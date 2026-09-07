import { describe, expect, test } from 'bun:test';
import { WorkspaceIdSchema, type ApplicationSession, type WorkspaceSession } from '@hearth/contracts';
import { createWorkspaceSession } from '@hearth/core';
import { SessionSnapshotStore } from './session-store';

describe('session snapshot store', () => {
  test('updates memory immediately and persists only when flushed', () => {
    const saved: WorkspaceSession[][] = [];
    const applications: ApplicationSession[] = [];
    const storage = {
      getWorkspaceSession: () => undefined,
      saveWorkspaceSessions: (sessions: WorkspaceSession[]) => saved.push(sessions),
      getApplicationSession: () => undefined,
      saveApplicationSession: (session: ApplicationSession) => applications.push(session),
    };
    const store = new SessionSnapshotStore(storage as never);
    const workspaceId = WorkspaceIdSchema.parse('workspace-1');
    const initial = store.getWorkspace(workspaceId);
    const updated = store.updateWorkspace({
      ...initial,
      sidebar: { ...initial.sidebar, width: 400 },
      updatedAt: new Date().toISOString(),
    });
    expect(store.getWorkspace(workspaceId).sidebar.width).toBe(400);
    expect(saved).toHaveLength(0);
    store.updateApplication({
      ...store.getApplication(),
      currentView: 'standalone-chat',
      updatedAt: new Date().toISOString(),
    });
    store.flush();
    expect(saved[0]?.[0]).toEqual(updated);
    expect(applications[0]?.currentView).toBe('standalone-chat');
    store.close();
  });

  test('persists early v1 Terminal placeholders once without rewriting current v2 snapshots', () => {
    const now = '2026-01-01T00:00:00.000Z';
    const saved: WorkspaceSession[][] = [];
    const legacy = {
      schemaVersion: 1 as const,
      workspaceId: WorkspaceIdSchema.parse('workspace-1'),
      tabs: [{ id: 'terminal-1', kind: 'terminal', title: 'Terminal', status: 'placeholder' as const, createdAt: now }],
      activeTabId: 'terminal-1',
      sidebar: { visible: true, width: 320, activeTool: 'file-explorer' as const },
      updatedAt: now,
    };
    const storage = {
      getWorkspaceSession: () => legacy,
      saveWorkspaceSessions: (sessions: WorkspaceSession[]) => saved.push(sessions),
      getApplicationSession: () => undefined,
      saveApplicationSession: () => undefined,
    };
    const store = new SessionSnapshotStore(storage as never);
    expect(store.getWorkspace(legacy.workspaceId).tabs[0]).toMatchObject({
      kind: 'terminal',
      activePaneId: 'terminal-1:pane',
    });
    store.flush();
    expect(saved).toHaveLength(1);

    const current = saved[0]![0]!;
    const currentWrites: WorkspaceSession[][] = [];
    const currentStore = new SessionSnapshotStore({
      ...storage,
      getWorkspaceSession: () => current,
      saveWorkspaceSessions: (sessions: WorkspaceSession[]) => currentWrites.push(sessions),
    } as never);
    currentStore.getWorkspace(current.workspaceId);
    currentStore.flush();
    expect(currentWrites).toHaveLength(0);
  });

  test('lists dirty file and writable diff drafts without returning their content', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-drafts');
    const emptySession = createWorkspaceSession(workspaceId);
    const session: WorkspaceSession = {
      ...emptySession,
      tabs: [
        {
          id: 'file-1', kind: 'file', title: 'notes.txt', status: 'ready', workspaceId,
          relativePath: 'notes.txt', viewMode: 'source', dirtyDraftContent: 'file draft',
          diskBaseline: { kind: 'existing', mtime: 1, size: 4, etag: '1-4' }, createdAt: new Date(0).toISOString(),
        },
        {
          id: 'diff-1', kind: 'git-diff', title: 'code.ts', status: 'ready', workspaceId,
          source: { kind: 'status', area: 'unstaged', path: 'code.ts' }, dirtyDraftContent: 'diff draft',
          diskBaseline: { kind: 'missing' }, createdAt: new Date(0).toISOString(),
        },
      ],
      activeTabId: 'file-1',
      tabGroups: [{ ...emptySession.tabGroups[0]!, tabIds: ['file-1', 'diff-1'], activeTabId: 'file-1' }],
      updatedAt: new Date(0).toISOString(),
    };
    const store = new SessionSnapshotStore({
      listWorkspaceSessions: () => [session],
      getWorkspaceSession: () => session,
      saveWorkspaceSessions: () => undefined,
      getApplicationSession: () => undefined,
      saveApplicationSession: () => undefined,
    } as never);

    expect(store.listDirtyDrafts()).toEqual([
      { workspaceId, tabId: 'file-1', owner: 'file', relativePath: 'notes.txt', diskBaseline: { kind: 'existing', mtime: 1, size: 4, etag: '1-4' } },
      { workspaceId, tabId: 'diff-1', owner: 'git-diff', relativePath: 'code.ts', diskBaseline: { kind: 'missing' } },
    ]);
  });

  test('rejects rebinding an existing Chat tab to another Thread', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-chat');
    const emptySession = createWorkspaceSession(workspaceId);
    const initial: WorkspaceSession = {
      ...emptySession,
      tabs: [{
        id: 'chat-1', kind: 'chat', title: 'Chat', status: 'ready', workspaceId,
        threadId: 'thread-1' as never, createdAt: new Date(0).toISOString(),
      }],
      activeTabId: 'chat-1',
      tabGroups: [{ ...emptySession.tabGroups[0]!, tabIds: ['chat-1'], activeTabId: 'chat-1' }],
    };
    const store = new SessionSnapshotStore({
      getWorkspaceSession: () => initial,
      saveWorkspaceSessions: () => undefined,
      getApplicationSession: () => undefined,
      saveApplicationSession: () => undefined,
    } as never);

    expect(() => store.updateWorkspace({
      ...initial,
      tabs: [{ ...initial.tabs[0]!, threadId: 'thread-2' } as never],
      updatedAt: new Date(1).toISOString(),
    })).toThrow('cannot be rebound');
  });
});
