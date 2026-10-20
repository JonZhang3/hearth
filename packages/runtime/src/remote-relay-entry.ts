import { acquireRelayStartupLock } from './remote-relay-startup-lock.ts';
import { spawn } from 'node:child_process';
import { randomBytes, randomUUID, createHash, timingSafeEqual } from 'node:crypto';
import { mkdir, readFile, writeFile, chmod, rm, open, lstat, rename } from 'node:fs/promises';
import { createServer, connect } from 'node:net';
import { join, resolve } from 'node:path';
import { homedir, tmpdir } from 'node:os';
import { Duplex } from 'node:stream';
import { RuntimeInstanceIdSchema } from '@hearth/contracts';
import { RuntimeHost } from './host.ts';
import { RemoteRelayServer } from './remote-relay-server.ts';
import { RemoteOperationStore } from './remote-operation-store.ts';
import { encodeRemoteFrame, RemoteFrameDecoder } from './remote-frame.ts';

declare const HEARTH_RELAY_BUILD_ID: string;
const buildId = typeof HEARTH_RELAY_BUILD_ID === 'string' ? HEARTH_RELAY_BUILD_ID : 'development';
const root = resolve(process.argv[3] ?? join(homedir(), '.hearth', 'remote'));
const socketDirectory = join(
  tmpdir(),
  `hr-${createHash('sha256').update(root).digest('hex').slice(0, 16)}`,
);
const endpoint =
  process.platform === 'win32'
    ? `\\\\.\\pipe\\hearth-${createHash('sha256').update(root).digest('hex').slice(0, 32)}`
    : join(socketDirectory, 'relay.sock');
const tokenPath = join(root, 'relay.token');

async function token(): Promise<string> {
  await mkdir(root, { recursive: true, mode: 0o700 });
  if (process.platform !== 'win32') await chmod(root, 0o700);
  if (process.platform !== 'win32') {
    await mkdir(socketDirectory, { mode: 0o700, recursive: true });
    const owner = await lstat(socketDirectory);
    if (!owner.isDirectory() || owner.isSymbolicLink() || owner.uid !== process.getuid?.())
      throw new Error('Invalid relay socket directory owner.');
    await chmod(socketDirectory, 0o700);
  }
  try {
    await writeFile(tokenPath, randomBytes(32).toString('hex'), { flag: 'wx', mode: 0o600 });
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'EEXIST') throw error;
  }
  const value = (await readFile(tokenPath, 'utf8')).trim();
  if (!/^[0-9a-f]{64}$/.test(value)) throw new Error('Invalid relay authentication token.');
  return value;
}

async function daemon(): Promise<void> {
  const secret = await token();
  let relay: RemoteRelayServer | undefined;
  let readyResolve!: () => void;
  let readyReject!: (error: unknown) => void;
  const ready = new Promise<void>((resolve, reject) => {
    readyResolve = resolve;
    readyReject = reject;
  });
  void ready.catch(() => undefined);
  const channels = new Set<Duplex>();
  const server = createServer((socket) => {
    let authenticated = false;
    const deadline = setTimeout(() => socket.destroy(), 10_000);
    const channel = new Duplex({
      read() {
        socket.resume();
      },
      write(bytes, encoding, callback) {
        socket.write(bytes, encoding, callback);
      },
      destroy(error, callback) {
        socket.destroy();
        callback(error);
      },
    });
    channels.add(channel);
    channel.on('error', () => undefined);
    channel.once('close', () => {
      channels.delete(channel);
      clearTimeout(deadline);
    });
    const decoder = new RemoteFrameDecoder((value) => {
      if (authenticated) {
        if (!channel.push(encodeRemoteFrame(value))) socket.pause();
        return;
      }
      const auth = value as { kind?: unknown; token?: unknown };
      if (
        auth?.kind !== 'relay.attach' ||
        typeof auth.token !== 'string' ||
        auth.token.length !== 64 ||
        !timingSafeEqual(Buffer.from(auth.token), Buffer.from(secret))
      )
        throw new Error('Relay authentication failed.');
      authenticated = true;
      clearTimeout(deadline);
      void ready.then(
        () => relay!.attach(channel),
        () => channel.destroy(),
      );
    });
    socket.on('data', (bytes: Buffer) => {
      try {
        decoder.feed(bytes);
      } catch {
        channel.destroy();
      }
    });
    socket.once('close', () => channel.destroy());
    socket.once('error', () => channel.destroy());
  });
  // A socket already owned by another daemon wins; never unlink an active endpoint.
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(endpoint, resolve);
  });
  if (process.platform !== 'win32') await chmod(endpoint, 0o600);
  // The bootstrap can reuse this executable before inspecting or installing a new release.
  const nodeStage = join(root, `relay-node-${randomUUID()}`);
  try {
    await writeFile(nodeStage, process.execPath, { mode: 0o600 });
    await rename(nodeStage, join(root, 'relay-node'));
  } catch {
    // Executable discovery can fall back to installed releases or the account PATH.
  } finally {
    await rm(nodeStage, { force: true }).catch(() => undefined);
  }
  const incarnation = RuntimeInstanceIdSchema.parse(randomUUID());
  process.env.HEARTH_REMOTE_RELAY = '1';
  const host = new RuntimeHost(
    join(root, 'runtime.sqlite'),
    join(root, 'terminal-history'),
    incarnation,
    join(root, 'worktrees'),
  );
  const receipts = new RemoteOperationStore(join(root, 'relay.sqlite'));
  try {
    await host.start();
  } catch (error) {
    readyReject(error);
    server.close();
    for (const channel of channels) channel.destroy();
    await host.close().catch(() => undefined);
    receipts.close();
    if (process.platform !== 'win32') await rm(endpoint, { force: true });
    throw error;
  }
  let stopping = false;
  const stop = async () => {
    if (stopping) return;
    stopping = true;
    server.close();
    await host.close();
    // The stop receipt is sent only after owned processes have finished teardown.
    setTimeout(() => {
      for (const channel of channels) channel.destroy();
      receipts.close();
    }, 100);
  };
  relay = new RemoteRelayServer(
    host,
    receipts,
    {
      buildId,
      incarnation,
      capabilities: [
        'workspace',
        'git',
        'files',
        'terminal',
        'chat',
        'chat-branching',
        'turn-diffs',
        'diff-patch-export',
        'script-discovery',
        'provider',
        'operation-receipts',
        'event-replay',
        'relay-lifecycle',
      ],
    },
    stop,
    () => host.relayBlockers(),
  );
  readyResolve();
  process.on(
    'SIGTERM',
    () =>
      void stop().catch(() => {
        process.exitCode = 1;
      }),
  );
  // Session detach and shell process groups cannot terminate the service.
  process.on('SIGINT', () => undefined);
}

