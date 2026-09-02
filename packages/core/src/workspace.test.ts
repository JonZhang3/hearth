import { describe, expect, test } from 'bun:test';
import { WorkspaceIdSchema } from '@hearth/contracts';
import { createWorkspaceSession, normalizeWorkspaceSession } from './workspace';

describe('workspace session rules', () => {
  test('creates an empty recoverable shell snapshot', () => {
    const session = createWorkspaceSession(WorkspaceIdSchema.parse('workspace-1'));
    expect(session.tabs).toEqual([]);
    expect(session.sidebar).toEqual({
      visible: true,
      width: 320,
      activeTool: 'file-explorer',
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
    expect(session.schemaVersion).toBe(2);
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
});
