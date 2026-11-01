import { resolve } from 'node:path';
import { defineConfig, mergeConfig } from 'electron-vite';
import main from './vite.main.config';
import renderer from './vite.renderer.config.mts';

// Keep worker and preload paths stable across development and packaged builds.
export default defineConfig((env) => ({
  main: mergeConfig(main(env), {
    build: {
      outDir: '.vite/build',
      externalizeDeps: false,
      emptyOutDir: true,
      rollupOptions: {
        input: {
          main: resolve('src/main/index.ts'),
          runtime: resolve('src/runtime.ts'),
          'skills-cli-worker': resolve('src/skills-cli-worker.ts'),
          'claude-title-worker': resolve('src/claude-title-worker.ts'),
        },
        external: ['electron-updater'],
        output: { format: 'cjs', entryFileNames: '[name].js' },
      },
    },
  }),
  preload: {
    build: {
      outDir: '.vite/build',
      externalizeDeps: false,
      emptyOutDir: false,
      isolatedEntries: true,
      rollupOptions: {
        input: {
          preload: resolve('src/preload/index.ts'),
          'browser-annotation': resolve('src/preload/browser-annotation.ts'),
        },
        output: { format: 'cjs', entryFileNames: '[name].js', inlineDynamicImports: false },
      },
    },
  },
  renderer: mergeConfig(renderer, {
    root: '.',
    base: './',
    build: {
      outDir: '.vite/renderer/main_window',
      rollupOptions: { input: resolve('index.html') },
    },
  }),
}));
