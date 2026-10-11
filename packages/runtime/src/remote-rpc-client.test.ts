import { expect, test } from 'bun:test';
import { Duplex } from 'node:stream';
import { RemoteRpcClient } from './remote-rpc-client.ts';
import { encodeRemoteFrame, RemoteFrameDecoder } from './remote-frame.ts';
import { REMOTE_PROVIDER_LOGIN_TIMEOUT_MS, REMOTE_REQUEST_MAX_TIMEOUT_MS } from '@hearth/contracts';

test('account login fits the shared request limit while excessive timeouts are rejected', async () => {
  const received: string[] = [];
  const stream = channel((request, stream) => {
    received.push(request.method);
    stream.push(
      encodeRemoteFrame({
        kind: 'response',
        id: request.id,
        ok: false,
        error: { code: 'LOGIN_TEST_REACHED', message: 'Host received login.', retryable: false },
      }),
    );
  });
  const client = new RemoteRpcClient(stream);
  stream.push(encodeRemoteFrame(hello));
  try {
    for (const method of ['provider.accounts.add', 'provider.accounts.reauthenticate'] as const) {
      const params =
        method === 'provider.accounts.reauthenticate'
          ? {
              providerInstanceId: 'codex' as any,
              accountId: '11111111-1111-4111-8111-111111111111' as any,
            }
          : { providerInstanceId: 'codex' as any };
      await expect(
        client.request(method, params, { timeoutMs: REMOTE_PROVIDER_LOGIN_TIMEOUT_MS }),
      ).rejects.toMatchObject({ code: 'LOGIN_TEST_REACHED' });
    }
    expect(received).toEqual(['provider.accounts.add', 'provider.accounts.reauthenticate']);
    await expect(
      client.request('project.list', {}, { timeoutMs: REMOTE_REQUEST_MAX_TIMEOUT_MS + 1 }),
    ).rejects.toMatchObject({ code: 'REMOTE_REQUEST_INVALID' });
    expect(received).toHaveLength(2);
  } finally {
    client.close();
  }
});

const hello = {
  kind: 'relay.hello',
  protocolVersion: 1,
  buildId: 'test',
  incarnation: '11111111-1111-4111-8111-111111111111',
  platform: 'linux',
  arch: 'x64',
  homePath: '/home/user',
  capabilities: [],
};
function channel(onRequest: (request: any, channel: Duplex) => void) {
  let stream: Duplex;
  const decoder = new RemoteFrameDecoder((value) => onRequest(value, stream));
  stream = new Duplex({
    read() {},
    write(bytes, _encoding, callback) {
      try {
        decoder.feed(bytes);
        callback();
      } catch (error) {
        callback(error as Error);
      }
    },
  });
  return stream;
}

test('relay client validates handshake and method results over fragmented framing', async () => {
  const stream = channel((request, stream) =>
    stream.push(encodeRemoteFrame({ kind: 'response', id: request.id, ok: true, result: [] })),
  );
  const client = new RemoteRpcClient(stream);
  const frame = encodeRemoteFrame(hello);
  stream.push(frame.subarray(0, 5));
  stream.push(frame.subarray(5));
  try {
    expect(await client.request('project.list', {})).toEqual([]);
  } finally {
    client.close();
  }
});

test('binary preview results preserve bytes including zero and non-UTF8 values', async () => {
  const bytes = new Uint8Array([0, 255, 128, 65, 10]);
  const stream = channel((request, stream) =>
    stream.push(encodeRemoteFrame({ kind: 'response', id: request.id, ok: true, result: bytes })),
  );
  const client = new RemoteRpcClient(stream);
  stream.push(encodeRemoteFrame(hello));
  try {
    expect(
      await client.request('files.preview.read', {
        resourceId: crypto.randomUUID(),
        ownerId: 'test',
        version: '1',
        offset: 0,
        length: 5,
      }),
    ).toEqual(bytes);
  } finally {
    client.close();
  }
});

test('loss and timeout preserve operation identity without automatically replaying writes', async () => {
  let writes = 0;
  const stream = channel((request) => {
    if (request.kind === 'request') writes++;
  });
  const client = new RemoteRpcClient(stream);
  stream.push(encodeRemoteFrame(hello));
  try {
    const pending = client.request('project.list', {}, { id: 'receipt-1', timeoutMs: 10 });
    await expect(pending).rejects.toMatchObject({
      code: 'REMOTE_OUTCOME_UNKNOWN',
      details: { operationId: 'receipt-1' },
    });
    expect(writes).toBe(1);
    const pending2 = client.request('project.list', {}, { id: 'receipt-2' });
    await new Promise((resolve) => setImmediate(resolve));
    stream.destroy();
    await expect(pending2).rejects.toMatchObject({
      code: 'REMOTE_OUTCOME_UNKNOWN',
      details: { operationId: 'receipt-2' },
    });
    expect(writes).toBe(2);
  } finally {
    client.close();
  }
});

test('malformed handshake fails closed and aborted requests do not enter the channel', async () => {
  const stream = channel(() => {
    throw new Error('Unexpected request');
  });
  const client = new RemoteRpcClient(stream);
  stream.push(encodeRemoteFrame({ ...hello, protocolVersion: 2 }));
  await expect(client.ready).rejects.toThrow();
  const stream2 = channel(() => {
    throw new Error('Unexpected request');
  });
  const client2 = new RemoteRpcClient(stream2);
  stream2.push(encodeRemoteFrame(hello));
  try {
    await expect(
      client2.request('project.list', {}, { signal: AbortSignal.abort() }),
    ).rejects.toMatchObject({ code: 'REMOTE_REQUEST_CANCELED' });
  } finally {
    client2.close();
  }
});

test('explicit health checks require a matching pong and preserve channels on timeout', async () => {
  let reply = true;
  const stream = channel((request, stream) => {
    if (request.kind === 'relay.ping' && reply)
      stream.push(encodeRemoteFrame({ kind: 'relay.pong', id: request.id }));
  });
  const client = new RemoteRpcClient(stream);
  stream.push(encodeRemoteFrame(hello));
  try {
    await client.checkHealth(100);
    reply = false;
    await expect(client.checkHealth(10)).rejects.toMatchObject({
      code: 'REMOTE_SERVICE_UNRESPONSIVE',
    });
    expect(client.isClosed).toBe(false);
    reply = true;
    await client.checkHealth(100);
  } finally {
    client.close();
  }
});

for (const reason of ['absent', 'unresponsive'] as const)
  test(`read-only probe distinguishes ${reason} from transport closure`, async () => {
    const stream = channel(() => {});
    const client = new RemoteRpcClient(stream);
    stream.push(encodeRemoteFrame({ kind: 'relay.unavailable', reason }));
    await expect(client.ready).rejects.toMatchObject({
      code: reason === 'absent' ? 'REMOTE_SERVICE_ABSENT' : 'REMOTE_SERVICE_UNRESPONSIVE',
    });
    expect(client.isClosed).toBe(true);
  });
