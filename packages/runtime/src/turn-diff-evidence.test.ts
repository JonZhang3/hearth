import { expect, test } from 'bun:test';
import {
  mergeTurnEvidence,
  reverseReplacement,
  reverseFilePatch,
  splitTurnPatch,
  decodeGitPatchPath,
  reverseToolEdits,
} from './turn-diff-evidence';

test('rejects ambiguous and overlapping batched reverse edits', () => {
  expect(reverseToolEdits('new new', { oldText: 'old', newText: 'new' })).toBeUndefined();
  expect(
    reverseToolEdits('abc', {
      edits: [
        { oldText: 'one', newText: 'ab' },
        { oldText: 'two', newText: 'bc' },
      ],
    }),
  ).toBeUndefined();
  expect(reverseToolEdits('new', { edits: [] })).toBeUndefined();
});

test('isolates metadata, binary and malformed Git sections from complete text patches', () => {
  const text = 'diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -1 +1 @@\n-old\n+new\n';
  const files = splitTurnPatch(
    text +
      'diff --git a/old.ts b/renamed.ts\nsimilarity index 100%\nrename from old.ts\nrename to renamed.ts\n' +
      'diff --git a/empty.txt b/empty.txt\nnew file mode 100644\nindex 0000000..e69de29\n' +
      'diff --git a/broken.ts b/broken.ts\n--- a/broken.ts\n+++ b/broken.ts\n@@ -1 +1 @@\n-invalid\n' +
      'diff --git a/image.png b/image.png\nBinary files a/image.png and b/image.png differ\n',
  );
  expect(files).toMatchObject([
    { path: 'a.ts', state: 'patch', additions: 1, deletions: 1 },
    { path: 'renamed.ts', state: 'patch', additions: 0, deletions: 0 },
    { path: 'empty.txt', state: 'patch', additions: 0, deletions: 0 },
    { path: 'broken.ts', state: 'missing' },
    { path: 'image.png', state: 'missing' },
  ]);
});

test('decodes Git byte escapes without interpreting literal escaped backslashes twice', () => {
  const patch =
    '--- "a/\\344\\270\\255.txt"\n+++ "b/\\344\\270\\255.txt"\n@@ -1 +1 @@\n-old\n+new\n';
  expect(splitTurnPatch(patch)?.[0]?.path).toBe('中.txt');
  expect(decodeGitPatchPath('a/normal file.ts')).toBe('a/normal file.ts');
  expect(decodeGitPatchPath(String.raw`a/\\344.txt`)).toBe(String.raw`a/\344.txt`);
});

test('merges a continuous edit chain into one net change, including a full undo', () => {
  const first = mergeTurnEvidence(null, {
    path: 'a.ts',
    state: 'text',
    original: 'a\n',
    modified: 'b\n',
  });
  expect(first).toMatchObject({ additions: 1, deletions: 1 });
  expect(
    mergeTurnEvidence(first, { path: 'a.ts', state: 'text', original: 'b\n', modified: 'a\n' }),
  ).toMatchObject({ original: 'a\n', modified: 'a\n', additions: 0, deletions: 0 });
});

test('does not attribute external edits or guess ambiguous replacement positions', () => {
  expect(reverseReplacement('x x', 'before', 'x')).toBeUndefined();
  expect(reverseReplacement('prefix new suffix', 'old', 'new')).toBe('prefix old suffix');
  expect(
    mergeTurnEvidence(
      { path: 'a', state: 'text', original: 'a', modified: 'b' },
      { path: 'a', state: 'text', original: 'external', modified: 'c' },
    ),
  ).toEqual({ path: 'a', state: 'missing' });
});

test('retains patch coordinates and counts only changed lines', () => {
  const patch = '--- a/src/a.ts\n+++ b/src/a.ts\n@@ -10,2 +10,2 @@\n same\n-old\n+new\n';
  const [file] = splitTurnPatch(patch)!;
  expect(file).toMatchObject({ path: 'src/a.ts', state: 'patch', additions: 1, deletions: 1 });
  expect(file?.patch).toContain('@@ -10,2 +10,2 @@');
  expect(reverseFilePatch('different\n', patch)).toBeUndefined();
});

test('invalid provider patches do not erase known turn files', () => {
  expect(splitTurnPatch('not a patch')).toBeUndefined();
  expect(splitTurnPatch('')).toEqual([]);
});
