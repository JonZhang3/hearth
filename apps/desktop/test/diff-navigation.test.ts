import { expect, test } from 'bun:test';
import { parseDiffFromFile, parsePatchFiles } from '@pierre/diffs';
import { findDiffLines, nextDiffIndex } from '../src/renderer/features/files/diff-navigation';

test('starts backward navigation at the last change and wraps in both directions', () => {
  expect(nextDiffIndex(-1, -1, 3)).toBe(2);
  expect(nextDiffIndex(-1, 1, 3)).toBe(0);
  expect(nextDiffIndex(0, -1, 3)).toBe(2);
  expect(nextDiffIndex(2, 1, 3)).toBe(0);
  expect(nextDiffIndex(-1, -1, 1)).toBe(0);
  expect(nextDiffIndex(0, 1, 0)).toBe(-1);
});

test('searches collapsed context and deleted text once, independently of DOM visibility', () => {
  const before = Array.from({ length: 200 }, (_, i) => `context ${i}\n`);
  const after = [...before];
  after[100] = 'new value\n';
  const file = parseDiffFromFile(
    { name: 'a.ts', contents: before.join('') },
    { name: 'a.ts', contents: after.join('') },
    undefined,
    true,
  );
  expect(findDiffLines([file], 'CONTEXT 199')).toMatchObject([{ line: 200, side: 'additions' }]);
  expect(findDiffLines([file], 'context 100')).toMatchObject([{ line: 101, side: 'deletions' }]);
  expect(findDiffLines([file], '')).toEqual([]);
});

test('retains original line numbers when searching partial patches', () => {
  const files = parsePatchFiles(
    '--- a/a.ts\n+++ b/a.ts\n@@ -50,2 +50,2 @@\n context\n-old\n+new\n',
  ).flatMap((p) => p.files);
  expect(findDiffLines(files, 'old')).toMatchObject([{ line: 51, side: 'deletions' }]);
  expect(findDiffLines(files, 'context')).toMatchObject([{ line: 50, side: 'additions' }]);
});
