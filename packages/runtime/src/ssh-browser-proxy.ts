import { createServer, type Server, type Socket } from 'node:net';
import type { Duplex } from 'node:stream';
import { randomUUID } from 'node:crypto';
import type { SshPortForward } from '@hearth/contracts';
import type { SshConnectionProfileId } from '@hearth/contracts';
import type { SshConnectionManager } from './ssh-connection-manager.ts';

/** Loopback-only SOCKS5 endpoints resolve destinations on their owning SSH host. */
export class SshBrowserProxy {
  private readonly connections: SshConnectionManager;
  private readonly endpoints = new Map<
    SshConnectionProfileId,
    Promise<{ server: Server; port: number; sockets: Set<Socket> }>
  >();
  private readonly forwards = new Map<
    string,
    { value: SshPortForward; server: Server; sockets: Set<Socket> }
  >();
  constructor(connections: SshConnectionManager) {
    this.connections = connections;
  }
  async prepare(id: SshConnectionProfileId): Promise<number> {
    await this.connections.connect(id);
    let endpoint = this.endpoints.get(id);
    if (!endpoint) {
      endpoint = this.listen(id);
      this.endpoints.set(id, endpoint);
      void endpoint.catch(() => this.endpoints.delete(id));
    }
    return (await endpoint).port;
  }
  listForwards(): SshPortForward[] {
    return [...this.forwards.values()].map(({ value }) => value);
  }
  async forward(
    input: Pick<SshPortForward, 'connectionProfileId' | 'remoteHost' | 'remotePort'>,
  ): Promise<SshPortForward> {
    if (this.forwards.size >= 32) throw new Error('SSH port forwarding limit reached.');
    await this.connections.connect(input.connectionProfileId);
    const sockets = new Set<Socket>();
    const server = createServer((socket) => {
      if (sockets.size >= 256) {
        socket.destroy();
        return;
      }
      sockets.add(socket);
      socket.pause();
      socket.setTimeout(30_000, () => socket.destroy());
      socket.once('close', () => sockets.delete(socket));
      socket.on('error', () => undefined);
      void (async () => {
        const transport = this.connections.requireTransport(input.connectionProfileId);
        const stream = await transport.forward(input.remoteHost, input.remotePort);
        if (socket.destroyed) {
          stream.destroy();
          return;
        }
        const detach = transport.onClose(() => socket.destroy());
        socket.once('close', () => {
          detach();
          stream.destroy();
        });
        stream.on('error', () => socket.destroy());
        socket.setTimeout(0);
        socket.pipe(stream).pipe(socket);
        socket.resume();
      })().catch(() => socket.destroy());
    });
    await new Promise<void>((resolve, reject) => {
      server.once('error', reject);
      server.listen(0, '127.0.0.1', resolve);
    });
    server.on('error', () => {
      for (const socket of sockets) socket.destroy();
    });
    const value = {
      ...input,
      id: randomUUID(),
      localPort: (server.address() as { port: number }).port,
    };
    this.forwards.set(value.id, { value, server, sockets });
    return value;
  }
  removeForward(id: string): void {
    const forward = this.forwards.get(id);
    if (!forward) return;
    for (const socket of forward.sockets) socket.destroy();
    forward.server.close();
    this.forwards.delete(id);
  }
  closeHost(id: SshConnectionProfileId): void {
    const endpoint = this.endpoints.get(id);
    this.endpoints.delete(id);
    if (endpoint)
      void endpoint.then(
        ({ server, sockets }) => {
          for (const socket of sockets) socket.destroy();
          server.close();
        },
        () => undefined,
      );
    for (const [key, forward] of this.forwards)
      if (forward.value.connectionProfileId === id) this.removeForward(key);
  }
  close(): void {
    for (const id of this.forwards.keys()) this.removeForward(id);
    for (const endpoint of this.endpoints.values())
      void endpoint.then(
        ({ server, sockets }) => {
          for (const socket of sockets) socket.destroy();
          server.close();
        },
        () => undefined,
      );
    this.endpoints.clear();
  }
  private async listen(id: SshConnectionProfileId) {
    const sockets = new Set<Socket>();
    const server = createServer((socket) => {
      if (sockets.size >= 256) {
        socket.destroy();
        return;
      }
      sockets.add(socket);
      socket.once('close', () => sockets.delete(socket));
      let stage: 'greeting' | 'request' | 'connecting' | 'stream' = 'greeting';
      let buffer = Buffer.alloc(0);
      let stream: Duplex | undefined;
      socket.setTimeout(30_000, () => socket.destroy());
      socket.on('error', () => stream?.destroy());
      socket.once('close', () => stream?.destroy());
      const fail = () => {
        socket.end(Buffer.from([5, 1, 0, 1, 0, 0, 0, 0, 0, 0]));
      };
      const receive = (bytes: Buffer) => {
        buffer = Buffer.concat([buffer, bytes]);
        if (buffer.length > 4096) {
          socket.destroy();
          return;
        }
        if (stage === 'greeting') {
          if (buffer.length < 2 || buffer.length < 2 + buffer[1]!) return;
          if (buffer[0] !== 5 || !buffer.subarray(2, 2 + buffer[1]!).includes(0)) {
            socket.end(Buffer.from([5, 255]));
            return;
          }
          buffer = buffer.subarray(2 + buffer[1]!);
          stage = 'request';
          socket.write(Buffer.from([5, 0]));
        }
        if (stage !== 'request' || buffer.length < 5) return;
        if (buffer[0] !== 5 || buffer[1] !== 1 || buffer[2] !== 0) {
          fail();
          return;
        }
        const type = buffer[3];
        const length = type === 1 ? 4 : type === 4 ? 16 : type === 3 ? buffer[4]! + 1 : -1;
        if (length < 0) {
          fail();
          return;
        }
        if (buffer.length < 4 + length + 2) return;
        const address = buffer.subarray(4, 4 + length);
        const host =
          type === 1
            ? [...address].join('.')
            : type === 4
              ? Array.from({ length: 8 }, (_, index) =>
                  address.readUInt16BE(index * 2).toString(16),
                ).join(':')
              : address.subarray(1).toString('utf8');
        const port = buffer.readUInt16BE(4 + length);
        if (!host || host.includes('\0') || port === 0) {
          fail();
          return;
        }
        const remainder = buffer.subarray(6 + length);
        stage = 'connecting';
        socket.pause();
        socket.removeListener('data', receive);
        void (async () => {
          // An unavailable transport fails this connection; it never opens a local TCP socket.
          const transport = this.connections.requireTransport(id);
          stream = await transport.forward(host, port);
          if (socket.destroyed) {
            stream.destroy();
            return;
          }
          const detach = transport.onClose(() => socket.destroy());
          socket.once('close', detach);
          stream.on('error', () => socket.destroy());
          stage = 'stream';
          socket.setTimeout(0);
          socket.write(Buffer.from([5, 0, 0, 1, 0, 0, 0, 0, 0, 0]));
          if (remainder.length) stream.write(remainder);
          socket.pipe(stream).pipe(socket);
          socket.resume();
        })().catch(fail);
      };
      socket.on('data', receive);
    });
    await new Promise<void>((resolve, reject) => {
      server.once('error', reject);
      server.listen(0, '127.0.0.1', () => {
        server.removeListener('error', reject);
        resolve();
      });
    });
    server.on('error', () => {
      for (const socket of sockets) socket.destroy();
    });
    const port = (server.address() as { port: number }).port;
    return { server, port, sockets };
  }
}
