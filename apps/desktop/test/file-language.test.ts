import { describe, expect, test } from 'bun:test';

import { detectLanguage, resolveLanguageId } from '../src/renderer/features/files/language';

describe('file syntax language routing', () => {
  test('uses precise grammars for filenames and compound source extensions', () => {
    expect(detectLanguage('src/component.tsx')).toBe('tsx');
    expect(detectLanguage('Dockerfile')).toBe('dockerfile');
    expect(detectLanguage('data.jsonl')).toBe('jsonl');
  });

  test('normalizes Markdown fence and Notebook metadata aliases', () => {
    expect(resolveLanguageId('typescript')).toBe('typescript');
    expect(resolveLanguageId('py')).toBe('python');
    expect(resolveLanguageId('bash')).toBe('shellscript');
    expect(resolveLanguageId('unknown-language')).toBe('text');
  });
});
