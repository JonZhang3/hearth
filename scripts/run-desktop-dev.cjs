#!/usr/bin/env node
const { execFileSync, spawn } = require('node:child_process');
const { createHash } = require('node:crypto');
const {
  cpSync,
  existsSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  renameSync,
  rmSync,
  writeFileSync,
} = require('node:fs');
const { createRequire } = require('node:module');
const path = require('node:path');

const repositoryRoot = path.resolve(__dirname, '..');
const desktopRoot = path.join(repositoryRoot, 'apps', 'desktop');
const desktopRequire = createRequire(path.join(desktopRoot, 'package.json'));
const environment = { ...process.env };
const macBundleId = 'dev.ifhearth.dev';
// Must match the packaged application; a development bundle with this identity hijacks its TCC grants.
const macProductionBundleId = 'dev.ifhearth';
const macHelperBundleId = `${macBundleId}.helper`;
// Bump this value whenever the development bundle signing or validation policy changes.
const macSignaturePolicyVersion = 6;
const electronLoadTimeoutMs = 5_000;
delete environment.ELECTRON_RUN_AS_NODE;
delete environment.ELECTRON_OVERRIDE_DIST_PATH;
delete environment.ELECTRON_EXEC_PATH;

/** Returns the SHA-256 digest of a file that affects the cached application bundle. */
function digestFile(filePath) {
  return createHash('sha256').update(readFileSync(filePath)).digest('hex');
}

/** Runs Electron as Node to prove that macOS can map the signed framework into the executable. */
function assertElectronBundleLoads(targetApp, expectedVersion) {
  const executable = path.join(targetApp, 'Contents', 'MacOS', 'Electron');
  const actualVersion = execFileSync(executable, ['-p', 'process.versions.electron'], {
    encoding: 'utf8',
    env: { ...environment, ELECTRON_RUN_AS_NODE: '1' },
    stdio: ['ignore', 'pipe', 'pipe'],
    timeout: electronLoadTimeoutMs,
  }).trim();
  if (actualVersion !== expectedVersion) {
    throw new Error(
      `Expected Electron ${expectedVersion}, but the cached bundle loaded ${actualVersion || 'no version'}.`,
    );
  }
}

/** Checks the inexpensive cache contract plus an actual framework-loading probe. */
function isReusableMacBundle({ targetApp, marker, expectedMarker, electronVersion }) {
  const requiredFiles = [
    path.join(targetApp, 'Contents', 'MacOS', 'Electron'),
    path.join(targetApp, 'Contents', 'MacOS', 'hearth-notification-permission'),
    path.join(targetApp, 'Contents', 'Resources', 'Hearth.icns'),
    path.join(targetApp, 'Contents', 'Resources', 'electron.icns'),
    path.join(
      targetApp,
      'Contents',
      'Frameworks',
      'Electron Framework.framework',
      'Versions',
      'A',
      'Electron Framework',
    ),
  ];
  if (!existsSync(marker) || requiredFiles.some((filePath) => !existsSync(filePath))) return false;
  try {
    if (readFileSync(marker, 'utf8') !== expectedMarker) return false;
    assertElectronBundleLoads(targetApp, electronVersion);
    return true;
  } catch {
    return false;
  }
}

/** Moves an invalid cache aside so a potentially running bundle is never overwritten. */
function quarantineMacBundle(cacheRoot, cacheKey) {
  if (!existsSync(cacheRoot)) return;
  const quarantineRoot = path.join(desktopRoot, '.electron-dev', 'quarantine');
  mkdirSync(quarantineRoot, { recursive: true });
  const quarantinePath = path.join(quarantineRoot, `${cacheKey}-${Date.now()}-${process.pid}`);
  renameSync(cacheRoot, quarantinePath);
  console.warn(`[hearth-dev] Invalid macOS bundle cache moved to ${quarantinePath}`);
}

