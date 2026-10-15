import { describe, expect, test } from 'bun:test';
import { join, resolve } from 'node:path';
import {
  resolveDefaultProjectParentDirectory,
  resolveHearthDataRoot,
  resolveHearthWorkRoot,
} from '../src/main/data-root';

describe('desktop data root', () => {
  test('isolates development data from packaged application data', () => {
    const homeDirectory = join('Users', 'tester');
    expect(resolveHearthDataRoot(homeDirectory, false)).toBe(join(homeDirectory, '.hearth-dev'));
    expect(resolveHearthDataRoot(homeDirectory, true)).toBe(join(homeDirectory, '.hearth'));
  });

  test('keeps managed worktrees outside resettable application state', () => {
    const homeDirectory = join('Users', 'tester');
    expect(resolveHearthWorkRoot(homeDirectory, false)).toBe(
      join(homeDirectory, 'hearth-dev', 'work'),
    );
    expect(resolveHearthWorkRoot(homeDirectory, true)).toBe(join(homeDirectory, 'hearth', 'work'));
  });

  test('expands the default Project parent below the real user home directory', () => {
    const homeDirectory = join('Users', 'tester');
    expect(resolveDefaultProjectParentDirectory(homeDirectory)).toBe(join(homeDirectory, 'hearth'));
  });
});

test('terminal test data and worktrees are isolated only in development', () => {
  const homeDirectory = resolve('Users', 'tester');
  const testRoot = resolve('tmp', 'terminal-test');
  expect(resolveHearthDataRoot(homeDirectory, false, testRoot)).toBe(join(testRoot, 'runtime'));
  expect(resolveHearthWorkRoot(homeDirectory, false, testRoot)).toBe(join(testRoot, 'work'));
  expect(resolveHearthDataRoot(homeDirectory, true, testRoot)).toBe(join(homeDirectory, '.hearth'));
  expect(resolveHearthWorkRoot(homeDirectory, true, testRoot)).toBe(
    join(homeDirectory, 'hearth', 'work'),
  );
  expect(resolveHearthDataRoot(homeDirectory, false, '../relative')).toBe(
    join(homeDirectory, '.hearth-dev'),
  );
});
