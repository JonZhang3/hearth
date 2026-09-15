import { describe, expect, test } from 'bun:test';
import { ThreadIdSchema, WorkspaceIdSchema, WorkspaceTabGroupIdSchema } from '@hearth/contracts';
import { createTerminalTab, createWorkspaceSession, insertWorkspacePreviewTab, insertWorkspaceTab, moveWorkspaceTab, normalizeWorkspaceSession, pinWorkspaceTab, removeWorkspaceTabFromSession, reorderWorkspaceGroupTabs, reorderWorkspaceSidebarTabs, workspaceLayoutDepth } from './workspace';

describe('workspace session rules', () => {
  test('persists a Sidebar permutation without changing content or fixed tool state', () => {
    const session = createWorkspaceSession(WorkspaceIdSchema.parse('workspace-1'));
    session.tabs = ['a', 'b'].map((id) => createTerminalTab({ id, paneId: `${id}-pane` }));
    session.sidebar.tabIds = session.tabs.map((tab) => tab.id);
    session.sidebar.activeTabId = session.tabs[0]!.id;
    session.activeTabId = session.tabs[0]!.id;
    const next = reorderWorkspaceSidebarTabs(session, ['b', 'a']);
    expect(next.sidebar.tabIds).toEqual(['b', 'a']);
    expect(next.tabs).toEqual(session.tabs);
    expect(next.sidebar.activeTabId).toBe(session.sidebar.activeTabId);
    expect(next.sidebar.width).toBe(session.sidebar.width);
    expect(next.sidebar.activeTool).toBe(session.sidebar.activeTool);
    for (const invalid of [['a'], ['b', 'b'], ['a', 'unknown'], ['a', 'b']]) {
      expect(reorderWorkspaceSidebarTabs(session, invalid)).toBe(session);
    }
  });
  test('creates an empty recoverable shell snapshot', () => {
    const session = createWorkspaceSession(WorkspaceIdSchema.parse('workspace-1'));
    expect(session.tabs).toEqual([]);
    expect(session.sidebar).toEqual({
      visible: true,
      width: 320,
      activeTool: 'file-explorer',
      tabIds: [],
      activeTabId: null,
      sourceControl: {
        viewMode: 'tree',
        historyViewMode: 'tree',
        collapsedSections: ['commits', 'branches', 'remotes'],
        collapsedChangeAreas: [],
        sectionHeights: { commits: null, branches: null, remotes: null },
        targetBranch: null,
        historyFollowComparison: true,
        historyRefFilter: { mode: 'auto' },
        collapsedBranchPaths: [],
      },
    });
  });

  test('replaces one preview Tab in place and preserves pinned Tabs', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-1');
    const groupId = WorkspaceTabGroupIdSchema.parse('workspace-1:root');
    const now = '2026-01-01T00:00:00.000Z';
    let session = insertWorkspaceTab(
      createWorkspaceSession(workspaceId),
      createTerminalTab({ id: 'terminal-1', paneId: 'pane-1', createdAt: now }),
    );
    session = insertWorkspacePreviewTab(session, {
      id: 'file-1', kind: 'file', title: 'one.ts', status: 'ready', workspaceId,
      relativePath: 'one.ts', viewMode: 'preview', createdAt: now,
    });
    session = insertWorkspaceTab(session, createTerminalTab({ id: 'terminal-2', paneId: 'pane-2', createdAt: now }));
    const replaced = insertWorkspacePreviewTab(session, {
      id: 'chat-1', kind: 'chat', title: 'Chat', status: 'ready', workspaceId,
      threadId: ThreadIdSchema.parse('thread-1'), createdAt: now,
    }, groupId);
    expect(replaced.tabGroups[0]).toMatchObject({
      tabIds: ['terminal-1', 'chat-1', 'terminal-2'],
      activeTabId: 'chat-1',
      previewTabId: 'chat-1',
    });
    expect(replaced.tabs.some((tab) => tab.id === 'file-1')).toBeFalse();
  });

  test('pins previews explicitly and after completed preview layout changes', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-1');
    const groupId = WorkspaceTabGroupIdSchema.parse('workspace-1:root');
    const now = '2026-01-01T00:00:00.000Z';
    const preview = insertWorkspacePreviewTab(createWorkspaceSession(workspaceId), {
      id: 'file-1', kind: 'file', title: 'one.ts', status: 'ready', workspaceId,
      relativePath: 'one.ts', viewMode: 'preview', createdAt: now,
    });
    expect(pinWorkspaceTab(preview, 'file-1').tabGroups[0]?.previewTabId).toBeNull();

    const withTerminal = insertWorkspaceTab(preview, createTerminalTab({ id: 'terminal-1', paneId: 'pane-1', createdAt: now }));
    const reordered = reorderWorkspaceGroupTabs(withTerminal, groupId, ['terminal-1', 'file-1'], 'file-1');
    expect(reordered.tabGroups[0]?.previewTabId).toBeNull();

    const split = moveWorkspaceTab(withTerminal, 'file-1', {
      kind: 'split', groupId, groupIdHint: WorkspaceTabGroupIdSchema.parse('group-2'), direction: 'right',
    });
    expect(split.tabGroups.every((group) => group.previewTabId === null)).toBeTrue();
  });

  test('repairs a missing active tab without dropping future tab kinds', () => {
    const now = '2026-01-01T00:00:00.000Z';
    const session = normalizeWorkspaceSession({
      schemaVersion: 1,
      workspaceId: WorkspaceIdSchema.parse('workspace-1'),
      tabs: [
        {
          id: 'tab-1',
          kind: 'future-resource',
          title: 'Future',
          status: 'placeholder',
          createdAt: now,
        },
      ],
      activeTabId: 'missing',
      sidebar: { visible: true, width: 320, activeTool: 'file-explorer' },
      updatedAt: now,
    });
    expect(session.activeTabId).toBe('tab-1');
    expect(session.tabs[0]?.kind).toBe('future-resource');
  });

  test('migrates an early v1 terminal placeholder to the stable single-pane v2 model', () => {
    const now = '2026-01-01T00:00:00.000Z';
    const session = normalizeWorkspaceSession({
      schemaVersion: 1,
      workspaceId: WorkspaceIdSchema.parse('workspace-1'),
      tabs: [{ id: 'terminal-1', kind: 'terminal', title: 'Terminal', status: 'placeholder', createdAt: now }],
      activeTabId: 'terminal-1',
      sidebar: { visible: true, width: 320, activeTool: 'file-explorer' },
      updatedAt: now,
    });
    expect(session.schemaVersion).toBe(3);
    expect(session.tabs[0]).toMatchObject({
      id: 'terminal-1',
      kind: 'terminal',
      activePaneId: 'terminal-1:pane',
      layout: { kind: 'leaf', paneId: 'terminal-1:pane' },
    });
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
    expect(() =>
      normalizeWorkspaceSession({
        schemaVersion: 1,
        workspaceId: WorkspaceIdSchema.parse('workspace-1'),
        tabs: [tab, tab],
        activeTabId: 'tab-1',
        sidebar: { visible: true, width: 320, activeTool: 'file-explorer' },
        updatedAt: now,
      }),
    ).toThrow('duplicate tab');
  });

  test('moves eligible Tabs into the Sidebar but keeps Chat in the main layout', () => {
    const now = '2026-01-01T00:00:00.000Z';
    const session = normalizeWorkspaceSession({
      schemaVersion: 2,
      workspaceId: WorkspaceIdSchema.parse('workspace-1'),
      tabs: [
        { id: 'chat-1', kind: 'chat', title: 'Chat', status: 'placeholder', createdAt: now },
        { id: 'browser-1', kind: 'browser', title: 'Browser', status: 'placeholder', createdAt: now },
      ],
      activeTabId: 'chat-1',
      sidebar: { visible: true, width: 360, activeTool: 'file-explorer' },
      updatedAt: now,
    });
    const chatMove = moveWorkspaceTab(session, 'chat-1', { kind: 'sidebar' });
    expect(chatMove).toBe(session);

    const browserMove = moveWorkspaceTab(session, 'browser-1', { kind: 'sidebar' });
    expect(browserMove.sidebar.tabIds).toEqual(['browser-1']);
    expect(browserMove.sidebar.width).toBe(360);
    expect(browserMove.tabGroups[0]?.tabIds).toEqual(['chat-1']);

    const closed = removeWorkspaceTabFromSession(browserMove, 'browser-1');
    expect(closed?.sidebar.width).toBe(360);

    const restored = moveWorkspaceTab(browserMove, 'browser-1', {
      kind: 'group',
      groupId: browserMove.focusedGroupId,
    });
    expect(restored.sidebar.tabIds).toEqual([]);
    expect(restored.sidebar.width).toBe(360);
  });

  test('rejects future resource kinds from the Sidebar', () => {
    const now = '2026-01-01T00:00:00.000Z';
    const session = normalizeWorkspaceSession({
      schemaVersion: 2,
      workspaceId: WorkspaceIdSchema.parse('workspace-1'),
      tabs: [{ id: 'future-1', kind: 'future-resource', title: 'Future', status: 'placeholder', createdAt: now }],
      activeTabId: 'future-1',
      sidebar: { visible: true, width: 320, activeTool: 'file-explorer' },
      updatedAt: now,
    });
    expect(moveWorkspaceTab(session, 'future-1', { kind: 'sidebar' })).toBe(session);
  });

  test('bounds nested splits to two levels and four Groups', () => {
    const now = '2026-01-01T00:00:00.000Z';
    let session = normalizeWorkspaceSession({
      schemaVersion: 2,
      workspaceId: WorkspaceIdSchema.parse('workspace-1'),
      tabs: ['a', 'b', 'c', 'd', 'e'].map((id) => ({ id, kind: 'future-resource', title: id, status: 'placeholder' as const, createdAt: now })),
      activeTabId: 'a',
      sidebar: { visible: true, width: 320, activeTool: 'file-explorer' },
      updatedAt: now,
    });
    const root = session.focusedGroupId;
    session = moveWorkspaceTab(session, 'b', { kind: 'split', groupId: root, groupIdHint: WorkspaceTabGroupIdSchema.parse('group-b'), direction: 'right' });
    session = moveWorkspaceTab(session, 'c', { kind: 'split', groupId: root, groupIdHint: WorkspaceTabGroupIdSchema.parse('group-c'), direction: 'down' });
    session = moveWorkspaceTab(session, 'd', { kind: 'split', groupId: WorkspaceTabGroupIdSchema.parse('group-b'), groupIdHint: WorkspaceTabGroupIdSchema.parse('group-d'), direction: 'down' });
    expect(session.tabGroups).toHaveLength(4);
    expect(workspaceLayoutDepth(session.mainLayout)).toBe(2);
    expect(moveWorkspaceTab(session, 'e', { kind: 'split', groupId: root, groupIdHint: WorkspaceTabGroupIdSchema.parse('group-e'), direction: 'left' })).toBe(session);
  });

  test('collapses an empty source Group after moving its last Tab', () => {
    const now = '2026-01-01T00:00:00.000Z';
    let session = normalizeWorkspaceSession({
      schemaVersion: 2,
      workspaceId: WorkspaceIdSchema.parse('workspace-1'),
      tabs: ['a', 'b'].map((id) => ({ id, kind: 'future-resource', title: id, status: 'placeholder' as const, createdAt: now })),
      activeTabId: 'a',
      sidebar: { visible: true, width: 320, activeTool: 'file-explorer' },
      updatedAt: now,
    });
    const root = session.focusedGroupId;
    const second = WorkspaceTabGroupIdSchema.parse('group-b');
    session = moveWorkspaceTab(session, 'b', { kind: 'split', groupId: root, groupIdHint: second, direction: 'right' });
    session = moveWorkspaceTab(session, 'b', { kind: 'group', groupId: root });
    expect(session.tabGroups).toHaveLength(1);
    expect(session.mainLayout).toEqual({ kind: 'leaf', groupId: root });
    expect(session.tabGroups[0]?.tabIds).toEqual(['a', 'b']);
  });
});
