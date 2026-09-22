import { describe, expect, test } from 'bun:test';
import type { GitBranch, GitRemote, GitStatusResult } from '@hearth/contracts';

import { resolveComparisonTarget } from '../src/renderer/features/source-control/source-control-panel';

const status = {
  branch: 'feature/current',
  head: 'abc',
  upstream: 'origin/feature/current',
  ahead: 0,
  behind: 0,
  operation: 'none',
  entries: [],
} satisfies GitStatusResult;

const branches = [
  { name: 'main', fullName: 'refs/heads/main', kind: 'local' },
  { name: 'origin/main', fullName: 'refs/remotes/origin/main', kind: 'remote' },
  {
    name: 'origin/feature/current',
    fullName: 'refs/remotes/origin/feature/current',
    kind: 'remote',
  },
].map((branch) => ({
  ...branch,
  current: branch.name === 'main',
  target: 'abc',
  upstream: null,
  ahead: 0,
  behind: 0,
  subject: '',
  checkedOutWorkspaceId: null,
})) satisfies GitBranch[];

const remotes = [
  {
    name: 'origin',
    fetchUrl: 'https://example.invalid/repository.git',
    pushUrl: 'https://example.invalid/repository.git',
    headBranch: 'main',
    branches: ['main', 'feature/current'],
  },
] satisfies GitRemote[];

describe('resolveComparisonTarget', () => {
  test('uses a persisted target only while it remains live', () => {
    expect(resolveComparisonTarget('main', status, branches, remotes)).toBe('main');
    expect(resolveComparisonTarget('deleted-branch', status, branches, remotes)).toBe(
      'origin/main',
    );
  });

  test('falls back to upstream and then no comparison when no live remote HEAD exists', () => {
    expect(resolveComparisonTarget(null, status, branches, [])).toBe('origin/feature/current');
    expect(
      resolveComparisonTarget(null, { ...status, upstream: 'origin/deleted' }, branches, []),
    ).toBeNull();
  });
});
