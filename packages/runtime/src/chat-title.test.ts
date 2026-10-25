import { expect, test, spyOn } from 'bun:test';
import {
  ChatThreadSchema,
  ProviderSessionSchema,
  RuntimeInstanceIdSchema,
  type ChatThread,
  type ProviderSession,
} from '@hearth/contracts';
import { ChatManager } from './chat-manager.ts';
import { RuntimeEventBus } from './event-bus.ts';

function fixture(
  read: () => Promise<string | undefined> = async () => 'Generated',
  rename = async (_title: string) => {},
  generate?: (
    session: ProviderSession,
    user: string,
    signal: AbortSignal,
  ) => Promise<string | undefined>,
  nativeTitleGeneration: 'automatic' | 'none' = 'none',
) {
  const date = new Date(0).toISOString();
  let thread = ChatThreadSchema.parse({
    id: 'title-thread',
    workspaceId: 'workspace',
    title: 'First prompt',
    providerInstanceId: 'codex',
    modelId: null,
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 1,
    configurationLocked: true,
    status: 'idle',
    activeTurnId: null,
    draft: '',
    createdAt: date,
    updatedAt: date,
    titleRead: { messageId: 'first-message', turnId: 'first', consumed: false },
  });
  let session = ProviderSessionSchema.parse({
    threadId: thread.id,
    providerInstanceId: 'codex',
    provider: 'codex',
    cwd: '/workspace',
    runtimeMode: 'provider-default',
    status: 'ready',
    resumeCursor: { provider: 'codex', threadId: 'native' },
    createdAt: date,
    updatedAt: date,
  });
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('title-runtime'));
  const manager = new ChatManager(
    {
      getChatThread: () => thread,
      getSession: () => session,
      getChatMessage: () => ({ id: 'first-message', logicalTurnId: 'first', content: 'Fix login' }),
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      saveChatThread: (value: ChatThread) => (thread = value),
    } as never,
    {
      get: () => ({
        nativeTitleGeneration,
        readSessionTitle: read,
        renameSession: (_s: unknown, title: string) => rename(title),
      }),
      listSettings: () => [],
    } as never,
    events,
    undefined,
    undefined,
    undefined,
    generate ? ({ generate } as never) : undefined,
  );
  const internal = manager as any;
  return {
    manager,
    events,
    internal,
    get thread() {
      return thread;
    },
    patch(value: Partial<ChatThread>) {
      thread = { ...thread, ...value };
    },
    patchSession(value: Partial<ProviderSession>) {
      session = { ...session, ...value };
    },
    rotate() {
      session = { ...session, resumeCursor: { provider: 'codex', threadId: 'replacement' } };
    },
    read: (accepted = true, turnId = 'first') =>
      internal.scheduleChatTitle(thread.id, turnId, accepted ? 'accepted' : 'completed'),
    rename: (title: string) =>
      manager.manage({ action: 'rename', threadId: thread.id, title }, {} as never),
    async writes() {
      await Promise.all([...internal.titleWrites.values()]);
    },
    close() {
      manager.close();
      events.close();
    },
  };
}

test('accepted Codex request generates before any assistant response and only once', async () => {
  let calls = 0;
  const f = fixture(
    async () => {
      throw new Error('must not read');
    },
    undefined,
    async (_s, user) => {
      expect(user).toBe('Fix login');
      calls++;
      return 'Generated';
    },
  );
  f.patch({ status: 'running' });
  await Promise.all([f.read(), f.read()]);
  await f.read(false, 'second');
  expect(calls).toBe(1);
  expect(f.thread.titleRead).toMatchObject({ consumed: true, status: 'completed', attempts: 1 });
  f.close();
});

test.each(['manual', 'native', 'legacy', 'consumed'])(
  'does not backfill %s titles',
  async (kind) => {
    let calls = 0;
    const f = fixture(undefined, undefined, async () => {
      calls++;
      return 'Title';
    });
    if (kind === 'manual') f.patch({ manualTitle: true });
    if (kind === 'native') f.patch({ nativeTitle: true });
    if (kind === 'legacy') f.patch({ titleRead: undefined });
    if (kind === 'consumed') f.patch({ titleRead: { ...f.thread.titleRead!, consumed: true } });
    await f.read();
    await f.read(false, 'later');
    expect(calls).toBe(0);
    f.close();
  },
);

test.each([false, true])(
  'retry is limited to one later successful interaction (success: %s)',
  async (success) => {
    let calls = 0;
    const f = fixture(undefined, undefined, async () =>
      ++calls === 2 && success ? 'Recovered' : undefined,
    );
    await f.read();
    expect(f.thread.titleRead).toMatchObject({ consumed: false, status: 'pending', attempts: 1 });
    await f.read();
    await f.read(false);
    expect(calls).toBe(1);
    await f.read(false, 'second');
    await f.read(false, 'third');
    expect(calls).toBe(2);
    expect(f.thread.title).toBe(success ? 'Recovered' : 'First prompt');
    f.close();
  },
);

