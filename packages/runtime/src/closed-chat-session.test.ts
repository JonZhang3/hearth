import { describe, expect, test } from 'bun:test';
import { spawn, type ChildProcess } from 'node:child_process';
import { once } from 'node:events';
import {
  ChatThreadSchema,
  ProviderSessionSchema,
  RuntimeInstanceIdSchema,
  WorkspaceIdSchema,
  type ChatThread,
  type ProviderSession,
} from '@hearth/contracts';
import { createWorkspaceSession, insertWorkspacePreviewTab } from '@hearth/core';
import { ChatManager } from './chat-manager';
import { RuntimeEventBus } from './event-bus';
import { SessionSnapshotStore } from './session-store';

async function fixture() {
  const now = Date.now();
  const createdAt = new Date(now).toISOString();
  let thread: ChatThread | undefined = ChatThreadSchema.parse({
    id: 'closed-chat',
    workspaceId: 'closed-workspace',
    title: 'Closed Chat',
    providerInstanceId: 'codex',
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 1,
    configurationLocked: true,
    status: 'idle',
    activeTurnId: null,
    draft: 'Keep this draft',
    createdAt,
    updatedAt: createdAt,
  });
  let session = ProviderSessionSchema.parse({
    threadId: thread.id,
    providerInstanceId: 'codex',
    provider: 'codex',
    status: 'ready',
    cwd: '/tmp',
    runtimeMode: 'provider-default',
    resumeCursor: { provider: 'codex', threadId: 'native-closed-chat' },
    createdAt,
    updatedAt: createdAt,
  });
  const originalThread = thread;
  let resident = true;
  let stopCalls = 0;
  let failStop = false;
  let pending = false;
  let child: ChatThread | undefined;
  let agentWaiting = false;
  let agentCommand = false;
  let onStop: (() => Promise<void>) | undefined;
  let onRecover: (() => Promise<void>) | undefined;
  let workspaceReads = 0;
  const adapter = {
    hasSession: () => resident,
    stopSession: async () => {
      stopCalls++;
      if (failStop) throw new Error('Injected stop failure');
      await onStop?.();
      resident = false;
    },
    recoverSession: async (input: { session: ProviderSession }) => {
      expect(input.session.resumeCursor).toEqual(session.resumeCursor);
      await onRecover?.();
      resident = true;
      return { ...input.session, status: 'ready' };
    },
  };
  const storage = {
    listProjects: () => [],
    listArchivedChatThreads: () => [],
    listRecoverableSessions: () => [],
    getSession: () => session,
    saveSession: (value: ProviderSession) => {
      session = value;
    },
    getChatThread: () => thread,
    listPendingChatActivities: () => (pending ? [{}] : []),
    listChatChildThreads: () => (child ? [child] : []),
    listChatProviderAgents: () => (agentWaiting ? [{ status: 'waiting' }] : []),
    nextChatAgentCommand: () => (agentCommand ? {} : undefined),
    listWorkspaceSessions: () => {
      workspaceReads++;
      return [];
    },
    getWorkspaceSession: () => undefined,
    saveWorkspaceSessions: () => undefined,
  };
  const snapshots = new SessionSnapshotStore(storage as never);
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('closed-chat-test'));
  const manager = new ChatManager(storage as never, { get: () => adapter } as never, events);
  await manager.start(snapshots);
  const ready = () =>
    manager.sessions.ensureReady({
      threadId: originalThread.id,
      providerInstanceId: session.providerInstanceId,
      cwd: '/tmp',
      runtimeMode: 'provider-default',
    });
  await ready();
  const workspaceId = WorkspaceIdSchema.parse('closed-workspace');
  const tab = {
    id: 'closed-tab',
    kind: 'chat' as const,
    status: 'ready' as const,
    workspaceId,
    threadId: originalThread.id,
    title: originalThread.title,
    createdAt,
  };
  const open = (id = workspaceId, tabId = tab.id) =>
    snapshots.updateWorkspace(
      insertWorkspacePreviewTab(createWorkspaceSession(id), { ...tab, id: tabId, workspaceId: id }),
    );
  const close = (id = workspaceId) => snapshots.updateWorkspace(createWorkspaceSession(id));
  open();
  return {
    now,
    manager,
    snapshots,
    ready,
    open,
    close,
    tab,
    get stopped() {
      return stopCalls;
    },
    get workspaceReads() {
      return workspaceReads;
    },
    get session() {
      return session;
    },
    recoveryFailed() {
      session = {
        ...session,
        status: 'recoveryFailed',
        updatedAt: new Date(now + 61_000).toISOString(),
      };
    },
    get thread() {
      return thread!;
    },
    get resident() {
      return resident;
    },
    busy(value: boolean) {
      thread = { ...originalThread, status: value ? 'running' : 'idle' };
    },
    pending(value: boolean) {
      pending = value;
    },
    child(value: boolean) {
      child = value
        ? { ...originalThread, id: 'child' as ChatThread['id'], status: 'running' }
        : undefined;
    },
    agent(value: boolean) {
      agentWaiting = value;
    },
    command(value: boolean) {
      agentCommand = value;
    },
    fail(value: boolean) {
      failStop = value;
    },
    stopWith(value: () => Promise<void>) {
      onStop = value;
    },
    recoverWith(value: () => Promise<void>) {
      onRecover = value;
    },
    activity() {
      thread = { ...originalThread, updatedAt: new Date(now + 30_000).toISOString() };
    },
    noCursor() {
      session = { ...session, resumeCursor: undefined };
    },
    remove() {
      thread = undefined;
    },
    async dispose() {
      await manager.close();
      snapshots.close();
      events.close();
    },
  };
}

