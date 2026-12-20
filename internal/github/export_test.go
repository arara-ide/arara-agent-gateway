package github_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/arara-ide/arara-agent-gateway/internal/docker/fakedocker"
	"github.com/arara-ide/arara-agent-gateway/internal/github"
	"github.com/arara-ide/arara-agent-gateway/internal/instance"
	"github.com/arara-ide/arara-agent-gateway/internal/store"
)

func TestExport(t *testing.T) {
	gh, _, env := setup(t)
	first := env.Running(t, "first")
	second := env.Running(t, "second")
	ws := github.NewWorkspace(gh, env.Engine)
	for _, dir := range []string{"../x", "a/../x", "/tmp", `a\b`, "a\nb", "a\x00b"} {
		if _, err := ws.Export(context.Background(), first, "octo/app", "", dir); !errors.Is(err, github.ErrInvalidExportDir) {
			t.Fatalf("%q: %v", dir, err)
		}
	}
	if _, err := ws.Export(context.Background(), first, "octo/../app", "", ""); !errors.Is(err, github.ErrInvalidRepo) {
		t.Fatalf("invalid repo: %v", err)
	}
	for _, tc := range []struct {
		code     int
		expected error
	}{{2, github.ErrExportNotFound}, {3, github.ErrExportTooLarge}, {4, github.ErrGitFailed}, {5, github.ErrExportChanged}, {1, github.ErrGitFailed}} {
		env.Engine.SetHandler(func(e *fakedocker.Exec) int { return tc.code })
		if _, err := ws.Export(context.Background(), first, "octo/app", "", "src"); !errors.Is(err, tc.expected) {
			t.Fatalf("exit %d: %v", tc.code, err)
		}
	}
	env.Engine.SetHandler(func(e *fakedocker.Exec) int {
		fmt.Fprint(e.Stdout, `{"files":null}`)
		return 0
	})
	if _, err := ws.Export(context.Background(), first, "octo/app", "", ""); !errors.Is(err, github.ErrGitFailed) {
		t.Fatalf("null files: %v", err)
	}
	env.Engine.SetHandler(func(e *fakedocker.Exec) int {
		fmt.Fprint(e.Stdout, `{"files":[{"path":"x.txt","contentBase64":"aGk="}]}`)
		return 0
	})
	for _, tc := range []struct {
		in    string
		agent string
		root  string
	}{
		{in: first.ID, root: github.RepoDir("octo", "app")},
		{in: second.ID, agent: "codex", root: github.WorktreeDir("octo", "app", "codex")},
	} {
		selected := first
		if tc.in == second.ID {
			selected = second
		}
		got, err := ws.Export(context.Background(), selected, "octo/app", tc.agent, "src")
		if err != nil || len(got.Files) != 1 || got.Files[0].Path != "x.txt" || got.Files[0].ContentBase64 != "aGk=" {
			t.Fatalf("got %+v %v", got, err)
		}
		log := env.Engine.ExecLog()
		spec := log[len(log)-1]
		if spec.Container != "aag-"+tc.in {
			t.Fatalf("wrong container: %s", spec.Container)
		}
		if len(spec.Cmd) != 9 || spec.Cmd[0] != "node" || spec.Cmd[3] != tc.root || spec.Cmd[4] != "src" || !slices.Equal(spec.Cmd[5:], []string{"200", "10485760", "52428800", "repo"}) {
			t.Fatalf("command: %q", spec.Cmd)
		}
		if !slices.Contains(spec.Env, "GIT_CONFIG_GLOBAL=/dev/null") || !slices.Contains(spec.Env, "GIT_CONFIG_NOSYSTEM=1") {
			t.Fatalf("env: %q", spec.Env)
		}
	}
}

func TestExportAgentWorkspace(t *testing.T) {
	gh, _, env := setup(t)
	first := env.Running(t, "first")
	second := env.Running(t, "second")
	ws := github.NewWorkspace(gh, env.Engine)
	for _, dir := range []string{"../x", "/tmp", `a\b`, "a\x00b"} {
		if _, err := ws.ExportAgentWorkspace(context.Background(), first, "antigravity", dir); !errors.Is(err, github.ErrInvalidExportDir) {
			t.Fatalf("%q: %v", dir, err)
		}
	}
	env.Engine.SetHandler(func(e *fakedocker.Exec) int { return 2 })
	if _, err := ws.ExportAgentWorkspace(context.Background(), first, "antigravity", ""); !errors.Is(err, github.ErrExportNotFound) {
		t.Fatalf("missing workspace: %v", err)
	}
	env.Engine.SetHandler(func(e *fakedocker.Exec) int {
		fmt.Fprint(e.Stdout, `{"files":[{"path":"index.html","contentBase64":"aGk="}]}`)
		return 0
	})
	for _, in := range []store.Instance{first, second} {
		got, err := ws.ExportAgentWorkspace(context.Background(), in, "antigravity", "site")
		if err != nil || len(got.Files) != 1 || got.Files[0].Path != "index.html" {
			t.Fatalf("got %+v %v", got, err)
		}
		log := env.Engine.ExecLog()
		spec := log[len(log)-1]
		if spec.Container != "aag-"+in.ID || len(spec.Cmd) != 9 || spec.Cmd[3] != instance.AgentDir("antigravity") || spec.Cmd[4] != "site" || spec.Cmd[8] != "workspace" {
			t.Fatalf("spec: %s %q", spec.Container, spec.Cmd)
		}
	}
}

func TestExportRoot(t *testing.T) {
	if got := github.ExportRoot("octo", "app", ""); got != github.RepoDir("octo", "app") {
		t.Fatalf("clone root: %s", got)
	}
	if got := github.ExportRoot("octo", "app", "claude"); got != github.WorktreeDir("octo", "app", "claude") {
		t.Fatalf("worktree root: %s", got)
	}
}
