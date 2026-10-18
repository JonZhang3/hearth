const { spawnSync } = require('node:child_process');
const { mkdirSync, readFileSync, readdirSync, copyFileSync, existsSync } = require('node:fs');
const path = require('node:path');

const revision = 'ae6f25256f48bfa48a0f302801cbc682914c2c4b';
const root = path.resolve(__dirname, '..');
const source = process.env.HEARTH_SIMULATOR_SOURCE;
const arch = process.env.HEARTH_SIMULATOR_ARCH || process.arch;
if (process.platform !== 'darwin' || !source || !['arm64', 'x64'].includes(arch))
  throw new Error('Set HEARTH_SIMULATOR_SOURCE to the pinned idb checkout on macOS.');
function run(command, args, cwd = root) {
  const result = spawnSync(command, args, { cwd, stdio: 'inherit' });
  if (result.status !== 0) throw new Error(`${command} failed (${result.status})`);
}
const actual = spawnSync('git', ['rev-parse', 'HEAD'], { cwd: source, encoding: 'utf8' });
if (actual.stdout.trim() !== revision)
  throw new Error(`Native dependency must be pinned to ${revision}`);
const library = path.join(source, 'Build/LibraryPackage');
const manifest = JSON.parse(readFileSync(path.join(library, 'manifest.json'), 'utf8'));
const names = ['FBSimulatorControl', 'FBSimulatorVideo'];
const archives = [...new Set(names.flatMap((name) => manifest.libraries[name].archives))];
const frameworks = [...new Set(names.flatMap((name) => manifest.libraries[name].frameworks))];
const slice = `macos-${arch === 'x64' ? 'x86_64' : 'arm64'}`;
const args = [
  '-parse-as-library',
  '-swift-version',
  '5',
  '-target',
  `${arch === 'x64' ? 'x86_64' : 'arm64'}-apple-macos15.0`,
];
for (const entry of readdirSync(library).filter(
  (entry) => entry.endsWith('.xcframework') && !entry.includes('Stub'),
)) {
  const directory = path.join(library, entry, slice);
  args.push('-I', directory);
  if (existsSync(path.join(directory, 'Headers'))) args.push('-I', path.join(directory, 'Headers'));
}
args.push('-I', path.join(library, 'PrivateHeaders'));
for (const archive of archives)
  args.push(path.join(library, `${archive.slice(3, -2)}.xcframework`, slice, archive));
for (const framework of frameworks) args.push('-framework', framework.replace(/\.framework$/, ''));
args.push(
  '-Xlinker',
  '-weak_library',
  '-Xlinker',
  path.join(library, 'PrivateHeaders/CoreSimulator/CoreSimulator.tbd'),
);
const output = path.join(root, '.native/simulator', arch);
mkdirSync(output, { recursive: true });
args.push(
  path.join(root, 'apps/desktop/native/simulator/main.swift'),
  '-o',
  path.join(output, 'hearth-simulator'),
);
run('/usr/bin/xcrun', ['swiftc', ...args]);
copyFileSync(path.join(source, 'LICENSE'), path.join(output, 'idb-LICENSE'));
run('/usr/bin/codesign', ['--force', '--sign', '-', path.join(output, 'hearth-simulator')]);
