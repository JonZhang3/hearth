// Builds the actual application and its supervised Runtime together.
const fs = require('node:fs');
const os = require('node:os');
const { createHash } = require('node:crypto');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const root = path.resolve(__dirname, '../../..');
const buildOnly = process.argv.includes('--build-only');
const updateValidation = process.argv.includes('--update-validation');
if (updateValidation) require('../../../scripts/require-window-tests.cjs')();
const nativeArgs = process.argv.slice(2).filter((value) => value !== '--build-only' && value !== '--update-validation');
const rootArgument = nativeArgs.findIndex((value) => value === '--data-root' || value === '-data-root');
const assignedRoot = nativeArgs.find((value) => /^--?data-root=/.test(value));
const dataRoot = rootArgument !== -1 ? nativeArgs[rootArgument + 1] : assignedRoot?.slice(assignedRoot.indexOf('=') + 1);
if (updateValidation && (!dataRoot || !path.isAbsolute(dataRoot))) throw new Error('Update validation requires an explicit isolated absolute data root.');
const identifier = updateValidation ? 'dev.hearth.native.update-validation' : 'dev.hearth.native';
const updateFlags = [];
if (updateValidation) {
 const feed = new URL(process.env.HEARTH_VALIDATE_UPDATE_FEED ?? '');
 const key = process.env.HEARTH_VALIDATE_UPDATE_KEY ?? '';
 if (feed.protocol !== 'http:' || !['127.0.0.1', '[::1]'].includes(feed.hostname) || feed.username || feed.password || !/^[A-Za-z0-9+/]{43}=$/.test(key) || Buffer.from(key, 'base64').length !== 32) throw new Error('Update validation requires a loopback feed and an ephemeral Ed25519 public key.');
 updateFlags.push('-X github.com/egoist/mygo.production=1', `-X github.com/egoist/mygo.packageUpdateFeed=${feed.href}`, `-X github.com/egoist/mygo.packageUpdateKey=${key}`);
}
const markdownBuild = spawnSync('bun', ['build', 'apps/desktop-native/scripts/markdown-parser.ts', '--target=browser', '--conditions=react-native', '--format=iife', '--outfile=apps/desktop-native/internal/markdown/parser.js'], { cwd: root, stdio: 'inherit' });
if (markdownBuild.status !== 0) process.exit(markdownBuild.status ?? 1);
const version = updateValidation ? process.env.HEARTH_VALIDATE_UPDATE_VERSION : require(path.join(root, 'apps/desktop/package.json')).version;
if (!/^\d+\.\d+\.\d+$/.test(version ?? '')) throw new Error('A valid build version is required.');
const validationEnvironment = updateValidation
 ? '<key>LSEnvironment</key><dict><key>HEARTH_RUN_WINDOW_TESTS</key><string>1</string><key>HEARTH_VALIDATE_APP_UPDATES</key><string>1</string></dict>'
 : process.env.HEARTH_RUN_WINDOW_TESTS === '1' && process.env.HEARTH_VALIDATE_SETTINGS === '1'
 ? '<key>LSEnvironment</key><dict><key>HEARTH_RUN_WINDOW_TESTS</key><string>1</string><key>HEARTH_VALIDATE_SETTINGS</key><string>1</string></dict>'
 : '';
// Keep Launch Services and permission identity bound to one development bundle.
const slot = process.env.HEARTH_VALIDATE_UPDATE_SLOT ?? 'current';
if (updateValidation && !['current', 'next'].includes(slot)) throw new Error('Unknown update validation slot.');
const directory = path.join(root, '.native', updateValidation ? `update-validation-${slot}` : 'desktop');
fs.mkdirSync(directory, { recursive: true });
const contents = path.join(directory, 'Hearth Native.app', 'Contents');
const bin = process.platform === 'darwin' ? path.join(contents, 'MacOS') : directory;
fs.mkdirSync(bin, { recursive: true });
const resources = process.platform === 'darwin' ? path.join(contents, 'Resources') : directory;
fs.mkdirSync(resources, { recursive: true });
// Read the manifest from the same MyGo module selected for the Go build.
const terminalPackage = spawnSync('go', ['list', '-f', '{{.Dir}}', 'github.com/egoist/mygo/plugins/terminal'], {
 cwd: root,
 encoding: 'utf8',
 stdio: ['ignore', 'pipe', 'inherit'],
});
if (terminalPackage.error) throw terminalPackage.error;
if (terminalPackage.status !== 0) process.exit(terminalPackage.status ?? 1);
const terminalManifest = require(path.join(terminalPackage.stdout.trim(), 'mygo-plugin.json'));
const terminalOS = { darwin: 'darwin', linux: 'linux', win32: 'windows' }[process.platform];
const terminalArch = { arm64: 'arm64', x64: 'amd64' }[process.arch];
const terminalLibrary = terminalManifest.libraries[0].files[terminalOS + '-' + terminalArch];
if (!terminalLibrary) throw new Error('No bundled Ghostty library for this platform');
const terminalDestination = path.join(resources, terminalLibrary.name);
const terminalCacheBase = process.platform === 'darwin'
 ? path.join(os.homedir(), 'Library', 'Caches')
 : process.platform === 'win32' ? process.env.LOCALAPPDATA : process.env.XDG_CACHE_HOME || path.join(os.homedir(), '.cache');