async function bridge(): Promise<void> {
  const secret = await token();
  let started = false;
  let startupLock: Awaited<ReturnType<typeof acquireRelayStartupLock>>;
  const startupLockPath = join(root, 'startup.lock');
  let socket: ReturnType<typeof connect> | undefined;
  try {
    for (let attempt = 0; attempt < 600; attempt++) {
      try {
        socket = await new Promise<ReturnType<typeof connect>>((resolve, reject) => {
          const candidate = connect(endpoint);
          candidate.once('connect', () => resolve(candidate));
          candidate.once('error', (error) => {
            candidate.destroy();
            reject(error);
          });
        });
        break;
      } catch (error) {
        if (!['ENOENT', 'ECONNREFUSED'].includes((error as NodeJS.ErrnoException).code ?? ''))
          throw error;
        if (!started) {
          startupLock = await acquireRelayStartupLock(startupLockPath);
          if (!startupLock) {
            await new Promise((resolve) => setTimeout(resolve, 100));
            continue;
          }
          // Recheck under the startup lock before removing a stale endpoint.
          try {
            const existing = await new Promise<ReturnType<typeof connect>>((resolve, reject) => {
              const candidate = connect(endpoint);
              candidate.once('connect', () => resolve(candidate));
              candidate.once('error', (error) => {
                candidate.destroy();
                reject(error);
              });
            });
            socket = existing;
            break;
          } catch (error) {
            if (!['ENOENT', 'ECONNREFUSED'].includes((error as NodeJS.ErrnoException).code ?? ''))
              throw error;
          }
          started = true;
          // Stale endpoints are removed only after a failed connection, never by killing a guessed PID.
          if (process.platform !== 'win32') await rm(endpoint, { force: true });
          const log = await open(join(root, 'relay.log'), 'a', 0o600);
          try {
            const child = spawn(process.execPath, [process.argv[1]!, '--daemon', root], {
              detached: true,
              stdio: ['ignore', log.fd, log.fd],
              windowsHide: true,
              env: process.env,
            });
            child.on('error', () => undefined);
            if (child.pid) await startupLock.setDaemon(child.pid);
            child.unref();
          } finally {
            await log.close();
          }
        }
        await new Promise((resolve) => setTimeout(resolve, 100));
      }
    }
  } finally {
    await startupLock?.release();
  }
  if (!socket) throw new Error('The SSH relay service did not start.');
  socket.on('error', () => {
    process.exitCode = 1;
    process.stdin.destroy();
  });
  socket.write(encodeRemoteFrame({ kind: 'relay.attach', token: secret }));
  process.stdin.pipe(socket);
  socket.pipe(process.stdout);
  process.stdin.once('end', () => socket?.destroy());
  socket.once('close', () => process.stdin.destroy());
}

// Import the complete deployed bundle before marking a release ready, without starting a service.
void (
  process.argv[2] === '--check'
    ? Promise.resolve()
    : process.argv[2] === '--daemon'
      ? daemon()
      : bridge()
).catch(() => {
  // stdout is exclusively binary protocol; authentication material never enters logs.
  process.stderr.write('The SSH relay could not start.\n');
  process.exitCode = 1;
});
