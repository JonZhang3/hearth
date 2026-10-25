import { expect, test } from 'bun:test';
import { ChatActivitySchema, ChatMessageSchema } from '@hearth/contracts';
import type { ChatThreadSnapshot } from '@hearth/contracts';
import { buildChatTimeline } from '../src/renderer/features/chat/chat-timeline';
import { chatResponseFooterHosts } from '../src/renderer/features/chat/chat-response-footer';

const at = '2026-10-13T00:00:00.000Z';
const message = (id: string, ordinal: number, role: 'user' | 'assistant', turnId?: string) =>
  ChatMessageSchema.parse({
    id,
    ordinal,
    role,
    turnId,
    threadId: 'thread',
    content: id,
    status: 'done',
    createdAt: at,
    updatedAt: at,
  });
const tool = (id: string, ordinal: number, turnId?: string) =>
  ChatActivitySchema.parse({
    id,
    ordinal,
    turnId,
    threadId: 'thread',
    kind: 'tool',
    eventType: 'item.updated',
    status: 'running',
    title: 'Read',
    payload: {},
    createdAt: at,
    updatedAt: at,
  });
function snapshot(running = false): ChatThreadSnapshot {
  return {
    thread: { status: running ? 'running' : 'idle', activeTurnId: running ? 'turn' : null },
    messages: [message('user', 0, 'user', 'turn'), message('answer', 1, 'assistant', 'turn')],
    activities: [tool('tail', 2, 'turn')],
    pendingInteractions: [],
  } as unknown as ChatThreadSnapshot;
}
test('active Turn text completion does not expose a completed footer', () => {
  const value = snapshot(true);
  expect(chatResponseFooterHosts(buildChatTimeline(value), value).size).toBe(0);
});
test('settled response footer follows its last visible tool', () => {
  const value = snapshot();
  const hosts = chatResponseFooterHosts(buildChatTimeline(value), value);
  expect([...hosts.keys()]).toEqual(['tool-group:tail']);
  expect(hosts.get('tool-group:tail')?.message.id).toBe('answer');
});
test('a new running Turn preserves older response footers', () => {
  const value = snapshot(true);
  for (const item of value.messages) item.ordinal += 2;
  value.activities[0]!.ordinal += 2;
  value.messages.unshift(
    message('older-user', 0, 'user', 'older'),
    message('older-answer', 1, 'assistant', 'older'),
  );
  const hosts = chatResponseFooterHosts(buildChatTimeline(value), value);
  expect([...hosts.values()].map(({ message }) => message.id)).toEqual(['older-answer']);
});
test('response actions remain before the user stop notice', () => {
  const value = snapshot();
  value.activities.push(
    ChatActivitySchema.parse({
      ...tool('stop', 3, 'turn'),
      kind: 'status',
      status: 'done',
      eventType: 'chat.turn.stopped',
      payload: { durationMs: 2000 },
    }),
  );
  const rows = buildChatTimeline(value);
  expect(rows.at(-1)?.id).toBe('activity:stop');
  const hosts = chatResponseFooterHosts(rows, value);
  expect(hosts.has('activity:stop')).toBe(false);
  expect(hosts.has('tool-group:tail')).toBe(true);
});
test('unkeyed history uses user boundaries and suppresses only the live segment', () => {
  const value = snapshot(true);
  value.thread.activeTurnId = null;
  value.messages = [
    message('old-user', 0, 'user'),
    message('old-answer', 1, 'assistant'),
    message('new-user', 2, 'user'),
    message('new-answer', 3, 'assistant'),
  ];
  value.activities = [tool('tail', 4)];
  expect(
    [...chatResponseFooterHosts(buildChatTimeline(value), value).values()].map(
      ({ message }) => message.id,
    ),
  ).toEqual(['old-answer']);
});
test('logical Turn ownership covers agent continuations', () => {
  const value = snapshot();
  value.messages[1]!.logicalTurnId = value.messages[0]!.logicalTurnId = 'logical' as any;
  value.thread.agentTurn = { logicalTurnId: 'logical' as any, phase: 'waiting-agents' };
  expect(chatResponseFooterHosts(buildChatTimeline(value), value).size).toBe(0);
});
test('settled footer uses persisted Turn completion time', () => {
  const value = snapshot();
  const end = '2026-10-13T00:02:00.000Z';
  value.messages[1]!.turnTiming = { startedAt: at, completedAt: end };
  value.thread.latestTurn = {
    turnId: 'turn' as any,
    state: 'done',
    requestedAt: at,
    startedAt: at,
    completedAt: end,
    assistantMessageId: 'answer' as any,
  };
  expect(
    [...chatResponseFooterHosts(buildChatTimeline(value), value).values()][0]?.completedAt,
  ).toBe(end);
});

test.each([false, true])(
  'historical footer time survives a new Turn and reload, persisted timing %s',
  (persisted) => {
    const value = snapshot();
    const end = '2026-10-13T00:04:00.000Z';
    if (persisted) value.messages[1]!.turnTiming = { startedAt: at, completedAt: end };
    value.thread.latestTurn = {
      turnId: 'turn' as any,
      state: 'done',
      requestedAt: at,
      startedAt: at,
      completedAt: end,
      assistantMessageId: 'answer' as any,
    };
    const before = chatResponseFooterHosts(buildChatTimeline(value), value).get('tool-group:tail');
    expect(before?.completedAt).toBe(persisted ? end : at);
    value.thread.status = 'running';
    value.thread.activeTurnId = 'next' as any;
    value.thread.latestTurn = {
      ...value.thread.latestTurn,
      turnId: 'next' as any,
      state: 'running',
      completedAt: null,
    };
    expect(chatResponseFooterHosts(buildChatTimeline(value), value).get('tool-group:tail')).toBe(
      before,
    );
    const reloaded = structuredClone(value);
    expect(
      chatResponseFooterHosts(buildChatTimeline(reloaded), reloaded).get('tool-group:tail')
        ?.completedAt,
    ).toBe(before?.completedAt);
  },
);

test('unkeyed trailing reasoning owns the footer for the preceding response', () => {
  const value = snapshot();
  value.messages = [
    message('user', 0, 'user'),
    message('answer', 1, 'assistant'),
    {
      ...message('thought', 2, 'assistant'),
      stream: 'reasoning',
    },
  ];
  value.activities = [];
  const footer = chatResponseFooterHosts(buildChatTimeline(value), value).get('message:thought');
  expect(footer?.message.id).toBe('answer');
});

test('unchanged footer metadata retains identity across unrelated snapshot updates', () => {
  const value = snapshot();
  const first = chatResponseFooterHosts(buildChatTimeline(value), value).get('tool-group:tail');
  value.thread.title = 'Changed title';
  expect(chatResponseFooterHosts(buildChatTimeline(value), value).get('tool-group:tail')).toBe(
    first,
  );
  value.messages[1] = { ...value.messages[1]!, content: 'Revised answer' };
  const revised = chatResponseFooterHosts(buildChatTimeline(value), value).get('tool-group:tail');
  expect(revised).not.toBe(first);
  expect(revised?.message.content).toBe('Revised answer');
});

test('footer completion time changes invalidate only that message metadata', () => {
  const value = snapshot();
  const first = chatResponseFooterHosts(buildChatTimeline(value), value).get('tool-group:tail');
  const end = '2026-10-13T00:03:00.000Z';
  value.messages[1]!.turnTiming = { startedAt: at, completedAt: end };
  const updated = chatResponseFooterHosts(buildChatTimeline(value), value).get('tool-group:tail');
  expect(updated).not.toBe(first);
  expect(updated?.completedAt).toBe(end);
});
