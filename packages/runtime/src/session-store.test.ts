import { describe, expect, test } from 'bun:test';
import {
  WorkspaceIdSchema,
  ProjectIdSchema,
  ThreadIdSchema,
  type ApplicationSession,
  type WorkspaceSession,
} from '@hearth/contracts';
import {
  createApplicationSession,
  createWorkspaceSession,
  insertWorkspacePreviewTab,
} from '@hearth/core';
import { SessionSnapshotStore } from './session-store';

describe('session snapshot store', () => {
  test('removal durably clears selected navigation but preserves unrelated selection', () => {
    const workspaceId = WorkspaceIdSchema.parse('removed');
    const projectId = ProjectIdSchema.parse('removed-project');
    let persisted: ApplicationSession = {
      ...createApplicationSession(),
      currentProjectId: projectId,
      currentWorkspaceId: workspaceId,
    };
    const store = new SessionSnapshotStore({
      getApplicationSession: () => persisted,
      saveApplicationSession: (session: ApplicationSession) => {
        persisted = session;
      },
      saveWorkspaceSessions: () => undefined,
    } as never);
    try {
      store.forgetWorkspaces([WorkspaceIdSchema.parse('unrelated')]);
      expect(store.getApplication().currentWorkspaceId).toBe(workspaceId);
      store.forgetWorkspaces([workspaceId], projectId);
      expect(persisted).toMatchObject({
        currentProjectId: null,
        currentWorkspaceId: null,
        currentView: 'standalone-chat',
      });
      store.updateApplication({ ...persisted, currentProjectId: projectId });
      store.forgetWorkspaces([], projectId);
      expect(persisted.currentProjectId).toBeNull();
    } finally {
      store.close();
    }
  });
  test('Chat references seed once and follow unsaved updates, adoption and Workspace removal', () => {
    const firstId = WorkspaceIdSchema.parse('first');
    const secondId = WorkspaceIdSchema.parse('second');
    const sharedThread = ThreadIdSchema.parse('shared-thread');
    const otherThread = ThreadIdSchema.parse('other-thread');
    const withChat = (workspaceId: typeof firstId, threadId: typeof sharedThread) =>
      insertWorkspacePreviewTab(createWorkspaceSession(workspaceId), {
        id: `chat-${workspaceId}`,
        kind: 'chat',
        status: 'ready',
        title: 'Chat',
        workspaceId,
        threadId,
        createdAt: new Date(0).toISOString(),
      });
    const persisted = [withChat(firstId, sharedThread), withChat(secondId, sharedThread)];
    let reads = 0;
    const store = new SessionSnapshotStore({
      listWorkspaceSessions: () => {
        reads++;
        return persisted;
      },
      getWorkspaceSession: (id: typeof firstId) =>
        persisted.find((item) => item.workspaceId === id),
      saveWorkspaceSessions: () => undefined,
      getApplicationSession: () => undefined,
    } as never);
    try {
      // Seed from the latest memory snapshot even while the durable snapshot still has its tab.
      store.updateWorkspace(createWorkspaceSession(firstId));
      expect([...store.listOpenChatThreadIds()]).toEqual([sharedThread]);
      store.adoptPersistedWorkspace(withChat(firstId, otherThread));
      expect(store.listOpenChatThreadIds()).toEqual(new Set([sharedThread, otherThread]));
      store.forgetWorkspaces([secondId]);
      expect([...store.listOpenChatThreadIds()]).toEqual([otherThread]);
      store.updateWorkspace(createWorkspaceSession(firstId));
      expect(store.listOpenChatThreadIds().size).toBe(0);
      expect(reads).toBe(1);
    } finally {
      store.close();
    }
  });

  test('Chat references retain another Workspace owner and callers cannot mutate the index', () => {
    const firstId = WorkspaceIdSchema.parse('first');
    const secondId = WorkspaceIdSchema.parse('second');
    const threadId = ThreadIdSchema.parse('shared-thread');
    const store = new SessionSnapshotStore({
      listWorkspaceSessions: () => [],
      getWorkspaceSession: () => undefined,
      saveWorkspaceSessions: () => undefined,
      getApplicationSession: () => undefined,
    } as never);
    try {
      expect(store.listOpenChatThreadIds().size).toBe(0);
      for (const workspaceId of [firstId, secondId]) {
        store.updateWorkspace(
          insertWorkspacePreviewTab(createWorkspaceSession(workspaceId), {
            id: `chat-${workspaceId}`,
            kind: 'chat',
            status: 'ready',
            title: 'Chat',
            workspaceId,
            threadId,
            createdAt: new Date(0).toISOString(),
          }),
        );
      }
      store.listOpenChatThreadIds().clear();
      store.forgetWorkspaces([firstId]);
      expect([...store.listOpenChatThreadIds()]).toEqual([threadId]);
      store.forgetWorkspaces([secondId]);
      expect(store.listOpenChatThreadIds().size).toBe(0);
    } finally {
      store.close();
    }
  });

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

  test('does not rewrite an already-normalized persisted Workspace snapshot', () => {
    const persisted = createWorkspaceSession(WorkspaceIdSchema.parse('workspace-1'));
    const writes: WorkspaceSession[][] = [];
    const store = new SessionSnapshotStore({
      getWorkspaceSession: () => persisted,
      saveWorkspaceSessions: (sessions: WorkspaceSession[]) => writes.push(sessions),
      getApplicationSession: () => undefined,
      saveApplicationSession: () => undefined,
    } as never);
    store.getWorkspace(persisted.workspaceId);
    store.flush();
    expect(writes).toHaveLength(0);
  });

  test('lists dirty file and writable diff drafts without returning their content', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-drafts');
    const emptySession = createWorkspaceSession(workspaceId);
    const session: WorkspaceSession = {
      ...emptySession,
      tabs: [
        {
          id: 'file-1',
          kind: 'file',
          title: 'notes.txt',
          status: 'ready',
          workspaceId,
          relativePath: 'notes.txt',
          viewMode: 'source',
          dirtyDraftContent: 'file draft',
          diskBaseline: { kind: 'existing', mtime: 1, size: 4, etag: '1-4' },
          createdAt: new Date(0).toISOString(),
        },
        {
          id: 'diff-1',
          kind: 'git-diff',
          title: 'code.ts',
          status: 'ready',
          workspaceId,
          source: { kind: 'status', area: 'unstaged', path: 'code.ts' },
          dirtyDraftContent: 'diff draft',
          diskBaseline: { kind: 'missing' },
          createdAt: new Date(0).toISOString(),
        },
      ],
      activeTabId: 'file-1',
      tabGroups: [
        { ...emptySession.tabGroups[0]!, tabIds: ['file-1', 'diff-1'], activeTabId: 'file-1' },
      ],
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
      {
        workspaceId,
        tabId: 'file-1',
        owner: 'file',
        relativePath: 'notes.txt',
        diskBaseline: { kind: 'existing', mtime: 1, size: 4, etag: '1-4' },
      },
      {
        workspaceId,
        tabId: 'diff-1',
        owner: 'file',
        relativePath: 'code.ts',
        diskBaseline: { kind: 'missing' },
      },
    ]);
  });

  test('rejects rebinding an existing Chat tab to another Thread', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-chat');
    const emptySession = createWorkspaceSession(workspaceId);
    const initial: WorkspaceSession = {
      ...emptySession,
      tabs: [
        {
          id: 'chat-1',
          kind: 'chat',
          title: 'Chat',
          status: 'ready',
          workspaceId,
          threadId: 'thread-1' as never,
          createdAt: new Date(0).toISOString(),
        },
      ],
      activeTabId: 'chat-1',
      tabGroups: [{ ...emptySession.tabGroups[0]!, tabIds: ['chat-1'], activeTabId: 'chat-1' }],
    };
    const store = new SessionSnapshotStore({
      getWorkspaceSession: () => initial,
      saveWorkspaceSessions: () => undefined,
      getApplicationSession: () => undefined,
      saveApplicationSession: () => undefined,
    } as never);

    expect(() =>
      store.updateWorkspace({
        ...initial,
        tabs: [{ ...initial.tabs[0]!, threadId: 'thread-2' } as never],
        updatedAt: new Date(1).toISOString(),
      }),
    ).toThrow('cannot be rebound');
  });
});

