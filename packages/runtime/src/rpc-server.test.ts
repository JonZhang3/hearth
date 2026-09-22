import { describe, expect, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import { RuntimeRpcServer, type RuntimeMessagePort } from './rpc-server';

class FakePort extends EventEmitter implements RuntimeMessagePort {
  readonly messages: unknown[] = [];

  postMessage(message: unknown): void {
    this.messages.push(message);
  }

  receive(message: unknown): void {
    this.emit('message', { data: message });
  }
}

const emptyEvents = {
  async *subscribe() {
    return;
  },
};

describe('runtime RPC transport', () => {
  test('handles concurrent requests without coupling response order', async () => {
    const port = new FakePort();
    const host = {
      events: emptyEvents,
      async handle(request: { id: string }) {
        await Bun.sleep(request.id === 'slow' ? 10 : 0);
        return { requestId: request.id };
      },
    };
    new RuntimeRpcServer(host as never, port).start();

    port.receive({ kind: 'request', id: 'slow', method: 'runtime.getStatus', params: {} });
    port.receive({ kind: 'request', id: 'fast', method: 'project.list', params: {} });
    await Bun.sleep(20);

    expect(port.messages).toEqual([
      { kind: 'response', id: 'fast', ok: true, result: { requestId: 'fast' } },
      { kind: 'response', id: 'slow', ok: true, result: { requestId: 'slow' } },
    ]);
  });

  test('rejects malformed and unknown requests at the port boundary', async () => {
    const port = new FakePort();
    const host = { events: emptyEvents, handle: () => Promise.resolve({}) };
    new RuntimeRpcServer(host as never, port).start();

    port.receive({ kind: 'request', id: 'bad', method: 'unknown.method', params: {} });
    await Bun.sleep(0);

    expect(port.messages).toHaveLength(1);
    expect(port.messages[0]).toMatchObject({
      kind: 'response',
      id: 'bad',
      ok: false,
      error: { code: 'INVALID_REQUEST' },
    });
  });
});
