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

test('terminal operation queue continues after a failed operation', async () => {
  const queue = new TerminalOperationQueue();
  await expect(
    queue.run(() => {
      throw new Error('failed');
    }),
  ).rejects.toThrow('failed');
  await expect(queue.run(() => 'continued')).resolves.toBe('continued');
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

test('coalesces pending output with exact byte accounting', async () => {
  const queue = new TerminalOperationQueue();
  const batches: Array<[string, number]> = [];
  const apply = async (data: string, bytes: number) => {
    batches.push([data, bytes]);
  };
  queue.enqueueOutput('你', 3, apply);
  queue.enqueueOutput('🙂', 4, apply);
  await queue.run(() => undefined);
  expect(batches).toEqual([['你🙂', 7]]);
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

test('does not mutate an in-flight batch and limits queued batch size', async () => {
  const queue = new TerminalOperationQueue();
  const batches: string[] = [];
  let release!: () => void;
  const blocked = new Promise<void>((resolve) => {
    release = resolve;
  });
  const apply = async (data: string) => {
    batches.push(data);
    if (batches.length === 1) await blocked;
  };
  queue.enqueueOutput('first', 5, apply);
  await Promise.resolve();
  queue.enqueueOutput('x'.repeat(65536), 65536, apply);
  queue.enqueueOutput('a', 1, apply);
  queue.enqueueOutput('b', 1, apply);
  release();
  await queue.run(() => undefined);
  expect(batches).toEqual(['first', 'x'.repeat(65536), 'ab']);
});

test('output parsing failure does not block later batches', async () => {
  const queue = new TerminalOperationQueue();
  const batches: string[] = [];
  queue.enqueueOutput('bad', 3, async () => {
    throw new Error('parse failed');
  });
  queue.enqueue(() => undefined);
  queue.enqueueOutput('good', 4, async (data) => {
    batches.push(data);
  });
  await queue.run(() => undefined);
  expect(batches).toEqual(['good']);
});

test('bounds a large producer chunk without splitting Unicode or losing reservations', async () => {
  const queue = new TerminalOperationQueue();
  const data = '🙂'.repeat(40000);
  const batches: Array<{ data: string; bytes: number }> = [];
  queue.enqueueOutput(data, Buffer.byteLength(data), async (data, bytes) => {
    batches.push({ data, bytes });
  });
  await queue.run(() => undefined);
  expect(batches.map((batch) => batch.data).join('')).toBe(data);
  expect(batches.every((batch) => batch.bytes <= 65536)).toBe(true);
  expect(batches.reduce((sum, batch) => sum + batch.bytes, 0)).toBe(Buffer.byteLength(data));
});