test('remote renames update hidden session selectors and removals restore automatic history', () => {
  const first = createWorkspaceSession(WorkspaceIdSchema.parse('remote-first'));
  const hidden = createWorkspaceSession(WorkspaceIdSchema.parse('remote-hidden'));
  for (const session of [first, hidden]) {
    session.sidebar.sourceControl.targetBranch = 'team/main';
    session.sidebar.sourceControl.historyRefFilter = {
      mode: 'custom',
      refs: ['refs/remotes/team/main'],
    };
  }
  const store = new SessionSnapshotStore({
    getWorkspaceSession: (id: string) =>
      [first, hidden].find((session) => session.workspaceId === id),
    saveWorkspaceSessions: () => undefined,
  } as never);
  try {
    store.remapGitRemote(
      [first.workspaceId, hidden.workspaceId],
      [
        { from: 'team/main', to: 'backup/main' },
        { from: 'refs/remotes/team/main', to: 'refs/remotes/backup/main' },
      ],
    );
    expect(store.getWorkspace(hidden.workspaceId).sidebar.sourceControl.targetBranch).toBe(
      'backup/main',
    );
    expect(store.getWorkspace(hidden.workspaceId).sidebar.sourceControl.historyRefFilter).toEqual({
      mode: 'custom',
      refs: ['refs/remotes/backup/main'],
    });
    store.remapGitRemote(
      [first.workspaceId, hidden.workspaceId],
      [
        { from: 'backup/main', to: null },
        { from: 'refs/remotes/backup/main', to: null },
      ],
    );
    expect(store.getWorkspace(hidden.workspaceId).sidebar.sourceControl.targetBranch).toBeNull();
    expect(store.getWorkspace(hidden.workspaceId).sidebar.sourceControl.historyRefFilter).toEqual({
      mode: 'auto',
    });
  } finally {
    store.close();
  }
});
