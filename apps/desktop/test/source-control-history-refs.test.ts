import { describe, expect, test } from 'bun:test';
import type { GitHistoryRef } from '@hearth/contracts';

import {
  getDisplayHistoryRefs,
  getVisibleHistoryRefLimit,
} from '../src/renderer/features/source-control/source-control-history-refs';

/** Creates a local branch decoration for one history item. */
function local(name: string, isHead = false): GitHistoryRef {
  return { fullName: `refs/heads/${name}`, name, kind: 'local', isHead };
}

/** Creates a remote-tracking branch decoration for one history item. */
function remote(remoteName: string, branch: string): GitHistoryRef {
  return {
    fullName: `refs/remotes/${remoteName}/${branch}`,
    name: `${remoteName}/${branch}`,
    kind: 'remote',
    isHead: false,
  };
}

describe('Source Control history ref display', () => {
  test('filters remote default pointers and sorts actionable refs by category', () => {
    const refs: GitHistoryRef[] = [
      { fullName: 'refs/tags/v1', name: 'v1', kind: 'tag', isHead: false },
      remote('origin', 'release'),
      local('develop'),
      local('feature', true),
      {
        fullName: 'refs/remotes/origin/HEAD -> refs/remotes/origin/main',
        name: 'origin/HEAD',
        kind: 'remote',
        isHead: false,
      },
      remote('origin', 'feature/HEAD'),
    ];
    expect(getDisplayHistoryRefs(refs, ['origin']).map(({ ref }) => ref.name)).toEqual([
      'feature',
      'develop',
      'origin/feature/HEAD',
      'origin/release',
      'v1',
    ]);
  });

  test('filters a default pointer for a configured remote name containing slashes', () => {
    const refs: GitHistoryRef[] = [
      {
        fullName: 'refs/remotes/team/origin/HEAD -> refs/remotes/team/origin/main',
        name: 'team/origin/HEAD',
        kind: 'remote',
        isHead: false,
      },
    ];
    expect(getDisplayHistoryRefs(refs, ['team/origin'])).toEqual([]);
  });

  test('hides one matching remote ref when the local branch points at the same commit', () => {
    const refs = [local('feature/ui'), remote('origin', 'feature/ui')];
    expect(getDisplayHistoryRefs(refs, ['origin']).map(({ ref }) => ref.name)).toEqual([
      'feature/ui',
    ]);
  });

  test('keeps remote refs when they are unique context or multiple remotes match', () => {
    expect(
      getDisplayHistoryRefs([remote('origin', 'main')], ['origin']).map(({ ref }) => ref.name),
    ).toEqual(['origin/main']);
    const refs = [local('main'), remote('origin', 'main'), remote('upstream', 'main')];
    expect(getDisplayHistoryRefs(refs, ['origin', 'upstream']).map(({ ref }) => ref.name)).toEqual([
      'main',
      'origin/main',
      'upstream/main',
    ]);
  });

  test('uses the existing width tiers to bound visible ref metadata', () => {
    expect(getVisibleHistoryRefLimit(4)).toBe(0);
    expect(getVisibleHistoryRefLimit(6)).toBe(1);
    expect(getVisibleHistoryRefLimit(8)).toBe(2);
  });
});
