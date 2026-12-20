package github

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/arara-ide/arara-agent-gateway/internal/docker"
	"github.com/arara-ide/arara-agent-gateway/internal/instance"
	"github.com/arara-ide/arara-agent-gateway/internal/store"
)

var (
	ErrInvalidExportDir = errors.New("invalid export directory")
	ErrExportNotFound   = errors.New("repository or directory not found")
	ErrExportTooLarge   = errors.New("export exceeds limits")
	ErrExportChanged    = errors.New("files changed during export")
)

const (
	MaxExportFiles      = 200
	MaxExportFileBytes  = 10 << 20
	MaxExportTotalBytes = 50 << 20
	exportTimeout       = 30 * time.Second
	exportOutputLimit   = 71 << 20
)

type exportLimits struct {
	files, fileBytes, totalBytes int64
}

var defaultExportLimits = exportLimits{files: MaxExportFiles, fileBytes: MaxExportFileBytes, totalBytes: MaxExportTotalBytes}

var exportEnv = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL="}

type ExportFile struct {
	Path          string `json:"path"`
	ContentBase64 string `json:"contentBase64"`
}

type ManifestEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

type exportList[T any] struct {
	Files []T `json:"files"`
}

type ExportResult = exportList[ExportFile]
type Manifest = exportList[ManifestEntry]

