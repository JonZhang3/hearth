import { expect, test } from 'bun:test';
import { buildTurnChangesTree } from '../src/renderer/features/chat/turn-changes-tree';

test('compacts directory chains, aggregates stats, and retains original file paths', () => {
  const tree = buildTurnChangesTree([
    { path: 'src/features/b.ts', state: 'text', additions: 2, deletions: 1 },
    { path: 'src/features/a.ts', state: 'text', additions: 3, deletions: 0 },
    { path: 'README.md', state: 'text', additions: 1, deletions: 0 },
  ]);
  expect(tree[0]?.name).toBe('src/features');
  expect(tree[0]?.additions).toBe(5);
  expect(tree[0]?.children.map((node) => node.file?.path)).toEqual([
    'src/features/a.ts',
    'src/features/b.ts',
  ]);
  expect(tree[1]?.name).toBe('README.md');
});
test('does not present incomplete counts as directory totals', () => {
  const tree = buildTurnChangesTree([
    { path: 'src/a.ts', state: 'text', additions: 2, deletions: 0 },
    { path: 'src/b.ts', state: 'missing' },
  ]);
  expect(tree[0]?.additions).toBeUndefined();
  expect(tree[0]?.deletions).toBeUndefined();
});
