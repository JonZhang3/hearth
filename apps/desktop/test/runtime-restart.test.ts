import { describe, expect, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import { restartManagedRuntime, ResourceManagementQueue } from '../src/main/runtime-restart';

describe('Runtime management restart', () => {
  function fixture(graceful = true) {
    const calls: string[] = [];
    const child = Object.assign(new EventEmitter(), {
      pid: 123,
      kill: () => {
        calls.push('graceful');
        if (graceful) child.emit('exit');
      },
    });
    return {
      calls,
      options: {
        child,
        flush: async () => {
          calls.push('flush');
        },
        owns: () => true,
        forceKill: () => {
          calls.push('force');
          child.emit('exit');
        },
        quitting: () => false,
        start: () => {
          calls.push('start');
        },
        ready: async () => {
          calls.push('ready');
          return 'new-runtime';
        },
        gracefulTimeout: 5,
        forceTimeout: 5,
      },
    };
  }
  test('flushes and stops before replacement, and waits for ready', async () => {
    const { calls, options } = fixture();
    expect(await restartManagedRuntime(options)).toEqual({ runtimeInstanceId: 'new-runtime' });
    expect(calls).toEqual(['flush', 'graceful', 'start', 'ready']);
  });
  test('force kills a wedged owned process before relaunch', async () => {
    const { calls, options } = fixture(false);
    await restartManagedRuntime(options);
    expect(calls).toEqual(['flush', 'graceful', 'force', 'start', 'ready']);
  });
  test('does not start a replacement when exit cannot be confirmed', async () => {
    const { calls, options } = fixture(false);
    options.forceKill = () => {
      calls.push('force');
    };
    await expect(restartManagedRuntime(options)).rejects.toThrow('did not stop');
    expect(calls).not.toContain('start');
  });
  test('application quit wins over manual restart', async () => {
    const { calls, options } = fixture();
    options.quitting = () => true;
    await expect(restartManagedRuntime(options)).rejects.toThrow('shutting down');
    expect(calls).not.toContain('start');
  });
  test('reports replacement readiness failures', async () => {
    const { options } = fixture();
    options.ready = async () => {
      throw new Error('launch failed');
    };
    await expect(restartManagedRuntime(options)).rejects.toThrow('launch failed');
  });
  test('observes exit while preparing forced cleanup without waiting for a second exit', async () => {
    const { calls, options } = fixture(false);
    options.owns = () => false;
    await restartManagedRuntime({
      ...options,
      prepareForceKill: async () => {
        options.child.emit('exit');
      },
    });
    expect(calls).toEqual(['flush', 'start', 'ready']);
  });
});

test('management coalesces duplicate requests, rejects conflicts and allows retry after failure', async () => {
  const queue = new ResourceManagementQueue();
  let reject!: (error: Error) => void;
  const first = queue.run(
    'restart',
    () =>
      new Promise<void>((_, fail) => {
        reject = fail;
      }),
  );
  expect(
    queue.run('restart', async () => {
      throw new Error('must not run');
    }),
  ).toBe(first);
  await expect(queue.run('terminate', async () => {})).rejects.toThrow('already in progress');
  reject(new Error('failed restart'));
  await expect(first).rejects.toThrow('failed restart');
  expect(await queue.run('terminate', async () => 2)).toBe(2);
});
