package preview

const (
	projectDir  = "/tmp/project"
	readyMarker = "/tmp/preview-ready"
	port        = "4173"
)

const launcher = `
const fs = require('node:fs');
const {spawn} = require('node:child_process');
const {createServer} = require('node:http');
const path = require('node:path');
const [project, marker, port, lifetime] = process.argv.slice(1);
setTimeout(() => process.exit(0), Number(lifetime));
const env = {PATH: '/usr/local/bin:/usr/bin:/bin', HOME: '/tmp', NODE_ENV: 'production', PORT: port, HOST: '127.0.0.1', npm_config_offline: 'true', npm_config_update_notifier: 'false'};
fs.mkdirSync(project, {recursive: true});
const run = args => new Promise((resolve, reject) => {
  const child = spawn('npm', args, {cwd: project, env, stdio: 'ignore'});
  child.on('error', reject);
  child.on('exit', code => code === 0 ? resolve() : reject(new Error('project command failed')));
});
const type = new Map([['.html','text/html'], ['.js','text/javascript'], ['.mjs','text/javascript'], ['.css','text/css'], ['.json','application/json'], ['.svg','image/svg+xml'], ['.png','image/png'], ['.jpg','image/jpeg'], ['.jpeg','image/jpeg'], ['.webp','image/webp'], ['.gif','image/gif'], ['.ico','image/x-icon'], ['.woff','font/woff'], ['.woff2','font/woff2'], ['.wasm','application/wasm']]);
function serveStatic(root) {
  createServer((req, res) => {
    try {
      const pathname = decodeURIComponent(new URL(req.url, 'http://preview').pathname);
      let target = fs.realpathSync(path.join(root, pathname.endsWith('/') ? pathname + 'index.html' : pathname));
      if (!target.startsWith(root + '/') || !fs.statSync(target).isFile()) throw new Error('missing');
      res.setHeader('content-type', type.get(path.extname(target).toLowerCase()) || 'application/octet-stream');
      fs.createReadStream(target).on('error', () => res.destroy()).pipe(res);
    } catch { res.writeHead(404).end(); }
  }).listen(Number(port), '127.0.0.1');
}
async function launch() {
  process.chdir(project);
  const manifest = fs.existsSync('package.json') ? JSON.parse(fs.readFileSync('package.json', 'utf8')) : {};
  if (manifest.scripts?.build) await run(['run', 'build']);
  if (manifest.scripts?.start) return run(['run', 'start']);
  const root = ['dist', 'build', 'out', '.'].find(dir => fs.existsSync(path.join(dir, 'index.html')));
  if (!root) throw new Error('missing entry point');
  const resolved = fs.realpathSync(root);
  if (resolved !== project && !resolved.startsWith(project + '/')) throw new Error('invalid root');
  serveStatic(resolved);
}
const wait = setInterval(() => {
  if (!fs.existsSync(marker)) return;
  clearInterval(wait);
  launch().catch(() => process.exit(1));
}, 100);
`

const readResponse = `
const {request} = require('node:http');
const [port, path, limit] = process.argv.slice(1);
const req = request({host:'127.0.0.1',port,path,method:'GET'}, res => {
  let size = 0;
  const chunks = [];
  res.on('data', chunk => {
    size += chunk.length;
    if (size > Number(limit)) process.exit(3);
    chunks.push(chunk);
  });
  res.on('end', () => process.stdout.write(JSON.stringify({
    status: res.statusCode,
    contentType: (res.headers['content-type'] || 'application/octet-stream').slice(0, 255),
    contentBase64: Buffer.concat(chunks).toString('base64'),
  })));
  res.on('error', () => process.exit(2));
});
setTimeout(() => process.exit(2), 4000).unref();
req.on('error', () => process.exit(2));
req.end();
`
