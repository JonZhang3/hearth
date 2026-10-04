import { describe, expect, test } from 'bun:test';
import { createWorkspaceSession, createTerminalTab } from '@hearth/core';
import { TerminalManager } from './terminal-manager';
import type { SessionSnapshotStore } from './session-store';

describe('Terminal bulk management', () => {
  function fixture() {
    const workspaces = new Map(
      ['a', 'b'].map((id) => {
        const session = createWorkspaceSession(id as never);
        const tab = createTerminalTab({
          id: `tab-${id}` as never,
          paneId: `pane-${id}` as never,
          title: id,
        });
        session.tabs = [tab];
        session.tabGroups[0]!.tabIds = [tab.id];
        session.tabGroups[0]!.activeTabId = tab.id;
        return [id, session];
      }),
    );
    const sessions = new Map(
      ['a', 'b'].map((id) => [
        id,
        {
          session: {
            id,
            workspaceId: id,
            tabId: `tab-${id}`,
            state: 'running',
          },
          closePromise: Promise.reject(new Error('old failure')).catch(() => undefined),
        },
      ]),
    );
    const manager = Object.assign(Object.create(TerminalManager.prototype), {
      sessions,
      creates: new Map(),
      sessionsByPane: new Map(),
      retiredTabs: new Set(),
      shuttingDown: false,
      termination: undefined,
    }) as TerminalManager;
    manager.closeTab = async ({ workspaceId }) => {
      if (workspaceId === 'b') throw new Error('failed to close');
      sessions.delete(workspaceId);
      return { status: 'closed', sessionIds: [workspaceId], forced: false } as never;
    };
    let flushed = 0;
    const store = {
      listWorkspaces: () => [...workspaces.values()],
      getWorkspace: (id: string) => workspaces.get(id)!,
      updateWorkspace: (value: ReturnType<typeof createWorkspaceSession>) =>
        workspaces.set(value.workspaceId, value),
      flush: () => {
        flushed++;
      },
    } as unknown as SessionSnapshotStore;
    return { manager, sessions, workspaces, store, flushed: () => flushed };
  }
  test('coalesces requests, blocks admission and retains failed surfaces for retry', async () => {
    const { manager, sessions, workspaces, store, flushed } = fixture();
    const oldA = workspaces.get('a')!;
    const operation = manager.terminateAll(store);
    expect(manager.terminateAll(store)).toBe(operation);
    await expect(
      manager.create({ workspaceId: 'new', tabId: 'new', paneId: 'new' } as never),
    ).rejects.toThrow('management');
    const result = await operation;
    expect(result.sessions).toEqual([
      { sessionId: 'a', state: 'exited' },
      { sessionId: 'b', state: 'closing' },
    ]);
    expect(result.remainingTabs).toBe(1);
    expect(workspaces.get('a')!.tabs).toHaveLength(0);
    expect(workspaces.get('b')!.tabs).toHaveLength(1);
    expect(sessions.get('b')!.closePromise).toBeUndefined();
    expect(manager.reconcileWorkspace(oldA).tabs).toHaveLength(0);
    expect(flushed()).toBe(1);
    manager.closeTab = async ({ workspaceId }) => {
      sessions.delete(workspaceId);
      return { status: 'closed', sessionIds: [workspaceId], forced: false } as never;
    };
    expect((await manager.terminateAll(store)).remainingTabs).toBe(0);
    Object.assign(manager, {
      createSession: async () => ({ session: { id: 'new' }, disposition: 'created' }),
    });
    expect(
      (await manager.create({ workspaceId: 'new', tabId: 'new', paneId: 'new' } as never)).session
        .id,
    ).toBe('new' as never);
  });
  test('empty inventory succeeds without disabling the manager', async () => {
    const { manager, sessions, workspaces, store } = fixture();
    sessions.clear();
    workspaces.clear();
    expect(await manager.terminateAll(store)).toEqual({
      sessions: [],
      closedTabs: [],
      remainingTabs: 0,
    });
  });
});
