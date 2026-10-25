import { expect, test } from 'bun:test';
import { StartupTasks } from './startup-tasks';
import { needsStartupEnvironment } from './startup-environment';

const wait = (ms = 10) => new Promise<void>((resolve) => setTimeout(resolve, ms));

test('optional startup tasks wait for readiness and serialize duplicate notifications', async () => {
  const calls: string[] = [];
  let release!: () => void;
  const barrier = new Promise<void>((resolve) => {
    release = resolve;
  });
  const tasks = new StartupTasks(
    [
      async () => {
        calls.push('first');
        await barrier;
        calls.push('finished');
      },
      async () => {
        calls.push('second');
      },
    ],
    0,
  );
  await wait();
  expect(calls).toEqual([]);
  tasks.ready();
  tasks.ready();
  await wait();
  expect(calls).toEqual(['first']);
  release();
  await wait();
  expect(calls).toEqual(['first', 'finished', 'second']);
  await tasks.close();
});

test('shutdown cancels pending and in-flight optional work without starting the next task', async () => {
  let calls = 0;
  const pending = new StartupTasks(
    [
      async () => {
        calls++;
      },
    ],
    100,
  );
  pending.ready();
  await pending.close();
  await wait();
  expect(calls).toBe(0);
  const running = new StartupTasks(
    [
      async (signal) => {
        calls++;
        await new Promise<void>((resolve) =>
          signal.addEventListener('abort', () => resolve(), { once: true }),
        );
      },
      async () => {
        calls++;
      },
    ],
    0,
  );
  running.ready();
  await wait();
  await running.close();
  running.ready();
  await wait();
  expect(calls).toBe(1);
});

test('a failed maintenance task does not block independent maintenance', async () => {
  let errors = 0;
  let completed = false;
  const tasks = new StartupTasks(
    [
      async () => {
        throw new Error('failure');
      },
      async () => {
        completed = true;
      },
    ],
    0,
    () => {
      errors++;
    },
  );
  tasks.ready();
  await wait();
  await tasks.close();
  expect(errors).toBe(1);
  expect(completed).toBe(true);
});

test('workbench reads do not wait for tool discovery while execution does', () => {
  for (const method of [
    'project.list',
    'workspaceSession.get',
    'applicationSession.get',
    'script.runs.list',
    'provider.list',
    'chat.thread.get',
  ])
    expect(needsStartupEnvironment(method)).toBe(false);
  for (const method of [
    'git.status',
    'chat.turn.start',
    'provider.refresh',
    'script.run',
    'project.clone',
  ])
    expect(needsStartupEnvironment(method)).toBe(true);
});
