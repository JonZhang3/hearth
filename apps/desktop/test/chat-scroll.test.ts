import { expect, test } from 'bun:test';
import {
  canAnimateChatRowCollapse,
  chatFollowStep,
  chatSendScrollStep,
} from '../src/renderer/features/chat/chat-scroll';

test('turn collapse requires every newly visible survivor to be mounted', () => {
  const rows = ['header', 'tools', 'answer', 'next'].map((id) => ({ id }));
  const measurements = [
    { start: 24, end: 64 },
    { start: 64, end: 1064 },
    { start: 1064, end: 1264 },
    { start: 1264, end: 1464 },
  ];
  const removed = new Set(['tools']);
  const viewport = { scrollTop: 0, height: 400, totalHeight: 1600 };
  expect(
    canAnimateChatRowCollapse(rows, measurements, removed, new Set(['header', 'tools']), viewport),
  ).toBeFalse();
  expect(
    canAnimateChatRowCollapse(
      rows,
      measurements,
      removed,
      new Set(['header', 'answer', 'next']),
      viewport,
    ),
  ).toBeTrue();
  // A shrinking scroll range exposes rows above the old viewport as well.
  expect(
    canAnimateChatRowCollapse(rows, measurements, removed, new Set(['next']), {
      ...viewport,
      scrollTop: 1100,
    }),
  ).toBeFalse();
  expect(
    canAnimateChatRowCollapse(rows, measurements, removed, new Set(['answer', 'next']), {
      ...viewport,
      scrollTop: 1100,
    }),
  ).toBeTrue();
});

test('continuous following is monotonic and independent of display refresh rate', () => {
  const follow = (hz: number) => {
    let position = 0;
    for (let frame = 0; frame < hz / 2; frame++) {
      const next = chatFollowStep(position, 1000, 1000 / hz);
      expect(next).toBeGreaterThanOrEqual(position);
      expect(next).toBeLessThanOrEqual(1000);
      position = next;
    }
    return position;
  };
  expect(follow(60)).toBeCloseTo(follow(120), 6);
  expect(chatFollowStep(999.8, 1000, 16)).toBe(1000);
  expect(chatFollowStep(1000, 500, 16)).toBe(500);
});
import {
  chatAnchorScrollTop,
  chatClampScrollTop,
  chatDisclosureAnchorPlan,
  chatEndPadding,
  chatFollowOutputAfterScroll,
  chatInitialScrollOffset,
  chatMinimapKeyboardScrollTop,
  chatMinimapScrollTop,
  chatShouldFollowOutput,
  chatShouldPinToBottom,
} from '../src/renderer/features/chat/chat-scroll';

test('short and first messages use only the viewport area above the Composer', () => {
  const viewportHeight = 600;
  const composerHeight = 120;
  const availableHeight = viewportHeight - composerHeight;
  const padding = chatEndPadding(availableHeight, 24, 124);
  expect(padding).toBe(356);
  expect(124 + padding + composerHeight - viewportHeight).toBe(chatAnchorScrollTop(24));
  expect(chatEndPadding(availableHeight, 500, 600)).toBe(356);
  expect(600 + padding + composerHeight - viewportHeight).toBe(chatAnchorScrollTop(500));
});

test('streamed content consumes trailing space and long responses retain only the normal inset', () => {
  expect(chatEndPadding(600, 500, 900)).toBe(176);
  expect(chatEndPadding(600, 500, 1500)).toBe(24);
  expect(chatAnchorScrollTop(0)).toBe(0);
});