/** Creates, signs, and validates a development Electron bundle before marking it reusable. */
function buildMacBundle({ sourceApp, targetApp, marker, expectedMarker, electronVersion }) {
  const cacheRoot = path.dirname(targetApp);
  mkdirSync(cacheRoot, { recursive: true });
  cpSync(sourceApp, targetApp, { recursive: true, verbatimSymlinks: true });
  const plist = path.join(targetApp, 'Contents', 'Info.plist');
  for (const [key, value] of [
    ['CFBundleIdentifier', macBundleId],
    ['CFBundleName', 'Hearth Dev'],
    ['CFBundleDisplayName', 'Hearth Dev'],
    ['CFBundleIconFile', 'electron.icns'],
  ]) {
    execFileSync('/usr/bin/plutil', ['-replace', key, '-string', value, plist]);
  }
  for (const helperName of [
    'Electron Helper.app',
    'Electron Helper (GPU).app',
    'Electron Helper (Plugin).app',
    'Electron Helper (Renderer).app',
  ]) {
    const helperPlist = path.join(
      targetApp,
      'Contents',
      'Frameworks',
      helperName,
      'Contents',
      'Info.plist',
    );
    execFileSync('/usr/bin/plutil', [
      '-replace',
      'CFBundleIdentifier',
      '-string',
      macHelperBundleId,
      helperPlist,
    ]);
  }
  const applicationIcon = path.join(desktopRoot, 'assets', 'Hearth.icns');
  cpSync(applicationIcon, path.join(targetApp, 'Contents', 'Resources', 'Hearth.icns'));
  // Existing development registrations may still resolve Electron's stock
  // resource name, so both icon paths must contain the Hearth artwork.
  cpSync(applicationIcon, path.join(targetApp, 'Contents', 'Resources', 'electron.icns'));
  execFileSync(
    process.execPath,
    [
      path.join(desktopRoot, 'scripts', 'build-notification-permission-macos.cjs'),
      '--output',
      path.join(targetApp, 'Contents', 'MacOS', 'hearth-notification-permission'),
      '--bundle-id',
      macBundleId,
    ],
    { stdio: 'inherit' },
  );
  execFileSync(
    process.execPath,
    [
      path.join(desktopRoot, 'scripts', 'build-display-metrics-macos.cjs'),
      '--output',
      path.join(targetApp, 'Contents', 'MacOS', 'hearth-display-metrics'),
    ],
    { stdio: 'inherit' },
  );
  execFileSync('/usr/bin/codesign', ['--force', '--deep', '--sign', '-', targetApp], {
    stdio: 'inherit',
  });
  execFileSync('/usr/bin/codesign', ['--verify', '--deep', '--strict', targetApp], {
    stdio: 'inherit',
  });
  assertElectronBundleLoads(targetApp, electronVersion);
  writeFileSync(marker, expectedMarker);
}

/** Finds cached development bundles without following links outside the cache root. */
function cachedMacBundles(cacheRoot) {
  if (!existsSync(cacheRoot)) return [];
  const bundles = [];
  const pending = [cacheRoot];
  while (pending.length > 0) {
    const directory = pending.pop();
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      if (!entry.isDirectory()) continue;
      const entryPath = path.join(directory, entry.name);
      if (entry.name.endsWith('.app')) {
        bundles.push(entryPath);
        continue;
      }
      pending.push(entryPath);
    }
  }
  return bundles;
}

/** Reads a bundle identifier, returning undefined when the Info.plist is missing or unreadable. */
function readBundleIdentifier(appPath) {
  try {
    return execFileSync(
      '/usr/bin/plutil',
      ['-extract', 'CFBundleIdentifier', 'raw', path.join(appPath, 'Contents', 'Info.plist')],
      { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] },
    ).trim();
  } catch {
    return undefined;
  }
}

