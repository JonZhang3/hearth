import { describe, expect, test } from 'bun:test';
import { ChatActivitySchema, ChatMessageSchema, ChatThreadSchema, ProviderInstanceIdSchema, ThreadIdSchema, TurnIdSchema, WorkspaceIdSchema, type ChatThreadSnapshot } from '@hearth/contracts';
import { buildChatTimeline, terminalAssistantMessageIds } from '../src/renderer/features/chat/chat-timeline';

const threadId = ThreadIdSchema.parse('thread-1');
const turnId = TurnIdSchema.parse('turn-1');

/** Creates the smallest valid Thread snapshot needed by Timeline projection tests. */
function snapshot(status: 'idle' | 'running' = 'idle'): ChatThreadSnapshot {
  const createdAt = '2026-09-04T00:00:00.000Z';
  return {
    thread: ChatThreadSchema.parse({
      id: threadId, workspaceId: WorkspaceIdSchema.parse('workspace-1'), title: 'Chat',
      providerInstanceId: ProviderInstanceIdSchema.parse('provider-1'), modelId: 'model-1',
      runtimeMode: 'approval-required', interactionMode: 'default', messageCount: 0, nextOrdinal: 0,
      configurationLocked: true, status, activeTurnId: status === 'running' ? turnId : null,
      latestTurn: status === 'running' ? { turnId, state: 'running', requestedAt: createdAt, startedAt: createdAt, completedAt: null, assistantMessageId: null } : null,
      revision: 0, draft: '', createdAt, updatedAt: createdAt,
    }),
    messages: [],
    activities: [],
  };
}