test('released anchors retain the standard timeline inset', () => {
  expect(chatEndPadding(600, 24, 124, false)).toBe(24);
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

test('a following Timeline starts from its final virtual range', () => {
  expect(chatInitialScrollOffset(true)).toBe(Number.MAX_SAFE_INTEGER);
  expect(chatInitialScrollOffset(false)).toBe(0);
});

test('collapsing a row outside the fold leaves the reading position untouched', () => {
  // Fully above the fold: the virtualizer compensates the size change itself.
  expect(
    chatDisclosureAnchorPlan({ rowStart: 0, rowEnd: 400, scrollTop: 400, clientHeight: 600 }),
  ).toEqual({ kind: 'none' });
  // Fully below the fold: nothing visible moves.
  expect(
    chatDisclosureAnchorPlan({ rowStart: 1_000, rowEnd: 1_400, scrollTop: 200, clientHeight: 600 }),
  ).toEqual({ kind: 'none' });
});

test('a collapse within one viewport glides and a longer one lands in a single step', () => {
  expect(
    chatDisclosureAnchorPlan({
      rowStart: 500,
      rowEnd: 3_500,
      scrollTop: 600,
      clientHeight: 600,
      savedOffset: 100,
    }),
  ).toEqual({ kind: 'glide', offset: 100 });
  // The row's own top stays at 500, so the travel is measured against the saved target of 600.
  expect(
    chatDisclosureAnchorPlan({
      rowStart: 500,
      rowEnd: 3_500,
      scrollTop: 1_200,
      clientHeight: 600,
      savedOffset: 100,
    }),
  ).toEqual({ kind: 'glide', offset: 100 });
  expect(
    chatDisclosureAnchorPlan({
      rowStart: 500,
      rowEnd: 3_500,
      scrollTop: 1_201,
      clientHeight: 600,
      savedOffset: 100,
    }),
  ).toEqual({ kind: 'jump', offset: 100 });
});

test('a collapse without a saved position holds the row where the reader left it', () => {
  // Including a heading parked below the viewport top, which yields a negative offset.
  expect(
    chatDisclosureAnchorPlan({ rowStart: 700, rowEnd: 3_500, scrollTop: 600, clientHeight: 600 }),
  ).toEqual({ kind: 'glide', offset: -100 });
  expect(
    chatDisclosureAnchorPlan({ rowStart: 500, rowEnd: 3_500, scrollTop: 2_000, clientHeight: 600 }),
  ).toEqual({ kind: 'glide', offset: 1_500 });
});

test('a saved position always wins over the deep scroll reading it required', () => {
  // Expanded at scrollTop 900 with the row starting at 1000 (offset -100, saved). The reader then
  // scrolls deep into the document to read it, landing at scrollTop 3000 before collapsing — this
  // is the ordinary way to read a long Plan, not a decision to abandon the saved position, so it
  // must never be discarded just because scrolling happened while the row was open.
  expect(
    chatDisclosureAnchorPlan({
      rowStart: 1_000,
      rowEnd: 4_000,
      scrollTop: 3_000,
      clientHeight: 600,
      savedOffset: -100,
    }),
  ).toEqual({ kind: 'jump', offset: -100 });
});

test('resolved anchors stay inside the range the collapsed content leaves behind', () => {
  expect(chatClampScrollTop(5_000, 1_200, 600)).toBe(600);
  expect(chatClampScrollTop(-40, 1_200, 600)).toBe(0);
  expect(chatClampScrollTop(400, 1_200, 600)).toBe(400);
  expect(chatClampScrollTop(100, 400, 600)).toBe(0);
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

import {
  chatShouldShowScrollToBottom,
  chatChildConsumesScroll,
} from '../src/renderer/features/chat/chat-scroll';

test('early tools consume send-anchor space gradually instead of collapsing the scroll range', () => {
  const viewport = 800;
  const composer = 200;
  const anchor = 1000;
  const ends = [1120, 1180, 1300, 1450, 1700];
  const offsets = ends.map(
    (end) => end + chatEndPadding(viewport - composer, anchor, end) + composer - viewport,
  );
  expect(offsets.slice(0, 4)).toEqual([976, 976, 976, 976]);
  expect(offsets[4]).toBeGreaterThan(976);
});

test('return-to-bottom stays available after a small manual scroll during streaming', () => {
  expect(chatFollowOutputAfterScroll(true, 400, 1000, 380, 600)).toBe(false);
  expect(chatShouldShowScrollToBottom(false, 1000, 380, 600)).toBe(true);
  expect(chatShouldShowScrollToBottom(false, 1010, 380, 600)).toBe(true);
  expect(chatShouldShowScrollToBottom(false, 1000, 399.6, 600)).toBe(false);
  expect(chatShouldShowScrollToBottom(true, 1200, 380, 600)).toBe(false);
});

test('nested scroll navigation stays local across node realms until its scroll range is exhausted', () => {
  const originalElement = globalThis.Element;
  const originalStyle = globalThis.getComputedStyle;
  class ScrollElement {
    nodeType = 1;
    ownerDocument = {
      defaultView: { getComputedStyle: (element: ScrollElement) => element.style },
    };
    parentElement: ScrollElement | null = null;
    scrollHeight = 400;
    clientHeight = 100;
    scrollTop = 100;
    style = { overflowY: 'auto', overscrollBehaviorY: 'auto' };
  }
  Object.assign(globalThis, {
    Element: class MainElement {},
    getComputedStyle: () => {
      throw new Error('Styles must be read from the presenting window.');
    },
  });
  try {
    const viewport = new ScrollElement();
    const child = new ScrollElement();
    child.parentElement = viewport;
    const target = new ScrollElement();
    target.scrollHeight = target.clientHeight;
    target.parentElement = child;
    const consumes = (delta?: number) =>
      chatChildConsumesScroll(
        target as unknown as EventTarget,
        viewport as unknown as HTMLElement,
        delta,
      );
    expect(consumes(-1)).toBe(true);
    expect(consumes(1)).toBe(true);
    expect(consumes()).toBe(true);
    child.scrollTop = 0;
    expect(consumes(-1)).toBe(false);
    child.scrollTop = 300;
    expect(consumes(1)).toBe(false);
    child.style.overscrollBehaviorY = 'contain';
    expect(consumes(1)).toBe(true);
    child.style.overflowY = 'hidden';
    expect(consumes()).toBe(false);
    expect(
      chatChildConsumesScroll(
        viewport as unknown as EventTarget,
        viewport as unknown as HTMLElement,
        -1,
      ),
    ).toBe(false);
  } finally {
    Object.assign(globalThis, { Element: originalElement, getComputedStyle: originalStyle });
  }
});

test('following terminates when the browser rounds each scroll write to whole pixels', () => {
  for (const hz of [60, 120, 240]) {
    let position = 990;
    for (let frame = 0; frame < hz; frame++)
      position = Math.round(chatFollowStep(position, 1000, 1000 / hz));
    expect(position).toBe(1000);
  }
});

test('send scrolling has intermediate frames and settles exactly at 300ms', () => {
  for (const hz of [60, 120, 240]) {
    let previous = 100;
    for (let frame = 0; frame <= hz; frame++) {
      const next = chatSendScrollStep(100, 1000, (frame * 1000) / hz);
      expect(next).toBeGreaterThanOrEqual(previous);
      expect(next).toBeLessThanOrEqual(1000);
      previous = next;
    }
    expect(previous).toBe(1000);
  }
  expect(chatSendScrollStep(100, 1000, 150)).toBe(887.5);
  expect(chatSendScrollStep(100, 100, 150)).toBe(100);
  expect(chatSendScrollStep(1000, 100, 300)).toBe(100);
});
