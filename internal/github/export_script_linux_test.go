//go:build linux

package github

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func runExportScript(t *testing.T, root, dir string, limits exportLimits) (map[string]string, int) {
	t.Helper()
	return runExportScriptMode(t, root, dir, exportModeRepo, limits)
}

func runExportScriptMode(t *testing.T, root, dir, mode string, limits exportLimits) (map[string]string, int) {
	t.Helper()
	cmd := exec.Command("node", exportCommand(root, dir, mode, limits)[1:]...)
	cmd.Env = append(os.Environ(), exportEnv...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, exit.ExitCode()
	}
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	var result ExportResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("json: %v %q", err, stdout.String())
	}
	files := map[string]string{}
	for _, file := range result.Files {
		data, err := base64.StdEncoding.DecodeString(file.ContentBase64)
		if err != nil {
			t.Fatal(err)
		}
		files[file.Path] = string(data)
	}
	return files, 0
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exportRepo(t *testing.T) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside")
	write(t, filepath.Join(outside, "secret.txt"), "outside secret")
	repo := filepath.Join(base, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "init")
	write(t, filepath.Join(repo, "site", "index.html"), "<h1>home</h1>")
	write(t, filepath.Join(repo, "site", "assets", "app.css"), "body{}")
	write(t, filepath.Join(repo, "site", ".env.local"), "TOKEN=1")
	write(t, filepath.Join(repo, "site", "deploy.pem"), "key")
	write(t, filepath.Join(repo, "site", "ignored.log"), "log")
	write(t, filepath.Join(repo, ".gitignore"), "*.log\n")
	write(t, filepath.Join(repo, "readme.md"), "root")
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "commit", "-m", "init")
	write(t, filepath.Join(repo, "site", "draft.html"), "untracked")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(repo, "site", "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "site", "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(outside, "secret.txt"), filepath.Join(repo, "site", "hard.txt")); err != nil {
		t.Fatal(err)
	}
	return base, repo
}

func TestExportScriptReadsOnlySafeRepositoryFiles(t *testing.T) {
	_, repo := exportRepo(t)
	files, code := runExportScript(t, repo, "site", defaultExportLimits)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	keys := make([]string, 0, len(files))
	for key := range files {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"assets/app.css", "draft.html", "index.html"}) || files["index.html"] != "<h1>home</h1>" {
		t.Fatalf("files: %v", files)
	}
	for _, content := range files {
		if strings.Contains(content, "outside secret") {
			t.Fatal("exported content outside the repository")
		}
	}
	if all, code := runExportScript(t, repo, "", defaultExportLimits); code != 0 || all["readme.md"] != "root" || all["site/index.html"] == "" {
		t.Fatalf("root export %d: %v", code, all)
	}
}

func TestExportScriptRespectsAraraIgnore(t *testing.T) {
	base, repo := exportRepo(t)
	write(t, filepath.Join(repo, "site", "private.txt"), "tracked")
	write(t, filepath.Join(repo, "site", "private.log"), "excluded by Git")
	gitRun(t, repo, "add", "-f", "site/private.txt", "site/private.log")
	gitRun(t, repo, "commit", "-m", "synthetic private files")
	worktree := filepath.Join(base, "worktrees", "codex")
	gitRun(t, repo, "worktree", "add", "-b", "arara/codex", worktree, "HEAD")

	for _, root := range []string{repo, worktree} {
		write(t, filepath.Join(root, ".araraignore"), "/site/private.txt\n/site/drafts/\n!*.log\n")
		write(t, filepath.Join(root, "site", "drafts", "draft.html"), "untracked")
		write(t, filepath.Join(root, "other", "private.txt"), "visible")

		for _, scope := range []struct{ dir, prefix string }{{"", "site/"}, {"site", ""}} {
			files, code := runExportScript(t, root, scope.dir, defaultExportLimits)
			if code != 0 || files[scope.prefix+"index.html"] == "" {
				t.Fatalf("%s %q: exit %d, files %v", root, scope.dir, code, files)
			}
			for _, blocked := range []string{"private.txt", "private.log", "drafts/draft.html"} {
				if _, exists := files[scope.prefix+blocked]; exists {
					t.Errorf("%s %q: exported %q", root, scope.dir, blocked)
				}
			}
			if scope.dir == "" && files["other/private.txt"] != "visible" {
				t.Errorf("%s: anchored rule hid a file outside site/", root)
			}
		}
	}
}

