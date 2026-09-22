import { describe, expect, test } from 'bun:test';

import { createScrollbarActivity } from '../src/renderer/theme/scrollbar-activity';

/** Advances the same monotonic clock used by the activity scheduler without real-time sleeps. */
function testClock() {
  let now = 0;
  let nextId = 0;
  let scheduled = 0;
  const timers = new Map<number, { deadline: number; callback: () => void }>();
  const clock = {
    performance: { now: () => now } as Performance,
    setTimeout(callback: TimerHandler, delay = 0): number {
      const id = ++nextId;
      scheduled++;
      timers.set(id, { deadline: now + delay, callback: callback as () => void });
      return id;
    },
    clearTimeout(id?: number): void {
      if (id !== undefined) timers.delete(id);
    },
  };
  return {
    clock,
    timers,
    get scheduled() {
      return scheduled;
    },
    advance(milliseconds: number): void {
      const end = now + milliseconds;
      while (true) {
        const next = [...timers].sort((a, b) => a[1].deadline - b[1].deadline)[0];
        if (!next || next[1].deadline > end) break;
        now = next[1].deadline;
        timers.delete(next[0]);
        next[1].callback();
      }
      now = end;
    },
  };
}

/** Counts actual attribute writes so the test detects redundant hot-path DOM mutations. */
function surface() {
  let writes = 0;
  const dataset = new Proxy({} as DOMStringMap, {
    set(target, key, value) {
      writes++;
      return Reflect.set(target, key, value);
    },
    deleteProperty(target, key) {
      writes++;
      return Reflect.deleteProperty(target, key);
    },
  });
  const element = { dataset, isConnected: true } as HTMLElement;
  return {
    element,
    get writes() {
      return writes;
    },
  };
}

describe('Scrollbar activity hot path', () => {
  test('a burst writes one attribute and allocates one timer', () => {
    const time = testClock();
    const activity = createScrollbarActivity(time.clock);
    const target = surface();
    for (let index = 0; index < 1000; index++) activity.mark(target.element);
    expect(target.writes).toBe(1);
    expect(time.scheduled).toBe(1);
    time.advance(800);
    expect(target.element.dataset.scrollbarActive).toBeUndefined();
    expect(target.writes).toBe(2);
    expect(time.timers.size).toBe(0);
  });

  test('later activity extends the deadline without replacing the pending timer', () => {
    const time = testClock();
    const activity = createScrollbarActivity(time.clock);
    const target = surface();
    activity.mark(target.element);
    time.advance(700);
    activity.mark(target.element);
    expect(time.scheduled).toBe(1);
    time.advance(799);
    expect(target.element.dataset.scrollbarActive).toBe('true');
    expect(target.writes).toBe(1);
    time.advance(1);
    expect(target.element.dataset.scrollbarActive).toBeUndefined();
    expect(time.timers.size).toBe(0);
  });

  test('nested or independent surfaces expire separately on one scheduler', () => {
    const time = testClock();
    const activity = createScrollbarActivity(time.clock);
    const parent = surface();
    const child = surface();
    activity.mark(parent.element);
    time.advance(300);
    activity.mark(child.element);
    expect(time.timers.size).toBe(1);
    time.advance(500);
    expect(parent.element.dataset.scrollbarActive).toBeUndefined();
    expect(child.element.dataset.scrollbarActive).toBe('true');
    time.advance(300);
    expect(child.element.dataset.scrollbarActive).toBeUndefined();
  });

  test('releases detached surfaces at cleanup and ignores subsequent detached events', () => {
    const time = testClock();
    const activity = createScrollbarActivity(time.clock);
    const target = surface();
    activity.mark(target.element);
    time.advance(700);
    activity.mark(target.element);
    Object.defineProperty(target.element, 'isConnected', { value: false });
    time.advance(100);
    expect(target.element.dataset.scrollbarActive).toBeUndefined();
    activity.mark(target.element);
    expect(time.timers.size).toBe(0);
    expect(target.writes).toBe(2);
  });

  test('unmount or preference change clears every attribute and pending callback', () => {
    const time = testClock();
    const activity = createScrollbarActivity(time.clock);
    const targets = [surface(), surface()];
    targets.forEach((target) => activity.mark(target.element));
    activity.dispose();
    activity.dispose();
    time.advance(1600);
    expect(time.timers.size).toBe(0);
    targets.forEach((target) => {
      expect(target.element.dataset.scrollbarActive).toBeUndefined();
      expect(target.writes).toBe(2);
    });
  });
});
