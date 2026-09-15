import { expect, test } from 'bun:test';
import { chatAnchorScrollTop, chatEndPadding, chatFollowOutputAfterScroll, chatShouldFollowOutput, chatShouldPinToBottom } from '../src/renderer/features/chat/chat-scroll';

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

test('completed Turns release temporary send-anchor space', () => {
  expect(chatEndPadding(600, 16, 116, false)).toBe(16);
});

test('bottom-follow remains active within the trailing threshold', () => {
  expect(chatShouldFollowOutput(1_000, 400, 600)).toBe(true);
  expect(chatShouldFollowOutput(1_000, 305, 600)).toBe(true);
  expect(chatShouldFollowOutput(1_000, 304, 600)).toBe(false);
});

test('any upward movement exits bottom-follow before leaving the trailing threshold', () => {
  expect(chatFollowOutputAfterScroll(true, 400, 1_000, 399, 600)).toBe(false);
  expect(chatFollowOutputAfterScroll(false, 399, 1_000, 400, 600)).toBe(true);
  expect(chatFollowOutputAfterScroll(true, 500, 1_000, 400, 600)).toBe(true);
});

test('history restoration takes priority over bottom-follow', () => {
  expect(chatShouldPinToBottom(true, false)).toBe(true);
  expect(chatShouldPinToBottom(true, true)).toBe(false);
  expect(chatShouldPinToBottom(false, false)).toBe(false);
});
