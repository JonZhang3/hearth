import { afterEach, expect, jest, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import type { BrowserWindow, Rectangle } from 'electron';
import { animateWindowBounds } from '../src/main/window-bounds-animation';

class Window extends EventEmitter {
  bounds: Rectangle = { x: 100, y: 80, width: 1000, height: 800 };
  writes: Rectangle[] = [];
  destroyed = false;
  getBounds() {
    return { ...this.bounds };
  }
  setBounds(bounds: Rectangle) {
    this.bounds = bounds;
    this.writes.push(bounds);
    this.emit('resize');
  }
  isDestroyed() {
    return this.destroyed;
  }
  isFullScreen() {
    return false;
  }
  isMaximized() {
    return false;
  }
}
afterEach(() => jest.useRealTimers());
function setup() {
  jest.useFakeTimers();
  const window = new Window();
  let finished = 0;
  const target = { x: 100, y: 80, width: 440, height: 800 };
  const stop = animateWindowBounds(window as unknown as BrowserWindow, target, () => finished++);
  return { window, target, stop, finished: () => finished };
}
test('fallback produces intermediate frames and finishes at exact bounds without changing height', () => {
  const { window, target, finished } = setup();
  jest.advanceTimersByTime(64);
  expect(window.bounds.width).toBeLessThan(1000);
  expect(window.bounds.width).toBeGreaterThan(440);
  jest.advanceTimersByTime(160);
  expect(window.bounds).toEqual(target);
  expect(window.writes.every((frame) => frame.height === 800 && frame.y === 80)).toBe(true);
  expect(finished()).toBe(1);
  expect(window.listenerCount('resize')).toBe(0);
});
for (const event of ['will-move', 'will-resize', 'closed', 'minimize']) {
  test(`fallback stops on ${event} without later overwriting the window`, () => {
    const { window, finished } = setup();
    jest.advanceTimersByTime(32);
    window.emit(event);
    const count = window.writes.length;
    jest.advanceTimersByTime(300);
    expect(window.writes.length).toBe(count);
    expect(finished()).toBe(1);
  });
}
test('external size changes cancel the animation on platforms without will-resize', () => {
  const { window, finished } = setup();
  jest.advanceTimersByTime(32);
  window.bounds = { x: 200, y: 100, width: 900, height: 600 };
  window.emit('resize');
  jest.advanceTimersByTime(300);
  expect(window.bounds).toEqual({ x: 200, y: 100, width: 900, height: 600 });
  expect(finished()).toBe(1);
});
test('explicit cancellation is idempotent', () => {
  const { stop, finished } = setup();
  stop();
  stop();
  jest.advanceTimersByTime(300);
  expect(finished()).toBe(1);
});
