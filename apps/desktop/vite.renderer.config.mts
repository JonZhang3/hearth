import { realpathSync } from 'node:fs';
import { createRequire } from 'node:module';

import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'vite';

const requireFromUiPackage = createRequire(
  new URL('../../packages/ui/package.json', import.meta.url),
);

/** Resolves through Bun workspace symlinks so Vite can find Radix transitive dependencies. */
function resolveUiDependency(packageName: string): string {
  return realpathSync(requireFromUiPackage.resolve(packageName));
}

export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: {
    // The Renderer only runs in Electron's bundled Chromium. Vite 5's default es2020 target makes
    // esbuild 0.21 lower `||=` while minifying, which rewrote xterm's DECRQM handler to assign an
    // undeclared variable and threw on every mode query from Claude Code and OpenCode.
    target: 'esnext',
  },
  worker: {
    format: 'es',
  },
  optimizeDeps: {
    // Workspace source changes must remain live during development instead of
    // being hidden behind Vite's dependency pre-bundle cache.
    exclude: ['@hearth/contracts', '@hearth/core', '@hearth/ui'],
  },
  resolve: {
    preserveSymlinks: false,
    // Resolve browser UI packages from their physical locations so Vite 5 can
    // follow transitive dependencies under Bun's isolated workspace linker.
    alias: {
      cmdk: resolveUiDependency('cmdk'),
      '@radix-ui/react-alert-dialog': resolveUiDependency('@radix-ui/react-alert-dialog'),
      '@radix-ui/react-checkbox': resolveUiDependency('@radix-ui/react-checkbox'),
      '@radix-ui/react-collapsible': resolveUiDependency('@radix-ui/react-collapsible'),
      '@radix-ui/react-context-menu': resolveUiDependency('@radix-ui/react-context-menu'),
      '@radix-ui/react-dialog': resolveUiDependency('@radix-ui/react-dialog'),
      '@radix-ui/react-dropdown-menu': resolveUiDependency('@radix-ui/react-dropdown-menu'),
      '@radix-ui/react-hover-card': resolveUiDependency('@radix-ui/react-hover-card'),
      '@radix-ui/react-label': resolveUiDependency('@radix-ui/react-label'),
      '@radix-ui/react-popover': resolveUiDependency('@radix-ui/react-popover'),
      '@radix-ui/react-progress': resolveUiDependency('@radix-ui/react-progress'),
      '@radix-ui/react-separator': resolveUiDependency('@radix-ui/react-separator'),
      '@radix-ui/react-slot': resolveUiDependency('@radix-ui/react-slot'),
      '@radix-ui/react-switch': resolveUiDependency('@radix-ui/react-switch'),
      '@radix-ui/react-toggle': resolveUiDependency('@radix-ui/react-toggle'),
      '@radix-ui/react-toggle-group': resolveUiDependency('@radix-ui/react-toggle-group'),
      '@radix-ui/react-tooltip': resolveUiDependency('@radix-ui/react-tooltip'),
    },
  },
});