describe('Chat Timeline', () => {
  test('groups adjacent tool calls from the same Turn and keeps chronological order', () => {
    const snapshot = {
      messages: [{ id: 'm1', role: 'assistant', content: 'done', status: 'done', createdAt: '2026-01-01T00:00:03.000Z', updatedAt: '2026-01-01T00:00:03.000Z' }],
      activities: [
        { id: 'a1', kind: 'tool', turnId: 'turn-1', createdAt: '2026-01-01T00:00:01.000Z' },
        { id: 'a2', kind: 'tool', turnId: 'turn-1', createdAt: '2026-01-01T00:00:02.000Z' },
      ],
    } as any;

    const rows = buildChatTimeline(snapshot);

    expect(rows.map(({ type }) => type)).toEqual(['tool-group', 'message']);
    expect(rows[0]?.type === 'tool-group' ? rows[0].values.map(({ id }) => id) : []).toEqual(['a1', 'a2']);
  });

  test('uses provider-neutral ordinals when timestamps arrive out of order', () => {
    const snapshot = {
      messages: [{ id: 'm1', role: 'assistant', ordinal: 2, content: 'done', status: 'done', createdAt: '2026-01-01T00:00:01.000Z', updatedAt: '2026-01-01T00:00:01.000Z' }],
      activities: [{ id: 'a1', kind: 'tool', ordinal: 1, turnId: 'turn-1', createdAt: '2026-01-01T00:00:03.000Z' }],
    } as any;

    expect(buildChatTimeline(snapshot).map(({ type }) => type)).toEqual(['tool-group', 'message']);
  });

  test('shows working and thinking immediately after an optimistic user message', () => {
    const value = snapshot();
    const optimisticMessage = ChatMessageSchema.parse({
      id: 'user-1', threadId, role: 'user', content: 'Hello', ordinal: 0, status: 'pending',
      createdAt: '2026-09-04T00:00:01.000Z', updatedAt: '2026-09-04T00:00:01.000Z',
    });
    expect(buildChatTimeline(value, { optimisticMessage }).map(({ type }) => type)).toEqual(['message', 'working', 'thinking']);
  });

  test('does not render a tool group when a Turn has no tool activity', () => {
    const value = snapshot('running');
    value.messages.push(ChatMessageSchema.parse({ id: 'user-1', threadId, turnId, role: 'user', content: 'Hello', ordinal: 0, status: 'done', createdAt: '2026-09-04T00:00:00.000Z', updatedAt: '2026-09-04T00:00:00.000Z' }));
    expect(buildChatTimeline(value).some(({ type }) => type === 'tool-group')).toBe(false);
  });

  test.each([
    ['approval', 'pending'],
    ['approval', 'running'],
    ['user-input', 'pending'],
    ['user-input', 'running'],
  ] as const)('does not show thinking for a %s interaction in %s state', (kind, status) => {
    const value = snapshot('running');
    value.messages.push(ChatMessageSchema.parse({ id: 'user-1', threadId, turnId, role: 'user', content: 'Continue', ordinal: 0, status: 'done', createdAt: '2026-09-04T00:00:00.000Z', updatedAt: '2026-09-04T00:00:00.000Z' }));
    value.activities.push(ChatActivitySchema.parse({ id: `${kind}-1`, threadId, turnId, ordinal: 1, kind, eventType: `${kind}.requested`, status, title: 'Input required', payload: {}, createdAt: '2026-09-04T00:00:01.000Z', updatedAt: '2026-09-04T00:00:01.000Z' }));

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual(kind === 'approval' ? ['message', 'working'] : ['message', 'working', 'activity']);
  });

  test('resolved user interaction does not suppress thinking while the Turn continues', () => {
    const value = snapshot('running');
    value.messages.push(ChatMessageSchema.parse({ id: 'user-1', threadId, turnId, role: 'user', content: 'Continue', ordinal: 0, status: 'done', createdAt: '2026-09-04T00:00:00.000Z', updatedAt: '2026-09-04T00:00:00.000Z' }));
    value.activities.push(ChatActivitySchema.parse({ id: 'approval-1', threadId, turnId, ordinal: 1, kind: 'approval', eventType: 'approval.resolved', status: 'resolved', title: 'Approved', payload: {}, createdAt: '2026-09-04T00:00:01.000Z', updatedAt: '2026-09-04T00:00:01.000Z' }));

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual(['message', 'working', 'thinking']);
  });

  test('keeps the completed Turn header above collapsed and expanded response content', () => {
    const value = snapshot();
    value.messages.push(
      ChatMessageSchema.parse({ id: 'user-1', threadId, turnId, role: 'user', content: 'Work', ordinal: 0, status: 'done', createdAt: '2026-09-04T00:00:00.000Z', updatedAt: '2026-09-04T00:00:00.000Z' }),
      ChatMessageSchema.parse({ id: 'reasoning-1', threadId, turnId, role: 'assistant', stream: 'reasoning', content: 'Thinking', ordinal: 1, status: 'done', createdAt: '2026-09-04T00:00:01.000Z', updatedAt: '2026-09-04T00:00:01.000Z' }),
      ChatMessageSchema.parse({ id: 'assistant-1', threadId, turnId, role: 'assistant', content: 'Done', ordinal: 3, status: 'done', createdAt: '2026-09-04T00:00:03.000Z', updatedAt: '2026-09-04T00:00:03.000Z' }),
    );
    value.activities.push(ChatActivitySchema.parse({ id: 'tool-1', threadId, turnId, ordinal: 2, kind: 'tool', eventType: 'item.completed', status: 'done', title: 'Read file', payload: {}, createdAt: '2026-09-04T00:00:02.000Z', updatedAt: '2026-09-04T00:00:02.000Z' }));

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual(['message', 'turn-fold', 'message']);
    expect(buildChatTimeline(value, { expandedTurnIds: new Set([turnId]) }).map(({ type }) => type)).toEqual(['message', 'turn-fold', 'message', 'tool-group', 'message']);
    expect(terminalAssistantMessageIds(value.messages)).toEqual(new Set(['assistant-1']));
  });

  test('keeps completed Turn duration visible without intermediate output', () => {
    const value = snapshot();
    value.messages.push(
      ChatMessageSchema.parse({ id: 'user-1', threadId, turnId, role: 'user', content: 'Hello', ordinal: 0, status: 'done', createdAt: '2026-09-04T00:00:00.000Z', updatedAt: '2026-09-04T00:00:00.000Z' }),
      ChatMessageSchema.parse({ id: 'assistant-1', threadId, turnId, role: 'assistant', content: 'Done', ordinal: 1, status: 'done', createdAt: '2026-09-04T00:00:02.000Z', updatedAt: '2026-09-04T00:00:02.000Z' }),
    );

    const rows = buildChatTimeline(value);
    expect(rows.map(({ type }) => type)).toEqual(['message', 'turn-fold', 'message']);
    expect(rows[1]?.type === 'turn-fold' ? rows[1].durationMs : null).toBe(2_000);
    expect(rows[1]?.type === 'turn-fold' ? rows[1].hidden : []).toEqual([]);
    value.thread = { ...value.thread, status: 'running', activeTurnId: null, latestTurn: { turnId, state: 'done', requestedAt: value.messages[0]!.createdAt, startedAt: value.messages[0]!.createdAt, completedAt: value.messages[1]!.updatedAt, assistantMessageId: value.messages[1]!.id } };
    const nextUser = ChatMessageSchema.parse({ id: 'user-2', threadId, role: 'user', content: 'Next', ordinal: 2, status: 'pending', createdAt: '2026-09-04T00:01:00.000Z', updatedAt: '2026-09-04T00:01:00.000Z' });
    const starting = buildChatTimeline(value, { optimisticMessage: nextUser, sendStartedAt: nextUser.createdAt });
    expect(starting.slice(0, 3).map(({ type }) => type)).toEqual(['message', 'turn-fold', 'message']);
    const working = starting.find((row) => row.type === 'working');
    expect(working?.type === 'working' ? working.startedAt : null).toBe(nextUser.createdAt);
  });

  test('keeps the completed Turn header above visible failed tool activity', () => {
    const value = snapshot();
    value.messages.push(
      ChatMessageSchema.parse({ id: 'user-1', threadId, turnId, role: 'user', content: 'Work', ordinal: 0, status: 'done', createdAt: '2026-09-04T00:00:00.000Z', updatedAt: '2026-09-04T00:00:00.000Z' }),
      ChatMessageSchema.parse({ id: 'assistant-1', threadId, turnId, role: 'assistant', content: 'Could not finish', ordinal: 2, status: 'done', createdAt: '2026-09-04T00:00:02.000Z', updatedAt: '2026-09-04T00:00:02.000Z' }),
    );
    value.activities.push(ChatActivitySchema.parse({ id: 'tool-1', threadId, turnId, ordinal: 1, kind: 'tool', eventType: 'item.completed', status: 'failed', title: 'Ran command', payload: {}, createdAt: '2026-09-04T00:00:01.000Z', updatedAt: '2026-09-04T00:00:01.000Z' }));

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual(['message', 'turn-fold', 'tool-group', 'message']);
  });

  test('keeps the completed Turn header above tool activity when no terminal response exists', () => {
    const value = snapshot();
    value.messages.push(ChatMessageSchema.parse({ id: 'user-1', threadId, turnId, role: 'user', content: 'Work', ordinal: 0, status: 'done', createdAt: '2026-09-04T00:00:00.000Z', updatedAt: '2026-09-04T00:00:00.000Z' }));
    value.activities.push(ChatActivitySchema.parse({ id: 'tool-1', threadId, turnId, ordinal: 1, kind: 'tool', eventType: 'item.completed', status: 'failed', title: 'Ran command', payload: {}, createdAt: '2026-09-04T00:00:01.000Z', updatedAt: '2026-09-04T00:00:01.000Z' }));
    value.thread = { ...value.thread, latestTurn: { turnId, state: 'failed', requestedAt: value.messages[0]!.createdAt, startedAt: value.messages[0]!.createdAt, completedAt: value.activities[0]!.updatedAt, assistantMessageId: null } };

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual(['message', 'turn-fold', 'tool-group']);
  });
});


test('writer conflicts are hidden without suppressing unrelated errors', () => {
  const value = snapshot();
  for (const [id, detail] of [['writer', 'thread native already has an active writer'], ['network', 'Connection failed']]) value.activities.push(ChatActivitySchema.parse({ id, threadId, turnId, kind: 'error', eventType: 'turn.failed', status: 'failed', title: 'Error', detail, payload: {}, createdAt: '2026-09-12T00:00:00.000Z', updatedAt: '2026-09-12T00:00:00.000Z' }));
  expect(buildChatTimeline(value).map(row => row.id)).toEqual(['activity:network']);
});
