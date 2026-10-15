import { describe, expect, test } from 'bun:test';
import {
  splitTerminalInput,
  TerminalInputQueue,
} from '../src/renderer/features/terminal/terminal-input';

describe('Terminal input', () => {
  test('splits large UTF-8 input without breaking Unicode code points', () => {
    const input = `${'a'.repeat(64 * 1024 - 2)}你🙂`;
    const chunks = splitTerminalInput(input);
    expect(chunks.join('')).toBe(input);
    expect(chunks).toHaveLength(2);
    expect(new TextEncoder().encode(chunks[0]).byteLength).toBeLessThanOrEqual(64 * 1024);
    expect(new TextEncoder().encode(chunks[1]).byteLength).toBeLessThanOrEqual(64 * 1024);
  });
});

describe('Terminal input queue', () => {
  test('coalesces reports accumulated behind an in-flight write in byte order', async () => {
    const writes: string[] = [];
    let release!: () => void;
    const blocked = new Promise<void>((resolve) => {
      release = resolve;
    });
    const queue = new TerminalInputQueue(
      async (_id, data) => {
        writes.push(data);
        if (writes.length === 1) await blocked;
      },
      () => true,
      () => {},
    );
    queue.enqueue('one', 'first');
    await Promise.resolve();
    for (let i = 0; i < 100; i++) queue.enqueue('one', '\x1b[<64;1;1M');
    queue.enqueue('one', 'last');
    release();
    await queue.waitForDrain();
    expect(writes).toEqual(['first', '\x1b[<64;1;1M'.repeat(100) + 'last']);
  });

  test('drops stale input and never merges sessions', async () => {
    const writes: string[] = [];
    let active = 'one';
    const queue = new TerminalInputQueue(
      async (id, data) => {
        writes.push(id + data);
      },
      (id) => id === active,
      () => {},
    );
    queue.enqueue('one', 'stale');
    active = 'two';
    queue.enqueue('two', 'current');
    await queue.waitForDrain();
    expect(writes).toEqual(['twocurrent']);
  });

  test('keeps Unicode batches within the IPC byte limit', async () => {
    const writes: string[] = [];
    const queue = new TerminalInputQueue(
      async (_id, data) => {
        writes.push(data);
      },
      () => true,
      () => {},
    );
    const data = '🙂'.repeat(20_000);
    queue.enqueue('one', data);
    await queue.waitForDrain();
    expect(writes.join('')).toBe(data);
    expect(writes.every((part) => new TextEncoder().encode(part).length <= 65536)).toBe(true);
  });

  test('does not retry uncertain input and allows fresh user input after failure', async () => {
    const errors: unknown[] = [];
    let fail = true;
    const writes: string[] = [];
    const queue = new TerminalInputQueue(
      async (_id, data) => {
        if (fail) throw new Error('offline');
        writes.push(data);
      },
      () => true,
      (_id, error) => errors.push(error),
    );
    queue.enqueue('one', 'old');
    await queue.waitForDrain();
    fail = false;
    queue.enqueue('one', 'new');
    await queue.waitForDrain();
    expect(errors).toHaveLength(1);
    expect(writes).toEqual(['new']);
  });
});

test('pipelines four ordered batches and waits for all acknowledgments', async () => {
  const writes: string[] = [];
  const completions: Array<() => void> = [];
  const queue = new TerminalInputQueue(
    (_id, data) => {
      writes.push(data);
      return new Promise<void>((resolve) => completions.push(resolve));
    },
    () => true,
    () => {},
    4,
  );
  for (let i = 0; i < 6; i++) queue.enqueue('one', String(i).repeat(65536));
  await Promise.resolve();
  expect(writes.map((data) => data[0])).toEqual(['0', '1', '2', '3']);
  let drained = false;
  const finished = queue.waitForDrain().then(() => {
    drained = true;
  });
  completions[2]!();
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(writes.map((data) => data[0])).toEqual(['0', '1', '2', '3', '4']);
  expect(drained).toBe(false);
  completions[0]!();
  completions[1]!();
  completions[3]!();
  completions[4]!();
  await new Promise((resolve) => setTimeout(resolve, 0));
  completions[5]!();
  await finished;
  expect(drained).toBe(true);
});

test('transient scrolling yields to typing and never queues behind a pending RPC', async () => {
  const writes: string[] = [];
  let release!: () => void;
  const blocked = new Promise<void>((resolve) => {
    release = resolve;
  });
  const queue = new TerminalInputQueue(
    async (_id, data) => {
      writes.push(data);
      if (writes.length === 1) await blocked;
    },
    () => true,
    () => {},
  );
  queue.enqueueTransient('one', 'obsolete-wheel');
  queue.discardTransient();
  queue.enqueue('one', 'typing');
  queue.enqueueTransient('one', 'wheel-behind-key');
  await Promise.resolve();
  expect(queue.canAcceptTransient()).toBe(false);
  queue.enqueueTransient('one', 'wheel-behind-rpc');
  release();
  await queue.waitForDrain();
  expect(writes).toEqual(['typing']);
  expect(queue.canAcceptTransient()).toBe(true);
  queue.enqueueTransient('one', 'fresh-wheel');
  await queue.waitForDrain();
  expect(writes).toEqual(['typing', 'fresh-wheel']);
});
