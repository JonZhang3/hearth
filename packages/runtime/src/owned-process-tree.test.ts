import { expect, test } from 'bun:test';
import { OwnedProcessTree } from './owned-process-tree';
import type { ProcessSample } from './resource-process-sampler';

const row = (pid: number, parentPid: number, startedAt = '100'): ProcessSample => ({
  pid,
  parentPid,
  startedAt,
  name: 'tool',
  cpuMs: 0,
  memory: 0,
});

test('owned descendants retain their identity after reparenting and discover new children', async () => {
  let rows = [row(10, 1), row(20, 10), row(30, 20), row(40, 1)];
  const tree = new OwnedProcessTree(10, async () => rows);
  await tree.initialize(() => true);
  expect((await tree.live()).map(({ pid }) => pid)).toEqual([10, 20, 30]);
  rows = [row(20, 1), row(30, 20), row(50, 30)];
  expect((await tree.live()).map(({ pid }) => pid)).toEqual([20, 30, 50]);
});

test('recycled PIDs and their descendants are excluded from cleanup', async () => {
  let rows = [row(10, 1), row(20, 10)];
  const tree = new OwnedProcessTree(10, async () => rows);
  await tree.initialize(() => true);
  rows = [row(10, 1, '200'), row(20, 1, '200'), row(30, 20, '201')];
  expect(await tree.live()).toEqual([]);
});

test('stale parent links do not claim children older than their parent', async () => {
  const tree = new OwnedProcessTree(10, async () => [row(10, 1, '200'), row(20, 10, '100')]);
  await tree.initialize(() => true);
  expect((await tree.live()).map(({ pid }) => pid)).toEqual([10]);
});

test('first shutdown cannot adopt a PID after its spawn handle has exited', async () => {
  const tree = new OwnedProcessTree(10, async () => [row(10, 1, '200'), row(20, 10, '201')]);
  await tree.initialize(() => false);
  expect(await tree.live()).toEqual([]);
  expect(tree.hasCapturedRoot).toBe(false);
});

test('exit during startup capture invalidates the sampled root', async () => {
  let alive = true;
  const tree = new OwnedProcessTree(10, async () => {
    alive = false;
    return [row(10, 1, '200')];
  });
  await tree.initialize(() => alive);
  expect(await tree.live()).toEqual([]);
});
