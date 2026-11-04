import { type ChatThread, type ProviderSession } from '@hearth/contracts';
import { expect, test } from 'bun:test';
import {
  ChatThreadSchema,
  ProviderSessionSchema,
  RuntimeInstanceIdSchema,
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
