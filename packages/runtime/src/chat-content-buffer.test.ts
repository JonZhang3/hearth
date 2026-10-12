import { expect, test } from 'bun:test';
import { ThreadIdSchema, TurnIdSchema, type ProviderRuntimeEvent } from '@hearth/contracts';
import {
  CHAT_CONTENT_PUBLISH_THRESHOLD,
  ChatContentBuffer,
  type BufferedContentEvent,
} from './chat-content-buffer';

const threadId = ThreadIdSchema.parse('thread');
const turnId = TurnIdSchema.parse('turn');

function event(
  eventId: string,
  delta: string,
  overrides: Partial<ProviderRuntimeEvent> = {},
): BufferedContentEvent {
  return {
    eventId,
    type: 'content.delta',
    provider: 'codex',
    threadId,
    turnId,
    createdAt: '2026-09-18T00:00:00.000Z',
    payload: { delta, blockId: 'message' },
    ...overrides,
  } as BufferedContentEvent;
}

test('buffers small deltas, ignores replayed events, and trusts final snapshots', () => {
  const buffer = new ChatContentBuffer();
  expect(buffer.accept(event('one', 'par')).events[0]?.payload.delta).toBe('par');
  expect(buffer.accept(event('one', 'par')).events).toEqual([]);
  expect(buffer.accept(event('two', 'tial')).pending).toBe(true);
  const completed = buffer.accept(event('done', 'complete', { type: 'content.completed' }));
  expect(completed.events.map((item) => item.payload.delta)).toEqual(['complete']);
  expect(buffer.drain()).toEqual([]);
});

test('publishes large batches without mixing threads or streams', () => {
  const buffer = new ChatContentBuffer();
  buffer.accept(event('assistant-first', 'a'));
  expect(
    buffer.accept(event('large', 'x'.repeat(CHAT_CONTENT_PUBLISH_THRESHOLD))).events[0]?.payload
      .delta,
  ).toHaveLength(CHAT_CONTENT_PUBLISH_THRESHOLD);
  expect(buffer.accept(event('assistant-tail', 'answer')).pending).toBe(true);
  buffer.accept(
    event('reasoning-first', 'thought', {
      payload: { delta: 'thought', blockId: 'message', stream: 'reasoning' },
    }),
  );
  expect(
    buffer.accept(
      event('reasoning-tail', ' tail', {
        payload: { delta: ' tail', blockId: 'message', stream: 'reasoning' },
      }),
    ).pending,
  ).toBe(true);
  const otherThread = ThreadIdSchema.parse('other-thread');
  buffer.accept(event('other-first', 'other', { threadId: otherThread }));
  buffer.accept(event('other-tail', ' tail', { threadId: otherThread }));
  expect(buffer.drain('thread').map((item) => item.payload.delta)).toEqual(['answer', ' tail']);
  expect(buffer.drain().map((item) => item.payload.delta)).toEqual([' tail']);
});

test('never coalesces two executions of the same child and native content block', () => {
  const buffer = new ChatContentBuffer();
  buffer.accept(event('old-first', 'old', { agentId: 'child', agentRunId: 'old' }));
  buffer.accept(event('old-tail', ' tail', { agentId: 'child', agentRunId: 'old' }));
  const next = buffer.accept(event('new-first', 'new', { agentId: 'child', agentRunId: 'new' }));
  expect(next.events.map((item) => item.payload.delta)).toEqual(['new']);
  expect(buffer.drain().map((item) => [item.agentRunId, item.payload.delta])).toEqual([
    ['old', ' tail'],
  ]);
  buffer.forget(threadId, turnId);
  expect(
    buffer.accept(event('new-first', 'fresh', { agentId: 'child', agentRunId: 'new' })).events,
  ).toHaveLength(1);
});
