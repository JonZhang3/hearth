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

test.each(['ap/io', 'apio', 'AP/IO', 'apps/mobile/i', 'ap io'])(
  'finds abbreviated paths and their derived directories for %s',
  (query) => {
    expect(rankChatPaths(['apps/mobile/ios/Runner.swift'], query)).toContainEqual({
      path: 'apps/mobile/ios',
      kind: 'directory',
    });
    expect(rankChatPaths(['apps/mobile/ios/Runner.swift'], query)).toContainEqual({
      path: 'apps/mobile/ios/Runner.swift',
      kind: 'file',
    });
  },
);

test('requires ordered fuzzy characters and every search term', () => {
  const paths = ['apps/mobile/ios/Runner.swift'];
  expect(rankChatPaths(paths, 'io/ap')).toEqual([]);
  expect(rankChatPaths(paths, 'ap/io missing')).toEqual([]);
});

test('prioritizes compact directory prefixes over scattered characters in competing paths', () => {
  const paths = [
    'apps/android/app/src/main/java/app/tourvia/ui/index.kt',
    'apps/mobile/lib/controllers/me/index.dart',
    'apps/web/src/api/routes/v1/index.ts',
    'apps/web/src/api/routes/v2/index.ts',
    'apps/ios/Packages/TourviaKit/Sources/Data/DTO/index.swift',
    'apps/ios/Tourvia/App/index.swift',
    'apps/mobile/android/app/index.kt',
    'apps/mobile/ios/Runner.swift',
  ];
  const results = rankChatPaths(paths, 'ap/io');
  expect(results[0]).toEqual({ path: 'apps/ios', kind: 'directory' });
  const index = (path: string) => results.findIndex((entry) => entry.path === path);
  expect(index('apps/mobile/ios')).toBeGreaterThan(0);
  expect(index('apps/ios/Tourvia')).toBeLessThan(index('apps/ios/Tourvia/App'));
  for (const path of [
    'apps/mobile/lib/controllers/me',
    'apps/web/src/api/routes/v1',
    'apps/android/app/src/main/java/app/tourvia/ui',
  ]) {
    expect(index(path)).toBeGreaterThan(index('apps/mobile/ios'));
  }
  expect(rankChatPaths([...paths].reverse(), 'AP/IO')).toEqual(results);
});

test('ranks path matches before truncating loose matches and retains exact path priority', () => {
  const noise = Array.from({ length: 40 }, (_, i) => `apps/api/routes/v${i}/index.ts`);
  const paths = [...noise, 'apps/mobile/ios/Runner.swift', 'apps/ios/Runner.swift'];
  expect(rankChatPaths(paths, 'ap/io')[0]?.path).toBe('apps/ios');
  expect(rankChatPaths(paths, 'ap/io').some(({ path }) => path === 'apps/mobile/ios')).toBe(true);
  expect(rankChatPaths([...paths, 'ap/io/exact.ts'], 'ap/io')[0]?.path).toBe('ap/io');
  expect(rankChatPaths(paths, 'ap/io Runner').map(({ path }) => path)).toEqual([
    'apps/ios/Runner.swift',
    'apps/mobile/ios/Runner.swift',
  ]);
});

test('ranks exact, prefix and contiguous names ahead of fuzzy paths', () => {
  const paths = ['apps/mobile/ios/Runner.swift', 'xapio.ts', 'apio.ts', 'apio'];
  expect(rankChatPaths(paths, 'apio').map(({ path }) => path)).toEqual([
    'apio',
    'apio.ts',
    'xapio.ts',
    'apps/mobile/ios',
    'apps/mobile/ios/Runner.swift',
  ]);
});

test('preserves alphabetical browsing and stable ties independently of enumeration order', () => {
  const paths = ['z/a.ts', 'a/a.ts', 'a/a.ts'];
  expect(rankChatPaths(paths, '  ')).toEqual([
    { path: 'a', kind: 'directory' },
    { path: 'a/a.ts', kind: 'file' },
    { path: 'z', kind: 'directory' },
    { path: 'z/a.ts', kind: 'file' },
  ]);
  expect(rankChatPaths(paths, 'a.ts')).toEqual([
    { path: 'a/a.ts', kind: 'file' },
    { path: 'z/a.ts', kind: 'file' },
  ]);
  expect(rankChatPaths([...paths].reverse(), 'a.ts')).toEqual(rankChatPaths(paths, 'a.ts'));
  const manyPaths = Array.from({ length: 50 }, (_, i) => `apps/mobile/ios/file-${i}.ts`);
  expect(rankChatPaths(manyPaths, 'ap/io')).toHaveLength(30);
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
