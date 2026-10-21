import type {
  ForgeConfig,
  ForgeMakeResult,
  ResolvedForgeConfig,
} from '@electron-forge/shared-types';
import { MakerSquirrel } from '@electron-forge/maker-squirrel';
import { MakerDMG } from '@electron-forge/maker-dmg';
import { MakerZIP } from '@electron-forge/maker-zip';
import { MakerDeb } from '@electron-forge/maker-deb';
import { MakerRpm } from '@electron-forge/maker-rpm';
import { VitePlugin } from '@electron-forge/plugin-vite';
import { FusesPlugin } from '@electron-forge/plugin-fuses';
import { AutoUnpackNativesPlugin } from '@electron-forge/plugin-auto-unpack-natives';
import { FuseV1Options, FuseVersion } from '@electron/fuses';
import { dirname, join } from 'node:path';
import { createRequire } from 'node:module';
import { execFileSync } from 'node:child_process';
import { readdirSync } from 'node:fs';

// Preserve the font package's platform helpers alongside the application resources.
const fontListResource = dirname(createRequire(__filename).resolve('font-list'));
const nodePtyResource = join(__dirname, '.native', 'node-pty');
const runtimeNodeModulesResource = join(__dirname, '.native', 'node_modules');
const appIconBase = join(__dirname, 'assets', 'Hearth');
const appIconPng = `${appIconBase}.png`;
const appIconDarkPng = join(__dirname, 'assets', 'Hearth-dark.png');
const appIconIco = `${appIconBase}.ico`;
const appIconDarkIco = join(__dirname, 'assets', 'Hearth-dark.ico');
const linuxAppIcons = Object.fromEntries(
  [16, 24, 32, 48, 64, 128, 256, 512].map((size) => [
    `${size}x${size}`,
    join(__dirname, 'assets', 'linux', `${size}x${size}`, 'Hearth.png'),
  ]),
);
// The underlying Linux installers support an icon-size map, while Forge 7 types expose only a string.
const linuxMakerIcon = linuxAppIcons as unknown as string;
const macBundleId = 'ai.hearthwork';
const macSignIdentity = process.env.HEARTH_MAC_SIGN_IDENTITY || '-';
const isAdHocMacSign = macSignIdentity === '-';
const macNotaryKeychainProfile = process.env.HEARTH_MAC_NOTARY_KEYCHAIN_PROFILE?.trim();

if (process.platform === 'darwin' && !isAdHocMacSign && !macNotaryKeychainProfile) {
  throw new Error(
    'HEARTH_MAC_NOTARY_KEYCHAIN_PROFILE is required for a Developer ID signed macOS build.',
  );
}

/** Builds the signed-bundle permission helper before Electron Packager signs the application. */
function installMacNotificationHelper(
  buildPath: string,
  _electronVersion: string,
  platform: string,
  arch: string,
  callback: (error?: Error | null) => void,
): void {
  if (platform !== 'darwin') {
    callback();
    return;
  }
  try {
    const appName = readdirSync(buildPath).find((entry) => entry.endsWith('.app'));
    if (!appName) throw new Error('Packaged macOS application was not found.');
    execFileSync(
      process.execPath,
      [
        join(__dirname, 'scripts', 'build-notification-permission-macos.cjs'),
        '--output',
        join(buildPath, appName, 'Contents', 'MacOS', 'hearth-notification-permission'),
        '--bundle-id',
        macBundleId,
        '--arch',
        arch,
      ],
      { stdio: 'inherit' },
    );
    const headerBinding = join(buildPath, appName, 'Contents', 'Resources', 'window-header.node');
    execFileSync(
      process.execPath,
      [
        join(__dirname, 'scripts', 'build-window-header-macos.cjs'),
        '--output',
        headerBinding,
        '--arch',
        arch,
      ],
      { stdio: 'inherit' },
    );
    const headerSignArguments = ['--sign', macSignIdentity, '--force'];
    if (!isAdHocMacSign) headerSignArguments.push('--timestamp', '--options', 'runtime');
    execFileSync('codesign', [...headerSignArguments, headerBinding], { stdio: 'inherit' });
    const displayHelper = join(buildPath, appName, 'Contents', 'MacOS', 'hearth-display-metrics');
    execFileSync(
      process.execPath,
      [
        join(__dirname, 'scripts', 'build-display-metrics-macos.cjs'),
        '--output',
        displayHelper,
        '--arch',
        arch,
      ],
      { stdio: 'inherit' },
    );
    const displaySignArguments = ['--sign', macSignIdentity, '--force'];
    if (!isAdHocMacSign) displaySignArguments.push('--timestamp', '--options', 'runtime');
    execFileSync('codesign', [...displaySignArguments, displayHelper], { stdio: 'inherit' });
    const helperPath = join(
      buildPath,
      appName,
      'Contents',
      'MacOS',
      'hearth-notification-permission',
    );
    const signArguments = ['--sign', macSignIdentity, '--force'];
    if (!isAdHocMacSign) signArguments.push('--timestamp', '--options', 'runtime');
    signArguments.push(helperPath);
    // The helper embeds a plist in its Mach-O image, which can make osx-sign's
    // binary detector treat it as text. Sign it explicitly before the outer app.
    execFileSync('codesign', signArguments, { stdio: 'inherit' });
    callback();
  } catch (error) {
    callback(error instanceof Error ? error : new Error(String(error)));
  }
}

