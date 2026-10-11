import assert from 'node:assert/strict';
import test from 'node:test';
import { mkdtemp, rm, appendFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';
import ssh2 from 'ssh2';
const { Server, utils } = ssh2;
import {
  SshTargetSchema,
  SshResolvedConfigSchema,
  TerminalSessionIdSchema,
  RuntimeInstanceIdSchema,
  ChatThreadSchema,
  ThreadIdSchema,
  WorkspaceIdSchema,
} from '@hearth/contracts';
import { RuntimeEventBus } from './event-bus.ts';
import { connectSshTransport } from './ssh-transport.ts';
import { RemoteRpcClient } from './remote-rpc-client.ts';
import { RemoteRelayServer } from './remote-relay-server.ts';
import { RemoteOperationStore } from './remote-operation-store.ts';
import { findSystemSsh } from './ssh-config.ts';

async function fixture(projectCompletion = false) {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-ssh-transport-'));
  const keys = utils.generateKeyPairSync('ed25519');
  const clients = new Set<import('ssh2').Connection>();
  const receipts = new RemoteOperationStore(':memory:');
  let calls = 0;
  let release: (() => void) | undefined;
  let started: (() => void) | undefined;
  const waiting = new Promise<void>((resolve) => {
    started = resolve;
  });
  const incarnation = randomUUID();
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse(incarnation));
  if (projectCompletion) {
    events.on(({ event }) => {
      if (event.type !== 'turn.completed') return;
      const createdAt = new Date().toISOString();
      events.publish({
        type: 'chat.updated',
        eventId: randomUUID(),
        createdAt,
        workspaceId: WorkspaceIdSchema.parse('workspace'),
        threadId: event.threadId!,
        sequence: 1,
        thread: ChatThreadSchema.parse({
          id: event.threadId,
          workspaceId: WorkspaceIdSchema.parse('workspace'),
          title: 'Test',
          providerInstanceId: 'codex',
          modelId: 'model',
          runtimeMode: 'provider-default',
          interactionMode: 'default',
          messageCount: 1,
          configurationLocked: true,
          status: 'idle',
          activeTurnId: null,
          draft: '',
          createdAt,
          updatedAt: createdAt,
        }),
      });
    });
    events.on(({ event }) => {
      if (event.type === 'chat.updated')
        events.publish({
          type: 'agent.navigation.changed',
          eventId: randomUUID(),
          createdAt: new Date().toISOString(),
          changes: [],
        });
    });
  }
  const relay = new RemoteRelayServer(
    {
      events,
      async handle(request) {
        if (request.method === 'terminal.close') {
          calls++;
          started?.();
          await new Promise<void>((resolve) => {
            release = resolve;
          });
          return { sessionId: request.params.sessionId, state: 'exited', forced: false };
        }
        if (request.method === 'terminal.write') return { accepted: true };
        if (['terminal.resize', 'terminal.setVisibility'].includes(request.method)) return null;
        return [];
      },
    },
    receipts,
    { buildId: 'test', incarnation, capabilities: [] },
  );
  const server = new Server({ hostKeys: [keys.private] }, (client) => {
    clients.add(client);
    client.on('error', () => undefined);
    client.once('close', () => clients.delete(client));
    client.on('authentication', (context) => {
      if (
        context.method === 'password' &&
        context.username === 'developer' &&
        context.password === 'test-password'
      )
        context.accept();
      else context.reject(['password']);
    });
    client.on('ready', () =>
      client.on('session', (accept) => {
        const session = accept();
        session.on('exec', (accept, _reject, info) => {
          const stream = accept();
          stream.on('error', () => undefined);
          if (info.command === 'relay') relay.attach(stream);
          else {
            stream.write('ready\n');
            stream.exit(0);
            stream.end();
          }
        });
      }),
    );
  });
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  const address = server.address();
  assert.ok(address && typeof address !== 'string');
  const now = new Date().toISOString();
  const target = SshTargetSchema.parse({
    id: 'test-host',
    label: 'Test',
    source: 'manual',
    host: '127.0.0.1',
    username: 'developer',
    port: address.port,
    createdAt: now,
    updatedAt: now,
  });
  const config = SshResolvedConfigSchema.parse({
    hostname: target.host,
    user: target.username,
    port: target.port,
    identityFiles: [],
    identityAgent: 'none',
    identitiesOnly: false,
    forwardAgent: false,
    controlMaster: 'no',
    controlPersist: 'no',
    userKnownHostsFiles: [],
    globalKnownHostsFiles: [],
    strictHostKeyChecking: 'ask',
  });
  const prompts: string[] = [];
  const ask = async (question: { kind: string; fingerprint?: string }) => {
    prompts.push(question.kind);
    if (question.kind === 'host-key') {
      assert.match(question.fingerprint ?? '', /^SHA256:/);
      return 'yes';
    }
    return 'test-password';
  };
  const trustPath = join(directory, 'known_hosts');
  return {
    events,
    receipts,
    emit: () => {
      events.publish({
        type: 'git.changed',
        eventId: randomUUID(),
        createdAt: new Date().toISOString(),
        workspaceId: WorkspaceIdSchema.parse('workspace'),
        origin: 'watch',
      });
    },
    directory,
    config,
    target,
    ask,
    prompts,
    trustPath,
    waiting,
    release: () => release?.(),
    calls: () => calls,
    async close() {
      for (const client of clients) client.end();
      await new Promise<void>((resolve) => server.close(() => resolve()));
      receipts.close();
      events.close();
      await rm(directory, { recursive: true, force: true });
    },
  };
}

