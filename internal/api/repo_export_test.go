package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/arara-ide/arara-agent-gateway/internal/docker/fakedocker"
	"github.com/arara-ide/arara-agent-gateway/internal/github"
	"github.com/arara-ide/arara-agent-gateway/internal/instance"
)

func TestExportRepo(t *testing.T) {
	h := newHarness(t)
	in := h.env.Running(t, "export")
	endpoint := "/api/instances/" + in.ID + "/repos/octo/app/export"
	if got := h.do(t, http.MethodGet, endpoint, "", nil); got.status != 401 {
		t.Fatalf("unauthorized: %d", got.status)
	}
	if got := h.do(t, http.MethodGet, endpoint+"?dir=..%2Fsecret", adminKey, nil); got.status != 400 {
		t.Fatalf("traversal: %d", got.status)
	}
	for _, tc := range []struct{ exit, status int }{{2, 404}, {3, 413}, {0, 200}} {
		h.env.Engine.SetHandler(func(e *fakedocker.Exec) int {
			if tc.exit == 0 {
				fmt.Fprint(e.Stdout, `{"files":[]}`)
			}
			return tc.exit
		})
		got := h.do(t, http.MethodGet, endpoint+"?dir=src", adminKey, nil)
		if got.status != tc.status || got.header.Get("Cache-Control") != "no-store" {
			t.Fatalf("exit %d: %d %s", tc.exit, got.status, got.raw)
		}
	}
	if got := h.do(t, http.MethodGet, endpoint+"?agent=unknown", adminKey, nil); got.status != 404 {
		t.Fatalf("unknown agent: %d", got.status)
	}
	h.env.Engine.SetHandler(func(e *fakedocker.Exec) int {
		fmt.Fprint(e.Stdout, `{"files":[]}`)
		return 0
	})
	if got := h.do(t, http.MethodGet, endpoint+"?agent=codex&dir=site", adminKey, nil); got.status != 200 {
		t.Fatalf("agent export: %d %s", got.status, got.raw)
	}
	log := h.env.Engine.ExecLog()
	if cmd := log[len(log)-1].Cmd; len(cmd) < 5 || cmd[3] != github.WorktreeDir("octo", "app", "codex") || cmd[4] != "site" {
		t.Fatalf("agent root: %q", cmd)
	}
	h.env.Engine.SetHandler(func(e *fakedocker.Exec) int { return 2 })
	if got := h.do(t, http.MethodGet, endpoint+"?agent=claude", adminKey, nil); got.status != 404 || !strings.Contains(got.raw, `"code":"export_not_found"`) {
		t.Fatalf("missing worktree: %d %s", got.status, got.raw)
	}
	h.env.Engine.SetHandler(func(e *fakedocker.Exec) int { return 5 })
	if got := h.do(t, http.MethodGet, endpoint, adminKey, nil); got.status != 409 {
		t.Fatalf("changed: %d", got.status)
	}
	stopped := h.instance(t, "stopped-export")
	if got := h.do(t, http.MethodGet, "/api/instances/"+stopped+"/repos/octo/app/export", adminKey, nil); got.status != 409 {
		t.Fatalf("stopped instance: %d", got.status)
	}
}

