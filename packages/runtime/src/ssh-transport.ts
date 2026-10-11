import ssh2, { type Client as SshClient, type AnyAuthMethod, type ClientChannel } from 'ssh2';
const { Client, utils } = ssh2;
import { mkdir, open, rm } from 'node:fs/promises';
import { spawn, type ChildProcessWithoutNullStreams } from 'node:child_process';
import { createServer } from 'node:net';
import { Duplex } from 'node:stream';
import { randomBytes } from 'node:crypto';
import { join } from 'node:path';
import type { SshTarget, SshResolvedConfig, SshPrompt } from '@hearth/contracts';
import { buildSystemSshArgs, findSystemSsh, type SshExecutionTarget } from './ssh-config.ts';
import { SshHostTrustStore } from './ssh-host-trust.ts';
import { HearthRuntimeError } from './errors.ts';
import { createSshAskpass } from './ssh-askpass.ts';

export type SshQuestion = Pick<SshPrompt, 'kind' | 'message' | 'fingerprint' | 'algorithm'>;
export type SshAsk = (question: SshQuestion) => Promise<string>;
export interface SshTransport {
  readonly kind: 'ssh2' | 'openssh';
  exec(command: string): Promise<Duplex>;
  forward(host: string, port: number): Promise<Duplex>;
  close(): void;
  onClose(listener: () => void): () => void;
  updateManagedIdentity?(path?: string): void;
}

/** Config-backed connections use OpenSSH so unsupported Match and security options remain authoritative. */
export async function connectSshTransport(
  target: SshTarget,
  config: SshResolvedConfig,
  trustPath: string,
  ask: SshAsk,
  signal?: AbortSignal,
): Promise<SshTransport> {
  signal?.throwIfAborted();
  if (
    (target as SshExecutionTarget).managedIdentityFile ||
    target.source === 'ssh-config' ||
    config.proxyCommand ||
    config.proxyJump ||
    config.gssapiAuthentication
  )
    return new OpenSshTransport(target, config, trustPath, ask);
  const methods: AnyAuthMethod[] = [{ type: 'none', username: config.user ?? target.username }];
  const username = config.user ?? target.username;
  const agent =
    config.identityAgent === 'none'
      ? undefined
      : (config.identityAgent ?? process.env.SSH_AUTH_SOCK);
  if (agent && !config.identitiesOnly) methods.push({ type: 'agent', username, agent });
  for (const path of config.identityFiles) {
    let file;
    let bytes: Buffer;
    try {
      file = await open(path, 'r');
      if ((await file.stat()).size > 1024 * 1024)
        throw new Error('SSH identity exceeds its read limit.');
      bytes = await file.readFile();
      if (bytes.length > 1024 * 1024) throw new Error('SSH identity exceeds its read limit.');
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code === 'ENOENT') continue;
      throw error;
    } finally {
      await file?.close();
    }
    let parsed = utils.parseKey(bytes);
    if (parsed instanceof Error && /encrypted|passphrase/i.test(parsed.message)) {
      const passphrase = await ask({
        kind: 'passphrase',
        message: `Passphrase for SSH identity ${path}`,
      });
      parsed = utils.parseKey(bytes, passphrase);
    }
    bytes.fill(0);
    if (parsed instanceof Error) return new OpenSshTransport(target, config, trustPath, ask);
    for (const key of Array.isArray(parsed) ? parsed : [parsed]) {
      if (key.type.startsWith('sk-')) return new OpenSshTransport(target, config, trustPath, ask);
      methods.push({ type: 'publickey', username, key });
    }
  }
  if (agent && config.identitiesOnly) {
    // ssh2 cannot restrict agent identities to OpenSSH IdentityFile selections.
    return new OpenSshTransport(target, config, trustPath, ask);
  }
  const trust = new SshHostTrustStore(trustPath);
  const client = new Client();
  let verificationError: Error | undefined;
  let index = 0;
  let passwordTried = false;
  let interactiveTried = false;
  await new Promise<void>((resolve, reject) => {
    const abort = (): void => {
      client.destroy();
      reject(new HearthRuntimeError('SSH_AUTHENTICATION_CANCELED', 'SSH connection canceled.'));
    };
    signal?.addEventListener('abort', abort, { once: true });
    client.once('ready', () => {
      signal?.removeEventListener('abort', abort);
      resolve();
    });
    client.once('close', () => signal?.removeEventListener('abort', abort));
    client.once('error', (error) => {
      client.destroy();
      reject(verificationError ?? error);
    });
    client.once('close', () =>
      reject(
        verificationError ??
          new HearthRuntimeError('SSH_CONNECTION_LOST', 'SSH closed during authentication.'),
      ),
    );
    client.connect({
      host: config.hostname,
      port: config.port,
      username,
      readyTimeout: 180_000,
      keepaliveInterval: 10_000,
      keepaliveCountMax: 3,
      agentForward: config.forwardAgent,
      ...(agent ? { agent } : {}),
      hostVerifier: (key: Buffer, callback: (accepted: boolean) => void) => {
        void (async () => {
          signal?.throwIfAborted();
          const result = await trust.inspect(config, key);
          if (result.status === 'unknown') {
            const answer = await ask({
              kind: 'host-key',
              message: `Trust SSH host ${result.key.lookup}?`,
              fingerprint: result.key.fingerprint,
              algorithm: result.key.algorithm,
            });
            if (answer !== 'yes')
              throw new HearthRuntimeError(
                'SSH_HOST_KEY_REJECTED',
                'The SSH host key was not accepted.',
              );
            // Recheck all policy files immediately before saving the exact handshake key.
            await trust.inspect(config, key);
            signal?.throwIfAborted();
            await trust.confirm(result.key);
          }
          callback(true);
        })().catch((error: unknown) => {
          verificationError =
            error instanceof Error ? error : new Error('SSH host verification failed.');
          callback(false);
        });
      },
      authHandler: (allowed, _partial, callback) => {
        void (async () => {
          while (index < methods.length) {
            const method = methods[index++]!;
            if (!allowed || allowed.includes(method.type === 'agent' ? 'publickey' : method.type)) {
              callback(method);
              return;
            }
          }
          if (allowed?.includes('password') && !passwordTried) {
            passwordTried = true;
            callback({
              type: 'password',
              username,
              password: await ask({
                kind: 'password',
                message: `SSH password for ${username}@${config.hostname}`,
              }),
            });
            return;
          }
          if (allowed?.includes('keyboard-interactive') && !interactiveTried) {
            interactiveTried = true;
            callback({
              type: 'keyboard-interactive',
              username,
              prompt: (_name, instructions, _lang, prompts, finish) => {
                void Promise.all(
                  prompts.map((prompt) =>
                    ask({
                      kind: 'challenge',
                      message: `${instructions}\n${prompt.prompt}`.slice(0, 8192),
                    }),
                  ),
                ).then(finish, () => {
                  finish([]);
                  client.destroy();
                });
              },
            });
            return;
          }
          client.destroy();
        })().catch(() => {
          client.destroy();
        });
      },
    });
  });
  return new BuiltInSshTransport(client);
}

