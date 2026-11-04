import { expect, test } from 'bun:test';
import { TerminalOperationQueue } from './terminal-operation-queue';

test('terminal operation queue keeps output arriving during clear after the clear boundary', async () => {
  const queue = new TerminalOperationQueue();
  const operations: string[] = [];
  let releasePriorOutput!: () => void;
  const priorOutputBlocked = new Promise<void>((resolve) => {
    releasePriorOutput = resolve;
  });

  queue.enqueue(async () => {
    await priorOutputBlocked;
    operations.push('before');
  });
  const clear = queue.run(() => {
    operations.push('clear');
    return 1;
  });
  queue.enqueue(() => {
    operations.push('after');
  });

  releasePriorOutput();
  expect(await clear).toBe(1);
  await queue.run(() => undefined);
  expect(operations).toEqual(['before', 'clear', 'after']);
});

test('terminal snapshot and clear observe one output sequence boundary', async () => {
  const queue = new TerminalOperationQueue();
  const retained: string[] = [];

  queue.enqueue(() => {
    retained.push('before');
  });
  const snapshot = queue.run(() => retained.join(','));
  const clear = queue.run(() => {
    retained.length = 0;
  });
  queue.enqueue(() => {
    retained.push('after');
  });

  expect(await snapshot).toBe('before');
  await clear;
  await queue.run(() => undefined);
  expect(retained).toEqual(['after']);
});

test('terminal exit runs after every output chunk observed before it', async () => {
  const queue = new TerminalOperationQueue();
  const operations: string[] = [];
  let releaseOutput!: () => void;
  const outputBlocked = new Promise<void>((resolve) => {
    releaseOutput = resolve;
  });

  queue.enqueue(async () => {
    await outputBlocked;
    operations.push('final-output');
  });
  queue.enqueue(() => {
    operations.push('exit');
  });

  releaseOutput();
  await queue.run(() => undefined);
  expect(operations).toEqual(['final-output', 'exit']);
});

test('output batches cannot cross snapshot, clear, resize, or exit operations', async () => {
  const queue = new TerminalOperationQueue();
  const operations: string[] = [];
  const apply = async (data: string) => {
    operations.push(data);
  };
  for (const boundary of ['snapshot', 'clear', 'resize', 'exit']) {
    queue.enqueueOutput('a', 1, apply);
    queue.enqueueOutput('b', 1, apply);
    queue.enqueue(() => {
      operations.push(boundary);
    });
  }
  queue.enqueueOutput('last', 4, apply);
  await queue.run(() => undefined);
  expect(operations).toEqual([
    'ab',
    'snapshot',
    'ab',
    'clear',
    'ab',
    'resize',
    'ab',
    'exit',
    'last',
  ]);
});
