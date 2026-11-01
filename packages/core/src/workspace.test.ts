import { describe, expect, test } from 'bun:test';
import {
  ThreadIdSchema,
  WorkspaceIdSchema,
  WorkspaceTabGroupIdSchema,
  type WorkspaceSessionInput,
} from '@hearth/contracts';
import {
  activateWorkspaceTab,
  openWorkspaceSidebarTool,
  closeWorkspaceSidebarTool,
  createTerminalTab,
  createWorkspaceSession,
  insertWorkspacePreviewTab,
  insertWorkspaceTab,
  moveWorkspaceTab,
  normalizeWorkspaceSession,
  pinWorkspaceTab,
  removeWorkspaceTabFromSession,
  reorderWorkspaceGroupTabs,
  reorderWorkspaceSidebarTabs,
  workspaceLayoutDepth,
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
  test('closing a linked preview returns to the previously active tab after snapshot restore', () => {
    let session = createWorkspaceSession(WORKSPACE_ID);
    for (const id of ['first', 'second', 'third'])
      session = insertWorkspaceTab(session, createTerminalTab({ id, paneId: `${id}-pane` }));
    session = activateWorkspaceTab(session, 'second');
    const opened = insertWorkspacePreviewTab(session, {
      id: 'linked',
      kind: 'file',
      title: 'linked.ts',
      status: 'ready',
      workspaceId: WORKSPACE_ID,
      relativePath: 'linked.ts',
      viewMode: 'source',
      createdAt: new Date().toISOString(),
    });
    const restored = normalizeWorkspaceSession(JSON.parse(JSON.stringify(opened)));
    const closed = removeWorkspaceTabFromSession(restored, 'linked')!;
    expect(closed.activeTabId).toBe('second');
    expect(closed.tabGroups[0]?.activeTabId).toBe('second');
    expect(closed.tabGroups[0]?.activationHistory).not.toContain('linked');
  });

  test('preview replacement and visual reordering preserve activation order', () => {
    let session = createWorkspaceSession(WORKSPACE_ID);
    for (const id of ['first', 'second', 'third'])
      session = insertWorkspaceTab(session, createTerminalTab({ id, paneId: `${id}-pane` }));
    session = activateWorkspaceTab(session, 'second');
    for (const id of ['old-preview', 'new-preview'])
      session = insertWorkspacePreviewTab(session, {
        id,
        kind: 'file',
        title: `${id}.ts`,
        status: 'ready',
        workspaceId: WORKSPACE_ID,
        relativePath: `${id}.ts`,
        viewMode: 'source',
        createdAt: new Date().toISOString(),
      });
    session = reorderWorkspaceGroupTabs(session, session.focusedGroupId, [
      'third',
      'second',
      'first',
      'new-preview',
    ]);
    session = removeWorkspaceTabFromSession(session, 'new-preview')!;
    expect(session.activeTabId).toBe('second');
    expect(session.tabGroups[0]?.activationHistory).not.toContain('old-preview');
    session = removeWorkspaceTabFromSession(session, 'first')!;
    expect(session.activeTabId).toBe('second');
    session = removeWorkspaceTabFromSession(session, 'second')!;
    expect(session.activeTabId).toBe('third');
  });

  test('legacy groups remember their active tab when opening a new tab', () => {
    const tabs = ['first', 'second', 'third'].map((id) =>
      createTerminalTab({ id, paneId: `${id}-pane` }),
    );
    const legacy = normalizeWorkspaceSession(sessionInputWithTabs(tabs, 'second'));
    const opened = insertWorkspaceTab(legacy, createTerminalTab({ id: 'new', paneId: 'new-pane' }));
    expect(removeWorkspaceTabFromSession(opened, 'new')?.activeTabId).toBe('second');
  });

  test('moving the active tab restores its source group and isolates target history', () => {
    let session = createWorkspaceSession(WORKSPACE_ID);
    for (const id of ['first', 'second', 'third'])
      session = insertWorkspaceTab(session, createTerminalTab({ id, paneId: `${id}-pane` }));
    session = activateWorkspaceTab(session, 'second');
    session = activateWorkspaceTab(session, 'third');
    const sourceId = session.focusedGroupId;
    const targetId = WorkspaceTabGroupIdSchema.parse('workspace-1:split');
    session = moveWorkspaceTab(session, 'third', {
      kind: 'split',
      groupId: sourceId,
      direction: 'right',
      groupIdHint: targetId,
    });
    expect(session.tabGroups.find((group) => group.id === sourceId)?.activeTabId).toBe('second');
    expect(session.tabGroups.find((group) => group.id === targetId)?.activationHistory).toEqual([
      'third',
    ]);
    session = removeWorkspaceTabFromSession(session, 'first')!;
    expect(session.activeTabId).toBe('third');
  });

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
      visible: false,
      width: 320,
      openTools: [],
      itemOrder: [],
      activeTool: null,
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

  test('pins previews explicitly and after completed preview layout changes', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-1');
    const groupId = WorkspaceTabGroupIdSchema.parse('workspace-1:root');
    const now = '2026-01-01T00:00:00.000Z';
    const preview = insertWorkspacePreviewTab(createWorkspaceSession(workspaceId), {
      id: 'file-1',
      kind: 'file',
      title: 'one.ts',
      status: 'ready',
      workspaceId,
      relativePath: 'one.ts',
      viewMode: 'preview',
      createdAt: now,
    });
    expect(pinWorkspaceTab(preview, 'file-1').tabGroups[0]?.previewTabId).toBeNull();

    const withTerminal = insertWorkspaceTab(
      preview,
      createTerminalTab({ id: 'terminal-1', paneId: 'pane-1', createdAt: now }),
    );
    const reordered = reorderWorkspaceGroupTabs(
      withTerminal,
      groupId,
      ['terminal-1', 'file-1'],
      'file-1',
    );
    expect(reordered.tabGroups[0]?.previewTabId).toBeNull();

    const split = moveWorkspaceTab(withTerminal, 'file-1', {
      kind: 'split',
      groupId,
      groupIdHint: WorkspaceTabGroupIdSchema.parse('group-2'),
      direction: 'right',
    });
    expect(split.tabGroups.every((group) => group.previewTabId === null)).toBeTrue();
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

  test('moves eligible Tabs into the Sidebar but keeps Chat in the main layout', () => {
    const now = '2026-01-01T00:00:00.000Z';
    const session = normalizeWorkspaceSession(
      sessionInputWithTabs(
        [
          { id: 'chat-1', kind: 'chat', title: 'Chat', status: 'placeholder', createdAt: now },
          {
            id: 'browser-1',
            kind: 'browser',
            title: 'Browser',
            status: 'placeholder',
            createdAt: now,
          },
        ],
        'chat-1',
        360,
      ),
    );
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

  test('moves subagent details into the Sidebar', () => {
    const now = '2026-01-01T00:00:00.000Z';
    const session = normalizeWorkspaceSession(
      sessionInputWithTabs(
        [
          {
            id: 'subagent-1',
            kind: 'subagent',
            title: 'Child task',
            status: 'ready',
            workspaceId: WORKSPACE_ID,
            parentThreadId: ThreadIdSchema.parse('parent-thread'),
            agentId: 'agent-1',
            createdAt: now,
          },
        ],
        'subagent-1',
      ),
    );

    const moved = moveWorkspaceTab(session, 'subagent-1', { kind: 'sidebar' });

    expect(moved.sidebar.tabIds).toEqual(['subagent-1']);
    expect(moved.sidebar.activeTabId).toBe('subagent-1');
    expect(moved.tabGroups[0]?.tabIds).toEqual([]);
  });

  test('rejects future resource kinds from the Sidebar', () => {
    const now = '2026-01-01T00:00:00.000Z';
    const session = normalizeWorkspaceSession(
      sessionInputWithTabs(
        [
          {
            id: 'future-1',
            kind: 'future-resource',
            title: 'Future',
            status: 'placeholder',
            createdAt: now,
          },
        ],
        'future-1',
      ),
    );
    expect(moveWorkspaceTab(session, 'future-1', { kind: 'sidebar' })).toBe(session);
  });

  test('bounds nested splits to two levels and four Groups', () => {
    const now = '2026-01-01T00:00:00.000Z';
    let session = normalizeWorkspaceSession(
      sessionInputWithTabs(
        ['a', 'b', 'c', 'd', 'e'].map((id) => ({
          id,
          kind: 'future-resource',
          title: id,
          status: 'placeholder' as const,
          createdAt: now,
        })),
        'a',
      ),
    );
    const root = session.focusedGroupId;
    session = moveWorkspaceTab(session, 'b', {
      kind: 'split',
      groupId: root,
      groupIdHint: WorkspaceTabGroupIdSchema.parse('group-b'),
      direction: 'right',
    });
    session = moveWorkspaceTab(session, 'c', {
      kind: 'split',
      groupId: root,
      groupIdHint: WorkspaceTabGroupIdSchema.parse('group-c'),
      direction: 'down',
    });
    session = moveWorkspaceTab(session, 'd', {
      kind: 'split',
      groupId: WorkspaceTabGroupIdSchema.parse('group-b'),
      groupIdHint: WorkspaceTabGroupIdSchema.parse('group-d'),
      direction: 'down',
    });
    expect(session.tabGroups).toHaveLength(4);
    expect(workspaceLayoutDepth(session.mainLayout)).toBe(2);
    expect(
      moveWorkspaceTab(session, 'e', {
        kind: 'split',
        groupId: root,
        groupIdHint: WorkspaceTabGroupIdSchema.parse('group-e'),
        direction: 'left',
      }),
    ).toBe(session);
  });

  test('collapses an empty source Group after moving its last Tab', () => {
    const now = '2026-01-01T00:00:00.000Z';
    let session = normalizeWorkspaceSession(
      sessionInputWithTabs(
        ['a', 'b'].map((id) => ({
          id,
          kind: 'future-resource',
          title: id,
          status: 'placeholder' as const,
          createdAt: now,
        })),
        'a',
      ),
    );
    const root = session.focusedGroupId;
    const second = WorkspaceTabGroupIdSchema.parse('group-b');
    session = moveWorkspaceTab(session, 'b', {
      kind: 'split',
      groupId: root,
      groupIdHint: second,
      direction: 'right',
    });
    session = moveWorkspaceTab(session, 'b', { kind: 'group', groupId: root });
    expect(session.tabGroups).toHaveLength(1);
    expect(session.mainLayout).toEqual({ kind: 'leaf', groupId: root });
    expect(session.tabGroups[0]?.tabIds).toEqual(['a', 'b']);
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

test('device tabs use ordinary sidebar ordering, main-area moves, and close semantics', () => {
  const threadId = ThreadIdSchema.parse('thread-device');
  let session = createWorkspaceSession(WORKSPACE_ID);
  const groupId = session.focusedGroupId;
  session = insertWorkspaceTab(session, {
    id: 'device',
    kind: 'simulator',
    status: 'ready',
    title: 'Devices',
    workspaceId: WORKSPACE_ID,
    threadId,
    createdAt: new Date().toISOString(),
  });
  session = insertWorkspaceTab(session, {
    id: 'other',
    kind: 'file',
    status: 'placeholder',
    title: 'Other',
    createdAt: new Date().toISOString(),
  });
  session = moveWorkspaceTab(session, 'device', { kind: 'sidebar' });
  session = moveWorkspaceTab(session, 'other', { kind: 'sidebar' });
  session = reorderWorkspaceSidebarTabs(session, ['other', 'device']);
  expect(session.sidebar.tabIds).toEqual(['other', 'device']);
  session = moveWorkspaceTab(session, 'device', { kind: 'group', groupId });
  expect(session.tabGroups.find((group) => group.id === groupId)?.tabIds).toContain('device');
  expect(session.tabs.find((tab) => tab.id === 'device')).toMatchObject({ threadId });
  session = moveWorkspaceTab(session, 'device', { kind: 'sidebar', index: 0 });
  expect(normalizeWorkspaceSession(session).sidebar.tabIds).toEqual(['device', 'other']);
  session = removeWorkspaceTabFromSession(session, 'device')!;
  expect(session.sidebar.tabIds).toEqual(['other']);
  expect(session.tabs.some((tab) => tab.id === 'device')).toBe(false);
});

describe('on-demand Sidebar tools', () => {
  test('migrates fixed tools away while preserving preferences and content', () => {
    const original = createWorkspaceSession(WORKSPACE_ID);
    const { openTools, ...legacy } = original.sidebar;
    const migrated = normalizeWorkspaceSession({
      ...original,
      sidebar: { ...legacy, visible: true, activeTool: 'source-control' },
    });
    expect(migrated.sidebar.openTools).toEqual([]);
    expect(migrated.sidebar.activeTool).toBeNull();
    expect(migrated.sidebar.visible).toBeFalse();
    expect(migrated.sidebar.sourceControl).toEqual(original.sidebar.sourceControl);
    const moved = moveWorkspaceTab(
      insertWorkspaceTab(original, createTerminalTab({ id: 'a', paneId: 'p' })),
      'a',
      { kind: 'sidebar' },
    );
    const restored = normalizeWorkspaceSession({
      ...moved,
      sidebar: { ...legacy, visible: true, activeTool: 'file-explorer', tabIds: ['a'] },
    });
    expect(restored.sidebar.activeTabId).toBe('a');
    expect(restored.sidebar.visible).toBeTrue();
  });
  test('deduplicates, reveals, restores and closes singleton tools', () => {
    let session = openWorkspaceSidebarTool(createWorkspaceSession(WORKSPACE_ID), 'file-explorer');
    session = openWorkspaceSidebarTool(session, 'source-control');
    session = openWorkspaceSidebarTool(
      { ...session, sidebar: { ...session.sidebar, visible: false } },
      'file-explorer',
    );
    expect(session.sidebar.openTools).toEqual(['file-explorer', 'source-control']);
    expect(session.sidebar.visible).toBeTrue();
    expect(normalizeWorkspaceSession(JSON.parse(JSON.stringify(session))).sidebar).toEqual(
      session.sidebar,
    );
    session = closeWorkspaceSidebarTool(session, 'file-explorer');
    expect(session.sidebar.activeTool).toBe('source-control');
    session = closeWorkspaceSidebarTool(session, 'source-control');
    expect(session.sidebar.visible).toBeFalse();
    expect(session.sidebar.activeTool).toBeNull();
  });
  test('closing active tools selects content to the right and preserves inactive selection', () => {
    let session = openWorkspaceSidebarTool(createWorkspaceSession(WORKSPACE_ID), 'file-explorer');
    session = openWorkspaceSidebarTool(session, 'source-control');
    session = moveWorkspaceTab(
      insertWorkspaceTab(session, createTerminalTab({ id: 'a', paneId: 'p' })),
      'a',
      { kind: 'sidebar' },
    );
    session = closeWorkspaceSidebarTool(session, 'file-explorer');
    expect(session.sidebar.activeTabId).toBe('a');
    session = openWorkspaceSidebarTool(session, 'source-control');
    session = closeWorkspaceSidebarTool(session, 'source-control');
    expect(session.sidebar.activeTabId).toBe('a');
    expect(session.sidebar.visible).toBeTrue();
    session = removeWorkspaceTabFromSession(session, 'a')!;
    expect(session.sidebar.visible).toBeFalse();
  });
});

test('mixed Sidebar order survives restore and selects visual neighbors on close', () => {
  let session = openWorkspaceSidebarTool(createWorkspaceSession(WORKSPACE_ID), 'file-explorer');
  session = openWorkspaceSidebarTool(session, 'source-control');
  session = moveWorkspaceTab(
    insertWorkspaceTab(session, createTerminalTab({ id: 'a', paneId: 'p' })),
    'a',
    { kind: 'sidebar' },
  );
  session = reorderWorkspaceSidebarTabs(session, ['source-control', 'a', 'file-explorer']);
  expect(session.sidebar.itemOrder).toEqual(['source-control', 'a', 'file-explorer']);
  expect(session.sidebar.activeTabId).toBe('a');
  expect(session.sidebar.openTools).toEqual(['source-control', 'file-explorer']);
  session = normalizeWorkspaceSession(JSON.parse(JSON.stringify(session)));
  expect(session.sidebar.itemOrder).toEqual(['source-control', 'a', 'file-explorer']);
  expect(reorderWorkspaceSidebarTabs(session, ['a', 'a', 'file-explorer'])).toBe(session);
  session = removeWorkspaceTabFromSession(session, 'a')!;
  expect(session.sidebar.activeTabId).toBeNull();
  expect(session.sidebar.activeTool).toBe('file-explorer');
  expect(session.sidebar.itemOrder).toEqual(['source-control', 'file-explorer']);
  session = closeWorkspaceSidebarTool(session, 'file-explorer');
  expect(session.sidebar.activeTool).toBe('source-control');
  session = openWorkspaceSidebarTool(session, 'file-explorer');
  expect(session.sidebar.itemOrder).toEqual(['source-control', 'file-explorer']);
});
