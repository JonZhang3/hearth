import { expect, test } from 'bun:test';
import { connect } from 'node:net';
import { Duplex } from 'node:stream';
import { SshBrowserProxy } from './ssh-browser-proxy.ts';
import type { SshConnectionManager } from './ssh-connection-manager.ts';
import { SshConnectionProfileIdSchema } from '@hearth/contracts';

test('SOCKS resolves domains through the owning host and fails closed after disconnect', async () => {
  const destinations: [string, number][] = [];
  let connected = true;
  const manager = {
    connect: async () => undefined,
    requireTransport() {
      if (!connected) throw new Error('Disconnected');
      return {
        onClose: () => () => undefined,
        async forward(host: string, port: number) {
          destinations.push([host, port]);
          return new Duplex({
            read() {},
            write(bytes, _encoding, callback) {
              this.push(bytes);
              callback();
            },
          });
        },
      };
    },
  } as unknown as SshConnectionManager;
  const proxy = new SshBrowserProxy(manager);
  const port = await proxy.prepare(SshConnectionProfileIdSchema.parse('host'));
  const domain = Buffer.from('ssh-only.test');
  const request = Buffer.concat([
    Buffer.from([5, 1, 0]),
    Buffer.from([5, 1, 0, 3, domain.length]),
    domain,
    Buffer.from([11, 184]),
    Buffer.from('remote-message'),
  ]);
  const roundtrip = async (minimum: number) => {
    const socket = connect(port, '127.0.0.1');
    let data = Buffer.alloc(0);
    socket.on('data', (bytes) => {
      data = Buffer.concat([data, typeof bytes === 'string' ? Buffer.from(bytes) : bytes]);
    });
    socket.on('error', () => undefined);
    socket.write(request);
    try {
      const deadline = Date.now() + 2000;
      while (data.length < minimum) {
        if (Date.now() > deadline) throw new Error('SOCKS test timed out.');
        await new Promise((resolve) => setTimeout(resolve, 5));
      }
      return data;
    } finally {
      socket.destroy();
    }
  };
  try {
    const data = await roundtrip(26);
    expect(data.subarray(0, 2)).toEqual(Buffer.from([5, 0]));
    expect(data.subarray(12).toString()).toBe('remote-message');
    expect(destinations).toEqual([['ssh-only.test', 3000]]);
    connected = false;
    expect((await roundtrip(12))[3]).toBe(1);
    expect(destinations).toHaveLength(1);
  } finally {
    proxy.close();
  }
});
