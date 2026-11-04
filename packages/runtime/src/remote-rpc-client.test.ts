import { expect, test } from 'bun:test';
import { Duplex } from 'node:stream';
import { RemoteRpcClient } from './remote-rpc-client.ts';
import { encodeRemoteFrame, RemoteFrameDecoder } from './remote-frame.ts';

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
