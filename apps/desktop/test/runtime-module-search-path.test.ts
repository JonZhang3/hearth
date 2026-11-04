import { describe, expect, test } from 'bun:test';
import { delimiter, join } from 'node:path';
import { resolveRuntimeModuleSearchPath } from '../src/main/runtime-module-search-path';

describe('Runtime module search path', () => {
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
