import { describe, expect, test } from 'bun:test';
import { ProviderInstanceConfigSchema } from '@hearth/contracts';
import { OpenCodeServerOwner } from './opencode-server-owner.ts';

const config = ProviderInstanceConfigSchema.parse({
  instanceId: 'opencode',
  kind: 'opencode',
  displayName: 'OpenCode',
  enabled: true,
  binaryPath: 'opencode',
});

function stubOwner(idleTimeoutMs = 5): {
  owner: OpenCodeServerOwner;
  internal: any;
  counts: { starts: number; stops: number };
} {
  const owner = new OpenCodeServerOwner(config, undefined, idleTimeoutMs);
  const internal = owner as any;
  const counts = { starts: 0, stops: 0 };
  internal.startOwnedServer = async () => {
    counts.starts += 1;
    await Promise.resolve();
    return (internal.server = { url: 'http://localhost:1234' });
  };
  internal.stopOwnedServer = async () => {
    if (!internal.server) return;
    counts.stops += 1;
    internal.server = undefined;
  };
  return { owner, internal, counts };
}

describe('OpenCode server lifecycle', () => {
  test('shares one startup and closes after the final lease becomes idle', async () => {
    const { owner, counts } = stubOwner();
    const [first, second] = await Promise.all([owner.acquire(), owner.acquire()]);
    expect(counts.starts).toBe(1);
    await first.release();
    await Bun.sleep(10);
    expect(counts.stops).toBe(0);
    await second.release();
    await Bun.sleep(15);
    expect(counts.stops).toBe(1);
  });

  test('reacquiring cancels a pending idle close', async () => {
    const { owner, internal, counts } = stubOwner(20);
    internal.server = { url: 'http://localhost:1234' };
    const first = await owner.acquire();
    await first.release();
    await Bun.sleep(5);
    const second = await owner.acquire();
    await Bun.sleep(25);
    expect(counts.stops).toBe(0);
    await second.release();
    await Bun.sleep(25);
    expect(counts.stops).toBe(1);
  });

  test('stops an unreferenced owned server immediately after a failed operation', async () => {
    const { owner, internal, counts } = stubOwner();
    internal.server = { url: 'http://localhost:1234' };
    await expect(
      owner.withServer(new AbortController().signal, async () => {
        throw new Error('inventory failed');
      }),
    ).rejects.toThrow('inventory failed');
    expect(counts.stops).toBe(1);
  });

  test('aborts during startup without running inventory or retaining a borrower', async () => {
    const { owner, internal, counts } = stubOwner();
    let finishStartup!: () => void;
    const startupGate = new Promise<void>((resolve) => {
      finishStartup = resolve;
    });
    internal.startOwnedServer = async () => {
      counts.starts += 1;
      await startupGate;
      return (internal.server = { url: 'http://localhost:1234' });
    };
    const controller = new AbortController();
    let inventoryCalls = 0;
    const operation = owner.withServer(controller.signal, async () => {
      inventoryCalls += 1;
    });

    controller.abort(new Error('cancelled'));
    await expect(operation).rejects.toThrow('cancelled');
    finishStartup();
    await Bun.sleep(10);

    expect(inventoryCalls).toBe(0);
    expect(internal.borrowers).toBe(0);
    expect(internal.pendingAcquirers).toBe(0);
    expect(counts.stops).toBe(1);
  });

  test('does not close shared startup when another waiter remains active', async () => {
    const { owner, internal, counts } = stubOwner();
    let finishStartup!: () => void;
    const startupGate = new Promise<void>((resolve) => {
      finishStartup = resolve;
    });
    internal.startOwnedServer = async () => {
      counts.starts += 1;
      await startupGate;
      return (internal.server = { url: 'http://localhost:1234' });
    };
    const cancelled = new AbortController();
    const first = owner.acquire(cancelled.signal);
    const second = owner.acquire();

    cancelled.abort(new Error('cancelled'));
    await expect(first).rejects.toThrow('cancelled');
    finishStartup();
    const activeLease = await second;
    await Bun.sleep(10);

    expect(counts.starts).toBe(1);
    expect(counts.stops).toBe(0);
    expect(internal.borrowers).toBe(1);
    await activeLease.release(true);
    expect(counts.stops).toBe(1);
  });

  test('retries startup after a failed attempt', async () => {
    const { owner, internal, counts } = stubOwner();
    internal.startOwnedServer = async () => {
      counts.starts += 1;
      if (counts.starts === 1) throw new Error('startup failed');
      return (internal.server = { url: 'http://localhost:1234' });
    };

    await expect(owner.acquire()).rejects.toThrow('startup failed');
    const lease = await owner.acquire();

    expect(counts.starts).toBe(2);
    await lease.release(true);
    expect(counts.stops).toBe(1);
  });

  test('waits for startup and closes the resulting server during disposal', async () => {
    const { owner, internal, counts } = stubOwner();
    let finishStartup!: () => void;
    const startupGate = new Promise<void>((resolve) => {
      finishStartup = resolve;
    });
    internal.startOwnedServer = async () => {
      counts.starts += 1;
      await startupGate;
      return (internal.server = { url: 'http://localhost:1234' });
    };
    const acquisition = owner.acquire();
    const disposal = owner.dispose();

    finishStartup();
    await disposal;
    await expect(acquisition).rejects.toThrow('disposed');

    expect(counts.starts).toBe(1);
    expect(counts.stops).toBe(1);
  });
});
