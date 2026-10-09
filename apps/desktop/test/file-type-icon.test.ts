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

  test('matches configuration file stems with arbitrary suffixes', () => {
    expect(resolveFileTypeIcon('tsconfig.base.json')).toBe('typescript');
    expect(resolveFileTypeIcon('vitest.config.mts')).toBe('vite');
    expect(resolveFileTypeIcon('.env.local')).toBe('dotenv');
    expect(resolveFileTypeIcon('Dockerfile.dev')).toBe('docker');
    expect(resolveFileTypeIcon('LICENSE')).toBe('license');
    expect(resolveFileTypeIcon('LICENSE.md')).toBe('license');
  });

  test('maps language and asset extensions with a neutral fallback', () => {
    expect(resolveFileTypeIcon('src/App.tsx')).toBe('react');
    expect(resolveFileTypeIcon('src/native.c')).toBe('c');
    expect(resolveFileTypeIcon('logo.svg')).toBe('svg');
    expect(resolveFileTypeIcon('src/Main.kt')).toBe('kotlin');
    expect(resolveFileTypeIcon('sounds/bell.wav')).toBe('audio');
    expect(resolveFileTypeIcon('fix.patch')).toBe('diff');
    expect(resolveFileTypeIcon('yarn.lock')).toBe('yarn');
    expect(resolveFileTypeIcon('Cargo.lock')).toBe('lock');
    expect(resolveFileTypeIcon('src/main.cpp')).toBe('cpp');
    expect(resolveFileTypeIcon('lib/main.dart')).toBe('dart');
    expect(resolveFileTypeIcon('src/Main.java')).toBe('java');
    expect(resolveFileTypeIcon('src/app.erl')).toBe('erlang');
    expect(resolveFileTypeIcon('build.gradle.kts')).toBe('gradle');
    expect(resolveFileTypeIcon('app.js.map')).toBe('json');
    expect(resolveFileTypeIcon('types.d.ts')).toBe('typescript');
    expect(resolveFileTypeIcon('blob.unknownext')).toBe('default');
  });

  test('converts common fenced-code aliases into resolvable filenames', () => {
    expect(fileNameForLanguage('typescript')).toBe('file.ts');
    expect(fileNameForLanguage('shellscript')).toBe('file.sh');
  });
});
