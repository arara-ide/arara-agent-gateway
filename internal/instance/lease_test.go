package instance_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/arara-ide/arara-agent-gateway/internal/instance"
	"github.com/arara-ide/arara-agent-gateway/internal/store"
	"github.com/arara-ide/arara-agent-gateway/internal/testutil"
)

func TestLeaseFencesDelayedStartsStopsAndRuns(t *testing.T) {
	env := testutil.NewEnv(t, 10)
	ctx := context.Background()
	in, err := env.Instances.Create(ctx, "leased")
	if err != nil {
		t.Fatal(err)
	}
	apply := func(action string, generation int64) error {
		_, err := env.Instances.ApplyLease(ctx, in.ID, instance.LeaseCommand{
			Action: action, Generation: generation, ExpiresAt: env.Clock.Now().Add(time.Minute),
		})
		return err
	}
	if err := apply("stop", 1); err != nil {
		t.Fatal(err)
	}
	if err := apply("start", 1); !errors.Is(err, instance.ErrNotRunning) {
		t.Fatalf("closed generation start: %v", err)
	}
	if err := apply("start", 2); err != nil {
		t.Fatal(err)
	}
	if err := apply("stop", 1); !errors.Is(err, instance.ErrNotRunning) {
		t.Fatalf("stale stop: %v", err)
	}
	if _, err := env.Instances.AcquireLease(ctx, in.ID, 1); !errors.Is(err, instance.ErrNotRunning) {
		t.Fatalf("stale run: %v", err)
	}
	release, err := env.Instances.AcquireLease(ctx, in.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestLeaseWatcherStopsBusyRuntimeAndRestartPreservesExpiredFence(t *testing.T) {
	env := testutil.NewEnv(t, 10)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in, err := env.Instances.Create(ctx, "leased")
	if err != nil {
		t.Fatal(err)
	}
	start := instance.LeaseCommand{Action: "start", Generation: 1, ExpiresAt: env.Clock.Now().Add(time.Minute)}
	if _, err := env.Instances.ApplyLease(ctx, in.ID, start); err != nil {
		t.Fatal(err)
	}
	release, err := env.Instances.AcquireLease(ctx, in.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	env.Clock.Advance(time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.Instances.WatchLeases(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	deadline := time.Now().Add(4 * time.Second)
	for {
		current, err := env.Store.GetInstance(ctx, in.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == store.StateStopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expired busy container was not stopped")
		}
		time.Sleep(20 * time.Millisecond)
	}
	restarted := instance.NewManager(env.Store, env.Engine, testutil.Settings(10), env.Clock.Now, testutil.Logger())
	if err := restarted.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	start.ExpiresAt = env.Clock.Now().Add(time.Minute)
	if _, err := restarted.ApplyLease(ctx, in.ID, start); !errors.Is(err, instance.ErrNotRunning) {
		t.Fatalf("replayed start after restart: %v", err)
	}
}

func TestLeaseRenewalCannotReviveAnExpiredRuntime(t *testing.T) {
	env := testutil.NewEnv(t, 10)
	ctx := context.Background()
	in, err := env.Instances.Create(ctx, "leased")
	if err != nil {
		t.Fatal(err)
	}
	start := instance.LeaseCommand{Action: "start", Generation: 1, ExpiresAt: env.Clock.Now().Add(time.Minute)}
	if _, err := env.Instances.ApplyLease(ctx, in.ID, start); err != nil {
		t.Fatal(err)
	}
	renew := instance.LeaseCommand{Action: "renew", Generation: 1, ExpiresAt: env.Clock.Now().Add(2 * time.Minute)}
	if _, err := env.Instances.ApplyLease(ctx, in.ID, renew); err != nil {
		t.Fatal(err)
	}
	env.Clock.Advance(time.Minute)
	release, err := env.Instances.AcquireLease(ctx, in.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	release()
	env.Clock.Advance(time.Minute)
	renew.ExpiresAt = env.Clock.Now().Add(time.Minute)
	if _, err := env.Instances.ApplyLease(ctx, in.ID, renew); !errors.Is(err, instance.ErrNotRunning) {
		t.Fatalf("expired renewal: %v", err)
	}
}

func TestReconcileClosesLeaseExpiredWhileGatewayWasOffline(t *testing.T) {
	env := testutil.NewEnv(t, 10)
	ctx := context.Background()
	in, err := env.Instances.Create(ctx, "leased")
	if err != nil {
		t.Fatal(err)
	}
	start := instance.LeaseCommand{Action: "start", Generation: 1, ExpiresAt: env.Clock.Now().Add(time.Minute)}
	if _, err := env.Instances.ApplyLease(ctx, in.ID, start); err != nil {
		t.Fatal(err)
	}
	env.Clock.Advance(time.Minute)
	restarted := instance.NewManager(env.Store, env.Engine, testutil.Settings(10), env.Clock.Now, testutil.Logger())
	if err := restarted.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := env.Engine.Container(instance.ContainerName(in.ID)); ok {
		t.Fatal("reconciliation kept the expired container")
	}
	start.ExpiresAt = env.Clock.Now().Add(time.Minute)
	if _, err := restarted.ApplyLease(ctx, in.ID, start); !errors.Is(err, instance.ErrNotRunning) {
		t.Fatalf("replayed start after expiration during downtime: %v", err)
	}
}
