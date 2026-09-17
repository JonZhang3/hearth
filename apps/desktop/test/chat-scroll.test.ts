import { expect, test } from 'bun:test';
import { chatAnchorScrollTop, chatEndPadding, chatFollowOutputAfterScroll, chatMinimapKeyboardScrollTop, chatMinimapScrollTop, chatShouldFollowOutput, chatShouldPinToBottom } from '../src/renderer/features/chat/chat-scroll';

test('short and first messages use only the viewport area above the Composer', () => {
  const viewportHeight = 600;
  const composerHeight = 120;
  const availableHeight = viewportHeight - composerHeight;
  const padding = chatEndPadding(availableHeight, 16, 116);
  expect(padding).toBe(364);
  expect(116 + padding + composerHeight - viewportHeight).toBe(chatAnchorScrollTop(16));
  expect(chatEndPadding(availableHeight, 500, 600)).toBe(364);
  expect(600 + padding + composerHeight - viewportHeight).toBe(chatAnchorScrollTop(500));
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

test('minimap dragging preserves the pointer grab offset and clamps to the scroll range', () => {
  expect(chatMinimapScrollTop(40, 400, 80, 40, 2_600, 600)).toBe(0);
  expect(chatMinimapScrollTop(200, 400, 80, 40, 2_600, 600)).toBe(1_000);
  expect(chatMinimapScrollTop(500, 400, 80, 40, 2_600, 600)).toBe(2_000);
  expect(chatMinimapScrollTop(200, 400, 400, 200, 600, 600)).toBe(0);
});

test('minimap keyboard navigation uses line, page, and boundary steps', () => {
  expect(chatMinimapKeyboardScrollTop('ArrowUp', 20, 2_600, 600)).toBe(0);
  expect(chatMinimapKeyboardScrollTop('ArrowDown', 20, 2_600, 600)).toBe(60);
  expect(chatMinimapKeyboardScrollTop('PageUp', 1_000, 2_600, 600)).toBe(460);
  expect(chatMinimapKeyboardScrollTop('PageDown', 1_800, 2_600, 600)).toBe(2_000);
  expect(chatMinimapKeyboardScrollTop('Home', 1_000, 2_600, 600)).toBe(0);
  expect(chatMinimapKeyboardScrollTop('End', 1_000, 2_600, 600)).toBe(2_000);
  expect(chatMinimapKeyboardScrollTop('Enter', 1_000, 2_600, 600)).toBeUndefined();
});
