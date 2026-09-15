import { describe, expect, test } from 'bun:test';
import type { FileTab, GitDiffTab, WorkspaceId, WorkspaceSession } from '@hearth/contracts';

import { workspaceNeedsFileWatch, workspaceNeedsGitWatch } from '../src/renderer/features/files/file-watch-policy';

const workspaceId = 'workspace-watch-policy' as WorkspaceId;

function session(overrides: Partial<WorkspaceSession> = {}): WorkspaceSession {
  return {
    schemaVersion: 2,
    workspaceId,
    tabs: [],
    sidebar: {
      visible: false,
      width: 320,
      activeTool: 'file-explorer',
      sourceControl: {
        viewMode: 'tree',
        historyViewMode: 'tree',
        collapsedSections: ['commits', 'branches', 'remotes'],
        collapsedChangeAreas: [],
        sectionHeights: { commits: null, branches: null, remotes: null },
        targetBranch: null,
        collapsedBranchPaths: [],
      },
    },
    updatedAt: new Date(0).toISOString(),
    ...overrides,
  };
}

describe('Workspace file watch policy', () => {
  test('keeps watching for any open file, including a background file tab', () => {
    const fileTab: FileTab = {
      id: 'file-tab',
      kind: 'file',
      status: 'ready',
      title: 'file.ts',
      workspaceId,
      relativePath: 'file.ts',
      viewMode: 'source',
      createdAt: new Date(0).toISOString(),
    };
    expect(workspaceNeedsFileWatch(session({ tabs: [fileTab], activeTabId: 'terminal-tab' }))).toBeTrue();
  });

  test('watches a visible File Explorer and releases an unused Workspace', () => {
    const sourceControl = session().sidebar.sourceControl;
    expect(workspaceNeedsFileWatch(session({ sidebar: { visible: true, width: 320, activeTool: 'file-explorer', sourceControl } }))).toBeTrue();
    expect(workspaceNeedsFileWatch(session({ sidebar: { visible: true, width: 320, activeTool: 'source-control', sourceControl } }))).toBeTrue();
    expect(workspaceNeedsFileWatch(session())).toBeFalse();
    expect(workspaceNeedsFileWatch(undefined)).toBeFalse();
    expect(workspaceNeedsGitWatch(session({ sidebar: { visible: true, width: 320, activeTool: 'file-explorer', sourceControl } }))).toBeTrue();
    expect(workspaceNeedsGitWatch(session())).toBeFalse();
  });

  test('keeps mutable Git diff tabs synchronized while Source Control is hidden', () => {
    const tab: GitDiffTab = {
      id: 'git-diff-tab', kind: 'git-diff', title: 'tracked.ts', status: 'ready', workspaceId,
      source: { kind: 'status', area: 'unstaged', path: 'tracked.ts' }, createdAt: new Date(0).toISOString(),
    };
    expect(workspaceNeedsFileWatch(session({ tabs: [tab] }))).toBeTrue();
    expect(workspaceNeedsGitWatch(session({ tabs: [tab] }))).toBeTrue();
  });

  test('separates ref-backed and immutable Git diffs from recursive file watching', () => {
    const committed: GitDiffTab = {
      id: 'committed-diff', kind: 'git-diff', title: 'tracked.ts', status: 'ready', workspaceId,
      source: { kind: 'committed', target: 'main', path: 'tracked.ts' }, createdAt: new Date(0).toISOString(),
    };
    const commit: GitDiffTab = {
      id: 'commit-diff', kind: 'git-diff', title: 'tracked.ts', status: 'ready', workspaceId,
      source: { kind: 'commit', commit: 'abc1234', path: 'tracked.ts' }, createdAt: new Date(0).toISOString(),
    };
    const activity: GitDiffTab = {
      id: 'activity-diff', kind: 'git-diff', title: 'tracked.ts', status: 'ready', workspaceId,
      source: { kind: 'chat-activity', threadId: 'thread-1', activityId: 'activity-1', path: 'tracked.ts' }, createdAt: new Date(0).toISOString(),
    };
    expect(workspaceNeedsFileWatch(session({ tabs: [committed] }))).toBeFalse();
    expect(workspaceNeedsGitWatch(session({ tabs: [committed] }))).toBeTrue();
    expect(workspaceNeedsFileWatch(session({ tabs: [commit] }))).toBeFalse();
    expect(workspaceNeedsGitWatch(session({ tabs: [commit] }))).toBeFalse();
    expect(workspaceNeedsFileWatch(session({ tabs: [activity] }))).toBeFalse();
    expect(workspaceNeedsGitWatch(session({ tabs: [activity] }))).toBeFalse();
  });
});
