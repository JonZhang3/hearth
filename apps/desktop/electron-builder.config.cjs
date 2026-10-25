const { execFileSync } = require('node:child_process');
const { dirname, join } = require('node:path');
const { Arch } = require('electron-builder');
const { notarize } = require('@electron/notarize');
const root = __dirname;
const identity = process.env.HEARTH_MAC_SIGN_IDENTITY?.trim() || '-';
// electron-builder chooses the certificate type itself; codesign accepts the full identity.
const builderIdentity = identity.replace(/^Developer ID Application:\s*/, '');
const signed = identity !== '-';
const release = process.env.HEARTH_RELEASE === '1';
if (release && process.platform === 'darwin' && !signed)
  throw new Error('A Developer ID identity is required for macOS releases.');
if (release && process.platform === 'win32' && !process.env.HEARTH_WIN_PUBLISHER_NAME)
  throw new Error('HEARTH_WIN_PUBLISHER_NAME is required for Windows releases.');
const keychainProfile = process.env.HEARTH_MAC_NOTARY_KEYCHAIN_PROFILE;
if (process.platform === 'darwin' && signed && !keychainProfile) {
  throw new Error('HEARTH_MAC_NOTARY_KEYCHAIN_PROFILE is required for signed releases.');
}
const run = (command, args) => execFileSync(command, args, { stdio: 'inherit' });

/** Preserve native resource paths and sign helpers before the outer application is sealed. */
async function afterPack(context) {
  if (context.electronPlatformName !== 'darwin') return;
  const appPath = join(context.appOutDir, 'Hearth.app');
  const arch = Arch[context.arch];
  for (const [script, relative] of [
    ['build-notification-permission-macos.cjs', 'MacOS/hearth-notification-permission'],
    ['build-display-metrics-macos.cjs', 'MacOS/hearth-display-metrics'],
    ['build-window-header-macos.cjs', 'Resources/window-header.node'],
  ]) {
    const target = join(appPath, 'Contents', relative);
    run(process.execPath, [
      join(root, 'scripts', script),
      '--output',
      target,
      '--arch',
      arch,
      '--bundle-id',
      'ai.hearthwork',
    ]);
    run('codesign', [
      '--force',
      '--sign',
      identity,
      ...(signed ? ['--timestamp', '--options', 'runtime'] : []),
      target,
    ]);
  }
}

module.exports = {
  appId: 'ai.hearthwork',
  forceCodeSigning: release && process.platform !== 'linux',
  productName: 'Hearth',
  directories: { app: '.packaged-app', output: 'out/make', buildResources: 'assets' },
  files: ['.vite/build/**', '.vite/renderer/**', 'package.json', 'LICENSE', 'NOTICE'],
  asar: true,
  asarUnpack: ['**/*.node', '**/node-pty/**', '**/@parcel/watcher*/**'],
  npmRebuild: false,
  extraResources: [
    { from: '.skills-cli/node_modules', to: '.skills-cli/node_modules' },
    { from: '.remote-relay', to: '.remote-relay' },
    { from: '.native/node-pty', to: 'node-pty' },
    { from: '.native/node_modules', to: 'node_modules' },
    { from: dirname(require.resolve('font-list')), to: 'font-list' },
    ...['Hearth.png', 'Hearth-dark.png', 'Hearth.ico', 'Hearth-dark.ico'].map((name) => ({
      from: `assets/${name}`,
      to: name,
    })),
  ],
  electronFuses: {
    runAsNode: false,
    enableCookieEncryption: true,
    enableNodeOptionsEnvironmentVariable: false,
    enableNodeCliInspectArguments: false,
    enableEmbeddedAsarIntegrityValidation: true,
    onlyLoadAppFromAsar: true,
  },
  beforePack: async (context) => {
    for (const name of ['prepare-node-pty.cjs', 'prepare-parcel-watcher.cjs']) {
      run(process.execPath, [
        join(root, '../../scripts', name),
        '--platform',
        context.electronPlatformName,
        '--arch',
        Arch[context.arch],
      ]);
    }
  },
  afterPack,
  afterSign: async (context) => {
    if (context.electronPlatformName === 'darwin' && signed) {
      await notarize({
        appPath: join(context.appOutDir, 'Hearth.app'),
        keychainProfile,
        ...(process.env.HEARTH_MAC_KEYCHAIN ? { keychain: process.env.HEARTH_MAC_KEYCHAIN } : {}),
      });
    }
  },
  artifactBuildCompleted: async (event) => {
    // DMGs are distribution-only; update metadata hashes the ZIP after app notarization.
    if (signed && event.file.endsWith('.dmg')) {
      run('xcrun', [
        'notarytool',
        'submit',
        event.file,
        '--keychain-profile',
        keychainProfile,
        ...(process.env.HEARTH_MAC_KEYCHAIN ? ['--keychain', process.env.HEARTH_MAC_KEYCHAIN] : []),
        '--wait',
      ]);
      run('xcrun', ['stapler', 'staple', event.file]);
      run('xcrun', ['stapler', 'validate', event.file]);
    }
  },
  mac: {
    identity: builderIdentity,
    hardenedRuntime: signed,
    notarize: false,
    icon: 'assets/Hearth.icns',
    target: ['dmg', 'zip'],
    artifactName: 'Hearth-${version}-${arch}.${ext}',
    extendInfo: {
      NSDocumentsFolderUsageDescription:
        'Hearth allows terminal-launched developer tools to access files in Documents when you request it.',
      NSDownloadsFolderUsageDescription:
        'Hearth allows terminal-launched developer tools to access files in Downloads when you request it.',
    },
  },
  dmg: { sign: signed, writeUpdateInfo: false },
  win: {
    icon: 'assets/Hearth.ico',
    target: ['nsis'],
    artifactName: 'Hearth-${version}-${arch}-setup.${ext}',
    ...(process.env.HEARTH_WIN_PUBLISHER_NAME
      ? { signtoolOptions: { publisherName: process.env.HEARTH_WIN_PUBLISHER_NAME } }
      : {}),
  },
  nsis: {
    oneClick: false,
    perMachine: false,
    allowToChangeInstallationDirectory: true,
    deleteAppDataOnUninstall: false,
  },
  linux: {
    executableName: 'hearth',
    icon: 'assets/linux',
    category: 'Development',
    target: ['AppImage', 'deb', 'rpm'],
    artifactName: 'Hearth-${version}-${arch}.${ext}',
    maintainer: 'Jon <jonzhang520s@gmail.com>',
  },
  publish: { provider: 'github', owner: 'JonZhang3', repo: 'hearth', releaseType: 'draft' },
};
