import { expect, test } from 'bun:test';
import { rankChatPaths } from './chat-resources';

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