for (const mode of ['live', 'replay'] as const)
  test(
    `SSH ${mode} delivers nested turn completion projections in sequence order`,
    { timeout: 15_000 },
    async () => {
      const value = await fixture(true);
      let transport;
      let client: RemoteRpcClient | undefined;
      try {
        transport = await connectSshTransport(
          value.target,
          value.config,
          value.trustPath,
          value.ask,
        );
        const complete = () =>
          value.events.publish({
            type: 'turn.completed',
            eventId: randomUUID(),
            createdAt: new Date().toISOString(),
            threadId: ThreadIdSchema.parse('thread'),
            payload: {},
          });
        if (mode === 'replay') complete();
        client = new RemoteRpcClient(await transport.exec('relay'));
        await client.ready;
        const received: Array<{ sequence: number; type: string }> = [];
        let status = 'running';
        client.onEvent(({ sequence, event }) => {
          received.push({ sequence, type: event.type });
          if (event.type === 'chat.updated') status = event.thread.status;
        });
        client.resumeEvents(undefined, () => assert.fail('Unexpected replay gap.'));
        if (mode === 'live') {
          // Round-trip after subscription so completion exercises the active event pump.
          await client.request('project.list', {});
          complete();
        }
        const deadline = Date.now() + 3000;
        while (received.length < 3 && Date.now() < deadline)
          await new Promise((resolve) => setTimeout(resolve, 10));
        assert.deepEqual(received, [
          { sequence: 1, type: 'turn.completed' },
          { sequence: 2, type: 'chat.updated' },
          { sequence: 3, type: 'agent.navigation.changed' },
        ]);
        assert.equal(status, 'idle');
      } finally {
        client?.close();
        transport?.close();
        await value.close();
      }
    },
  );

test(
  'real SSH authentication and relay reattachment preserve the remote operation receipt',
  { timeout: 15_000 },
  async () => {
    const value = await fixture();
    const transport = await connectSshTransport(
      value.target,
      value.config,
      value.trustPath,
      value.ask,
    );
    let first: RemoteRpcClient | undefined;
    let second: RemoteRpcClient | undefined;
    try {
      first = new RemoteRpcClient(await transport.exec('relay'));
      await first.ready;
      const input = { sessionId: TerminalSessionIdSchema.parse('terminal'), deleteHistory: false };
      const request = first.request('terminal.close', input, { id: 'close-once' });
      const rejected = assert.rejects(request, { code: 'REMOTE_OUTCOME_UNKNOWN' });
      await value.waiting;
      first.close();
      await rejected;
      value.release();
      await new Promise((resolve) => setImmediate(resolve));
      second = new RemoteRpcClient(await transport.exec('relay'));
      assert.deepEqual(await second.request('terminal.close', input, { id: 'close-once' }), {
        sessionId: input.sessionId,
        state: 'exited',
        forced: false,
      });
      assert.equal(value.calls(), 1);
      assert.deepEqual(value.prompts, ['host-key', 'password']);
      await assert.rejects(
        second.request('terminal.close', { ...input, deleteHistory: true }, { id: 'close-once' }),
        { code: 'REMOTE_OPERATION_CONFLICT' },
      );
    } finally {
      first?.close();
      second?.close();
      transport.close();
      await value.close();
    }
  },
);

