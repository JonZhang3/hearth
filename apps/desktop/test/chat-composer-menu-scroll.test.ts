import { expect, test } from 'bun:test';
import { composerMenuScrollTop } from '../src/renderer/features/chat/chat-composer-menu-scroll';

test('scrolls a row above the lower fade rather than merely into the viewport', () => {
  expect(
    composerMenuScrollTop({
      scrollTop: 0,
      viewportHeight: 240,
      scrollHeight: 1000,
      itemTop: 215,
      itemHeight: 40,
      fade: 24,
    }),
  ).toBe(39);
});

test('scrolls upward past the upper fade and clamps first and last rows', () => {
  expect(
    composerMenuScrollTop({
      scrollTop: 100,
      viewportHeight: 240,
      scrollHeight: 1000,
      itemTop: 110,
      itemHeight: 40,
      fade: 24,
    }),
  ).toBe(86);
  expect(
    composerMenuScrollTop({
      scrollTop: 100,
      viewportHeight: 240,
      scrollHeight: 1000,
      itemTop: 4,
      itemHeight: 40,
      fade: 24,
    }),
  ).toBe(0);
  expect(
    composerMenuScrollTop({
      scrollTop: 700,
      viewportHeight: 240,
      scrollHeight: 1000,
      itemTop: 956,
      itemHeight: 40,
      fade: 24,
    }),
  ).toBe(760);
});

test('keeps fully visible rows stable and avoids scrolling short lists', () => {
  expect(
    composerMenuScrollTop({
      scrollTop: 100,
      viewportHeight: 240,
      scrollHeight: 1000,
      itemTop: 160,
      itemHeight: 40,
      fade: 24,
    }),
  ).toBe(100);
  expect(
    composerMenuScrollTop({
      scrollTop: 0,
      viewportHeight: 200,
      scrollHeight: 100,
      itemTop: 55,
      itemHeight: 40,
      fade: 24,
    }),
  ).toBe(0);
});

test('reduces the inset when a narrow viewport cannot fit both fades', () => {
  expect(
    composerMenuScrollTop({
      scrollTop: 0,
      viewportHeight: 50,
      scrollHeight: 1000,
      itemTop: 50,
      itemHeight: 40,
      fade: 24,
    }),
  ).toBe(45);
});

test('keeps the active row above an overlapping Composer', () => {
  expect(
    composerMenuScrollTop({
      scrollTop: 100,
      viewportHeight: 240,
      scrollHeight: 1000,
      itemTop: 285,
      itemHeight: 32,
      fade: 24,
      bottomOcclusion: 17,
    }),
  ).toBe(118);
});