func ValidExportDir(dir string) bool {
	if path.IsAbs(dir) || strings.Contains(dir, `\`) || strings.ContainsFunc(dir, unicode.IsControl) {
		return false
	}
	for part := range strings.SplitSeq(dir, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

func ExportRoot(owner, name, agentName string) string {
	if agentName == "" {
		return RepoDir(owner, name)
	}
	return WorktreeDir(owner, name, agentName)
}

const (
	exportModeRepo      = "repo"
	exportModeWorkspace = "workspace"
)

func exportCommand(root, dir, mode string, limits exportLimits) []string {
	return []string{"node", "-e", exportScript, root, dir,
		strconv.FormatInt(limits.files, 10), strconv.FormatInt(limits.fileBytes, 10), strconv.FormatInt(limits.totalBytes, 10), mode}
}

func exportError(code int) error {
	switch code {
	case 0:
		return nil
	case 2:
		return ErrExportNotFound
	case 3:
		return ErrExportTooLarge
	case 5:
		return ErrExportChanged
	default:
		return ErrGitFailed
	}
}

func (w *Workspace) Export(ctx context.Context, in store.Instance, fullName, agentName, dir string) (ExportResult, error) {
	return readExport[ExportFile](ctx, w, in, fullName, agentName, dir, exportModeRepo, false)
}

func (w *Workspace) ExportAgentWorkspace(ctx context.Context, in store.Instance, agentName, dir string) (ExportResult, error) {
	return readExport[ExportFile](ctx, w, in, "", agentName, dir, exportModeWorkspace, false)
}

func (w *Workspace) Manifest(ctx context.Context, in store.Instance, fullName, agentName, dir string) (Manifest, error) {
	mode := exportModeWorkspace
	if fullName != "" {
		mode = exportModeRepo
	}
	return readExport[ManifestEntry](ctx, w, in, fullName, agentName, dir, mode, true)
}

func readExport[T any](ctx context.Context, w *Workspace, in store.Instance, fullName, agentName, dir, mode string, manifest bool) (exportList[T], error) {
	root := instance.AgentDir(agentName)
	if mode == exportModeRepo {
		owner, name, err := ParseFullName(fullName)
		if err != nil {
			return exportList[T]{}, err
		}
		root = ExportRoot(owner, name, agentName)
	}
	if !ValidExportDir(dir) {
		return exportList[T]{}, ErrInvalidExportDir
	}
	ctx, cancel := context.WithTimeout(ctx, exportTimeout)
	defer cancel()
	cmd := exportCommand(root, dir, mode, defaultExportLimits)
	limit := int64(exportOutputLimit)
	if manifest {
		cmd = append(cmd, "manifest")
		limit = 1 << 20
	}
	res, err := docker.Output(ctx, w.engine, docker.ExecSpec{Container: instance.ContainerName(in.ID), Cmd: cmd, Env: exportEnv}, nil, limit)
	if err != nil {
		return exportList[T]{}, err
	}
	if err := exportError(res.ExitCode); err != nil {
		return exportList[T]{}, err
	}
	var result exportList[T]
	if err := json.Unmarshal([]byte(res.Stdout), &result); err != nil || result.Files == nil {
		return exportList[T]{}, ErrGitFailed
	}
	return result, nil
}

const exportScript = `
const fs = require('fs');
const {spawnSync} = require('child_process');
const [root, requested, maxFiles, maxFile, maxTotal, mode, format] = process.argv.slice(1).map((value, index) => index < 2 || index > 4 ? value : Number(value));
const manifest = format === 'manifest';
const {O_RDONLY, O_NOFOLLOW, O_DIRECTORY, O_NONBLOCK} = fs.constants;
const secretNames = new Set(['.git', '.ssh', '.aws', '.gnupg', '.kube', '.docker', '.netrc', '.npmrc', '.pypirc', '.pgpass', '.htpasswd', '.git-credentials', 'credentials', 'credentials.json']);
const secretPrefixes = ['.env', 'id_rsa', 'id_dsa', 'id_ecdsa', 'id_ed25519'];
const secretSuffixes = ['.pem', '.key', '.p12', '.pfx'];
const sensitive = name => { const n = name.toLowerCase(); return secretNames.has(n) || secretPrefixes.some(p => n.startsWith(p)) || secretSuffixes.some(s => n.endsWith(s)); };
const fdPath = fd => '/proc/self/fd/' + fd;
const openDir = (fd, name) => fs.openSync(fdPath(fd) + '/' + name, O_RDONLY | O_NOFOLLOW | O_DIRECTORY);
const segments = value => value.split('/').filter(part => part && part !== '.');
const skippedDirs = new Set(['node_modules', '.vercel']);
let rootfd, dirfd, tracked = false;
try {
 rootfd = fs.openSync(root, O_RDONLY | O_NOFOLLOW | O_DIRECTORY);
 if (fs.readlinkSync(fdPath(rootfd)) !== root) process.exit(2);
 try {
  const marker = fs.lstatSync(fdPath(rootfd) + '/.git');
  tracked = marker.isDirectory() || marker.isFile();
 } catch (error) {
  if (error.code !== 'ENOENT') process.exit(2);
 }
 if (!tracked && mode !== 'workspace') process.exit(2);
 dirfd = rootfd;
 for (const part of segments(requested)) {
  if (sensitive(part)) process.exit(2);
  const next = openDir(dirfd, part);
  if (dirfd !== rootfd) fs.closeSync(dirfd);
  dirfd = next;
 }
} catch { process.exit(2); }
const listGitFiles = (options = []) => {
 const git = (args, extra) => spawnSync('git', ['-C', root, ...options, '-c', 'core.fsmonitor=false', ...args], {maxBuffer: 16 * 1024 * 1024, ...extra});
 const listPaths = ['ls-files', '-z', '--cached', '--others'];
 const listed = git([...listPaths, '--exclude-standard']);
 if (listed.error || listed.status !== 0) process.exit(4);
 const ignore = git(['check-ignore', '--no-index', '-z', '--stdin'], {input: listed.stdout});
 if (ignore.error || (ignore.status !== 0 && ignore.status !== 1)) process.exit(4);
 const ignored = new Set(ignore.stdout.toString().split('\0'));
 let araraIgnoreFd;
 try {
  araraIgnoreFd = fs.openSync(fdPath(rootfd) + '/.araraignore', O_RDONLY | O_NOFOLLOW | O_NONBLOCK);
 } catch (error) {
  if (error.code !== 'ENOENT') process.exit(4);
 }
 if (araraIgnoreFd !== undefined) {
  const stat = fs.fstatSync(araraIgnoreFd);
  if (!stat.isFile() || stat.nlink !== 1) process.exit(4);
  const araraIgnore = git([...listPaths, '--ignored', '--exclude-from=' + fdPath(3)], {stdio: ['ignore', 'pipe', 'pipe', araraIgnoreFd]});
  fs.closeSync(araraIgnoreFd);
  if (araraIgnore.error || araraIgnore.status !== 0 || araraIgnore.stderr.length) process.exit(4);
  for (const entry of araraIgnore.stdout.toString().split('\0')) ignored.add(entry);
 }
 return listed.stdout.toString().split('\0').filter(entry => !ignored.has(entry));
};
const listWorkspace = () => {
 const entries = [];
 let hasRules = false;
 const visit = (fd, base, depth) => {
  if (depth > 32) process.exit(3);
  let children;
  try { children = fs.readdirSync(fdPath(fd), {withFileTypes: true}); } catch { process.exit(4); }
  for (const child of children) {
   if (sensitive(child.name) || skippedDirs.has(child.name)) continue;
   const relative = base ? base + '/' + child.name : child.name;
   if (child.name === '.gitignore' || relative === '.araraignore') hasRules = true;
   if (child.isFile()) {
    entries.push(relative);
    if (entries.length > maxFiles) process.exit(3);
   } else if (child.isDirectory()) {
    let next;
    try { next = openDir(fd, child.name); } catch { continue; }
    try { visit(next, relative, depth + 1); } finally { fs.closeSync(next); }
   }
  }
 };
 visit(rootfd, '', 0);
 if (!hasRules) return entries;
 const metadata = fs.mkdtempSync('/tmp/aag-export-');
 process.once('exit', () => fs.rmSync(metadata, {recursive: true}));
 const init = spawnSync('git', ['init', '--quiet', '--bare', '--template=', metadata]);
 if (init.error || init.status !== 0) process.exit(4);
 const allowed = new Set(listGitFiles(['--git-dir=' + metadata, '--work-tree=' + root]));
 return entries.filter(entry => allowed.has(entry));
};
const entries = tracked ? listGitFiles() : listWorkspace();
const prefix = segments(requested).join('/');
const read = relative => {
 const names = relative.split('/'), opened = [];
 try {
  let fd = dirfd;
  for (const name of names.slice(0, -1)) { fd = openDir(fd, name); opened.push(fd); }
  fd = fs.openSync(fdPath(fd) + '/' + names.at(-1), O_RDONLY | O_NOFOLLOW | O_NONBLOCK);
  opened.push(fd);
  const stat = fs.fstatSync(fd);
  if (!stat.isFile() || stat.nlink !== 1) return null;
  if (stat.size > maxFile) process.exit(3);
  if (manifest) return stat.size;
  const buffer = Buffer.alloc(stat.size + 1);
  let size = 0, count;
  while (size < buffer.length && (count = fs.readSync(fd, buffer, size, buffer.length - size, null)) > 0) size += count;
  if (size !== stat.size) process.exit(5);
  return buffer.subarray(0, size);
 } catch (error) {
  if (['ENOENT', 'ELOOP', 'ENOTDIR'].includes(error.code)) return null;
  process.exit(4);
 } finally {
  for (const fd of opened.reverse()) fs.closeSync(fd);
 }
};
const files = [], seen = new Set();
let total = 0;
for (const entry of entries) {
 if (!entry || seen.has(entry)) continue;
 seen.add(entry);
 if (entry.split('/').some(part => !part || part === '.' || part === '..' || sensitive(part))) continue;
 if (prefix && !entry.startsWith(prefix + '/')) continue;
 const relative = prefix ? entry.slice(prefix.length + 1) : entry;
 const data = read(relative);
 if (data === null) continue;
 const size = manifest ? data : data.length;
 if (files.length >= maxFiles || total + size > maxTotal) process.exit(3);
 total += size;
 files.push(manifest ? {path: relative, size} : {path: relative, contentBase64: data.toString('base64')});
}
process.stdout.write(JSON.stringify({files}));
`
