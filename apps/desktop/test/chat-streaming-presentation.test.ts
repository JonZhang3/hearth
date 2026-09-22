import { expect, test } from 'bun:test';
import { chatStreamingBatchProgress } from '../src/renderer/features/chat/chat-streaming-presentation';

test('new batches keep their own reveal window without inheriting an old deadline', () => {
  expect(chatStreamingBatchProgress(180, 90)).toBe(90);
  expect(chatStreamingBatchProgress(180, 180) + chatStreamingBatchProgress(180, 20)).toBe(200);
  expect(chatStreamingBatchProgress(180, 300)).toBe(180);
});
import {
  CHAT_STREAMING_PRESENTATION_DEADLINE_MS,
  CHAT_STREAMING_PRESENTATION_INTERVAL_MS,
  appendChatGraphemeBoundaries,
  chatGraphemeBoundaries,
  chatStreamingRevealBudget,
} from '../src/renderer/features/chat/chat-streaming-presentation';

test('streaming presentation segments emoji and combining text as graphemes', () => {
  const content = 'Á👨‍👩‍👧‍👦世';
  const boundaries = chatGraphemeBoundaries(content);
  expect(boundaries.map((end, index) => content.slice(boundaries[index - 1] ?? 0, end))).toEqual([
    'Á',
    '👨‍👩‍👧‍👦',
    '世',
  ]);
});

test('streaming presentation resegments only the mutable final grapheme', () => {
  const previous = 'ab👨';
  const content = `${previous}\u200d👩`;
  expect(appendChatGraphemeBoundaries(previous, chatGraphemeBoundaries(previous), content)).toEqual(
    chatGraphemeBoundaries(content),
  );
});

test('streaming presentation drains every backlog within the configured deadline', () => {
  for (const backlog of [1, 12, 120, 2_048]) {
    let remaining = backlog;
    for (
      let elapsed = 0;
      elapsed < CHAT_STREAMING_PRESENTATION_DEADLINE_MS && remaining > 0;
      elapsed += CHAT_STREAMING_PRESENTATION_INTERVAL_MS
    ) {
      remaining -= chatStreamingRevealBudget(
        remaining,
        CHAT_STREAMING_PRESENTATION_DEADLINE_MS - elapsed,
      );
    }
    expect(remaining).toBeLessThanOrEqual(0);
  }
});
