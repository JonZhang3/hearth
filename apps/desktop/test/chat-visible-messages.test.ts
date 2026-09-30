import { expect, test } from 'bun:test';
import { ChatMessageSchema } from '@hearth/contracts';
import { visibleChatMessages } from '../src/renderer/features/chat/chat-visible-messages';

function message(overrides: Record<string, unknown> = {}) {
  return ChatMessageSchema.parse({
    id: 'streamed',
    threadId: 'thread-1',
    turnId: 'turn-1',
    role: 'assistant',
    stream: 'assistant',
    blockId: 'msg_native:1',
    itemId: 'msg_native',
    content: 'Same response',
    ordinal: 1,
    status: 'failed',
    createdAt: '2026-09-30T00:00:00.000Z',
    updatedAt: '2026-09-30T00:00:00.000Z',
    ...overrides,
  });
}

const final = (overrides: Record<string, unknown> = {}) =>
  message({
    id: 'snapshot',
    blockId: 'msg_native:0',
    itemId: undefined,
    ordinal: 2,
    status: 'done',
    ...overrides,
  });

test('hides blank legacy reasoning and repairs the adjacent Claude duplicate without mutating storage records', () => {
  const streamed = message();
  const snapshot = final();
  const empty = message({ id: 'empty', stream: 'reasoning', content: ' \n ', ordinal: 0 });
  expect(visibleChatMessages([snapshot, empty, streamed])).toEqual([
    { ...streamed, status: 'done' },
  ]);
  expect(streamed.status).toBe('failed');
  expect(snapshot.id).toBe('snapshot');
});

test.each([
  { blockId: 'msg_other:0' },
  { turnId: 'another-turn' },
  { ordinal: 3 },
  { itemId: 'msg_native' },
  { blockId: 'msg_native:2' },
  { proposedPlan: true },
  { content: 'Different response' },
])('preserves equal text without the complete legacy duplicate signature: %j', (overrides) => {
  expect(visibleChatMessages([message(), final(overrides)])).toHaveLength(2);
});

test('retains actual reasoning, user messages, and independent repeated assistant blocks', () => {
  const values = [
    message({ stream: 'reasoning', content: 'Reason' }),
    message({ id: 'user', role: 'user', content: '', ordinal: 2 }),
    message({ id: 'second', blockId: 'msg_native:2', ordinal: 3 }),
  ];
  expect(visibleChatMessages(values)).toEqual(values);
});
