import { describe, expect, test } from 'bun:test';
import { join } from 'node:path';
import { resolveDefaultProjectParentDirectory, resolveHearthDataRoot } from '../src/main/data-root';

describe('desktop data root', () => {
  test('isolates development data from packaged application data', () => {
    const homeDirectory = join('Users', 'tester');
    expect(resolveHearthDataRoot(homeDirectory, false)).toBe(join(homeDirectory, '.hearth-dev'));
    expect(resolveHearthDataRoot(homeDirectory, true)).toBe(join(homeDirectory, '.hearth'));
  });

  test('expands the default Project parent below the real user home directory', () => {
    const homeDirectory = join('Users', 'tester');
    expect(resolveDefaultProjectParentDirectory(homeDirectory)).toBe(join(homeDirectory, 'hearth'));
  });
});
