import { expect, test } from 'bun:test';
import { invokedSkillNames, parseLeadingSlashCommand, rankChatPaths } from './chat-resources';

test('search includes deduplicated directories and ranks basename matches before parent paths', () => {
  const entries = rankChatPaths(
    ['apps/main/a.ts', 'apps/main/b.ts', 'src/main.ts', 'main.ts', 'main.ts', 'domain.ts'],
    'main',
  );
  expect(entries[0]).toEqual({ path: 'apps/main', kind: 'directory' });
  expect(entries.filter(({ path }) => path === 'main.ts')).toHaveLength(1);
  expect(entries.findIndex(({ path }) => path === 'src/main.ts')).toBeLessThan(
    entries.findIndex(({ path }) => path === 'apps/main/a.ts'),
  );
});

test('empty and multi-term searches are deterministic and bounded', () => {
  expect(rankChatPaths(['src/a.ts', 'lib/b.ts'], 'SRC A')).toEqual([
    { path: 'src/a.ts', kind: 'file' },
  ]);
  expect(
    rankChatPaths(
      Array.from({ length: 50 }, (_, i) => `file-${i}`),
      '',
    ),
  ).toHaveLength(30);
  expect(rankChatPaths(['a.ts'], 'missing')).toEqual([]);
});

test('collects explicit Skill names once and excludes quoted tokens and path fragments', () => {
  expect(
    invokedSkillNames(
      '/beui /audit\n/audit inspect\n> /quoted\n  > /also-quoted\n/skill:review /tmp/file ~/ignored @file',
    ),
  ).toEqual(['beui', 'audit', 'skill:review']);
});

test('parses typed commands with whitespace and rejects paths and embedded tokens', () => {
  expect(parseLeadingSlashCommand(' /review\n inspect this  ')).toEqual({
    name: 'review',
    arguments: 'inspect this',
  });
  expect(parseLeadingSlashCommand('/review')).toEqual({ name: 'review', arguments: '' });
  expect(parseLeadingSlashCommand('Please /review changes')).toBeUndefined();
  expect(parseLeadingSlashCommand('/tmp/project')).toBeUndefined();
  expect(parseLeadingSlashCommand('`/review`')).not.toEqual({ name: 'review', arguments: '' });
});

test('preserves catalog spellings without treating paths or Markdown examples as invocations', () => {
  expect(invokedSkillNames('/Review /code_review /tools:Review.v2 /review /Review')).toEqual([
    'Review',
    'code_review',
    'tools:Review.v2',
    'review',
  ]);
  expect(
    invokedSkillNames('`/Review`\n> /code_review\n~~~\n/tools:Review.v2\n~~~\n/tmp/Review'),
  ).toEqual([]);
});

test('excludes fenced examples while preserving Skills after the closing fence', () => {
  expect(invokedSkillNames('/beui\n```text\n/audit\n```\n/after')).toEqual(['beui', 'after']);
  expect(invokedSkillNames('/beui\n~~~~text\n/audit\n~~~\n/still-code\n~~~~\n/after')).toEqual([
    'beui',
    'after',
  ]);
  expect(invokedSkillNames('/beui\n```\n/audit')).toEqual(['beui']);
  expect(invokedSkillNames('> ```\n/beui')).toEqual(['beui']);
});

test('excludes inline code with matching backtick runs without inventing token boundaries', () => {
  expect(invokedSkillNames('/beui ` /audit ` /after')).toEqual(['beui', 'after']);
  expect(invokedSkillNames('/beui `` code ` /audit `` /after')).toEqual(['beui', 'after']);
  expect(invokedSkillNames('/beui `code\n/audit` /after')).toEqual(['beui', 'after']);
  expect(invokedSkillNames('/beui /audit`code`')).toEqual(['beui']);
  expect(invokedSkillNames('/beui `unmatched\n\n/audit `unmatched')).toEqual(['beui', 'audit']);
});
