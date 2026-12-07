package preview

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/arara-ide/arara-agent-gateway/internal/docker"
	"github.com/arara-ide/arara-agent-gateway/internal/docker/fakedocker"
	"github.com/arara-ide/arara-agent-gateway/internal/github"
)

func TestArchiveRejectsUnsafeFiles(t *testing.T) {
	for _, name := range []string{"", ".", "..", "../escape", "/root", "x/../escape", "x//escape", "x\\escape", "x%2fescape"} {
		if _, err := archive([]github.ExportFile{{Path: name, ContentBase64: "aGk="}}); !errors.Is(err, ErrInvalidFiles) {
			t.Errorf("accepted path %q", name)
		}
	}
	for _, files := range [][]github.ExportFile{
		nil,
		{{Path: "same"}, {Path: "same"}},
		{{Path: "bad64", ContentBase64: "AB=="}},
	} {
		if _, err := archive(files); !errors.Is(err, ErrInvalidFiles) {
			t.Errorf("accepted invalid files: %#v", files)
		}
	}
}

func TestPreviewRuntimeIsolationAndExpiry(t *testing.T) {
	ctx := context.Background()
	engine := fakedocker.New("fixture")
	engine.SetHandler(func(e *fakedocker.Exec) int {
		_, _ = io.Copy(io.Discard, e.Stdin)
		return 0
	})
	m := New(engine, "fixture", "", "local", 4)
	t.Cleanup(func() { _ = m.Shutdown(ctx) })
	files := func() ([]github.ExportFile, error) {
		return []github.ExportFile{{Path: "index.html", ContentBase64: "aGk="}}, nil
	}
	if err := m.Start(ctx, "owner", "site", files); err != nil {
		t.Fatal(err)
	}
	s := m.sessions["owner"]
	c, ok := engine.Container(s.container)
	if !ok {
		t.Fatal("missing preview sandbox")
	}
	spec := c.Spec
	if spec.Network != "none" || spec.Memory != 256<<20 || spec.NanoCPUs != 500_000_000 || spec.Pids != 64 ||
		spec.User != "1000:1000" || !spec.AutoRemove || len(spec.Mounts) != 0 || len(spec.Env) != 0 || spec.Labels[containerLabel] != "local" {
		t.Fatalf("unsafe preview container: %+v", spec)
	}
	if err := m.stop(ctx, "owner", "site", s); err != nil {
		t.Fatal(err)
	}
	if _, ok := engine.Container(s.container); !ok {
		t.Fatal("a stale expiry callback stopped an active session")
	}
	m.mu.Lock()
	s.idle = time.Now().Add(-time.Second)
	m.mu.Unlock()
	if _, err := m.Read(ctx, "owner", "site", "/"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired preview read: %v", err)
	}
	if err := m.stop(ctx, "owner", "site", s); err != nil {
		t.Fatal(err)
	}
	if _, ok := engine.Container(s.container); ok {
		t.Fatal("expired preview container survived")
	}
}

func TestReconcileOnlyRemovesContainersInNamespace(t *testing.T) {
	ctx := context.Background()
	engine := fakedocker.New("fixture")
	for name, scope := range map[string]string{"ours": "local", "live": "local", "other": "other"} {
		_, err := engine.CreateContainer(ctx, docker.ContainerSpec{Name: name, Image: "fixture", Labels: map[string]string{containerLabel: scope}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.StartContainer(ctx, "live"); err != nil {
		t.Fatal(err)
	}
	if err := New(engine, "fixture", "", "local", 4).Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"ours": false, "live": false, "other": true} {
		if _, got := engine.Container(name); got != want {
			t.Errorf("%s exists = %v, want %v", name, got, want)
		}
	}
}
