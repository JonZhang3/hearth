import { type SimulatorDevice } from '@hearth/contracts';
import type { SimulatorDriver } from './driver';
import { expect, test } from 'bun:test';
import { ThreadIdSchema } from '@hearth/contracts';
import type { RuntimeStorage } from '../storage';

import { SimulatorService } from './service';

function fixture() {
  const threadId = ThreadIdSchema.parse('thread-simulator-test');
  const device: SimulatorDevice = {
    id: 'local:ios:test',
    nativeId: 'test',
    platform: 'ios',
    name: 'Test',
    osVersion: '18.6',
    state: 'running',
    capabilities: ['video', 'touch'],
  };
  let archived = false,
    streams = 0,
    maximumStreams = 0,
    releases = 0;
  const generations = new Map<string, number>();
  const storage = {
    nextSimulatorGeneration: (id: string, previous = 0) => {
      const next = Math.max(generations.get(id) ?? 0, previous) + 1;
      generations.set(id, next);
      return next;
    },
    listSimulatorStates: () => [],
    getChatThread: () => ({
      id: threadId,
      workspaceId: 'workspace-test',
      archivedAt: archived ? '2026-01-01' : null,
    }),
    getWorkspace: () => ({ projectId: 'project-test' }),
    getLocalProjectBinding: () => ({ projectId: 'project-test', host: { kind: 'local' } }),
    saveSimulatorState: () => {},
  } as unknown as RuntimeStorage;
  const driver: SimulatorDriver = {
    discover: async () => ({
      devices: [device],
      environment: { platform: 'ios', available: true, issues: [] },
    }),
    boot: async () => {},
    shutdown: async () => {},
    screenshot: async () => Buffer.alloc(0),
    input: async (_device, action) => {
      if (action.kind === 'release') releases++;
      return {};
    },
    stream: async () => {
      await new Promise((resolve) => setTimeout(resolve, 5));
      streams++;
      maximumStreams = Math.max(maximumStreams, streams);
      return async () => {
        streams--;
      };
    },
    close: async () => {},
  };
  const empty: SimulatorDriver = {
    ...driver,
    discover: async () => ({
      devices: [],
      environment: { platform: 'android', available: false, issues: [] },
    }),
  };
  let notify: () => void = () => {};
  const service = new SimulatorService(storage, { ios: driver, android: empty }, () => notify());
  return {
    service,
    storage,
    drivers: { ios: driver, android: empty },
    threadId,
    device,
    driver,
    nextChange: () =>
      new Promise<void>((resolve) => {
        notify = resolve;
      }),
    archive: () => {
      archived = true;
    },
    stats: () => ({ streams, maximumStreams, releases }),
  };
}

test('simultaneous stream opens replace rather than orphan the previous capture', async () => {
  const f = fixture();
  try {
    const state = await f.service.attach(f.threadId, f.device.id, false);
    const target = {
      threadId: f.threadId,
      deviceId: f.device.id,
      generation: state.attachments[0]!.generation,
    };
    const stops = await Promise.all([
      f.service.openStream(
        target,
        () => {},
        () => {},
      ),
      f.service.openStream(
        target,
        () => {},
        () => {},
      ),
    ]);
    expect(f.stats()).toMatchObject({ streams: 1, maximumStreams: 1 });
    await stops[0]!();
    expect(f.stats().streams).toBe(1);
    await f.service.detach(target);
    expect(f.stats()).toMatchObject({ streams: 0, releases: 1 });
    await expect(f.service.input(target, { kind: 'release' })).rejects.toThrow(
      'attachment changed',
    );
  } finally {
    await f.service.close();
  }
});

