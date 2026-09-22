import { expect, test } from 'bun:test';
import { TerminalSessionIdSchema, type TerminalDataEvent } from '@hearth/contracts';

import {
  hasTerminalSequenceGap,
  TerminalOutputLifecycle,
  terminalEventsAfterSequence,
  waitForTerminalWritesParsed,
} from '../src/renderer/features/terminal/terminal-output-lifecycle';

const sessionId = TerminalSessionIdSchema.parse('00000000-0000-4000-8000-000000000001');

function dataEvent(sequence: number, data = String(sequence)): TerminalDataEvent {
  return {
    eventId: `event-${sequence}`,
    createdAt: '2026-08-29T00:00:00.000Z',
    type: 'terminal.data',
    sessionId,
    sequence,
    data,
    byteLength: data.length,
  };
}

test('clear invalidates an in-flight hydration and defers snapshot requests until its boundary closes', () => {
  const lifecycle = new TerminalOutputLifecycle();
  const staleHydration = lifecycle.beginHydration();

  const clearGeneration = lifecycle.beginClear();

  expect(staleHydration).toBeDefined();
  expect(lifecycle.isCurrent(staleHydration!)).toBeFalse();
  expect(lifecycle.isCurrent(clearGeneration)).toBeTrue();
  expect(lifecycle.requestHydration()).toBeFalse();
  expect(lifecycle.beginHydration()).toBeUndefined();
  expect(lifecycle.finishClear()).toBeTrue();
  expect(lifecycle.beginHydration()).toBeGreaterThan(clearGeneration);
});

test('a snapshot that resolves after clear starts cannot publish its stale payload', async () => {
  const lifecycle = new TerminalOutputLifecycle();
  const writes: string[] = [];
  let resolveSnapshot!: (value: string) => void;
  const snapshot = new Promise<string>((resolve) => {
    resolveSnapshot = resolve;
  });
  const generation = lifecycle.beginHydration();
  const hydration = snapshot.then((data) => {
    if (generation !== undefined && lifecycle.isCurrent(generation)) writes.push(data);
  });

  lifecycle.beginClear();
  resolveSnapshot('stale snapshot');
  await hydration;

  expect(writes).toEqual([]);
});

test('xterm write barrier settles behind an already accepted stale snapshot', async () => {
  const callbacks: Array<() => void> = [];
  const writes: string[] = [];
  const terminal = {
    write(data: string, callback: () => void) {
      writes.push(data);
      callbacks.push(callback);
    },
  };

  terminal.write('stale snapshot', () => undefined);
  const barrier = waitForTerminalWritesParsed(terminal);

  expect(writes).toEqual(['stale snapshot', '']);
  callbacks.shift()?.();
  callbacks.shift()?.();
  await barrier;
});

test('clear boundary deduplicates events and keeps only ordered survivors', () => {
  const survivors = terminalEventsAfterSequence(
    [[dataEvent(2, 'old')], [dataEvent(3, 'first'), dataEvent(3, 'duplicate'), dataEvent(4)]],
    2,
  );

  expect(survivors.map(({ sequence, data }) => [sequence, data])).toEqual([
    [3, 'duplicate'],
    [4, '4'],
  ]);
  expect(hasTerminalSequenceGap(survivors, 2)).toBeFalse();
  expect(hasTerminalSequenceGap([dataEvent(4)], 2)).toBeTrue();
});
