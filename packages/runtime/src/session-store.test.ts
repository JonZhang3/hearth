import { type ApplicationSession, type WorkspaceSession } from '@hearth/contracts';
import { describe, expect, test } from 'bun:test';
import { WorkspaceIdSchema, ProjectIdSchema } from '@hearth/contracts';
import { createApplicationSession, createWorkspaceSession } from '@hearth/core';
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
