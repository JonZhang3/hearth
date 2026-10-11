import { randomUUID } from 'node:crypto';
import type {
  SshConnectionProfileId,
  SshConnectionState,
  SshPrompt,
  SshPromptAnswer,
} from '@hearth/contracts';
import type { RuntimeEventBus } from './event-bus.ts';
import type { SshTargetManager } from './ssh-target-manager.ts';
import {
  connectSshTransport,
  type SshTransport,
  type SshQuestion,
  type SshAsk,
} from './ssh-transport.ts';
import { HearthRuntimeError, toRuntimeError } from './errors.ts';

type Connection = {
  state: SshConnectionState;
  abort: AbortController;
  transport?: SshTransport;
  connecting?: Promise<SshConnectionState>;
};
type PendingPrompt = {
  prompt: SshPrompt;
  resolve: (answer: string) => void;
  reject: (error: Error) => void;
  timer: ReturnType<typeof setTimeout>;
};

/** Owns SSH generations and memory-only authentication requests in the supervised Runtime. */
export class SshConnectionManager {
  private readonly targets: SshTargetManager;
  private readonly events: RuntimeEventBus;
  private readonly trustPath: string;
  private readonly connections = new Map<SshConnectionProfileId, Connection>();
  private readonly prompts = new Map<string, PendingPrompt>();
  private closed = false;
  private readonly operations = new Set<Connection>();

  /** Authentication ownership for explicit operations without replacing a workspace connection. */
  authenticationScope(id: SshConnectionProfileId): { ask: SshAsk; close(): void } {
    if (this.closed) throw new HearthRuntimeError('RUNTIME_CLOSED', 'The SSH manager is closed.');
    const connection: Connection = {
      abort: new AbortController(),
      state: { connectionProfileId: id, generation: randomUUID(), status: 'connecting' },
    };
    this.operations.add(connection);
    return {
      ask: (question) => this.ask(connection, question),
      close: () => {
        this.operations.delete(connection);
        connection.abort.abort();
        this.cancelPrompts(connection);
      },
    };
  }

  constructor(targets: SshTargetManager, events: RuntimeEventBus, trustPath: string) {
    this.targets = targets;
    this.events = events;
    this.trustPath = trustPath;
  }
  /** Updates future OpenSSH children while preserving existing remote processes. */
  updateManagedIdentity(id: SshConnectionProfileId, path?: string): void {
    this.connections.get(id)?.transport?.updateManagedIdentity?.(path);
  }

  list(): SshConnectionState[] {
    return [...this.connections.values()].map(({ state }) => ({ ...state }));
  }
  listPrompts(): SshPrompt[] {
    return [...this.prompts.values()].map(({ prompt }) => ({ ...prompt }));
  }
  label(id: SshConnectionProfileId): string {
    return this.targets.require(id).label;
  }

  async connect(id: SshConnectionProfileId): Promise<SshConnectionState> {
    if (this.closed)
      throw new HearthRuntimeError('RUNTIME_CLOSED', 'The SSH connection manager is closed.');
    const existing = this.connections.get(id);
    if (existing?.connecting) return existing.connecting;
    if (existing?.state.status === 'connected') return existing.state;
    this.targets.require(id);
    const connection: Connection = {
      abort: new AbortController(),
      state: { connectionProfileId: id, generation: randomUUID(), status: 'connecting' },
    };
    this.connections.set(id, connection);
    this.publish(connection);
    connection.connecting = (async () => {
      try {
        const { target, config } = await this.targets.resolveExecutionTarget(id);
        this.assertCurrent(connection);
        const transport = await connectSshTransport(
          target,
          config,
          this.trustPath,
          (question) => this.ask(connection, question),
          connection.abort.signal,
        );
        try {
          this.assertCurrent(connection);
        } catch (error) {
          transport.close();
          throw error;
        }
        connection.transport = transport;
        transport.onClose(() => {
          if (this.isCurrent(connection) && connection.state.status === 'connected') {
            connection.state = { ...connection.state, status: 'disconnected' };
            this.publish(connection);
            this.cancelPrompts(connection);
          }
        });
        // OpenSSH is lazy until its first exec; authenticate a bounded, shell-independent echo probe.
        if (transport.kind === 'openssh') {
          const sentinel = `hearth-${randomUUID()}`;
          const channel = await transport.exec(`echo ${sentinel}`);
          await new Promise<void>((resolve, reject) => {
            let output = '';
            const timer = setTimeout(() => {
              channel.destroy();
              reject(
                new HearthRuntimeError(
                  'SSH_AUTHENTICATION_TIMEOUT',
                  'SSH authentication timed out.',
                ),
              );
            }, 180_000);
            channel.on('data', (bytes: Buffer) => {
              output += bytes;
              if (output.length > 64 * 1024)
                channel.destroy(new Error('SSH probe exceeds its output limit.'));
            });
            channel.once('error', (error) => {
              clearTimeout(timer);
              reject(error);
            });
            channel.once('end', () => {
              clearTimeout(timer);
              if (output.split(/\r?\n/).includes(sentinel)) resolve();
              else
                reject(
                  new HearthRuntimeError(
                    'SSH_CONNECTION_FAILED',
                    'SSH did not complete its connection probe.',
                  ),
                );
            });
            channel.once('close', () => {
              clearTimeout(timer);
              reject(new HearthRuntimeError('SSH_CONNECTION_LOST', 'SSH probe closed.'));
            });
          });
        }
        this.assertCurrent(connection);
        connection.state = { ...connection.state, status: 'connected', transport: transport.kind };
        this.publish(connection);
        return connection.state;
      } catch (error) {
        connection.transport?.close();
        this.cancelPrompts(connection);
        if (this.isCurrent(connection)) {
          const { code, message } = toRuntimeError(error);
          connection.state = { ...connection.state, status: 'error', error: { code, message } };
          this.publish(connection);
        }
        throw error;
      } finally {
        connection.connecting = undefined;
      }
    })();
    return connection.connecting;
  }

