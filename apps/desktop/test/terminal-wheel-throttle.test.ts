import { expect, test } from 'bun:test';
import { TerminalWheelThrottle } from '../src/renderer/features/terminal/terminal-wheel-throttle';

function harness() {
  let now = 0;
  let available = true;
  let discarded = 0;
  let id = 0;
  const timers = new Map<number, { at: number; callback: () => void }>();
  const writes: Array<{ at: number; count: number }> = [];
  const throttle = new TerminalWheelThrottle({
    now: () => now,
    canSend: () => available,
    send: (count) => writes.push({ at: now, count }),
    discard: () => discarded++,
    schedule: (callback, delay) => {
      timers.set(++id, { at: now + delay, callback });
      return id as unknown as ReturnType<typeof setTimeout>;
    },
    cancel: (timer) => {
      timers.delete(timer as unknown as number);
    },
  });
  return {
    throttle,
    writes,
    setAvailable: (value: boolean) => {
      available = value;
    },
    discarded: () => discarded,
    advance(ms: number) {
      const end = now + ms;
      for (;;) {
        const next = [...timers].sort((a, b) => a[1].at - b[1].at)[0];
        if (!next || next[1].at > end) break;
        now = next[1].at;
        timers.delete(next[0]);
        next[1].callback();
      }
      now = end;
    },
  };
}

test('ordinary gestures remain immediate and preserve distance', () => {
  const h = harness();
  for (let i = 0; i < 20; i++) {
    h.throttle.offer(2, 1);
    h.advance(12);
  }
  expect(h.writes).toHaveLength(20);
  expect(h.writes.reduce((sum, x) => sum + x.count, 0)).toBe(40);
  expect(h.writes.every((x, i) => x.at === i * 12)).toBe(true);
});

test('bursts are bounded in size, rate, and post-gesture tail', () => {
  const h = harness();
  for (let i = 0; i < 120; i++) {
    h.throttle.offer(80, 1);
    h.advance(4);
  }
  const stoppedAt = 480;
  h.advance(1000);
  expect(h.writes.every((x) => x.count <= 8)).toBe(true);
  expect(h.writes.every((x, i) => !i || x.at - h.writes[i - 1]!.at >= 8)).toBe(true);
  expect(h.writes.at(-1)!.at - stoppedAt).toBeLessThanOrEqual(16);
});

test('reversal discards old distance without bypassing the interval', () => {
  const h = harness();
  h.throttle.offer(80, 1);
  h.advance(1);
  h.throttle.offer(2, -1);
  h.advance(7);
  expect(h.writes).toEqual([
    { at: 0, count: 8 },
    { at: 8, count: 2 },
  ]);
  expect(h.discarded()).toBe(2);
});

test('a blocked PTY cannot create a stale scroll backlog', () => {
  const h = harness();
  h.setAvailable(false);
  h.throttle.offer(80, 1);
  h.advance(64);
  h.setAvailable(true);
  h.advance(100);
  expect(h.writes).toEqual([]);
  h.throttle.offer(1, 1);
  expect(h.writes).toEqual([{ at: 164, count: 1 }]);
});

test('reset cancels pending work', () => {
  const h = harness();
  h.throttle.offer(80, 1);
  h.throttle.reset();
  h.advance(100);
  expect(h.writes).toEqual([{ at: 0, count: 8 }]);
});
