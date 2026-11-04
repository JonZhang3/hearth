import { type WorkspaceSessionInput } from '@hearth/contracts';
import { describe, expect, test } from 'bun:test';
import { ThreadIdSchema, WorkspaceIdSchema, WorkspaceTabGroupIdSchema } from '@hearth/contracts';
import {
  createTerminalTab,
  createWorkspaceSession,
  insertWorkspacePreviewTab,
  insertWorkspaceTab,
  normalizeWorkspaceSession,
  workspaceRootGroupId,
} from './workspace';

const WORKSPACE_ID = WorkspaceIdSchema.parse('workspace-1');

/** Places every given Tab into the single root Group, matching what one Workspace normally persists. */
function sessionInputWithTabs(
  tabs: WorkspaceSessionInput['tabs'],
  activeTabId: string | null,
  sidebarWidth = 320,
): WorkspaceSessionInput {
  const groupId = workspaceRootGroupId(WORKSPACE_ID);
  return {
    schemaVersion: 1,
    workspaceId: WORKSPACE_ID,
    tabs,
    activeTabId,
    tabGroups: [{ id: groupId, tabIds: tabs.map((tab) => tab.id), activeTabId }],
    mainLayout: { kind: 'leaf', groupId },
    focusedGroupId: groupId,
    sidebar: { visible: true, width: sidebarWidth, activeTool: 'file-explorer' },
    updatedAt: '2026-01-01T00:00:00.000Z',
  };
}

describe('workspace session rules', () => {
  test('replaces one preview Tab in place and preserves pinned Tabs', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-1');
    const groupId = WorkspaceTabGroupIdSchema.parse('workspace-1:root');
    const now = '2026-01-01T00:00:00.000Z';
    let session = insertWorkspaceTab(
      createWorkspaceSession(workspaceId),
      createTerminalTab({ id: 'terminal-1', paneId: 'pane-1', createdAt: now }),
    );
    session = insertWorkspacePreviewTab(session, {
      id: 'file-1',
      kind: 'file',
      title: 'one.ts',
      status: 'ready',
      workspaceId,
      relativePath: 'one.ts',
      viewMode: 'preview',
      createdAt: now,
    });
    session = insertWorkspaceTab(
      session,
      createTerminalTab({ id: 'terminal-2', paneId: 'pane-2', createdAt: now }),
    );
    const replaced = insertWorkspacePreviewTab(
      session,
      {
        id: 'chat-1',
        kind: 'chat',
        title: 'Chat',
        status: 'ready',
        workspaceId,
        threadId: ThreadIdSchema.parse('thread-1'),
        createdAt: now,
      },
      groupId,
    );
    expect(replaced.tabGroups[0]).toMatchObject({
      tabIds: ['terminal-1', 'chat-1', 'terminal-2'],
      activeTabId: 'chat-1',
      previewTabId: 'chat-1',
    });
    expect(replaced.tabs.some((tab) => tab.id === 'file-1')).toBeFalse();

    const subagent = insertWorkspacePreviewTab(replaced, {
      id: 'subagent-1',
      kind: 'subagent',
      title: 'Child task',
      status: 'ready',
      workspaceId,
      parentThreadId: ThreadIdSchema.parse('thread-1'),
      agentId: 'agent-1',
      createdAt: now,
    });
    expect(subagent.tabGroups[0]).toMatchObject({
      tabIds: ['terminal-1', 'subagent-1', 'terminal-2'],
      activeTabId: 'subagent-1',
      previewTabId: 'subagent-1',
    });
    expect(subagent.tabs.some((tab) => tab.id === 'chat-1')).toBeFalse();
  });

  test('rejects duplicate tab identities', () => {
    const now = '2026-01-01T00:00:00.000Z';
    const tab = {
      id: 'tab-1',
      kind: 'chat',
      title: 'Chat',
      status: 'placeholder' as const,
      createdAt: now,
    };
    expect(() => normalizeWorkspaceSession(sessionInputWithTabs([tab, tab], 'tab-1'))).toThrow(
      /unique/i,
    );
  });
});

test('restores multiple legacy Diff drafts as separate file tabs without losing recovery state', () => {
  const tabs = ['first-draft', 'second-draft'].map((id) => ({
    id,
    kind: 'git-diff' as const,
    title: 'draft.ts',
    status: 'ready' as const,
    workspaceId: WORKSPACE_ID,
    createdAt: '2026-01-01T00:00:00.000Z',
    source: { kind: 'status' as const, area: 'unstaged' as const, path: 'draft.ts' },
    dirtyDraftContent: id,
  }));
  const restored = normalizeWorkspaceSession(sessionInputWithTabs(tabs, 'second-draft'));
  expect(restored.activeTabId).toBe('second-draft');
  expect(
    restored.tabs.map((tab) => [
      tab.id,
      tab.kind,
      'dirtyDraftContent' in tab ? tab.dirtyDraftContent : null,
    ]),
  ).toEqual([
    ['first-draft', 'file', 'first-draft'],
    ['second-draft', 'file', 'second-draft'],
  ]);
});
