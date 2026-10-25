const { existsSync, readFileSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { listPackage, extractFile } = require('@electron/asar');
const { execFileSync } = require('node:child_process');
const root = resolve(__dirname, '..');
const appPath = resolve(process.argv[2] || join(root, 'out/make/mac-arm64/Hearth.app'));
const mac = appPath.endsWith('.app');
const resources = join(appPath, mac ? 'Contents/Resources' : 'resources');
const archive = join(resources, 'app.asar');
const files = new Set(
  listPackage(archive).map((file) => file.replaceAll('\\', '/').replace(/^\//, '')),
);
for (const file of [
  '.vite/build/main.js',
  '.vite/build/runtime.js',
  '.vite/build/preload.js',
  '.vite/build/browser-annotation.js',
  '.vite/build/skills-cli-worker.js',
  '.vite/build/claude-title-worker.js',
  '.vite/renderer/main_window/index.html',
  'node_modules/electron-updater/package.json',
]) {
  if (!files.has(file)) throw new Error(`Missing packaged entry: ${file}`);
}
const manifest = JSON.parse(extractFile(archive, 'package.json').toString());
const source = JSON.parse(readFileSync(join(root, 'package.json'), 'utf8'));
if (manifest.version !== source.version || manifest.productName !== 'Hearth')
  throw new Error('Packaged application identity differs from source.');
for (const resource of [
  '.skills-cli',
  '.remote-relay',
  'node-pty',
  'node_modules/@parcel/watcher',
  'font-list',
  'app-update.yml',
]) {
  if (!existsSync(join(resources, resource)))
    throw new Error(`Missing runtime resource: ${resource}`);
}
for (const file of ['.vite/build/preload.js', '.vite/build/browser-annotation.js']) {
  const code = extractFile(archive, file).toString();
  if (/require\(["']\.\.?\//.test(code))
    throw new Error(`Sandboxed preload depends on another chunk: ${file}`);
}
if (mac) {
  for (const file of [
    'MacOS/hearth-notification-permission',
    'MacOS/hearth-display-metrics',
    'Resources/window-header.node',
  ]) {
    if (!existsSync(join(appPath, 'Contents', file)))
      throw new Error(`Missing native helper: ${file}`);
  }
  execFileSync('codesign', ['--verify', '--deep', '--strict', appPath], { stdio: 'inherit' });
}
console.log(
  `Verified Hearth ${manifest.version}: entries, updater, resources, isolated preloads${mac ? ', signature' : ''}`,
);
