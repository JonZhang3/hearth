import { expect, test } from 'bun:test';
import { exportHistoricalPatch } from './turn-patch-export';

test('exports complete historical evidence and rejects fragments, unsafe paths and repeated files', () => {
  const patch = '--- a/a.ts\n+++ b/a.ts\n@@ -1 +1 @@\n-old\n+new\n';
  expect(exportHistoricalPatch(patch)).toEqual({ state: 'ready', patch });
  for (const invalid of [
    '@@ -1 +1 @@\n-old\n+new\n',
    patch + patch,
    patch.replace('a/a.ts', 'a/../../secret'),
    patch.replace('b/a.ts', 'b/../secret'),
  ])
    expect(exportHistoricalPatch(invalid).state).toBe('unavailable');
  expect(exportHistoricalPatch('')).toEqual({ state: 'unavailable', reason: 'empty' });
});