const terminalCached = path.join(terminalCacheBase || os.tmpdir(), 'mygo', 'natives', terminalLibrary.sha256, terminalLibrary.name);
const matchesTerminalHash = (file) => fs.existsSync(file) &&
 createHash('sha256').update(fs.readFileSync(file)).digest('hex') === terminalLibrary.sha256;
if (!matchesTerminalHash(terminalDestination)) {
 if (matchesTerminalHash(terminalCached)) {
  fs.copyFileSync(terminalCached, terminalDestination);
 } else {
  const staging = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-ghostty-'));
  try {
   const temporary = path.join(staging, terminalLibrary.name);
   const download = spawnSync('curl', ['--fail', '--silent', '--show-error', '--location', '--output', temporary, terminalLibrary.url], { stdio: 'inherit' });
   if (download.status !== 0 || !matchesTerminalHash(temporary)) throw new Error('Cannot verify bundled Ghostty library');
   fs.copyFileSync(temporary, terminalDestination);
  } finally {
   fs.rmSync(staging, { recursive: true, force: true });
  }
 }
}

const relayBuild=spawnSync(process.execPath,[path.join(__dirname, 'build-native-relay.cjs'),'--all'],{cwd:root,encoding:'utf8',stdio:['ignore','pipe','inherit']});
if(relayBuild.status!==0)process.exit(relayBuild.status??1);
fs.cpSync(relayBuild.stdout.trim(),path.join(resources,'native-relay'),{recursive:true});

fs.copyFileSync(path.join(root, 'apps/desktop-native/internal/runtime/assets/script-discovery-NOTICES.txt'), path.join(resources, 'script-discovery-NOTICES.txt'));

fs.copyFileSync(path.join(root, 'apps/desktop-native/third-party/animateicons-LICENSE.txt'), path.join(resources, 'animateicons-LICENSE.txt'));

if (process.platform === 'darwin') fs.writeFileSync(path.join(contents, 'Info.plist'), `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleExecutable</key><string>hearth</string><key>CFBundleIdentifier</key><string>${identifier}</string><key>CFBundleName</key><string>Hearth Native</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleDevelopmentRegion</key><string>en</string><key>CFBundleLocalizations</key><array><string>en</string><string>ja</string><string>zh-Hans</string><string>zh-Hant</string></array><key>CFBundleShortVersionString</key><string>${version}</string><key>CFBundleVersion</key><string>${version}</string><key>NSHighResolutionCapable</key><true/>${validationEnvironment}</dict></plist>`);
for (const [name, source] of [['hearth-ssh-askpass', './apps/desktop-native/cmd/hearth-ssh-askpass'], ['hearth-runtime', './apps/desktop-native/cmd/hearth-runtime'], ['hearth', './apps/desktop-native/cmd/hearth']]) {
 // Non-macOS builds have no Info.plist for App.Version and notification identity.
 const metadata = name === 'hearth' ? ['-ldflags', ['-X main.nativeDevelopment=1', `-X github.com/egoist/mygo.packageVersion=${version}`, `-X github.com/egoist/mygo.packageIdentifier=${identifier}`, ...updateFlags].join(' ')] : [];
 const result = spawnSync('go', ['build', ...metadata, '-o', path.join(bin, name), source], { cwd: root, stdio: 'inherit' });
 if (result.status !== 0) process.exit(result.status ?? 1);
}
const launchConfig = path.join(resources, 'dev-launch.json');
if (dataRoot) fs.writeFileSync(launchConfig, JSON.stringify({ DataRoot: dataRoot }));
else fs.rmSync(launchConfig, { force: true });
if (process.platform === 'darwin') {
 // OS permission services need a stable app identity across rebuilds. Prefer
 // the one valid local development identity; never silently choose between teams.
 let identity = process.env.HEARTH_NATIVE_SIGN_IDENTITY;
 if (!identity) {
  const found = spawnSync('/usr/bin/security', ['find-identity', '-v', '-p', 'codesigning'], { encoding: 'utf8' });
  const candidates = [...(found.stdout ?? '').matchAll(/\b([A-F0-9]{40})\b\s+"Apple Development:[^"]+"/g)].map((match) => match[1]);
  if (candidates.length === 1) identity = candidates[0];
 }
 if (!identity) {
  identity = '-';
  console.warn('Using ad-hoc signing. Set HEARTH_NATIVE_SIGN_IDENTITY for a stable macOS permission identity.');
 }
 const app = path.dirname(contents);
 require('./cef.cjs')(root, contents, identity, identifier);
 const cefRuntime = process.arch === 'arm64' && identity !== '-' ? ['--options', 'runtime'] : [];
 for (const args of [['--force', '--sign', identity, terminalDestination], ['--force', '--sign', identity, ...cefRuntime, '--identifier', identifier, app], ['--verify', '--deep', '--strict', app]]) {
  const signing = spawnSync('/usr/bin/codesign', args, { stdio: 'inherit' });
  if (signing.status !== 0) process.exit(signing.status ?? 1);
 }
}
console.log(path.join(contents, '..'));
if (buildOnly) process.exit(0);
const command = process.platform === 'darwin' ? '/usr/bin/open' : path.join(bin, 'hearth');
const args = process.platform === 'darwin'
 ? ['-W', path.dirname(contents), '--args', ...nativeArgs]
 : nativeArgs;
const result = spawnSync(command, args, { cwd: root, stdio: 'inherit' });
process.exit(result.status ?? 1);
