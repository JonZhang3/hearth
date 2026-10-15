import { expect, test } from 'bun:test';
import { scheduleDiffMount } from '../src/renderer/features/files/diff-mount-queue';

test('spreads mounts across frames and cancels pending disclosures before reopening', () => {
  const request = globalThis.requestAnimationFrame;
  const cancel = globalThis.cancelAnimationFrame;
  const frames = new Map<number, FrameRequestCallback>();
  let id = 0;
  globalThis.requestAnimationFrame = (callback) => {
    frames.set(++id, callback);
    return id;
  };
  globalThis.cancelAnimationFrame = (frame) => {
    frames.delete(frame);
  };
  const mounted: string[] = [];
  const advance = () => {
    const callbacks = [...frames.values()];
    frames.clear();
    callbacks.forEach((callback) => callback(0));
  };
  const cleanups: Array<() => void> = [];
  try {
    cleanups.push(scheduleDiffMount(() => mounted.push('first')));
    const cancelled = scheduleDiffMount(() => mounted.push('cancelled'));
    cleanups.push(
      cancelled,
      scheduleDiffMount(() => mounted.push('last')),
    );
    cancelled();
    advance();
    expect(mounted).toEqual(['first']);
    advance();
    expect(mounted).toEqual(['first']);
    advance();
    expect(mounted).toEqual(['first', 'last']);
    expect(frames.size).toBe(0);
    const closed = scheduleDiffMount(() => mounted.push('closed'));
    cleanups.push(closed);
    closed();
    expect(frames.size).toBe(0);
    cleanups.push(scheduleDiffMount(() => mounted.push('reopened')));
    advance();
    expect(mounted).toEqual(['first', 'last', 'reopened']);
  } finally {
    cleanups.forEach((cleanup) => cleanup());
    globalThis.requestAnimationFrame = request;
    globalThis.cancelAnimationFrame = cancel;
  }
});
