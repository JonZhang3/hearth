import assert from 'node:assert/strict';
import test from 'node:test';
import { mkdtemp, rm, writeFile, readFile, utimes } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';
import { Duplex } from 'node:stream';
import { acquireRelayStartupLock } from './remote-relay-startup-lock.ts';
import { RemoteRelayServer } from './remote-relay-server.ts';
import { RemoteRpcClient } from './remote-rpc-client.ts';
import { RemoteOperationStore } from './remote-operation-store.ts';
import { relayUpgradeBlockers } from './remote-relay-lifecycle.ts';

test('completed plans allow upgrades while volatile work remains protected', () => {
  const idle = {
    hasDirtyDrafts: false,
    hasRunningTerminals: false,
    hasScriptRuns: false,
    agentActivities: ['plan-ready', 'idle', 'done'] as const,
  };
  assert.deepEqual(relayUpgradeBlockers(idle), []);
  for (const activity of ['working', 'connecting', 'waiting-permission', 'waiting-input'] as const)
    assert.deepEqual(relayUpgradeBlockers({ ...idle, agentActivities: [activity] }), [
      'running-agent',
    ]);
  assert.deepEqual(relayUpgradeBlockers({ ...idle, hasDirtyDrafts: true }), ['dirty-draft']);
  assert.deepEqual(relayUpgradeBlockers({ ...idle, hasRunningTerminals: true }), [
    'running-terminal',
  ]);
  assert.deepEqual(relayUpgradeBlockers({ ...idle, hasScriptRuns: true }), ['running-terminal']);
});

for (const scenario of ['dead', 'live', 'daemon', 'malformed'] as const)
  test(`startup lease recovery preserves ${scenario} owner semantics`, async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-relay-lock-'));
    const path = join(directory, 'startup.lock');
    try {
      await writeFile(
        path,
        scenario === 'malformed'
          ? '{'
          : JSON.stringify({
              id: 'previous',
              pid: scenario === 'live' ? process.pid : 2147483647,
              daemonPid: scenario === 'daemon' ? process.pid : undefined,
            }),
      );
      const old = new Date(Date.now() - 60_000);
      await utimes(path, old, old);
      assert.equal(await acquireRelayStartupLock(path), undefined);
      if (scenario === 'live' || scenario === 'daemon') {
        assert.equal(JSON.parse(await readFile(path, 'utf8')).id, 'previous');
      } else {
        const lock = await acquireRelayStartupLock(path);
        assert.ok(lock);
        await lock.release();
        await assert.rejects(readFile(path), { code: 'ENOENT' });
      }
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

test('a replaced lease is not removed by its previous owner', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-relay-lock-'));
  const path = join(directory, 'startup.lock');
  try {
    const lock = await acquireRelayStartupLock(path);
    assert.ok(lock);
    await lock.setDaemon(process.pid);
    assert.equal(JSON.parse(await readFile(path, 'utf8')).daemonPid, process.pid);
    await writeFile(path, JSON.stringify({ id: 'replacement', pid: process.pid }));
    await lock.release();
    assert.equal(JSON.parse(await readFile(path, 'utf8')).id, 'replacement');
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
});

function pair() {
  const left = new Duplex({
    read() {},
    write(bytes, _encoding, done) {
      right.push(bytes);
      done();
    },
  });
  const right = new Duplex({
    read() {},
    write(bytes, _encoding, done) {
      left.push(bytes);
      done();
    },
  });
  return { left, right };
}

test('idle retirement preserves busy work and rejects new work once draining', async () => {
  const receipts = new RemoteOperationStore(':memory:');
  const work = {
    hasDirtyDrafts: false,
    hasRunningTerminals: true,
    hasScriptRuns: false,
    agentActivities: ['plan-ready'] as const,
  };
  let handled = 0;
  let shutdowns = 0;
  let release!: () => void;
  let began!: () => void;
  const started = new Promise<void>((resolve) => {
    began = resolve;
  });
  const server = new RemoteRelayServer(
    {
      events: {
        on() {
          return () => {};
        },
      },
      async handle() {
        handled++;
        await new Promise<void>((resolve) => {
          release = resolve;
          began();
        });
        return [];
      },
    },
    receipts,
    { buildId: 'old', incarnation: randomUUID(), capabilities: ['relay-lifecycle'] },
    async () => {
      shutdowns++;
      await new Promise<void>((resolve) => {
        release = resolve;
        began();
      });
    },
    () => relayUpgradeBlockers(work),
  );
  const { left, right } = pair();
  const client = new RemoteRpcClient(left);
  server.attach(right);
  try {
    await client.ready;
    await client.checkHealth();
    assert.equal((await client.request('sshRelay.stopIfIdle', {})).stopped, false);
    assert.equal(shutdowns, 0);
    work.hasRunningTerminals = false;
    const request = client.request('project.list', {});
    await started;
    const busy = await client.request('sshRelay.stopIfIdle', {});
    assert.equal(busy.stopped, false);
    assert.equal(busy.activeRequests, 1);
    release();
    await request;
    const stopping = client.request('sshRelay.stopIfIdle', {});
    // Synchronous decoding sets the draining gate before shutdown awaits.
    await new Promise<void>((resolve) => setImmediate(resolve));
    await assert.rejects(client.request('project.list', {}), { code: 'REMOTE_BUSY' });
    assert.equal(handled, 1);
    assert.equal(shutdowns, 1);
    release();
    assert.equal((await stopping).stopped, true);
  } finally {
    client.close();
    right.destroy();
    receipts.close();
  }
});