/** Refreshes LaunchServices without leaving obsolete Electron identities registered. */
function registerMacBundle(targetApp) {
  const lsregister =
    '/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister';
  for (const cachedApp of cachedMacBundles(path.join(desktopRoot, '.electron-dev'))) {
    if (cachedApp === targetApp) continue;
    try {
      execFileSync(lsregister, ['-u', cachedApp], { stdio: 'ignore' });
    } catch {
      /* The cached bundle may never have been registered. */
    }
    // Older caches reused the production identifier, so macOS resolved the packaged app's
    // privacy prompts and grants to this ad-hoc signed Electron.app. Remove them outright
    // because Spotlight can re-register any bundle that remains on disk.
    if (readBundleIdentifier(cachedApp) === macProductionBundleId) {
      rmSync(path.dirname(cachedApp), { recursive: true, force: true });
      console.warn(
        `[hearth-dev] Removed development bundle using the production identity: ${cachedApp}`,
      );
    }
  }
  try {
    execFileSync(lsregister, ['-u', targetApp], { stdio: 'ignore' });
  } catch {
    /* The bundle may not have been registered yet. */
  }
  execFileSync(lsregister, ['-f', targetApp], { stdio: 'ignore' });
}

if (process.platform === 'darwin') {
  const electronExecutable = desktopRequire('electron');
  const sourceApp = path.resolve(electronExecutable, '../../..');
  const electronVersion = desktopRequire('electron/package.json').version;
  const helperSource = path.join(
    desktopRoot,
    'native',
    'notification-permission-macos',
    'main.swift',
  );
  const helperBuildScript = path.join(
    desktopRoot,
    'scripts',
    'build-notification-permission-macos.cjs',
  );
  const applicationIcon = path.join(desktopRoot, 'assets', 'Hearth.icns');
  const cacheKey = createHash('sha256')
    .update(
      JSON.stringify({
        signaturePolicy: macSignaturePolicyVersion,
        arch: process.arch,
        electronVersion,
        bundleId: macBundleId,
        displayMetricsSource: digestFile(
          path.join(desktopRoot, 'native/display-metrics-macos/main.swift'),
        ),
        displayMetricsBuild: digestFile(
          path.join(desktopRoot, 'scripts/build-display-metrics-macos.cjs'),
        ),
        helperSource: digestFile(helperSource),
        helperBuildScript: digestFile(helperBuildScript),
        applicationIcon: digestFile(applicationIcon),
      }),
    )
    .digest('hex')
    .slice(0, 16);
  const cacheRoot = path.join(desktopRoot, '.electron-dev', cacheKey);
  const targetApp = path.join(cacheRoot, 'Electron.app');
  const marker = path.join(cacheRoot, '.ready');
  const expectedMarker = `${JSON.stringify({ cacheKey, electronVersion, signaturePolicy: macSignaturePolicyVersion })}\n`;
  const bundle = { sourceApp, targetApp, marker, expectedMarker, electronVersion };
  if (!isReusableMacBundle(bundle)) {
    quarantineMacBundle(cacheRoot, cacheKey);
    try {
      buildMacBundle(bundle);
    } catch (error) {
      quarantineMacBundle(cacheRoot, cacheKey);
      const message = error instanceof Error ? error.message : String(error);
      throw new Error(
        `[hearth-dev] Failed to create a loadable macOS development bundle: ${message}`,
      );
    }
  }
  registerMacBundle(targetApp);
  environment.ELECTRON_OVERRIDE_DIST_PATH = cacheRoot;
  // electron-vite resolves its own executable and does not honor Electron's dist override.
  environment.ELECTRON_EXEC_PATH = path.join(targetApp, 'Contents', 'MacOS', 'Electron');
}

environment.HEARTH_DEV_BUNDLED_PLUGIN_ROOT = path.join(repositoryRoot, 'packages', 'plugins');
const child = spawn('bun', ['run', '--cwd', 'apps/desktop', 'start', ...process.argv.slice(2)], {
  cwd: repositoryRoot,
  env: environment,
  stdio: 'inherit',
});
child.once('error', (error) => {
  console.error(`[hearth-dev] Failed to start Bun: ${error.message}`);
  process.exit(1);
});
child.once('exit', (code, signal) => {
  if (signal) process.kill(process.pid, signal);
  else process.exit(code ?? 1);
});
