import test from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { RuntimeInstanceIdSchema, RuntimeRequestSchema } from '@hearth/contracts';
import { RuntimeHost } from './host.ts';

test('slow shell discovery does not delay basic RPC and concurrent tool requests share discovery', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-runtime-startup-'));
  let release!: () => void;
  let probes = 0;
  const barrier = new Promise<void>((resolve) => {
    release = resolve;
  });
  const host = new RuntimeHost(
    join(root, 'runtime.sqlite'),
    join(root, 'history'),
    RuntimeInstanceIdSchema.parse('startup-fixture'),
    join(root, 'worktrees'),
    async () => {
      probes++;
      await barrier;
      return { environment: {}, executables: {} };
    },
  );
  const request = (method: string) =>
    host.handle(
      RuntimeRequestSchema.parse({
        kind: 'request',
        id: crypto.randomUUID(),
        method,
        params: {},
      }),
    );
  try {
    await host.start(true);
    assert.equal(probes, 0);
    assert.deepEqual(await request('project.list'), []);
    const first = request('project.refreshAll');
    const second = request('project.refreshAll');
    const complete = Promise.allSettled([first, second]);
    assert.equal(probes, 1);
    assert.deepEqual(await request('project.list'), []);
    release();
    await complete;
    assert.equal(probes, 1);
  } finally {
    release();
    await host.close();
    await rm(root, { recursive: true, force: true });
  }
});

test('Terminal creation waits for Bridge readiness and propagates only the local initialization failure', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-terminal-startup-'));
  const host = new RuntimeHost(
    join(root, 'runtime.sqlite'),
    join(root, 'history'),
    RuntimeInstanceIdSchema.parse('terminal-startup-fixture'),
    undefined,
    async () => ({ environment: {}, executables: {} }),
  );
  let release!: () => void;
  const barrier = new Promise<void>((resolve) => {
    release = resolve;
  });
  const failure = new Error('Bridge unavailable');
  host.agentSessions.start = async () => {
    await barrier;
    throw failure;
  };
  try {
    await host.start(true);
    let settled = false;
    const request = host.handle(
      RuntimeRequestSchema.parse({
        kind: 'request',
        id: 'terminal-create',
        method: 'terminal.create',
        params: {
          workspaceId: 'startup-workspace',
          tabId: 'terminal-tab',
          paneId: 'terminal-pane',
          target: { kind: 'local' },
          cwd: { kind: 'fixed', path: root },
          cols: 80,
          rows: 24,
        },
      }),
    );
    const result = request.catch((error) => {
      settled = true;
      return error;
    });
    await new Promise<void>((resolve) => setImmediate(resolve));
    assert.equal(settled, false);
    assert.deepEqual(
      await host.handle(
        RuntimeRequestSchema.parse({
          kind: 'request',
          id: 'projects',
          method: 'project.list',
          params: {},
        }),
      ),
      [],
    );
    release();
    assert.equal(await result, failure);
  } finally {
    release();
    await host.close();
    await rm(root, { recursive: true, force: true });
  }
});
