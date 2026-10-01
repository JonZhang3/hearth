import { expect, test } from 'bun:test';
import {
  ChatThreadSchema,
  ProviderSessionSchema,
  RuntimeInstanceIdSchema,
  type ChatThread,
  type WorkspaceSession,
} from '@hearth/contracts';
import { createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';
import { ChatManager } from './chat-manager';
import { RuntimeEventBus } from './event-bus';

/** Supplies independent native and local archive boundaries for failure and retry tests. */
function fixture(native = true) {
  const now = new Date(0).toISOString();
  let thread = ChatThreadSchema.parse({
    id: 'archive-thread',
    workspaceId: 'archive-workspace',
    title: 'Conversation',
    providerInstanceId: 'codex',
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 1,
    configurationLocked: true,
    status: 'idle',
    activeTurnId: null,
    draft: '',
    createdAt: now,
    updatedAt: now,
  });
  let session = ProviderSessionSchema.parse({
    threadId: thread.id,
    providerInstanceId: 'codex',
    provider: 'codex',
    cwd: '/workspace',
    runtimeMode: 'provider-default',
    status: 'ready',
    resumeCursor: { provider: 'codex', threadId: 'native-thread' },
    createdAt: now,
    updatedAt: now,
  });
  let workspace = createWorkspaceSession(thread.workspaceId);
  workspace = insertWorkspaceTab(
    workspace,
    {
      id: 'archive-tab',
      kind: 'chat',
      status: 'ready',
      title: thread.title,
      workspaceId: thread.workspaceId,
      threadId: thread.id,
      createdAt: now,
    },
    workspace.focusedGroupId,
  );
  workspace = insertWorkspaceTab(
    workspace,
    {
      id: 'subagent-tab',
      kind: 'subagent',
      status: 'ready',
      title: 'Child task',
      workspaceId: thread.workspaceId,
      parentThreadId: thread.id,
      agentId: 'agent-tool',
      createdAt: now,
    },
    workspace.focusedGroupId,
  );
  const calls: boolean[] = [];
  let removed = false;
  let stopped = false;
  let durableSequence = 0;
  let nativeFailure = false,
    commitFailure = false;
  const storage = {
    getChatThread: () => (removed ? undefined : thread),
    getChatThreadSequence: () => durableSequence,
    getChatSnapshot: () => ({
      snapshotSequence: durableSequence,
      thread,
      messages: [],
      activities: [],
    }),
    listChatThreads: () => [thread],
    getSession: () => session,
    listPendingChatActivities: () => [],
    getLatestChatUserMessageAt: () => undefined,
    getLatestChatAssistantResponseAt: () => now,
    saveSession: (value: typeof session) => {
      session = value;
    },
    saveChatThread: (value: ChatThread) => {
      durableSequence += 1;
      thread = value;
      return value;
    },
    removeChat: (_threadId: string, next: WorkspaceSession) => {
      if (commitFailure) throw new Error('commit failed');
      removed = true;
      workspace = next;
    },
    commitChatArchive: (value: ChatThread, next?: WorkspaceSession) => {
      if (commitFailure) throw new Error('commit failed');
      durableSequence += 1;
      thread = value;
      if (next) workspace = next;
    },
  };
  const snapshots = {
    getWorkspace: () => workspace,
    adoptPersistedWorkspace: (value: WorkspaceSession) => {
      workspace = value;
    },
  };
  const adapter = {
    stopSession: async () => {
      stopped = true;
    },
    ...(native
      ? {
          setSessionArchived: async (_session: unknown, archived: boolean) => {
            calls.push(archived);
            if (nativeFailure) throw new Error('native failed');
          },
        }
      : {}),
  };
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('archive-runtime'));
  const manager = new ChatManager(
    storage as never,
    { get: () => adapter, listSettings: () => [] } as never,
    events,
  );
  return {
    manager,
    events,
    snapshots,
    calls,
    get removed() {
      return removed;
    },
    get stopped() {
      return stopped;
    },
    get thread() {
      return thread;
    },
    set thread(value) {
      thread = value;
    },
    get workspace() {
      return workspace;
    },
    failNative: () => {
      nativeFailure = true;
    },
    failCommit: (value: boolean) => {
      commitFailure = value;
    },
    close: () => {
      manager.close();
      events.close();
    },
  };
}

test('archives native and local state, closes the view, and restores without reopening', async () => {
  const f = fixture();
  try {
    await f.manager.manage({ action: 'archive', threadId: f.thread.id }, f.snapshots as never);
    expect(f.calls).toEqual([true]);
    expect(f.thread.archivedAt).toBeTruthy();
    expect(f.workspace.tabs).toHaveLength(0);
    expect(f.manager.listAgentSummaries([f.workspace])).toEqual([]);
    await expect(f.manager.send({ threadId: f.thread.id } as never)).rejects.toThrow('Restore');
    await f.manager.manage({ action: 'restore', threadId: f.thread.id }, f.snapshots as never);
    expect(f.calls).toEqual([true, false]);
    expect(f.thread.archivedAt).toBeNull();
    expect(f.workspace.tabs).toHaveLength(0);
  } finally {
    f.close();
  }
});

