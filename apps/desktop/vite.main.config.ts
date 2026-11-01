import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { defineConfig, loadEnv } from 'vite';
import { createRequire } from 'node:module';

const requireFromRuntime = createRequire(
  new URL('../../packages/runtime/package.json', import.meta.url),
);

export default defineConfig(({ mode }) => {
  // Resolve public integration settings from the repository, regardless of the launch directory.
  const githubEnv = loadEnv(
    mode,
    fileURLToPath(new URL('../../', import.meta.url)),
    'HEARTH_GITHUB_',
  );
  return {
    define: {
      'process.env.HEARTH_GITHUB_CLIENT_ID': JSON.stringify(
        githubEnv.HEARTH_GITHUB_CLIENT_ID ?? '',
      ),
      'process.env.HEARTH_GITHUB_INSTALLATION_URL': JSON.stringify(
        githubEnv.HEARTH_GITHUB_INSTALLATION_URL ?? '',
      ),
    },
    plugins: [
      {
        name: 'native-window-header',
        buildStart() {
          if (process.platform === 'darwin')
            execFileSync(
              process.execPath,
              [fileURLToPath(new URL('./scripts/build-window-header-macos.cjs', import.meta.url))],
              { stdio: 'inherit' },
            );
        },
      },
    ],
    build: {
      rollupOptions: {
        // Native modules stay outside the bundle; optional CPU probing uses its JavaScript fallback.
        external: ['node-pty', '@parcel/watcher', 'cpu-features'],
      },
    },
    resolve: {
      alias: {
        '@xterm/headless': requireFromRuntime.resolve(
          '@xterm/headless/lib-headless/xterm-headless.js',
        ),
      },
    },
  };
});
