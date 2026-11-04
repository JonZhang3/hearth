import { expect, test } from 'bun:test';
import { mergeTurnEvidence, reverseReplacement, reverseToolEdits } from './turn-diff-evidence';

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