describe('closed Chat session reclamation', () => {
  test('idle sweeps and Workspace updates reuse the Chat index without reading durable snapshots', async () => {
    const f = await fixture();
    try {
      expect(f.workspaceReads).toBe(0);
      await f.manager.cleanupIdleSessions(f.now);
      expect(f.workspaceReads).toBe(1);
      for (let i = 1; i <= 12; i++) {
        f.close();
        f.open();
        await f.manager.cleanupIdleSessions(f.now + i * 5_000);
      }
      expect(f.workspaceReads).toBe(1);
      f.close();
      await f.manager.cleanupIdleSessions(f.now + 65_000);
      expect(await f.manager.cleanupIdleSessions(f.now + 125_000)).toBe(1);
      expect(f.workspaceReads).toBe(1);
    } finally {
      await f.dispose();
    }
  });

  test('no resident sessions require no Workspace inventory reads', async () => {
    const f = await fixture();
    try {
      await f.manager.sessions.stop(f.thread.id);
      for (let i = 0; i < 12; i++) {
        f.close();
        f.open();
        expect(await f.manager.cleanupIdleSessions(f.now + i * 5_000)).toBe(0);
      }
      expect(f.workspaceReads).toBe(0);
    } finally {
      await f.dispose();
    }
  });

  test('waits sixty seconds, preserves the draft and resumes the same native session', async () => {
    const f = await fixture();
    try {
      expect(await f.manager.cleanupIdleSessions(f.now)).toBe(0);
      f.close();
      expect(await f.manager.cleanupIdleSessions(f.now)).toBe(0);
      expect(await f.manager.cleanupIdleSessions(f.now + 59_999)).toBe(0);
      expect(await f.manager.cleanupIdleSessions(f.now + 60_000)).toBe(1);
      expect(f.session.status).toBe('stopped');
      expect(f.thread.draft).toBe('Keep this draft');
      f.open();
      expect(f.resident).toBeFalse();
      await f.ready();
      expect(f.session.status).toBe('ready');
      expect(f.session.resumeCursor).toEqual({ provider: 'codex', threadId: 'native-closed-chat' });
    } finally {
      await f.dispose();
    }
  });

  test('a brief reopen between sweeps resets the grace period', async () => {
    const f = await fixture();
    try {
      f.close();
      await f.manager.cleanupIdleSessions(f.now);
      f.open();
      f.close();
      expect(await f.manager.cleanupIdleSessions(f.now + 60_000)).toBe(0);
      expect(await f.manager.cleanupIdleSessions(f.now + 120_000)).toBe(1);
    } finally {
      await f.dispose();
    }
  });

  test('another Workspace reference protects a session and preview replacement starts reclamation', async () => {
    const f = await fixture();
    try {
      const otherId = WorkspaceIdSchema.parse('other-workspace');
      f.open(otherId, 'other-tab');
      f.close();
      await f.manager.cleanupIdleSessions(f.now);
      expect(await f.manager.cleanupIdleSessions(f.now + 60_000)).toBe(0);
      const other = f.snapshots.getWorkspace(otherId);
      f.snapshots.updateWorkspace(
        insertWorkspacePreviewTab(other, {
          ...f.tab,
          id: 'replacement',
          workspaceId: otherId,
          threadId: 'another-chat' as ChatThread['id'],
        }),
      );
      await f.manager.cleanupIdleSessions(f.now + 60_000);
      expect(await f.manager.cleanupIdleSessions(f.now + 120_000)).toBe(1);
    } finally {
      await f.dispose();
    }
  });

  for (const guard of ['busy', 'pending', 'child', 'agent', 'command'] as const) {
    test(`${guard} work resets the grace period`, async () => {
      const f = await fixture();
      try {
        f.close();
        await f.manager.cleanupIdleSessions(f.now);
        f[guard](true);
        expect(await f.manager.cleanupIdleSessions(f.now + 60_000)).toBe(0);
        f[guard](false);
        expect(await f.manager.cleanupIdleSessions(f.now + 61_000)).toBe(0);
        expect(await f.manager.cleanupIdleSessions(f.now + 121_000)).toBe(1);
      } finally {
        f[guard](false);
        await f.dispose();
      }
    });
  }

  test('activity between sweeps restarts the countdown', async () => {
    const f = await fixture();
    try {
      f.close();
      await f.manager.cleanupIdleSessions(f.now);
      f.activity();
      expect(await f.manager.cleanupIdleSessions(f.now + 60_000)).toBe(0);
      expect(await f.manager.cleanupIdleSessions(f.now + 120_000)).toBe(1);
    } finally {
      await f.dispose();
    }
  });

  for (const field of ['providerOperations', 'compactions'] as const) {
    test(`${field} prevents reclamation until work settles`, async () => {
      const f = await fixture();
      const guards = (f.manager as unknown as Record<typeof field, Map<ChatThread['id'], unknown>>)[
        field
      ];
      try {
        f.close();
        await f.manager.cleanupIdleSessions(f.now);
        guards.set(f.thread.id, {});
        expect(await f.manager.cleanupIdleSessions(f.now + 60_000)).toBe(0);
        guards.clear();
        expect(await f.manager.cleanupIdleSessions(f.now + 65_000)).toBe(0);
        expect(await f.manager.cleanupIdleSessions(f.now + 125_000)).toBe(1);
      } finally {
        guards.clear();
        await f.dispose();
      }
    });
  }

  test('open tabs retain the existing five-minute idle policy', async () => {
    const f = await fixture();
    try {
      expect(await f.manager.cleanupIdleSessions(f.now + 5 * 60_000 - 1)).toBe(0);
      expect(await f.manager.cleanupIdleSessions(f.now + 5 * 60_000)).toBe(1);
    } finally {
      await f.dispose();
    }
  });

  test('rechecks reopened tabs and new work before stopping', async () => {
    const f = await fixture();
    try {
      f.close();
      await f.manager.cleanupIdleSessions(f.now);
      const cleanup = f.manager.cleanupIdleSessions(f.now + 60_000);
      f.open();
      expect(await cleanup).toBe(0);
      f.close();
      await f.manager.cleanupIdleSessions(f.now + 60_000);
      const raced = f.manager.cleanupIdleSessions(f.now + 120_000);
      f.busy(true);
      expect(await raced).toBe(0);
      expect(f.stopped).toBe(0);
    } finally {
      f.busy(false);
      await f.dispose();
    }
  });

  test('failed stops preserve recovery data and retry after a minute', async () => {
    const f = await fixture();
    try {
      f.close();
      await f.manager.cleanupIdleSessions(f.now);
      f.fail(true);
      expect(await f.manager.cleanupIdleSessions(f.now + 60_000)).toBe(0);
      expect(f.session.status).toBe('ready');
      expect(f.session.resumeCursor).toBeDefined();
      f.fail(false);
      expect(await f.manager.cleanupIdleSessions(f.now + 65_000)).toBe(0);
      expect(f.stopped).toBe(1);
      expect(await f.manager.cleanupIdleSessions(f.now + 120_000)).toBe(1);
    } finally {
      await f.dispose();
    }
  });

  for (const action of ['noCursor', 'remove'] as const) {
    test(`${action} prevents reclamation`, async () => {
      const f = await fixture();
      try {
        f.close();
        await f.manager.cleanupIdleSessions(f.now);
        f[action]();
        expect(await f.manager.cleanupIdleSessions(f.now + 60_000)).toBe(0);
        expect(f.stopped).toBe(0);
      } finally {
        await f.dispose();
      }
    });
  }

  test('a send queued behind shutdown waits and then restores the session', async () => {
    const f = await fixture();
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    let started!: () => void;
    const stopping = new Promise<void>((resolve) => {
      started = resolve;
    });
    try {
      f.close();
      await f.manager.cleanupIdleSessions(f.now);
      f.stopWith(async () => {
        started();
        await gate;
      });
      const cleanup = f.manager.cleanupIdleSessions(f.now + 60_000);
      await stopping;
      const queue = f.manager as unknown as {
        enqueue<T>(id: ChatThread['id'], operation: () => Promise<T>): Promise<T>;
      };
      let sent = false;
      const send = queue.enqueue(f.thread.id, async () => {
        await f.ready();
        sent = true;
      });
      await Promise.resolve();
      expect(sent).toBeFalse();
      release();
      expect(await cleanup).toBe(1);
      await send;
      expect(sent).toBeTrue();
      expect(f.resident).toBeTrue();
    } finally {
      release();
      await f.dispose();
    }
  });

  test('Runtime close cancels reclamation', async () => {
    const f = await fixture();
    try {
      f.close();
      await f.manager.cleanupIdleSessions(f.now);
      await f.manager.close();
      expect(await f.manager.cleanupIdleSessions(f.now + 60_000)).toBe(0);
      expect(f.stopped).toBe(0);
    } finally {
      await f.dispose();
    }
  });

  test('closed-tab reclamation exits a real process and recovery starts a replacement', async () => {
    const f = await fixture();
    let child: ChildProcess | undefined;
    const launch = async () => {
      child = spawn(process.execPath, ['-e', 'console.log("ready"); setInterval(() => {}, 1000)'], {
        stdio: ['ignore', 'pipe', 'pipe'],
      });
      await once(child.stdout!, 'data');
    };
    const stop = async () => {
      if (!child || child.exitCode !== null || child.signalCode !== null) return;
      const exited = once(child, 'exit');
      child.kill('SIGTERM');
      await exited;
    };
    try {
      await launch();
      f.stopWith(stop);
      f.recoverWith(launch);
      const firstPid = child!.pid;
      f.close();
      await f.manager.cleanupIdleSessions(f.now);
      expect(await f.manager.cleanupIdleSessions(f.now + 60_000)).toBe(1);
      expect(child!.signalCode).toBe('SIGTERM');
      f.open();
      await f.ready();
      expect(child!.pid).not.toBe(firstPid);
      expect(f.session.resumeCursor).toEqual({ provider: 'codex', threadId: 'native-closed-chat' });
    } finally {
      await stop();
      await f.dispose();
    }
  });
});

