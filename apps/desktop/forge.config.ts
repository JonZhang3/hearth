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

const nodePtyResource = join(__dirname, '.native', 'node-pty');
const appIconBase = join(__dirname, 'assets', 'Hearth');
const appIconPng = `${appIconBase}.png`;
const linuxAppIcons = Object.fromEntries(
  [16, 24, 32, 48, 64, 128, 256, 512].map((size) => [
    `${size}x${size}`,
    join(__dirname, 'assets', 'linux', `${size}x${size}`, 'Hearth.png'),
  ]),
);
// The underlying Linux installers support an icon-size map, while Forge 7 types expose only a string.
const linuxMakerIcon = linuxAppIcons as unknown as string;

const config: ForgeConfig = {
  packagerConfig: {
    asar: true,
    // The extensionless base lets Electron Packager select .icon/.icns on macOS and .ico on Windows.
    icon: appIconBase,
    extraResource: [nodePtyResource, appIconPng],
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
