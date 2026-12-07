const { spawnSync } = require('node:child_process');
const { mkdirSync, mkdtempSync, readFileSync, readdirSync, copyFileSync, existsSync, rmSync } = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const revision = 'ae6f25256f48bfa48a0f302801cbc682914c2c4b';
const root = path.resolve(__dirname, '../../../..');
const source = process.env.HEARTH_SIMULATOR_SOURCE;
const arch = process.env.HEARTH_SIMULATOR_ARCH || process.arch;
if (process.platform !== 'darwin' || !['arm64', 'x64'].includes(arch))
  throw new Error('The Simulator helper requires macOS on arm64 or x64.');
function run(command, args, cwd = root, env = process.env) {
  const result = spawnSync(command, args, { cwd, env, stdio: 'inherit' });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`${command} failed (${result.status})`);
}
const targetArch = arch === 'x64' ? 'x86_64' : 'arm64';
if (process.argv[2] === '--from-source' && process.argv.length === 3) {
  const checkout = mkdtempSync(path.join(os.tmpdir(), 'hearth-idb-'));
  const env = { ...process.env, IDB_BUILD_ARCH: targetArch, HEARTH_SIMULATOR_SOURCE: checkout };
  try {
    run('git', ['init', '--quiet'], checkout);
    run('git', ['fetch', '--depth=1', 'https://github.com/facebook/idb.git', revision], checkout);
    run('git', ['checkout', '--quiet', '--detach', 'FETCH_HEAD'], checkout);
    run('git', ['apply', path.join(__dirname, 'idb-change-cadence.patch')], checkout);
    run('./build.sh', ['build', 'libraries'], checkout, env);
    run('./build.sh', ['build', 'library-package'], checkout, env);
    run(process.execPath, [__filename], root, env);
  } finally {
    rmSync(checkout, { recursive: true, force: true });
  }
  process.exit(0);
}
if (!source || process.argv.length !== 2)
  throw new Error('Use --from-source or set HEARTH_SIMULATOR_SOURCE to a built idb checkout.');
const actual = spawnSync('git', ['rev-parse', 'HEAD'], { cwd: source, encoding: 'utf8' });
if (actual.stdout?.trim() !== revision)
  throw new Error(`Native dependency must be pinned to ${revision}`);
const library = path.join(source, 'Build/LibraryPackage');
const manifest = JSON.parse(readFileSync(path.join(source, 'LibraryPackage.json'), 'utf8'));
const names = ['FBSimulatorControl', 'FBSimulatorVideo', 'FBSimulatorServices', 'FBSimulatorAX'];
const archives = [...new Set(names.flatMap((name) => manifest.libraries[name].archives))];
const frameworks = [...new Set(names.flatMap((name) => manifest.libraries[name].frameworks))];
const weakLibraries = [...new Set(names.flatMap((name) =>
  manifest.libraries[name].linker_flags.filter((flag) => flag.endsWith('.tbd')),
))];
const slice = `macos-${targetArch}`;
const args = [
  '-parse-as-library',
  '-swift-version',
  '5',
  '-target',
  `${targetArch}-apple-macos15.0`,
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
for (const stub of weakLibraries)
  args.push('-Xlinker', '-weak_library', '-Xlinker', path.join(library, stub));
const output = path.join(root, '.native/simulator', arch);
mkdirSync(output, { recursive: true });
args.push(
  path.join(root, 'apps/desktop/native/simulator/main.swift'),
  path.join(root, 'apps/desktop/native/simulator/text_paste.swift'),
  '-o',
  path.join(output, 'hearth-simulator'),
);
run('/usr/bin/xcrun', ['swiftc', ...args]);
const guest = path.join(source, 'Build/Products/Release-iphonesimulator/SimulatorFrameworkBridge-iOS');
const packagedGuest = path.join(library, 'Resources/SimulatorFrameworkBridge-iOS');
copyFileSync(existsSync(packagedGuest) ? packagedGuest : guest, path.join(output, 'SimulatorFrameworkBridge-iOS'));
copyFileSync(path.join(source, 'LICENSE'), path.join(output, 'idb-LICENSE'));
run('/usr/bin/codesign', ['--force', '--sign', '-', path.join(output, 'hearth-simulator')]);
