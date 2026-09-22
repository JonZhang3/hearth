import { describe, expect, test } from 'bun:test';
import { HIGH_COST_DIRECTORY_NAMES } from '@hearth/core';

import {
  FILE_WATCHER_IGNORE_PATTERNS,
  shouldExcludeFromDirectoryListing,
  shouldExcludeFromFileWatch,
} from './file-system-ignore-policy';

describe('file system ignore policy', () => {
  test('keeps high-cost project directories listable while excluding fixed internal entries', () => {
    for (const name of HIGH_COST_DIRECTORY_NAMES) {
      expect(shouldExcludeFromDirectoryListing(name)).toBeFalse();
    }
    expect(shouldExcludeFromDirectoryListing('.git')).toBeTrue();
    expect(shouldExcludeFromDirectoryListing('.cache')).toBeTrue();
    expect(shouldExcludeFromDirectoryListing('__pycache__')).toBeTrue();
    expect(shouldExcludeFromDirectoryListing('.hearth-write-1.tmp')).toBeTrue();
    expect(shouldExcludeFromDirectoryListing('.env')).toBeFalse();
  });

  test('keeps the watcher denylist narrower than automatic expansion limits', () => {
    const expectedNames = [
      '.git',
      '.cache',
      '__pycache__',
      'node_modules',
      'dist',
      'build',
      '.next',
      'target',
      '.venv',
      '.wrangler',
    ];
    expect(FILE_WATCHER_IGNORE_PATTERNS).toEqual([
      ...expectedNames.map((name) => `**/${name}/**`),
      '**/.hearth-write-*.tmp',
    ]);
    for (const name of expectedNames) expect(shouldExcludeFromFileWatch(name)).toBeTrue();
    expect(shouldExcludeFromFileWatch('.hearth-write-1.tmp')).toBeTrue();
    for (const name of ['vendor', 'Pods', 'venv', '.gradle', '.dart_tool', 'DerivedData']) {
      expect(shouldExcludeFromFileWatch(name)).toBeFalse();
    }
    expect(shouldExcludeFromFileWatch('src')).toBeFalse();
  });
});