test(
  'revocation rejects a previously confirmed SSH key without requesting another confirmation',
  { timeout: 15_000 },
  async () => {
    const value = await fixture();
    try {
      const transport = await connectSshTransport(
        value.target,
        value.config,
        value.trustPath,
        value.ask,
      );
      transport.close();
      const lines = (await import('node:fs/promises')).readFile;
      const saved = await lines(value.trustPath, 'utf8');
      await appendFile(value.trustPath, '@revoked ' + saved);
      const count = value.prompts.length;
      await assert.rejects(
        connectSshTransport(value.target, value.config, value.trustPath, value.ask),
        { code: 'SSH_HOST_KEY_REVOKED' },
      );
      assert.equal(value.prompts.length, count);
    } finally {
      await value.close();
    }
  },
);

test(
  'system OpenSSH uses managed fingerprint confirmation and an askpass credential channel',
  { timeout: 15_000, skip: !findSystemSsh() },
  async () => {
    const value = await fixture();
    let transport;
    try {
      transport = await connectSshTransport(
        { ...value.target, gssapiAuthentication: true },
        { ...value.config, gssapiAuthentication: true },
        value.trustPath,
        value.ask,
      );
      assert.equal(transport.kind, 'openssh');
      const stream = await transport.exec('probe');
      let text = '';
      await new Promise<void>((resolve, reject) => {
        stream.on('data', (bytes) => {
          text += bytes;
        });
        stream.once('error', reject);
        stream.once('end', resolve);
        stream.end();
      }).catch((error) =>
        assert.fail(JSON.stringify({ error: error.message, prompts: value.prompts })),
      );
      assert.equal(text, 'ready\n');
      assert.deepEqual(value.prompts, ['host-key', 'password']);
    } finally {
      transport?.close();
      await value.close();
    }
  },
);

test(
  'SSH event replay survives detachment and bounded acknowledgement windows',
  { timeout: 15_000 },
  async () => {
    const value = await fixture();
    const transport = await connectSshTransport(
      value.target,
      value.config,
      value.trustPath,
      value.ask,
    );
    let client: RemoteRpcClient | undefined;
    try {
      for (let index = 0; index < 70; index++) value.emit();
      client = new RemoteRpcClient(await transport.exec('relay'));
      await client.ready;
      const received: number[] = [];
      client.onEvent((event) => received.push(event.sequence));
      client.resumeEvents(undefined, () => assert.fail('Unexpected replay gap.'));
      let deadline = Date.now() + 3000;
      while (received.length < 70) {
        if (Date.now() > deadline) assert.fail('Event replay timed out.');
        await new Promise((resolve) => setTimeout(resolve, 10));
      }
      assert.deepEqual(
        received,
        Array.from({ length: 70 }, (_, index) => index + 1),
      );
      const cursor = { incarnation: client.hello!.incarnation, sequence: 70 };
      client.close();
      value.emit();
      value.emit();
      client = new RemoteRpcClient(await transport.exec('relay'));
      await client.ready;
      const resumed: number[] = [];
      client.onEvent((event) => resumed.push(event.sequence));
      client.resumeEvents(cursor, () => assert.fail('Unexpected replay gap.'));
      deadline = Date.now() + 3000;
      while (resumed.length < 2) {
        if (Date.now() > deadline) assert.fail('Event resume timed out.');
        await new Promise((resolve) => setTimeout(resolve, 10));
      }
      assert.deepEqual(resumed, [71, 72]);
    } finally {
      client?.close();
      transport.close();
      await value.close();
    }
  },
);

test(
  'frequent Terminal updates bypass exhausted durable receipts',
  { timeout: 15_000 },
  async () => {
    const value = await fixture();
    const transport = await connectSshTransport(
      value.target,
      value.config,
      value.trustPath,
      value.ask,
    );
    const client = new RemoteRpcClient(await transport.exec('relay'));
    try {
      let receipts = 0;
      value.receipts.begin = () => {
        receipts++;
        throw Object.assign(new Error('Receipt quota exhausted.'), {
          code: 'REMOTE_RECEIPT_LIMIT',
        });
      };
      const sessionId = TerminalSessionIdSchema.parse('terminal');
      for (let i = 0; i < 100; i++) {
        assert.deepEqual(await client.request('terminal.write', { sessionId, data: 'x' }), {
          accepted: true,
        });
        assert.equal(
          await client.request('terminal.resize', { sessionId, cols: 80, rows: 24 }),
          null,
        );
        assert.equal(
          await client.request('terminal.setVisibility', { sessionId, visible: true }),
          null,
        );
      }
      assert.equal(receipts, 0);
      await assert.rejects(client.request('terminal.close', { sessionId, deleteHistory: false }));
      assert.equal(receipts, 1);
    } finally {
      client.close();
      transport.close();
      await value.close();
    }
  },
);
