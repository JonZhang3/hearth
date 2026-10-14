import { defineConfig } from 'vite';
import { createRequire } from 'node:module';

const requireFromRuntime = createRequire(
  new URL('../../packages/runtime/package.json', import.meta.url),
);

export default defineConfig({
  build: {
    rollupOptions: {
      // Native modules stay outside the bundle; optional CPU probing uses its JavaScript fallback.
      external: [
        'node-pty',
        '@parcel/watcher',
        'cpu-features',
        '@earendil-works/pi-coding-agent',
        '@earendil-works/pi-ai',
      ],
    },
  },
  resolve: {
    alias: {
      '@xterm/headless': requireFromRuntime.resolve(
        '@xterm/headless/lib-headless/xterm-headless.js',
      ),
    },
  },
});
