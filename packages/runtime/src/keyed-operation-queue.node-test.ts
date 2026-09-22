import { strict as assert } from 'node:assert';
import test from 'node:test';
import { KeyedOperationQueue } from './keyed-operation-queue.ts';

function deferred(): { promise: Promise<void>; resolve: () => void } {
  let resolve!: () => void;
  const promise = new Promise<void>((resolvePromise) => {
    resolve = resolvePromise;
  });
  return { promise, resolve };
}

test('serializes operations for the same key', async () => {
  const queue = new KeyedOperationQueue<string>();
  const release = deferred();
  const order: string[] = [];
  const first = queue.enqueue('project', async () => {
    order.push('first:start');
    await release.promise;
    order.push('first:end');
  });
  const second = queue.enqueue('project', () => {
    order.push('second');
  });
  await new Promise<void>((resolve) => setImmediate(resolve));
  assert.deepEqual(order, ['first:start']);

  release.resolve();
  await Promise.all([first, second]);
  assert.deepEqual(order, ['first:start', 'first:end', 'second']);
});

test('allows independent keys to proceed concurrently', async () => {
  const queue = new KeyedOperationQueue<string>();
  const release = deferred();
  const entered = new Set<string>();
  const first = queue.enqueue('first', async () => {
    entered.add('first');
    await release.promise;
  });
  const second = queue.enqueue('second', async () => {
    entered.add('second');
    await release.promise;
  });
  await new Promise<void>((resolve) => setImmediate(resolve));
  assert.deepEqual(entered, new Set(['first', 'second']));
  release.resolve();
  await Promise.all([first, second]);
});

test('continues a key after an operation fails', async () => {
  const queue = new KeyedOperationQueue<string>();
  const failed = queue.enqueue('project', () => {
    throw new Error('failed');
  });
  const recovered = queue.enqueue('project', () => 'recovered');
  await assert.rejects(failed, /failed/);
  assert.equal(await recovered, 'recovered');
});
