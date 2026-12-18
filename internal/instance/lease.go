package instance

import (
	"context"
	"errors"
	"time"

	"github.com/arara-ide/arara-agent-gateway/internal/store"
)

var ErrInvalidLease = errors.New("invalid instance lease")

type LeaseCommand struct {
	Action     string    `json:"action"`
	Generation int64     `json:"generation"`
	ExpiresAt  time.Time `json:"expires_at,omitempty"`
}

func (m *Manager) ApplyLease(ctx context.Context, id string, command LeaseCommand) (store.Instance, error) {
	if command.Generation <= 0 || command.Generation > 1<<53-1 {
		return store.Instance{}, ErrInvalidLease
	}
	unlock := m.lock(id)
	defer unlock()
	in, err := m.store.GetInstance(ctx, id)
	if err != nil {
		return store.Instance{}, err
	}
	current, err := m.store.InstanceLease(ctx, id)
	if err != nil {
		return store.Instance{}, err
	}
	if command.Generation < current.Generation {
		return store.Instance{}, ErrNotRunning
	}
	if command.Action == "stop" {
		return m.stopLeaseLocked(ctx, id, command.Generation)
	}
	now := m.now()
	if !command.ExpiresAt.After(now) || command.ExpiresAt.After(now.Add(31*time.Minute)) {
		return store.Instance{}, ErrNotRunning
	}
	next := store.InstanceLease{Generation: command.Generation, DeadlineMS: command.ExpiresAt.UnixMilli()}
	switch command.Action {
	case "renew":
		if current.Generation != next.Generation || current.DeadlineMS <= now.UnixMilli() || in.State != store.StateRunning {
			return store.Instance{}, ErrNotRunning
		}
		if next.DeadlineMS > current.DeadlineMS {
			err = m.store.SetInstanceLease(ctx, id, next)
		}
		return in, err
	case "start":
		if current.Generation == next.Generation {
			if current.DeadlineMS <= now.UnixMilli() {
				return store.Instance{}, ErrNotRunning
			}
			return m.startLocked(ctx, id)
		}
		if current.Generation != 0 && in.State != store.StateStopped {
			if _, err := m.stopLeaseLocked(ctx, id, current.Generation); err != nil {
				return store.Instance{}, err
			}
		}
		if err := m.store.SetInstanceLease(ctx, id, next); err != nil {
			return store.Instance{}, err
		}
		return m.startLocked(ctx, id)
	default:
		return store.Instance{}, ErrInvalidLease
	}
}

func (m *Manager) closeLease(ctx context.Context, id string) error {
	lease, err := m.store.InstanceLease(ctx, id)
	if err != nil || lease.Generation == 0 {
		return err
	}
	return m.store.SetInstanceLease(ctx, id, store.InstanceLease{Generation: lease.Generation})
}

func (m *Manager) stopLeaseLocked(ctx context.Context, id string, generation int64) (store.Instance, error) {
	if err := m.store.SetInstanceLease(ctx, id, store.InstanceLease{Generation: generation}); err != nil {
		return store.Instance{}, err
	}
	return m.stopLocked(ctx, id)
}

func (m *Manager) WatchLeases(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := m.expireLeases(ctx); err != nil {
				m.log.Warn("lease expiration scan failed", "error", err)
			}
		}
	}
}

func (m *Manager) expireLeases(ctx context.Context) error {
	ids, err := m.store.ExpiredInstances(ctx, m.now().UnixMilli())
	if err != nil {
		return err
	}
	for _, id := range ids {
		lock := m.instanceLock(id)
		if !lock.TryLock() {
			continue
		}
		go func() {
			defer lock.Unlock()
			attempt, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			lease, err := m.store.InstanceLease(attempt, id)
			if err == nil && lease.Generation != 0 && lease.DeadlineMS <= m.now().UnixMilli() {
				_, err = m.stopLeaseLocked(attempt, id, lease.Generation)
			}
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				m.log.Warn("lease stop failed", "instance", id, "error", err)
			}
		}()
	}
	return nil
}
