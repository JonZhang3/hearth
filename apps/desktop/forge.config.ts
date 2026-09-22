import type { ForgeConfig } from '@electron-forge/shared-types';
import { MakerSquirrel } from '@electron-forge/maker-squirrel';
import { MakerZIP } from '@electron-forge/maker-zip';
import { MakerDeb } from '@electron-forge/maker-deb';
import { MakerRpm } from '@electron-forge/maker-rpm';
import { VitePlugin } from '@electron-forge/plugin-vite';
import { FusesPlugin } from '@electron-forge/plugin-fuses';
import { AutoUnpackNativesPlugin } from '@electron-forge/plugin-auto-unpack-natives';
import { FuseV1Options, FuseVersion } from '@electron/fuses';
import { join } from 'node:path';
import { execFileSync } from 'node:child_process';
import { readdirSync } from 'node:fs';

const nodePtyResource = join(__dirname, '.native', 'node-pty');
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
    callback();
  } catch (error) {
    callback(error instanceof Error ? error : new Error(String(error)));
  }
}

const config: ForgeConfig = {
  packagerConfig: {
    asar: true,
    appBundleId: macBundleId,
    osxSign:
      process.platform === 'darwin'
        ? {
            identity: macSignIdentity,
            identityValidation: !isAdHocMacSign,
            // @electron/osx-sign 1.x exposes Hardened Runtime as a per-file policy.
            optionsForFile: () => ({ hardenedRuntime: !isAdHocMacSign }),
          }
        : undefined,
    // The extensionless base lets Electron Packager select .icon/.icns on macOS and .ico on Windows.
    icon: appIconBase,
    extraResource: [nodePtyResource, appIconPng, appIconDarkPng, appIconIco, appIconDarkIco],
    afterCopyExtraResources: [installMacNotificationHelper],
  },
  rebuildConfig: {},
  makers: [
    new MakerSquirrel({ setupIcon: `${appIconBase}.ico` }),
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