test('persisted interrupted generation retries on a later successful turn', async () => {
  const f = fixture(undefined, undefined, async () => 'Recovered');
  f.patch({
    titleRead: {
      ...f.thread.titleRead!,
      status: 'generating',
      attempts: 1,
      lastAttemptTurnId: 'first' as never,
    },
  });
  await f.read(false);
  expect(f.thread.title).toBe('First prompt');
  await f.read(false, 'second');
  expect(f.thread.title).toBe('Recovered');
  expect(f.thread.titleRead?.attempts).toBe(2);
  f.close();
});

test.each([false, true])(
  'unbound first message can generate after a later successful turn (success: %s)',
  async (success) => {
    let calls = 0;
    const f = fixture(undefined, undefined, async (_session, user) => {
      expect(user).toBe('Fix login');
      calls++;
      return success ? 'Recovered title' : undefined;
    });
    try {
      f.patch({ titleRead: { messageId: 'first-message' as never, consumed: false, attempts: 0 } });
      f.internal.storage.getChatMessage = () => ({
        id: 'first-message',
        content: 'Fix login',
        status: 'failed',
      });
      await f.read(true, 'second');
      expect(calls).toBe(0);
      await f.read(false, 'second');
      expect(calls).toBe(1);
      expect(f.thread.titleRead).toMatchObject({ turnId: 'second', attempts: 1 });
      await f.read(false, 'second');
      expect(calls).toBe(1);
      await f.read(false, 'third');
      await f.read(false, 'fourth');
      expect(calls).toBe(success ? 1 : 2);
      expect(f.thread.title).toBe(success ? 'Recovered title' : 'First prompt');
    } finally {
      f.close();
    }
  },
);

test('native grace accepts an event without invoking fallback', async () => {
  let calls = 0;
  const f = fixture(
    undefined,
    undefined,
    async () => {
      calls++;
      return 'Fallback';
    },
    'automatic',
  );
  const pending = f.read();
  f.patch({ nativeTitle: true, title: 'Native' });
  f.internal.publish(f.thread);
  await pending;
  expect(calls).toBe(0);
  expect(f.thread.titleRead?.status).toBe('completed');
  f.close();
});

test('unresponsive native metadata is bounded before fallback', async () => {
  const f = fixture(
    () => new Promise(() => {}),
    undefined,
    async () => 'Fallback',
    'automatic',
  );
  await f.read();
  expect(f.thread.title).toBe('Fallback');
  f.close();
});

test('native title events survive turn filtering without additional reads', () => {
  const f = fixture();
  try {
    f.patch({ activeTurnId: 'second' as never });
    f.events.publish({
      type: 'thread.metadata.updated',
      eventId: 'title-event',
      createdAt: new Date().toISOString(),
      provider: 'codex',
      providerInstanceId: f.thread.providerInstanceId!,
      threadId: f.thread.id,
      turnId: 'first' as never,
      payload: { title: 'Late generated title' },
    });
    expect(f.thread.title).toBe('Late generated title');
  } finally {
    f.close();
  }
});

test('renames save immediately, serialize writes and collapse queued superseded titles', async () => {
  const names: string[] = [];
  let finish!: () => void;
  const f = fixture(undefined, async (title) => {
    names.push(title);
    if (title === 'A')
      await new Promise<void>((resolve) => {
        finish = resolve;
      });
  });
  try {
    await f.rename('A');
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(f.thread.title).toBe('A');
    await f.rename('B');
    await f.rename('C');
    expect(f.thread.title).toBe('C');
    finish();
    await f.writes();
    expect(names).toEqual(['A', 'C']);
  } finally {
    f.close();
  }
});

test('Claude renames stay serialized when assistant messages advance the resume position', async () => {
  const names: string[] = [];
  let nativeTitle = '';
  let finish!: () => void;
  const f = fixture(undefined, async (title) => {
    names.push(title);
    if (title === 'A')
      await new Promise<void>((resolve) => {
        finish = resolve;
      });
    nativeTitle = title;
  });
  try {
    f.patchSession({
      provider: 'claude',
      providerInstanceId: 'claude' as ProviderSession['providerInstanceId'],
      resumeCursor: { provider: 'claude', sessionId: 'native', resumeSessionAt: 'message-1' },
    });
    await f.rename('A');
    await new Promise((resolve) => setTimeout(resolve, 0));
    f.patchSession({
      resumeCursor: { provider: 'claude', sessionId: 'native', resumeSessionAt: 'message-2' },
    });
    await f.rename('B');
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(names).toEqual(['A']);
    finish();
    await f.writes();
    expect(names).toEqual(['A', 'B']);
    expect(nativeTitle).toBe(f.thread.title);
    expect(nativeTitle).toBe('B');
  } finally {
    finish?.();
    await f.writes();
    f.close();
  }
});

