import { describe, expect, test } from 'bun:test';
import type { WorkspaceId } from '@hearth/contracts';

import {
  isEditableGitDiffSource,
  syncGitDiffWorkingCopy,
} from '../src/renderer/features/files/git-diff-edit-state';

const WORKSPACE_ID = 'workspace-git-diff-edit' as WorkspaceId;

describe('Git diff edit state', () => {
  test('makes only unstaged worktree diffs editable', () => {
    expect(isEditableGitDiffSource({ kind: 'status', area: 'unstaged', path: 'file.ts' })).toBe(
      true,
    );
    expect(isEditableGitDiffSource({ kind: 'status', area: 'staged', path: 'file.ts' })).toBe(
      false,
    );
    expect(isEditableGitDiffSource({ kind: 'status', area: 'conflict', path: 'file.ts' })).toBe(
      false,
    );
    expect(isEditableGitDiffSource({ kind: 'status', area: 'untracked', path: 'file.ts' })).toBe(
      false,
    );
    expect(isEditableGitDiffSource({ kind: 'committed', target: 'main', path: 'file.ts' })).toBe(
      false,
    );
    expect(isEditableGitDiffSource({ kind: 'commit', commit: 'abc1234', path: 'file.ts' })).toBe(
      false,
    );
    expect(
      isEditableGitDiffSource({
        kind: 'chat-activity',
        threadId: 'thread-1',
        activityId: 'activity-1',
        path: 'file.ts',
      }),
    ).toBe(false);
  });

  test('refreshes clean content without replacing an unsaved draft', () => {
    const owner = { workspaceId: WORKSPACE_ID, relativePath: 'file.ts' };
    const clean = syncGitDiffWorkingCopy(undefined, owner, 'disk');
    expect(syncGitDiffWorkingCopy(clean, owner, 'updated')).toMatchObject({
      content: 'updated',
      savedContent: 'updated',
    });

    const dirty = { ...clean, content: 'draft', revision: 1 };
    expect(syncGitDiffWorkingCopy(dirty, owner, 'external')).toBe(dirty);
  });
});