class BuiltInSshTransport implements SshTransport {
  readonly kind = 'ssh2' as const;
  private readonly client: SshClient;
  constructor(client: SshClient) {
    this.client = client;
  }
  exec(command: string): Promise<ClientChannel> {
    return new Promise((resolve, reject) =>
      this.client.exec(command, { pty: false }, (error, channel) => {
        if (error) {
          reject(error);
          return;
        }
        channel.stderr.resume();
        resolve(channel);
      }),
    );
  }
  forward(host: string, port: number): Promise<ClientChannel> {
    return new Promise((resolve, reject) =>
      this.client.forwardOut('127.0.0.1', 0, host, port, (error, channel) =>
        error ? reject(error) : resolve(channel),
      ),
    );
  }
  close(): void {
    this.client.destroy();
  }
  onClose(listener: () => void): () => void {
    this.client.once('close', listener);
    return () => this.client.removeListener('close', listener);
  }
}

/** Owns OpenSSH children without allocating a PTY that could corrupt the relay byte stream. */
export class OpenSshTransport implements SshTransport {
  readonly kind = 'openssh' as const;
  private readonly children = new Set<ChildProcessWithoutNullStreams>();
  private readonly listeners = new Set<() => void>();
  private closed = false;
  private target: SshExecutionTarget;
  private readonly config: SshResolvedConfig;
  private readonly trustPath: string;
  private readonly ask: SshAsk;
  private readonly secrets = new Map<string, string>();
  private readonly argumentOverride?: string[];
  constructor(
    target: SshTarget,
    config: SshResolvedConfig,
    trustPath: string,
    ask: SshAsk,
    argumentOverride?: string[],
  ) {
    this.argumentOverride = argumentOverride;
    this.target = target;
    this.config = config;
    this.trustPath = trustPath;
    this.ask = async (question) => {
      if (question.kind !== 'password' && question.kind !== 'passphrase') return ask(question);
      const cached = this.secrets.get(question.message);
      if (cached !== undefined) return cached;
      const value = await ask(question);
      if (!this.closed) this.secrets.set(question.message, value);
      return value;
    };
  }

