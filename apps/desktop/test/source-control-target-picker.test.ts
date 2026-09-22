import { describe, expect, test } from 'bun:test';
import type { GitBranch } from '@hearth/contracts';

import { filterComparisonTargets } from '../src/renderer/features/source-control/source-control-target-picker';

/** Creates one complete branch fixture for target projection tests. */
function branch(name: string, kind: GitBranch['kind'] = 'remote'): GitBranch {
  return {
    name,
    fullName: kind === 'local' ? `refs/heads/${name}` : `refs/remotes/${name}`,
    kind,
    current: false,
    target: 'abc',
    upstream: null,
    ahead: 0,
    behind: 0,
    subject: '',
    checkedOutWorkspaceId: null,
  };
}

describe('filterComparisonTargets', () => {
  test('bounds large repositories and retains a selected target outside the first page', () => {
    const branches = Array.from({ length: 5_000 }, (_, index) => branch(`origin/branch-${index}`));

    const targets = filterComparisonTargets(branches, 'main', 'origin/branch-4999', '', 200);

    expect(targets).toHaveLength(200);
    expect(targets[0]?.name).toBe('origin/branch-4999');
  });

  test('filters before limiting and removes symbolic remote heads and duplicate values', () => {
    const branches = [
      branch('main', 'local'),
      branch('main', 'local'),
      { ...branch('origin/HEAD'), fullName: 'refs/remotes/origin/HEAD' },
      branch('origin/release-1'),
      branch('origin/release-2'),
      branch('origin/feature-1'),
    ];

    expect(
      filterComparisonTargets(branches, 'current', null, 'release', 10).map(
        (target) => target.name,
      ),
    ).toEqual(['origin/release-1', 'origin/release-2']);
  });
});
