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
      getChatMessage: () => ({ id: 'first-message', logicalTurnId: 'first' }),
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      saveChatThread: (value: ChatThread) => (thread = value),
    } as never,
    {
      get: () => ({
        readSessionTitle: read,
        renameSession: (_s: unknown, title: string) => rename(title),
      }),
      listSettings: () => [],
    } as never,
    events,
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
    read: (completed = true, turnId = 'first') =>
      internal.readFirstTurnTitle(thread.id, turnId, completed),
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

test('only the first logical turn consumes one read; duplicate/later completions never retry', async () => {
  let reads = 0;
  const f = fixture(async () => {
    reads++;
    return 'Generated';
  });
  try {
    await f.read(true, 'child-turn');
    expect(reads).toBe(0);
    await Promise.all([f.read(), f.read()]);
    await f.read(true, 'second');
    expect(reads).toBe(1);
    expect(f.thread).toMatchObject({
      title: 'Generated',
      nativeTitle: true,
      titleRead: { consumed: true },
    });
  } finally {
    f.close();
  }
});

test.each(['failed', 'manual', 'native', 'legacy', 'empty', 'error'])(
  'first-title policy: %s',
  async (kind) => {
    let reads = 0;
    const f = fixture(async () => {
      reads++;
      if (kind === 'error') throw new Error('unavailable');
      return undefined;
    });
    try {
      if (kind === 'manual') f.patch({ manualTitle: true });
      if (kind === 'native') f.patch({ nativeTitle: true });
      if (kind === 'legacy') f.patch({ titleRead: undefined });
      await f.read(kind !== 'failed');
      await f.read();
      expect(reads).toBe(kind === 'empty' || kind === 'error' ? 1 : 0);
      expect(f.thread.title).toBe('First prompt');
    } finally {
      f.close();
    }
  },
);

test.each(['rename', 'rotation', 'event'])('late title reads cannot override %s', async (kind) => {
  let finish!: (title: string) => void;
  const f = fixture(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );
  try {
    const pending = f.read();
    if (kind === 'rename') f.patch({ manualTitle: true, title: 'Chosen' });
    if (kind === 'rotation') f.rotate();
    if (kind === 'event') f.patch({ nativeTitle: true, title: 'Newer native title' });
    finish('Old read');
    await pending;
    expect(f.thread.title).not.toBe('Old read');
  } finally {
    f.close();
  }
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

test('an initially unassigned message resolves to its first logical turn at completion', async () => {
  const f = fixture();
  try {
    f.patch({ titleRead: { messageId: 'first-message' as never, consumed: false } });
    await f.read();
    expect(f.thread.title).toBe('Generated');
    expect(f.thread.titleRead?.consumed).toBe(true);
  } finally {
    f.close();
  }
});