func TestExportAgentWorkspace(t *testing.T) {
	h := newHarness(t)
	in := h.env.Running(t, "workspace-export")
	other := h.env.Running(t, "workspace-other")
	endpoint := "/api/instances/" + in.ID + "/agents/antigravity/export"
	if got := h.do(t, http.MethodGet, endpoint, "", nil); got.status != 401 {
		t.Fatalf("unauthorized: %d", got.status)
	}
	if got := h.do(t, http.MethodGet, endpoint+"?dir=..%2Fsecret", adminKey, nil); got.status != 400 {
		t.Fatalf("traversal: %d", got.status)
	}
	if got := h.do(t, http.MethodGet, "/api/instances/"+in.ID+"/agents/unknown/export", adminKey, nil); got.status != 404 {
		t.Fatalf("unknown agent: %d", got.status)
	}
	for _, tc := range []struct{ exit, status int }{{2, 404}, {3, 413}, {5, 409}, {0, 200}} {
		h.env.Engine.SetHandler(func(e *fakedocker.Exec) int {
			if tc.exit == 0 {
				fmt.Fprint(e.Stdout, `{"files":[]}`)
			}
			return tc.exit
		})
		got := h.do(t, http.MethodGet, endpoint+"?dir=site", adminKey, nil)
		if got.status != tc.status || got.header.Get("Cache-Control") != "no-store" {
			t.Fatalf("exit %d: %d %s", tc.exit, got.status, got.raw)
		}
	}
	log := h.env.Engine.ExecLog()
	if spec := log[len(log)-1]; spec.Container != "aag-"+in.ID || len(spec.Cmd) != 9 || spec.Cmd[3] != instance.AgentDir("antigravity") || spec.Cmd[4] != "site" || spec.Cmd[8] != "workspace" {
		t.Fatalf("workspace spec: %s %q", spec.Container, spec.Cmd)
	}
	if got := h.do(t, http.MethodGet, "/api/instances/"+other.ID+"/agents/claude/export", adminKey, nil); got.status != 200 {
		t.Fatalf("other instance: %d", got.status)
	}
	log = h.env.Engine.ExecLog()
	if spec := log[len(log)-1]; spec.Container != "aag-"+other.ID || spec.Cmd[3] != instance.AgentDir("claude") {
		t.Fatalf("isolation: %s %q", spec.Container, spec.Cmd)
	}
	stopped := h.instance(t, "stopped-workspace")
	if got := h.do(t, http.MethodGet, "/api/instances/"+stopped+"/agents/antigravity/export", adminKey, nil); got.status != 409 {
		t.Fatalf("stopped instance: %d", got.status)
	}
}

func TestExportManifest(t *testing.T) {
	h := newHarness(t)
	a, b := h.env.Running(t, "manifest"), h.env.Running(t, "manifest-other")
	h.env.Engine.SetHandler(func(e *fakedocker.Exec) int {
		fmt.Fprint(e.Stdout, `{"files":[{"path":"page.html","size":12,"contentBase64":"discard"}]}`)
		return 0
	})
	for _, tc := range []struct{ id, path, root string }{
		{a.ID, "repos/octo/app/manifest?agent=codex&dir=site", github.WorktreeDir("octo", "app", "codex")},
		{b.ID, "agents/claude/manifest?dir=site", instance.AgentDir("claude")},
	} {
		endpoint := "/api/instances/" + tc.id + "/" + tc.path
		if got := h.do(t, http.MethodGet, endpoint, "", nil); got.status != 401 {
			t.Fatalf("unauthorized: %d", got.status)
		}
		got := h.do(t, http.MethodGet, endpoint, adminKey, nil)
		if got.status != 200 || got.header.Get("Cache-Control") != "no-store" || strings.TrimSpace(got.raw) != `{"files":[{"path":"page.html","size":12}]}` {
			t.Fatalf("manifest: %d %s", got.status, got.raw)
		}
		log := h.env.Engine.ExecLog()
		if spec := log[len(log)-1]; spec.Container != "aag-"+tc.id || len(spec.Cmd) != 10 || spec.Cmd[3] != tc.root || spec.Cmd[4] != "site" || spec.Cmd[9] != "manifest" {
			t.Fatalf("wrong source %s %q", spec.Container, spec.Cmd)
		}
	}
	for _, tc := range []struct {
		path   string
		status int
	}{
		{"agents/unknown/manifest", 404},
		{"repos/octo/app/manifest?agent=unknown", 404},
		{"agents/claude/manifest?dir=../other", 400},
	} {
		if got := h.do(t, http.MethodGet, "/api/instances/"+a.ID+"/"+tc.path, adminKey, nil); got.status != tc.status {
			t.Fatalf("%s: %d", tc.path, got.status)
		}
	}
	stopped := h.instance(t, "stopped-manifest")
	if got := h.do(t, http.MethodGet, "/api/instances/"+stopped+"/agents/claude/manifest", adminKey, nil); got.status != 409 {
		t.Fatalf("stopped: %d", got.status)
	}
}