test('native failure preserves the local conversation and its open Tab', async () => {
  const f = fixture();
  f.failNative();
  try {
    await expect(
      f.manager.manage({ action: 'archive', threadId: f.thread.id }, f.snapshots as never),
    ).rejects.toThrow('native failed');
    expect(f.thread.archivedAt).toBeNull();
    expect(f.thread.archiveOperation).toBeNull();
    expect(f.workspace.tabs).toHaveLength(2);
  } finally {
    f.close();
  }
});

test('retries a failed local commit without repeating a successful native archive', async () => {
  const f = fixture();
  f.failCommit(true);
  try {
    await expect(
      f.manager.manage({ action: 'archive', threadId: f.thread.id }, f.snapshots as never),
    ).rejects.toThrow('commit failed');
    expect(f.thread.archiveOperation).toEqual({ archived: true, nativeDone: true });
    f.failCommit(false);
    await f.manager.manage({ action: 'archive', threadId: f.thread.id }, f.snapshots as never);
    expect(f.calls).toEqual([true]);
    expect(f.thread.archivedAt).toBeTruthy();
    expect(f.thread.archiveOperation).toBeNull();
  } finally {
    f.close();
  }
});

test('supports local-only archives and blocks active turns at the Runtime boundary', async () => {
  const f = fixture(false);
  try {
    f.thread = { ...f.thread, status: 'running' };
    await expect(
      f.manager.manage({ action: 'archive', threadId: f.thread.id }, f.snapshots as never),
    ).rejects.toThrow('Finish');
    expect(f.thread.archiveOperation).toBeNull();
    f.thread = { ...f.thread, status: 'idle' };
    await f.manager.manage({ action: 'archive', threadId: f.thread.id }, f.snapshots as never);
    expect(f.thread.archivedAt).toBeTruthy();
    expect(f.calls).toEqual([]);
  } finally {
    f.close();
  }
});

test('manual titles survive later Provider metadata updates', async () => {
  const f = fixture();
  try {
    await f.manager.manage(
      { action: 'rename', threadId: f.thread.id, title: 'Chosen title' },
      f.snapshots as never,
    );
    f.events.publish({
      type: 'thread.metadata.updated',
      eventId: 'native-title',
      threadId: f.thread.id,
      provider: 'codex',
      providerInstanceId: f.thread.providerInstanceId!,
      createdAt: new Date().toISOString(),
      payload: { title: 'Automatic title', modelId: 'new-model' },
    });
    expect(f.thread.title).toBe('Chosen title');
    expect(f.thread.modelId).toBe('new-model');
    expect(f.thread.manualTitle).toBeTrue();
  } finally {
    f.close();
  }
});

for (const status of ['idle', 'running', 'failed', 'recovery-failed'] as const) {
  test(`removes a ${status} chat locally without Provider calls or resurrection`, async () => {
    const f = fixture();
    f.thread = { ...f.thread, status, archiveOperation: { archived: true, nativeDone: false } };
    f.failNative();
    const removedEvents: string[] = [];
    f.events.on(({ event }) => {
      if (event.type === 'chat.removed') removedEvents.push(event.threadId);
    });
    try {
      const result = await f.manager.manage(
        { action: 'remove', threadId: f.thread.id },
        f.snapshots as never,
      );
      expect(f.removed).toBeTrue();
      expect(result.workspaceSession?.tabs).toHaveLength(0);
      expect(f.calls).toEqual([]);
      expect(f.stopped).toBeFalse();
      expect(removedEvents).toEqual([f.thread.id]);
      f.events.publish({
        type: 'thread.metadata.updated',
        eventId: 'late-title',
        threadId: f.thread.id,
        provider: 'codex',
        providerInstanceId: f.thread.providerInstanceId!,
        createdAt: new Date().toISOString(),
        payload: { title: 'Late title' },
      });
      expect(f.thread.title).toBe('Conversation');
    } finally {
      f.close();
    }
  });
}

test('a failed local removal preserves the conversation and tabs', async () => {
  const f = fixture();
  f.failCommit(true);
  try {
    await expect(
      f.manager.manage({ action: 'remove', threadId: f.thread.id }, f.snapshots as never),
    ).rejects.toThrow('commit failed');
    expect(f.removed).toBeFalse();
    expect(f.workspace.tabs).toHaveLength(2);
    expect(f.calls).toEqual([]);
  } finally {
    f.close();
  }
});
