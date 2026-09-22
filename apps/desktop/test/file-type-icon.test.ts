import { describe, expect, test } from 'bun:test';

import {
  fileNameForLanguage,
  resolveFileTypeIcon,
} from '../src/renderer/components/file-type-icon';

describe('File type icon resolver', () => {
  test('prefers exact configuration names before extensions', () => {
    expect(resolveFileTypeIcon('packages/app/package.json')).toBe('npm');
    expect(resolveFileTypeIcon('apps/web/next.config.ts')).toBe('nextjs');
    expect(resolveFileTypeIcon('CLAUDE.md')).toBe('claude');
  });

  test('maps language and asset extensions with a neutral fallback', () => {
    expect(resolveFileTypeIcon('src/App.tsx')).toBe('react');
    expect(resolveFileTypeIcon('src/native.cpp')).toBe('c');
    expect(resolveFileTypeIcon('logo.svg')).toBe('svg');
    expect(resolveFileTypeIcon('LICENSE')).toBe('default');
  });

  test('converts common fenced-code aliases into resolvable filenames', () => {
    expect(fileNameForLanguage('typescript')).toBe('file.ts');
    expect(fileNameForLanguage('shellscript')).toBe('file.sh');
  });
});
