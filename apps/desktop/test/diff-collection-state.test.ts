import { expect, test } from 'bun:test';
import type { GitDiffTab } from '@hearth/contracts';
import {
  diffFocusRequest,
  diffCollectionKey,
  diffFileKey,
} from '../src/renderer/features/files/diff-collection-state';

test('all uncommitted areas share one collection but retain distinct file identities', () => {
  const first = {
    workspaceId: 'w',
    collection: 'uncommitted',
    source: { kind: 'status', area: 'staged', path: 'a.ts' },
  } as GitDiffTab;
  const next = {
    ...first,
    source: { kind: 'status', area: 'unstaged', path: 'b.ts' },
  } as GitDiffTab;
  expect(diffCollectionKey(first)).toBe(diffCollectionKey(next));
  expect(diffFileKey(first.source)).not.toBe(
    diffFileKey({ kind: 'status', area: 'unstaged', path: 'a.ts' }),
  );
});

test('commit collection identity follows the revision rather than the focused file', () => {
  const tab = {
    workspaceId: 'w',
    collection: 'commit',
    source: { kind: 'commit', commit: 'abc', path: 'a' },
  } as GitDiffTab;
  expect(diffCollectionKey(tab)).toBe(
    diffCollectionKey({ ...tab, source: { kind: 'commit', commit: 'abc', path: 'b' } }),
  );
  expect(diffCollectionKey(tab)).not.toBe(
    diffCollectionKey({ ...tab, source: { kind: 'commit', commit: 'def', path: 'a' } }),
  );
});

test('snapshot clones preserve scroll while explicit repeated file clicks navigate again', () => {
  const tab = {
    workspaceId: 'w',
    collection: 'uncommitted',
    source: { kind: 'status', area: 'staged', path: 'a.ts' },
    focusRequest: 'first',
  } as GitDiffTab;
  expect(diffFocusRequest(JSON.parse(JSON.stringify(tab)))).toBe(diffFocusRequest(tab));
  expect(diffFocusRequest({ ...tab, focusRequest: 'next' })).not.toBe(diffFocusRequest(tab));
});