func TestExportScriptFailsClosedOnUnsafeAraraIgnore(t *testing.T) {
	base, repo := exportRepo(t)
	ignore := filepath.Join(repo, ".araraignore")
	if err := os.Symlink(filepath.Join(base, "outside", "secret.txt"), ignore); err != nil {
		t.Fatal(err)
	}
	if _, code := runExportScript(t, repo, "site", defaultExportLimits); code != 4 {
		t.Fatalf("symlinked .araraignore: exit %d", code)
	}
	if err := os.Remove(ignore); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(ignore, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, code := runExportScript(t, repo, "site", defaultExportLimits); code != 4 {
		t.Fatalf("directory .araraignore: exit %d", code)
	}
}

func TestExportScriptRejectsUnsafeRoots(t *testing.T) {
	base, repo := exportRepo(t)
	for _, dir := range []string{"site/linkdir", "missing", "site/.env.local", ".git"} {
		if _, code := runExportScript(t, repo, dir, defaultExportLimits); code != 2 {
			t.Fatalf("%s: exit %d", dir, code)
		}
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(base, alias); err != nil {
		t.Fatal(err)
	}
	if _, code := runExportScript(t, filepath.Join(alias, "repo"), "site", defaultExportLimits); code != 2 {
		t.Fatalf("symlinked ancestor: exit %d", code)
	}
	if _, code := runExportScript(t, filepath.Join(base, "outside"), "", defaultExportLimits); code != 2 {
		t.Fatalf("not a repository: exit %d", code)
	}
}

func TestExportScriptEnforcesLimits(t *testing.T) {
	_, repo := exportRepo(t)
	for _, limits := range []exportLimits{
		{files: 2, fileBytes: 1 << 20, totalBytes: 1 << 20},
		{files: 200, fileBytes: 5, totalBytes: 1 << 20},
		{files: 200, fileBytes: 1 << 20, totalBytes: 20},
	} {
		if _, code := runExportScript(t, repo, "site", limits); code != 3 {
			t.Fatalf("%+v: exit %d", limits, code)
		}
	}
	if files, code := runExportScript(t, repo, "site", exportLimits{files: 3, fileBytes: 13, totalBytes: 28}); code != 0 || len(files) != 3 {
		t.Fatalf("exact limits: exit %d %v", code, files)
	}
}

func TestExportScriptReadsAgentWorktree(t *testing.T) {
	base, repo := exportRepo(t)
	worktree := filepath.Join(base, "worktrees", "codex")
	gitRun(t, repo, "worktree", "add", "-B", "arara/codex", worktree, "HEAD")
	write(t, filepath.Join(worktree, "site", "index.html"), "<h1>agent</h1>")
	files, code := runExportScript(t, worktree, "site", defaultExportLimits)
	if code != 0 || files["index.html"] != "<h1>agent</h1>" {
		t.Fatalf("worktree export %d: %v", code, files)
	}
	if main, _ := runExportScript(t, repo, "site", defaultExportLimits); main["index.html"] != "<h1>home</h1>" {
		t.Fatalf("clone export changed: %v", main)
	}
	if _, code := runExportScript(t, filepath.Join(base, "worktrees", "claude"), "site", defaultExportLimits); code != 2 {
		t.Fatalf("missing worktree: exit %d", code)
	}
}

func workspaceDir(t *testing.T) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside")
	write(t, filepath.Join(outside, "secret.txt"), "outside secret")
	root := filepath.Join(base, "antigravity")
	write(t, filepath.Join(root, "index.html"), "<h1>scratch</h1>")
	write(t, filepath.Join(root, "assets", "app.css"), "body{}")
	write(t, filepath.Join(root, ".env"), "TOKEN=1")
	write(t, filepath.Join(root, "deploy.key"), "key")
	write(t, filepath.Join(root, ".ssh", "id_ed25519"), "key")
	write(t, filepath.Join(root, ".vercel", "project.json"), "{}")
	write(t, filepath.Join(root, "node_modules", "lib", "index.js"), "dependency")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(outside, "secret.txt"), filepath.Join(root, "hard.txt")); err != nil {
		t.Fatal(err)
	}
	return base, root
}