for (const closed of [false, true]) {
  test(`cleanup retries survive recovery failure with ${closed ? 'closed' : 'open'} tabs`, async () => {
    const f = await fixture();
    try {
      if (closed) f.close();
      await f.manager.cleanupIdleSessions(f.now);
      f.fail(true);
      const firstAttemptAt = f.now + (closed ? 60_000 : 5 * 60_000);
      expect(await f.manager.cleanupIdleSessions(firstAttemptAt)).toBe(0);
      f.recoveryFailed();
      expect(await f.manager.cleanupIdleSessions(firstAttemptAt + 59_999)).toBe(0);
      expect(f.stopped).toBe(1);
      expect(await f.manager.cleanupIdleSessions(firstAttemptAt + 60_000)).toBe(0);
      expect(f.stopped).toBe(2);
      f.fail(false);
      f.pending(true);
      expect(await f.manager.cleanupIdleSessions(firstAttemptAt + 120_000)).toBe(0);
      f.pending(false);
      expect(await f.manager.cleanupIdleSessions(firstAttemptAt + 125_000)).toBe(1);
      expect(f.session.status).toBe('stopped');
      expect(f.manager.sessions.cleanupRetryAt(f.thread.id)).toBeUndefined();
      await f.ready();
      expect(f.resident).toBe(true);
    } finally {
      await f.dispose();
    }
  });
}