  requireTransport(id: SshConnectionProfileId): SshTransport {
    const connection = this.connections.get(id);
    if (connection?.state.status !== 'connected' || !connection.transport)
      throw new HearthRuntimeError(
        'SSH_CONNECTION_REQUIRED',
        'Connect the SSH target before accessing its workspaces.',
        true,
      );
    return connection.transport;
  }
  disconnect(id: SshConnectionProfileId): void {
    const connection = this.connections.get(id);
    if (!connection) return;
    connection.state = { ...connection.state, status: 'disconnected' };
    connection.abort.abort();
    this.publish(connection);
    this.cancelPrompts(connection);
    connection.transport?.close();
  }
  assertRemovable(id: SshConnectionProfileId): void {
    const connection = this.connections.get(id);
    if (connection && ['connected', 'connecting'].includes(connection.state.status))
      throw new HearthRuntimeError(
        'SSH_TARGET_REMOVE_BLOCKED',
        'Disconnect the SSH target before removing it.',
      );
  }
  answer(input: SshPromptAnswer): void {
    const pending = this.prompts.get(input.id);
    if (!pending || pending.prompt.generation !== input.generation)
      throw new HearthRuntimeError(
        'SSH_PROMPT_EXPIRED',
        'This SSH authentication request has expired.',
      );
    this.finishPrompt(pending);
    if (!input.accepted)
      pending.reject(
        new HearthRuntimeError('SSH_AUTHENTICATION_CANCELED', 'SSH authentication was canceled.'),
      );
    else pending.resolve(pending.prompt.kind === 'host-key' ? 'yes' : (input.value ?? ''));
  }
  close(): void {
    this.closed = true;
    for (const id of this.connections.keys()) this.disconnect(id);
    for (const connection of this.operations) this.cancelPrompts(connection);
    this.operations.clear();
  }

  private ask(connection: Connection, question: SshQuestion): Promise<string> {
    this.assertCurrent(connection);
    if (this.prompts.size >= 16)
      throw new HearthRuntimeError('SSH_PROMPT_LIMIT', 'Too many SSH authentication requests.');
    const prompt: SshPrompt = {
      ...question,
      id: randomUUID(),
      connectionProfileId: connection.state.connectionProfileId,
      generation: connection.state.generation,
    };
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        const pending = this.prompts.get(prompt.id);
        if (pending) {
          this.finishPrompt(pending);
          reject(
            new HearthRuntimeError('SSH_AUTHENTICATION_TIMEOUT', 'SSH authentication timed out.'),
          );
        }
      }, 180_000);
      const pending = { prompt, resolve, reject, timer };
      this.prompts.set(prompt.id, pending);
      this.events.publish({ type: 'ssh.prompt', prompt });
    });
  }
  private finishPrompt(pending: PendingPrompt): void {
    clearTimeout(pending.timer);
    this.prompts.delete(pending.prompt.id);
    this.events.publish({ type: 'ssh.prompt.closed', id: pending.prompt.id });
  }
  private cancelPrompts(connection: Connection): void {
    for (const pending of this.prompts.values())
      if (pending.prompt.generation === connection.state.generation) {
        this.finishPrompt(pending);
        pending.reject(
          new HearthRuntimeError('SSH_AUTHENTICATION_CANCELED', 'SSH connection detached.'),
        );
      }
  }
  private isCurrent(connection: Connection): boolean {
    return (
      !this.closed &&
      (this.operations.has(connection) ||
        this.connections.get(connection.state.connectionProfileId) === connection) &&
      connection.state.status !== 'disconnected'
    );
  }
  private assertCurrent(connection: Connection): void {
    if (!this.isCurrent(connection))
      throw new HearthRuntimeError(
        'SSH_CONNECTION_STALE',
        'This SSH connection attempt is no longer current.',
      );
  }
  private publish(connection: Connection): void {
    this.events.publish({ type: 'ssh.connection', state: connection.state });
  }
}
