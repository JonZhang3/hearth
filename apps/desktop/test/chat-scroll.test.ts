import { expect, test } from 'bun:test';
import { chatAnchorScrollTop, chatEndPadding } from '../src/renderer/features/chat/chat-scroll';

test('short and first messages can reach the inset without an extra empty viewport', () => {
  const padding = chatEndPadding(600, 16, 116);
  expect(padding).toBe(484);
  expect(116 + padding - 600).toBe(chatAnchorScrollTop(16));
  expect(chatEndPadding(600, 500, 600)).toBe(484);
  expect(600 + padding - 600).toBe(chatAnchorScrollTop(500));
});

test('streamed content consumes trailing space and long responses retain only the normal inset', () => {
  expect(chatEndPadding(600, 500, 900)).toBe(184);
  expect(chatEndPadding(600, 500, 1500)).toBe(16);
  expect(chatAnchorScrollTop(0)).toBe(0);
});
