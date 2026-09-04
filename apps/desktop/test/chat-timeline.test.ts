import { describe, expect, test } from 'bun:test';
import { buildChatTimeline } from '../src/renderer/features/chat/chat-timeline';

describe('Chat Timeline', () => {
  test('groups adjacent tool calls from the same Turn and keeps chronological order', () => {
    const snapshot = {
      messages: [{ id: 'm1', role: 'assistant', content: 'done', status: 'completed', createdAt: '2026-01-01T00:00:03.000Z', updatedAt: '2026-01-01T00:00:03.000Z' }],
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
      messages: [{ id: 'm1', role: 'assistant', ordinal: 2, content: 'done', status: 'completed', createdAt: '2026-01-01T00:00:01.000Z', updatedAt: '2026-01-01T00:00:01.000Z' }],
      activities: [{ id: 'a1', kind: 'tool', ordinal: 1, turnId: 'turn-1', createdAt: '2026-01-01T00:00:03.000Z' }],
    } as any;

    expect(buildChatTimeline(snapshot).map(({ type }) => type)).toEqual(['tool-group', 'message']);
  });
});
