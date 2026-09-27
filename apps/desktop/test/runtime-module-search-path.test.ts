import { describe, expect, test } from 'bun:test';
import { delimiter, join } from 'node:path';
import { resolveRuntimeModuleSearchPath } from '../src/main/runtime-module-search-path';

describe('Runtime module search path', () => {
  test('keeps development module resolution unchanged', () => {
    expect(resolveRuntimeModuleSearchPath(false, '/resources', '/workspace/node_modules')).toBe(
      '/workspace/node_modules',
    );
  });

  test('prepends packaged native modules while preserving an inherited path', () => {
    expect(resolveRuntimeModuleSearchPath(true, '/Hearth.app/Contents/Resources', '/shared')).toBe(
      [join('/Hearth.app/Contents/Resources', 'node_modules'), '/shared'].join(delimiter),
    );
  });

  test('creates a packaged path when NODE_PATH is absent', () => {
    expect(resolveRuntimeModuleSearchPath(true, '/resources', undefined)).toBe(
      join('/resources', 'node_modules'),
    );
  });
});
