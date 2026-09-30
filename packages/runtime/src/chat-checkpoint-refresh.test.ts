import { test, expect } from 'bun:test';
import {
  ChatActivitySchema,
  ChatMessageSchema,
  ChatThreadSchema,
  RuntimeInstanceIdSchema,
  TurnIdSchema,
  type ChatUpdatedEvent,
} from '@hearth/contracts';
import { ChatManager } from './chat-manager';
import { RuntimeEventBus } from './event-bus';
import type { ChatCheckpoint } from './chat-checkpoints';

for (const empty of [false, true])
  test(`publishes delayed checkpoint ${empty ? 'empty' : 'complete'} results without another user action`, async () => {
    const at = new Date().toISOString();
    let thread = ChatThreadSchema.parse({
      id: 'thread',
      workspaceId: 'workspace',
      title: 'Test',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt: at,
      updatedAt: at,
    });
    const turnId = TurnIdSchema.parse('turn');
    const user = ChatMessageSchema.parse({
      id: 'user',
      threadId: thread.id,
      turnId,
      role: 'user',
      source: 'user',
      stream: 'assistant',
      ordinal: 0,
      content: 'edit',
      status: 'done',
      createdAt: at,
      updatedAt: at,
    });
    let checkpoint: ChatCheckpoint = {
      messageId: user.id,
      threadId: thread.id,
      workspaceId: thread.workspaceId,
      ordinal: 0,
      before: {},
      native: {},
    };
    let sequence = 1;
    const storage = {
      getChatThread: () => thread,
      saveChatThread: (next: typeof thread) => {
        sequence++;
        thread = next;
        return thread;
      },
      getChatThreadSequence: () => sequence,
      getWorkspace: () => ({ path: '/workspace' }),
      getChatMessage: () => user,
      getChatSnapshot: () => ({
        thread,
        snapshotSequence: sequence,
        messages: [user],
        activities: [
          ChatActivitySchema.parse({
            id: 'partial',
            threadId: thread.id,
            turnId,
            ordinal: 1,
            kind: 'tool',
            eventType: 'item.completed',
            status: 'done',
            title: 'Edit',
            createdAt: at,
            updatedAt: at,
            payload: {
              toolName: 'Edit',
              itemType: 'file-change',
              action: 'edit',
              status: 'completed',
              changedFiles: ['old.ts'],
            },
          }),
        ],
      }),
      listChatCheckpoints: () => [checkpoint],
      getChatCheckpoint: () => checkpoint,
      saveChatCheckpoint: (next: ChatCheckpoint) => {
        checkpoint = next;
      },
      listPendingChatActivities: () => [],
    };
    const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime'));
    const updates: ChatUpdatedEvent[] = [];
    events.on(({ event }) => {
      if (event.type === 'chat.updated') updates.push(event);
    });
    let release!: () => void;
    let calls = 0;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const checkpoints = {
      finish: async () => {
        calls++;
        await gate;
        checkpoint = {
          ...checkpoint,
          after: {},
          files: empty
            ? []
            : Array.from({ length: 6 }, (_, i) => ({
                path: `file-${i}.ts`,
                kind: 'modified' as const,
                additions: i + 1,
                deletions: 0,
              })),
        };
      },
    };
    const manager = new ChatManager(
      storage as never,
      {} as never,
      events,
      undefined,
      checkpoints as never,
    );
    const internal = manager as unknown as {
      finishLogicalTurnCheckpoint(value: typeof thread, id: typeof turnId): void;
      checkpointSettlements: Map<string, Promise<void>>;
    };
    expect(manager.get(thread.id).turnFileChanges?.[0]?.state).toBe('pending');
    internal.finishLogicalTurnCheckpoint(thread, turnId);
    internal.finishLogicalTurnCheckpoint(thread, turnId);
    await Promise.resolve();
    expect(calls).toBe(1);
    expect(updates).toHaveLength(0);
    thread = { ...thread, status: 'running', activeTurnId: TurnIdSchema.parse('next-turn') };
    release();
    await internal.checkpointSettlements.get(user.id);
    expect(updates).toHaveLength(1);
    expect(updates[0]?.thread.activeTurnId).toBe(TurnIdSchema.parse('next-turn'));
    expect(updates[0]?.turnFileChanges?.[0]).toMatchObject({
      turnId,
      state: 'ready',
      source: 'checkpoint',
      files: checkpoint.files,
    });
    expect(updates[0]?.messages?.[0]?.canRevert).toBe(true);
    expect(updates[0]?.sequence).toBeGreaterThan(1);
  });
