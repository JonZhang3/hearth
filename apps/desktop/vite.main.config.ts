import { defineConfig } from 'vite';
import { createRequire } from 'node:module';

const requireFromRuntime = createRequire(
  new URL('../../packages/runtime/package.json', import.meta.url),
);

export default defineConfig({
  build: {
    rollupOptions: {
      // Keep the Electron-ABI native addon outside the bundled Main/Runtime graph.
      external: ['node-pty', '@parcel/watcher'],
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