test('runtime shutdown releases held input and stops capture before drivers close', async () => {
  const f = fixture();
  const state = await f.service.attach(f.threadId, f.device.id, false);
  const target = {
    threadId: f.threadId,
    deviceId: f.device.id,
    generation: state.attachments[0]!.generation,
  };
  await f.service.openStream(
    target,
    () => {},
    () => {},
  );
  await f.service.close();
  expect(f.stats()).toMatchObject({ streams: 0, releases: 1 });
  await expect(f.service.input(target, { kind: 'release' })).rejects.toThrow('stopping');
});

test('external shutdown reconciles attachment, tears down video and invalidates stale input', async () => {
  const f = fixture();
  try {
    const state = await f.service.attach(f.threadId, f.device.id, false);
    const target = {
      threadId: f.threadId,
      deviceId: f.device.id,
      generation: state.attachments[0]!.generation,
    };
    await f.service.openStream(
      target,
      () => {},
      () => {},
    );
    f.device.state = 'stopped';
    const next = await f.service.snapshot(f.threadId);
    expect(next.attachments[0]?.state).toBe('reconnectable');
    expect(next.attachments[0]?.generation).toBe(target.generation + 1);
    expect(f.stats().streams).toBe(0);
    await expect(f.service.input(target, { kind: 'button', button: 'home' })).rejects.toThrow(
      'attachment changed',
    );
    const again = await f.service.snapshot(f.threadId);
    expect(again.attachments[0]?.generation).toBe(target.generation + 1);
  } finally {
    await f.service.close();
  }
});

test('detach and reattach never accept a target from the previous attachment', async () => {
  const f = fixture();
  try {
    const initial = await f.service.attach(f.threadId, f.device.id, false);
    const stale = {
      threadId: f.threadId,
      deviceId: f.device.id,
      generation: initial.attachments[0]!.generation,
    };
    await f.service.detach(stale);
    const current = await f.service.attach(f.threadId, f.device.id, false);
    expect(current.attachments[0]!.generation).toBeGreaterThan(stale.generation);
    await expect(f.service.input(stale, { kind: 'release' })).rejects.toThrow('attachment changed');
    await expect(f.service.detach(stale, true)).rejects.toThrow('attachment changed');
    await expect(f.service.screenshot(stale)).rejects.toThrow('attachment changed');
  } finally {
    await f.service.close();
  }
});

test('closing a preview releases input and a late close cannot release its replacement', async () => {
  const f = fixture();
  try {
    const snapshot = await f.service.attach(f.threadId, f.device.id, false);
    const target = {
      threadId: f.threadId,
      deviceId: f.device.id,
      generation: snapshot.attachments[0]!.generation,
    };
    const first = await f.service.openStream(
      target,
      () => {},
      () => {},
    );
    await f.service.input(target, {
      kind: 'touch',
      phase: 'down',
      x: 1,
      y: 1,
      width: 100,
      height: 100,
    });
    await first();
    expect(f.stats()).toMatchObject({ streams: 0, releases: 1 });
    const next = await f.service.openStream(
      target,
      () => {},
      () => {},
    );
    await first();
    expect(f.stats()).toMatchObject({ streams: 1, releases: 1 });
    await next();
    expect(f.stats()).toMatchObject({ streams: 0, releases: 2 });
  } finally {
    await f.service.close();
  }
});

test('a detached target stays invalid after the service restarts', async () => {
  const f = fixture();
  const initial = await f.service.attach(f.threadId, f.device.id, false);
  const stale = {
    threadId: f.threadId,
    deviceId: f.device.id,
    generation: initial.attachments[0]!.generation,
  };
  await f.service.detach(stale);
  await f.service.close();
  const restarted = new SimulatorService(f.storage, f.drivers);
  try {
    const current = await restarted.attach(f.threadId, f.device.id, false);
    expect(current.attachments[0]!.generation).toBeGreaterThan(stale.generation);
    await expect(restarted.input(stale, { kind: 'release' })).rejects.toThrow('attachment changed');
    await expect(restarted.detach(stale, true)).rejects.toThrow('attachment changed');
  } finally {
    await restarted.close();
  }
});
