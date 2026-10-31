import { describe, expect, test } from 'bun:test';

import { absoluteFilePath, homeRelativePath } from '../src/renderer/features/files/file-path';

describe('file editor absolute paths', () => {
  test('joins POSIX Workspace paths', () => {
    expect(absoluteFilePath('/workspace/project/', 'src/index.ts')).toBe(
      '/workspace/project/src/index.ts',
    );
  });

  test('joins Windows Workspace paths', () => {
    expect(absoluteFilePath('C:\\workspaces\\project\\', 'src/index.ts')).toBe(
      'C:\\workspaces\\project\\src\\index.ts',
    );
  });
});

describe('home-relative display paths', () => {
  test('abbreviates the actual home without matching another user directory', () => {
    expect(homeRelativePath('/Users/jon/Developer/hearth', '/Users/jon')).toBe(
      '~/Developer/hearth',
    );
    expect(homeRelativePath('/Users/jon', '/Users/jon/')).toBe('~');
    expect(homeRelativePath('/Users/jonathan/project', '/Users/jon')).toBe(
      '/Users/jonathan/project',
    );
    expect(homeRelativePath('/srv/project', '/Users/jon')).toBe('/srv/project');
    expect(homeRelativePath('/home/dev/project', '/home/dev')).toBe('~/project');
    expect(homeRelativePath('/workspace/project', undefined)).toBe('/workspace/project');
  });
  test('supports Windows separators and case-insensitive home matching', () => {
    expect(homeRelativePath('C:\\Users\\Jon\\project', 'c:\\users\\jon')).toBe('~\\project');
    expect(homeRelativePath('C:/Users/Jon/project', 'C:\\Users\\Jon')).toBe('~/project');
  });
});