/** Notarizes and staples the final signed DMG after Forge has created all distributables. */
async function notarizeMacDiskImages(
  _forgeConfig: ResolvedForgeConfig,
  makeResults: ForgeMakeResult[],
): Promise<ForgeMakeResult[]> {
  if (process.platform !== 'darwin' || isAdHocMacSign) return makeResults;

  for (const result of makeResults) {
    if (result.platform !== 'darwin') continue;
    for (const artifact of result.artifacts) {
      if (!artifact.endsWith('.dmg')) continue;
      execFileSync(
        'xcrun',
        [
          'notarytool',
          'submit',
          artifact,
          '--keychain-profile',
          macNotaryKeychainProfile!,
          '--wait',
        ],
        { stdio: 'inherit' },
      );
      execFileSync('xcrun', ['stapler', 'staple', artifact], { stdio: 'inherit' });
      execFileSync('xcrun', ['stapler', 'validate', artifact], { stdio: 'inherit' });
    }
  }

  return makeResults;
}

const config: ForgeConfig = {
  packagerConfig: {
    asar: true,
    appBundleId: macBundleId,
    extendInfo: {
      NSDocumentsFolderUsageDescription:
        'Hearth allows terminal-launched developer tools to access files in Documents when you request it.',
      NSDownloadsFolderUsageDescription:
        'Hearth allows terminal-launched developer tools to access files in Downloads when you request it.',
    },
    osxSign:
      process.platform === 'darwin'
        ? ({
            identity: macSignIdentity,
            identityValidation: !isAdHocMacSign,
            // A release must stop at the first signing failure instead of producing an invalid bundle.
            continueOnError: false,
            // Electron locale packs are sealed as resources by the outer bundle; they are not code.
            ignore: (filePath: string) => filePath.endsWith('.pak'),
            // @electron/osx-sign 1.x exposes Hardened Runtime as a per-file policy.
            optionsForFile: () => ({ hardenedRuntime: !isAdHocMacSign }),
          } as Exclude<NonNullable<ForgeConfig['packagerConfig']>['osxSign'], true | undefined>)
        : undefined,
    osxNotarize:
      process.platform === 'darwin' && !isAdHocMacSign
        ? { keychainProfile: macNotaryKeychainProfile! }
        : undefined,
    // The extensionless base lets Electron Packager select .icon/.icns on macOS and .ico on Windows.
    icon: appIconBase,
    extraResource: [
      join(__dirname, '.skills-cli'),
      fontListResource,
      nodePtyResource,
      runtimeNodeModulesResource,
      join(__dirname, '.remote-relay'),
      appIconPng,
      appIconDarkPng,
      appIconIco,
      appIconDarkIco,
    ],
    afterCopyExtraResources: [installMacNotificationHelper],
  },
  rebuildConfig: {
    // These packages ship Node-API prebuilds for Windows. Reuse them instead of
    // invoking node-gyp (watcher's binary lives in a separate optional package).
    ignoreModules: process.platform === 'win32' ? ['@parcel/watcher', 'node-pty'] : [],
  },
  hooks: {
    preStart: async () => {
      execFileSync('bun', [join(__dirname, '..', '..', 'scripts', 'bundle-plugins.ts')]);
      execFileSync(process.execPath, [join(__dirname, 'scripts', 'prepare-skills-cli.cjs')]);
    },
    prePackage: async () => {
      execFileSync(process.execPath, [join(__dirname, 'scripts', 'prepare-skills-cli.cjs')]);
      execFileSync('bun', ['run', 'relay:build'], {
        cwd: join(__dirname, '..', '..'),
        stdio: 'inherit',
      });
    },
    postMake: notarizeMacDiskImages,
  },
  makers: [
    new MakerSquirrel({ setupIcon: `${appIconBase}.ico` }),
    new MakerDMG(
      {
        icon: `${appIconBase}.icns`,
        additionalDMGOptions: isAdHocMacSign
          ? undefined
          : {
              'code-sign': {
                'signing-identity': macSignIdentity,
                identifier: macBundleId,
              },
            },
      },
      ['darwin'],
    ),
    new MakerZIP({}, ['darwin']),
    new MakerRpm({ options: { icon: linuxMakerIcon } }),
    new MakerDeb({ options: { icon: linuxMakerIcon } }),
  ],
  plugins: [
    new AutoUnpackNativesPlugin({}),
    new VitePlugin({
      // `build` can specify multiple entry builds, which can be Main process, Preload scripts, Worker process, etc.
      // If you are familiar with Vite configuration, it will look really familiar.
      build: [
        {
          // `entry` is just an alias for `build.lib.entry` in the corresponding file of `config`.
          entry: {
            main: 'src/main/index.ts',
            runtime: 'src/runtime.ts',
            'skills-cli-worker': 'src/skills-cli-worker.ts',
            'claude-title-worker': 'src/claude-title-worker.ts',
          },
          config: 'vite.main.config.ts',
          target: 'main',
        },
        {
          entry: { preload: 'src/preload/index.ts' },
          config: 'vite.preload.config.ts',
          target: 'preload',
        },
        {
          entry: { 'browser-annotation': 'src/preload/browser-annotation.ts' },
          config: 'vite.preload.config.ts',
          target: 'preload',
        },
      ],
      renderer: [
        {
          name: 'main_window',
          config: 'vite.renderer.config.mts',
        },
      ],
    }),
    new FusesPlugin({
      version: FuseVersion.V1,
      [FuseV1Options.RunAsNode]: false,
      [FuseV1Options.EnableCookieEncryption]: true,
      [FuseV1Options.EnableNodeOptionsEnvironmentVariable]: false,
      [FuseV1Options.EnableNodeCliInspectArguments]: false,
      [FuseV1Options.EnableEmbeddedAsarIntegrityValidation]: true,
      [FuseV1Options.OnlyLoadAppFromAsar]: true,
    }),
  ],
};

export default config;