test('rename errors remain silent to the caller and preserve the local title', async () => {
  const log = spyOn(console, 'warn').mockImplementation(() => {});
  const f = fixture(undefined, async () => {
    throw new Error('offline');
  });
  try {
    await f.rename('Chosen');
    await f.writes();
    expect(f.thread.title).toBe('Chosen');
    expect(log).toHaveBeenCalledTimes(1);
  } finally {
    f.close();
    log.mockRestore();
  }
});

test('an initially unassigned message resolves to its first logical turn at acceptance', async () => {
  const f = fixture(undefined, undefined, async () => 'Generated');
  try {
    f.patch({ titleRead: { messageId: 'first-message' as never, consumed: false } });
    await f.read();
    expect(f.thread.title).toBe('Generated');
    expect(f.thread.titleRead?.consumed).toBe(true);
  } finally {
    f.close();
  }
});

test.each(['empty', 'error'])(
  'missing native title invokes one background fallback (%s)',
  async (kind) => {
    let generations = 0;
    const names: string[] = [];
    const f = fixture(
      async () => {
        if (kind === 'error') throw new Error('offline');
        return undefined;
      },
      async (title) => {
        names.push(title);
      },
      async (_session, user) => {
        expect(user).toBe('Fix login');
        generations++;
        return 'Fix login flow';
      },
      'automatic',
    );
    try {
      await Promise.all([f.read(false, 'second'), f.read(false, 'second')]);
      await f.writes();
      await f.read(true, 'later');
      expect(generations).toBe(1);
      expect(f.thread.title).toBe('Fix login flow');
      expect(f.thread.manualTitle).toBe(false);
      expect(names).toEqual(['Fix login flow']);
    } finally {
      f.close();
    }
  },
);

test.each(['manual', 'native', 'archive', 'rotation', 'close'])(
  'stale fallback cannot overwrite %s',
  async (kind) => {
    let finish!: (title: string) => void;
    let started!: () => void;
    const ready = new Promise<void>((resolve) => {
      started = resolve;
    });
    let signal!: AbortSignal;
    const f = fixture(
      async () => undefined,
      async () => {},
      async (_s, _u, abort) => {
        signal = abort;
        started();
        return new Promise<string>((resolve) => {
          finish = resolve;
        });
      },
    );
    try {
      const pending = f.read();
      await ready;
      if (kind === 'manual') await f.rename('Chosen');
      if (kind === 'native') {
        f.patch({ title: 'Native', nativeTitle: true });
        f.internal.publish(f.thread);
      }
      if (kind === 'archive') {
        f.patch({ archivedAt: new Date().toISOString() });
        f.internal.publish(f.thread);
      }
      if (kind === 'rotation') {
        f.rotate();
        f.internal.publish(f.thread);
      }
      const closing = kind === 'close' ? f.manager.close() : undefined;
      expect(signal.aborted).toBe(true);
      finish('Stale fallback');
      await pending;
      await closing;
      expect(f.thread.title).not.toBe('Stale fallback');
    } finally {
      f.close();
    }
  },
);

test('native title skips fallback and failed fallback preserves the provisional title', async () => {
  let calls = 0;
  const generate = async () => {
    calls++;
    throw new Error('failed');
  };
  const native = fixture(async () => 'Native', undefined, generate, 'automatic');
  const empty = fixture(async () => undefined, undefined, generate);
  try {
    await native.read(false, 'second');
    expect(calls).toBe(0);
    await empty.read();
    await empty.read();
    expect(calls).toBe(1);
    expect(empty.thread.title).toBe('First prompt');
  } finally {
    native.close();
    empty.close();
  }
});

test('manual rename wins over a queued automatic native write', async () => {
  let release!: () => void;
  const names: string[] = [];
  const f = fixture(
    async () => undefined,
    async (title) => {
      names.push(title);
      if (title === 'Auto')
        await new Promise<void>((resolve) => {
          release = resolve;
        });
    },
    async () => 'Auto',
  );
  try {
    await f.read();
    await f.rename('Chosen');
    release();
    await f.writes();
    expect(names).toEqual(['Auto', 'Chosen']);
    expect(f.thread.title).toBe('Chosen');
  } finally {
    f.close();
  }
});

test('shutdown does not wait for an unavailable native title reader', async () => {
  const f = fixture(() => new Promise(() => {}), undefined, undefined, 'automatic');
  const pending = f.read();
  await f.manager.close();
  await pending;
  expect(f.thread.title).toBe('First prompt');
  f.events.close();
});