  /** A future exec uses the current association without terminating already-running children. */
  updateManagedIdentity(path?: string): void {
    this.target = { ...this.target, managedIdentityFile: path };
  }

  async exec(command: string): Promise<Duplex> {
    return this.launch(command);
  }
  private async launch(command?: string, forwardingArgs: string[] = []): Promise<Duplex> {
    if (this.closed) throw new HearthRuntimeError('SSH_CONNECTION_LOST', 'SSH is disconnected.');
    const executable = findSystemSsh();
    if (!executable)
      throw new HearthRuntimeError(
        'SSH_CLIENT_UNAVAILABLE',
        'System OpenSSH client is unavailable.',
      );
    const directory = join(this.trustPath, '..', `askpass-${randomBytes(12).toString('hex')}`);
    await mkdir(directory, { recursive: true, mode: 0o700 });
    let helper: Awaited<ReturnType<typeof createSshAskpass>>;
    try {
      helper = await createSshAskpass(directory);
    } catch (error) {
      await rm(directory, { recursive: true, force: true });
      throw error;
    }
    if (this.closed) {
      await rm(directory, { recursive: true, force: true });
      throw new HearthRuntimeError('SSH_CONNECTION_LOST', 'SSH is disconnected.');
    }
    const token = randomBytes(32).toString('hex');
    let stderr = '';
    let authenticationError: Error | undefined;
    const sockets = new Set<import('node:net').Socket>();
    const server = createServer((socket) => {
      sockets.add(socket);
      socket.once('close', () => sockets.delete(socket));
      socket.setTimeout(180_000, () => socket.destroy());
      let input = Buffer.alloc(0);
      let handled = false;
      socket.on('data', (bytes) => {
        if (handled) return;
        input = Buffer.concat([input, Buffer.isBuffer(bytes) ? bytes : Buffer.from(bytes)]);
        if (input.length > 64 * 1024) {
          socket.destroy();
          return;
        }
        if (!input.includes(0)) return;
        handled = true;
        void (async () => {
          // NUL terminates the prompt; the two preceding lines cannot contain newlines.
          const text = input.subarray(0, input.indexOf(0)).toString('utf8');
          const first = text.indexOf('\n');
          const second = text.indexOf('\n', first + 1);
          const request = {
            token: text.slice(0, first),
            hint: text.slice(first + 1, second),
            prompt: text.slice(second + 1),
          };
          if (first < 0 || second < 0 || request.token !== token || request.prompt.length > 8192)
            throw new Error('Invalid SSH authentication request.');
          const hostKey =
            request.hint === 'confirm' || /continue connecting.*yes\/no/i.test(request.prompt);
          const fingerprint = hostKey
            ? /SHA256:[A-Za-z0-9+/]+/.exec(`${request.prompt}\n${stderr}`)?.[0]
            : undefined;
          if (hostKey && !fingerprint)
            throw new Error('OpenSSH did not provide a host fingerprint.');
          const value = await this.ask({
            kind: hostKey
              ? 'host-key'
              : /passphrase/i.test(request.prompt)
                ? 'passphrase'
                : /password/i.test(request.prompt)
                  ? 'password'
                  : 'challenge',
            message: request.prompt,
            ...(fingerprint ? { fingerprint } : {}),
          });
          socket.end(`ok\n${value}\n`);
        })().catch((error: unknown) => {
          authenticationError =
            error instanceof Error ? error : new Error('SSH authentication failed.');
          socket.end('error\n');
        });
      });
      socket.on('error', () => undefined);
    });
    await new Promise<void>((resolve, reject) => {
      server.once('error', reject);
      server.listen(0, '127.0.0.1', resolve);
    });
    const address = server.address();
    if (!address || typeof address === 'string') {
      server.close();
      throw new Error('SSH askpass did not bind a loopback port.');
    }
    if (this.closed) {
      server.close();
      await rm(directory, { recursive: true, force: true });
      throw new HearthRuntimeError('SSH_CONNECTION_LOST', 'SSH is disconnected.');
    }
    const knownHosts = [
      ...new Set([
        this.trustPath,
        ...this.config.userKnownHostsFiles.filter((path) => path !== 'none'),
      ]),
    ];
    const quotedPaths = knownHosts
      .map((path) => `"${path.replaceAll('\\', '\\\\').replaceAll('"', '\\"')}"`)
      .join(' ');
    const strict = ['yes', 'true'].includes(this.config.strictHostKeyChecking.toLowerCase())
      ? 'yes'
      : 'ask';
    const args = [
      '-T',
      '-o',
      'ControlMaster=no',
      '-o',
      'ControlPath=none',
      '-o',
      'ServerAliveInterval=10',
      '-o',
      'ServerAliveCountMax=3',
      '-o',
      `StrictHostKeyChecking=${strict}`,
      '-o',
      `UserKnownHostsFile=${quotedPaths}`,
      ...forwardingArgs,
      ...(this.argumentOverride ?? buildSystemSshArgs(this.target).slice(1)),
      ...(command ? [command] : []),
    ];
    const child = spawn(executable, args, {
      windowsHide: true,
      env: {
        ...process.env,
        ...helper.env,
        SSH_ASKPASS: helper.wrapper,
        SSH_ASKPASS_REQUIRE: 'force',
        DISPLAY: process.env.DISPLAY || ':0',
        HEARTH_ASKPASS_PORT: String(address.port),
        HEARTH_ASKPASS_TOKEN: token,
      },
    });
    this.children.add(child);
    const channel = new Duplex({
      read() {
        child.stdout.resume();
      },
      write(bytes, encoding, callback) {
        child.stdin.write(bytes, encoding, callback);
      },
      final(callback) {
        child.stdin.end(callback);
      },
      destroy(error, callback) {
        child.kill();
        callback(error);
      },
    });
    child.stdout.on('data', (bytes: Buffer) => {
      if (!channel.push(bytes)) child.stdout.pause();
    });
    let stdoutEnded = false;
    let exitCode: number | null | undefined;
    const finishRead = (): void => {
      if (stdoutEnded && exitCode === 0) channel.push(null);
    };
    child.stdout.once('end', () => {
      stdoutEnded = true;
      finishRead();
    });
    child.stdin.on('error', (error) => channel.destroy(error));
    const cleanup = (): void => {
      server.close();
      for (const socket of sockets) socket.destroy();
      this.children.delete(child);
      void rm(directory, { recursive: true, force: true }).catch(() => undefined);
    };
    child.stderr.on('data', (bytes: Buffer) => {
      stderr = (stderr + bytes.toString('utf8')).slice(-16 * 1024);
    });
    child.once('error', (error) => {
      cleanup();
      channel.destroy(error);
    });
    child.once('exit', (code) => {
      cleanup();
      exitCode = code;
      channel.emit('exit', code);
      if (code !== 0) {
        this.secrets.clear();
        channel.destroy(
          authenticationError ??
            new HearthRuntimeError(
              'SSH_CONNECTION_FAILED',
              this.argumentOverride
                ? `OpenSSH exited with code ${code}: ${
                    stderr
                      .replace(/\x1b\[[0-9;]*[A-Za-z]/g, '')
                      .slice(-2048)
                      .trim() || 'Connection or remote command failed.'
                  }`
                : 'OpenSSH connection failed.',
            ),
        );
      } else finishRead();
    });
    channel.once('close', () => {
      cleanup();
      child.kill();
    });
    return channel;
  }

  async forward(host: string, port: number): Promise<Duplex> {
    // -W creates an authenticated direct-tcpip channel and applies the same trust policy.
    if (!host || /[\r\n\0]/.test(host) || !Number.isInteger(port) || port < 1 || port > 65535)
      throw new Error('Invalid SSH forwarding destination.');
    return this.launch(undefined, ['-W', `${host.includes(':') ? `[${host}]` : host}:${port}`]);
  }
  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.secrets.clear();
    for (const child of this.children) child.kill();
    for (const listener of this.listeners) listener();
    this.listeners.clear();
  }
  onClose(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }
}