func TestExportScriptReadsAgentWorkspaceWithoutRepository(t *testing.T) {
	_, root := workspaceDir(t)
	files, code := runExportScriptMode(t, root, "", exportModeWorkspace, defaultExportLimits)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	keys := make([]string, 0, len(files))
	for key := range files {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"assets/app.css", "index.html"}) || files["index.html"] != "<h1>scratch</h1>" {
		t.Fatalf("files: %v", files)
	}
	if sub, code := runExportScriptMode(t, root, "assets", exportModeWorkspace, defaultExportLimits); code != 0 || len(sub) != 1 || sub["app.css"] != "body{}" {
		t.Fatalf("subdirectory export %d: %v", code, sub)
	}
	if _, code := runExportScript(t, root, "", defaultExportLimits); code != 2 {
		t.Fatalf("repository mode without .git: exit %d", code)
	}
}

func TestExportScriptHonorsIgnoresWithoutRepository(t *testing.T) {
	_, root := workspaceDir(t)
	write(t, filepath.Join(root, ".araraignore"), "/index.html\n")
	write(t, filepath.Join(root, ".gitignore"), "package.json\n")
	write(t, filepath.Join(root, "assets", ".gitignore"), "app.css\n")
	write(t, filepath.Join(root, "package.json"), "{}")
	write(t, filepath.Join(root, "visible.txt"), "visible")
	files, code := runExportScriptMode(t, root, "", exportModeWorkspace, defaultExportLimits)
	if code != 0 || files["visible.txt"] != "visible" {
		t.Fatalf("workspace export %d: %v", code, files)
	}
	for _, path := range []string{"index.html", "package.json", "assets/app.css"} {
		if _, ok := files[path]; ok {
			t.Errorf("ignored path %q in export", path)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("workspace was initialized: %v", err)
	}
}

func TestExportScriptRejectsUnsafeAgentWorkspace(t *testing.T) {
	base, root := workspaceDir(t)
	for _, dir := range []string{"linkdir", "missing", ".ssh", "node_modules/../.ssh"} {
		if _, code := runExportScriptMode(t, root, dir, exportModeWorkspace, defaultExportLimits); code != 2 {
			t.Fatalf("%s: exit %d", dir, code)
		}
	}
	if _, code := runExportScriptMode(t, filepath.Join(base, "missing"), "", exportModeWorkspace, defaultExportLimits); code != 2 {
		t.Fatalf("missing workspace: exit %d", code)
	}
	if _, code := runExportScriptMode(t, root, "", exportModeWorkspace, exportLimits{files: 1, fileBytes: 1 << 20, totalBytes: 1 << 20}); code != 3 {
		t.Fatalf("file limit: exit %d", code)
	}
}

func TestExportScriptKeepsGitRulesInsideAgentWorkspace(t *testing.T) {
	_, repo := exportRepo(t)
	files, code := runExportScriptMode(t, repo, "site", exportModeWorkspace, defaultExportLimits)
	if code != 0 || files["ignored.log"] != "" || files["index.html"] != "<h1>home</h1>" {
		t.Fatalf("tracked workspace %d: %v", code, files)
	}
	if _, exists := files["ignored.log"]; exists {
		t.Fatal("gitignored file exported")
	}
}
