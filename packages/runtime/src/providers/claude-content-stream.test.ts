import { type ClaudeContentUpdate } from './claude-content-stream';
import { describe, expect, test } from 'bun:test';
import { ClaudeContentStream } from './claude-content-stream';

const start = (id = 'msg_test') => ({
  type: 'stream_event',
  event: { type: 'message_start', message: { id } },
});
const delta = (index: number, text: string, reasoning = false) => ({
  type: 'stream_event',
  event: {
    type: 'content_block_delta',
    index,
    delta: reasoning ? { type: 'thinking_delta', thinking: text } : { type: 'text_delta', text },
  },
});
const stop = (index: number) => ({
  type: 'stream_event',
  event: { type: 'content_block_stop', index },
});
const snapshot = (content: unknown[], uuid?: string, id = 'msg_test') => ({
  type: 'assistant',
  uuid,
  message: { id, content },
});
const text = (value: string) => ({ type: 'text', text: value });
const thought = (value: string) => ({ type: 'thinking', thinking: value });

/** Models the storage contract: deltas append, completed snapshots replace the same block. */
function project(updates: ClaudeContentUpdate[]) {
  const messages = new Map<string, { text: string; status: string }>();
  for (const update of updates) {
    const key = `${update.stream}:${update.blockId}`;
    messages.set(key, {
      text:
        update.type === 'content.completed'
          ? update.delta
          : (messages.get(key)?.text ?? '') + update.delta,
      status: update.type === 'content.completed' ? 'done' : 'streaming',
    });
  }
  return [...messages.entries()];
}

describe('Claude content reconciliation', () => {
  test('handles cumulative snapshots, missing deltas, and duplicate SDK frames', () => {
    const stream = new ClaudeContentStream();
    const complete = snapshot([thought('Reason'), text('Answer')], 'complete');
    const events = [
      start(),
      delta(0, 'Reason', true),
      snapshot([thought('Reason')], 'reason'),
      delta(1, 'Ans'),
      complete,
      complete,
      { type: 'stream_event', event: { type: 'message_stop' } },
    ];
    expect(project(events.flatMap((event) => stream.consume(event)))).toEqual([
      ['reasoning:msg_test:0', { text: 'Reason', status: 'done' }],
      ['assistant:msg_test:1', { text: 'Answer', status: 'done' }],
    ]);
  });

  test('does not assign an earlier cumulative text block to a later unfinished block', () => {
    const stream = new ClaudeContentStream();
    const events = [
      start(),
      delta(0, 'Before'),
      snapshot([text('Before')], 'first'),
      delta(2, 'Af'),
      snapshot([text('Before'), { type: 'tool_use' }, text('After')], 'full'),
    ];
    expect(project(events.flatMap((event) => stream.consume(event)))).toEqual([
      ['assistant:msg_test:0', { text: 'Before', status: 'done' }],
      ['assistant:msg_test:2', { text: 'After', status: 'done' }],
    ]);
  });

  test('keeps equal content in different native messages and consumes initial block content', () => {
    const stream = new ClaudeContentStream();
    const events = [
      start(),
      {
        type: 'stream_event',
        event: { type: 'content_block_start', index: 0, content_block: text('Answer') },
      },
      stop(0),
      snapshot([text('Answer')], 'first'),
      start('msg_second'),
      snapshot([text('Answer')], 'second', 'msg_second'),
    ];
    expect(project(events.flatMap((event) => stream.consume(event)))).toEqual([
      ['assistant:msg_test:0', { text: 'Answer', status: 'done' }],
      ['assistant:msg_second:0', { text: 'Answer', status: 'done' }],
    ]);
  });

  test('uses a stable fallback identity and rejects late deltas after message stop', () => {
    const stream = new ClaudeContentStream();
    const events = [
      delta(0, 'A'),
      delta(0, 'B'),
      { type: 'stream_event', event: { type: 'message_stop' } },
      delta(1, 'late'),
    ];
    expect(project(events.flatMap((event) => stream.consume(event)))).toEqual([
      ['assistant:claude-message-1:0', { text: 'AB', status: 'done' }],
    ]);
  });
});
