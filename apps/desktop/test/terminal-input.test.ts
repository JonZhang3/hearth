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
