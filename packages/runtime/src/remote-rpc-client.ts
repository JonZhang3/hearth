import { randomUUID } from 'node:crypto';
import type { Duplex } from 'node:stream';
import {
  RuntimeRequestSchema,
  RuntimeResponseSchema,
  RuntimeEventEnvelopeSchema,
  RemoteRelayHelloSchema,
  RemoteRelayControlSchema,
  REMOTE_REQUEST_MAX_TIMEOUT_MS,
  parseRuntimeResult,
  type RuntimeMethod,
  type RuntimeRequest,
  type RuntimeResult,
  type RuntimeEventEnvelope,
  type RemoteRelayHello,
} from '@hearth/contracts';
import { encodeRemoteFrame, RemoteFrameDecoder, decodeRemoteBytes } from './remote-frame.ts';
import { HearthRuntimeError } from './errors.ts';

type PendingRequest = {
  resolve: (value: unknown) => void;
  reject: (error: Error) => void;
  cleanup: () => void;
};

/** Owns one SSH channel incarnation and never retries operations whose remote outcome is unknown. */
export class RemoteRpcClient {
  private readonly channel: Duplex;
  private readonly pending = new Map<string, PendingRequest>();
  private readonly listeners = new Set<(event: RuntimeEventEnvelope) => void>();
  private closed = false;
  private eventSequence = 0;
  private onGap?: () => void;
  buildCompatible = true;
  private readonly closeListeners = new Set<() => void>();
  private readonly healthChecks = new Map<
    string,
    { resolve(): void; reject(error: Error): void; timer: ReturnType<typeof setTimeout> }
  >();
  private helloValue: RemoteRelayHello | undefined;
  private settleHello!: (value: RemoteRelayHello) => void;
  private rejectHello!: (error: Error) => void;
  readonly ready: Promise<RemoteRelayHello>;
  private readonly helloTimer: ReturnType<typeof setTimeout>;
  private heartbeatTimer: ReturnType<typeof setInterval> | undefined;
  private heartbeat: { id: string; deadline: number } | undefined;

  constructor(channel: Duplex, handshakeTimeoutMs = 10_000) {
    this.channel = channel;
    this.ready = new Promise((resolve, reject) => {
      this.settleHello = resolve;
      this.rejectHello = reject;
    });
    // The connection owner awaits readiness, but early channel errors must not become unhandled rejections.
    void this.ready.catch(() => undefined);
    this.helloTimer = setTimeout(
      () =>
        this.fail(
          new HearthRuntimeError(
            'REMOTE_HANDSHAKE_TIMEOUT',
            'The SSH relay did not answer its handshake.',
            true,
          ),
        ),
      handshakeTimeoutMs,
    );
    this.helloTimer.unref?.();
    const decoder = new RemoteFrameDecoder((value) => this.receive(value));
    channel.on('data', (data: Buffer) => {
      try {
        decoder.feed(data);
      } catch (error) {
        this.fail(error instanceof Error ? error : new Error('Invalid relay frame.'));
      }
    });
    channel.on('error', (error) => this.fail(error));
    channel.on('close', () =>
      this.fail(
        new HearthRuntimeError(
          'SSH_CONNECTION_LOST',
          'SSH connection lost; remote work is unverifiable.',
          true,
        ),
      ),
    );
    channel.on('end', () => {
      try {
        decoder.end();
      } catch (error) {
        this.fail(error as Error);
        return;
      }
      this.fail(
        new HearthRuntimeError('SSH_CONNECTION_LOST', 'The SSH relay channel ended.', true),
      );
    });
  }

  get hello(): RemoteRelayHello | undefined {
    return this.helloValue;
  }

  onEvent(listener: (event: RuntimeEventEnvelope) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  /** Start replay only after the owner has installed its event listener. */
  resumeEvents(
    cursor: { incarnation: string; sequence: number } | undefined,
    onGap: () => void,
  ): void {
    if (!this.helloValue) throw new Error('Relay handshake is incomplete.');
    this.eventSequence = cursor?.incarnation === this.helloValue.incarnation ? cursor.sequence : 0;
    this.onGap = onGap;
    if (cursor && cursor.incarnation !== this.helloValue.incarnation) onGap();
    this.send({
      kind: 'relay.resume',
      incarnation: this.helloValue.incarnation,
      sequence: this.eventSequence,
    });
  }

  /** Verifies responsiveness without executing or replaying a host operation. */
  async checkHealth(timeoutMs = 5_000): Promise<void> {
    await this.ready;
    if (this.closed)
      throw new HearthRuntimeError('SSH_CONNECTION_LOST', 'The SSH relay is disconnected.', true);
    const id = randomUUID();
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.healthChecks.delete(id);
        reject(
          new HearthRuntimeError(
            'REMOTE_SERVICE_UNRESPONSIVE',
            'The remote service is not responding. Existing sessions have been preserved.',
            true,
          ),
        );
      }, timeoutMs);
      this.healthChecks.set(id, { resolve, reject, timer });
      try {
        this.send({ kind: 'relay.ping', id });
      } catch (error) {
        clearTimeout(timer);
        this.healthChecks.delete(id);
        reject(error);
      }
    });
  }

  async request<M extends RuntimeMethod>(
    method: M,
    params: Extract<RuntimeRequest, { method: M }>['params'],
    options: {
      id?: string;
      timeoutMs?: number;
      signal?: AbortSignal;
      pluginPolicy?: import('@hearth/contracts').PluginPolicy;
    } = {},
  ): Promise<RuntimeResult<M>> {
    await this.ready;
    if (this.closed)
      throw new HearthRuntimeError('SSH_CONNECTION_LOST', 'The SSH relay is disconnected.', true);
    if (options.signal?.aborted)
      throw new HearthRuntimeError('REMOTE_REQUEST_CANCELED', 'The request was canceled.');
    if (this.pending.size >= 128)
      throw new HearthRuntimeError(
        'REMOTE_BUSY',
        'The SSH relay request limit has been reached.',
        true,
      );
    const id = options.id ?? randomUUID();
    if (this.pending.has(id))
      throw new HearthRuntimeError(
        'REMOTE_REQUEST_DUPLICATE',
        'This operation is already in flight.',
      );
    const request = RuntimeRequestSchema.parse({
      kind: 'request',
      id,
      method,
      params,
      pluginPolicy: options.pluginPolicy,
    });
    const timeoutMs = options.timeoutMs ?? 30_000;
    if (!Number.isFinite(timeoutMs) || timeoutMs < 1 || timeoutMs > REMOTE_REQUEST_MAX_TIMEOUT_MS)
      throw new HearthRuntimeError(
        'REMOTE_REQUEST_INVALID',
        'Remote request timeout is outside its limits.',
      );
    const result = await new Promise<unknown>((resolve, reject) => {
      const finish = (error: Error): void => {
        this.pending.delete(id);
        cleanup();
        try {
          this.send({ kind: 'relay.cancel', id });
        } catch {
          /* Cancellation does not prove the host stopped the operation. */
        }
        reject(error);
      };
      const timer = setTimeout(
        () =>
          finish(
            new HearthRuntimeError(
              'REMOTE_OUTCOME_UNKNOWN',
              'The SSH request timed out; verify its outcome before retrying.',
              false,
              undefined,
              { operationId: id },
            ),
          ),
        timeoutMs,
      );
      const onAbort = (): void =>
        finish(
          new HearthRuntimeError(
            'REMOTE_OUTCOME_UNKNOWN',
            'The SSH request was canceled; its remote outcome is unverified.',
            false,
            undefined,
            { operationId: id },
          ),
        );
      const cleanup = (): void => {
        clearTimeout(timer);
        options.signal?.removeEventListener('abort', onAbort);
      };
      this.pending.set(id, { resolve, reject, cleanup });
      options.signal?.addEventListener('abort', onAbort, { once: true });
      try {
        this.send(request);
      } catch (error) {
        this.pending.delete(id);
        cleanup();
        reject(error);
      }
    });
    return parseRuntimeResult(
      method,
      method === 'files.preview.read' ? decodeRemoteBytes(result) : result,
    );
  }

  close(): void {
    this.fail(
      new HearthRuntimeError('SSH_CONNECTION_LOST', 'The SSH relay channel was detached.', true),
    );
  }
  get isClosed(): boolean {
    return this.closed;
  }
  onClose(listener: () => void): () => void {
    this.closeListeners.add(listener);
    return () => this.closeListeners.delete(listener);
  }

  private send(value: unknown): void {
    if (this.closed)
      throw new HearthRuntimeError('SSH_CONNECTION_LOST', 'The SSH relay is disconnected.', true);
    const frame = encodeRemoteFrame(value);
    if (this.channel.writableLength + frame.length > 16 * 1024 * 1024)
      throw new HearthRuntimeError('REMOTE_BUSY', 'The SSH relay write queue is full.', true);
    this.channel.write(frame, (error?: Error | null) => {
      if (error) this.fail(error);
    });
  }

  private receive(value: unknown): void {
    if (this.closed) return;
    if (!this.helloValue) {
      const unavailable = RemoteRelayControlSchema.safeParse(value);
      if (unavailable.success && unavailable.data.kind === 'relay.unavailable') {
        this.fail(
          new HearthRuntimeError(
            unavailable.data.reason === 'absent'
              ? 'REMOTE_SERVICE_ABSENT'
              : 'REMOTE_SERVICE_UNRESPONSIVE',
            'The remote service is unavailable.',
            true,
          ),
        );
        return;
      }
      const hello = RemoteRelayHelloSchema.parse(value);
      this.helloValue = hello;
      clearTimeout(this.helloTimer);
      this.settleHello(hello);
      this.heartbeatTimer = setInterval(() => {
        if (this.heartbeat) {
          if (Date.now() >= this.heartbeat.deadline)
            this.fail(
              new HearthRuntimeError(
                'SSH_CONNECTION_LOST',
                'The SSH relay stopped answering heartbeats.',
                true,
              ),
            );
          return;
        }
        const id = randomUUID();
        this.heartbeat = { id, deadline: Date.now() + 20_000 };
        try {
          this.send({ kind: 'relay.ping', id });
        } catch (error) {
          this.fail(error as Error);
        }
      }, 5_000);
      this.heartbeatTimer.unref?.();
      return;
    }
    const control = RemoteRelayControlSchema.safeParse(value);
    if (control.success && control.data.kind === 'relay.pong') {
      if (control.data.id === this.heartbeat?.id) this.heartbeat = undefined;
      const check = this.healthChecks.get(control.data.id);
      if (check) {
        clearTimeout(check.timer);
        this.healthChecks.delete(control.data.id);
        check.resolve();
      }
      return;
    }
    if (control.success && control.data.kind === 'relay.gap') {
      this.onGap?.();
      this.eventSequence = control.data.sequence;
      return;
    }
    const response = RuntimeResponseSchema.safeParse(value);
    if (response.success) {
      const pending = this.pending.get(response.data.id);
      if (!pending) return;
      this.pending.delete(response.data.id);
      pending.cleanup();
      if (response.data.ok) pending.resolve(response.data.result);
      else
        pending.reject(
          new HearthRuntimeError(
            response.data.error.code,
            response.data.error.message,
            response.data.error.retryable,
            undefined,
            response.data.error.details,
          ),
        );
      return;
    }
    const event = RuntimeEventEnvelopeSchema.parse(value);
    if (event.runtimeInstanceId !== this.helloValue.incarnation)
      throw new Error('Unexpected relay event incarnation.');
    if (event.sequence > this.eventSequence) {
      for (const listener of this.listeners) listener(event);
      this.eventSequence = event.sequence;
    }
    this.send({ kind: 'relay.ack', sequence: this.eventSequence });
  }

  private fail(error: Error): void {
    if (this.closed) return;
    this.closed = true;
    clearTimeout(this.helloTimer);
    clearInterval(this.heartbeatTimer);
    if (!this.helloValue) this.rejectHello(error);
    for (const [id, pending] of this.pending) {
      pending.cleanup();
      pending.reject(
        new HearthRuntimeError(
          'REMOTE_OUTCOME_UNKNOWN',
          'The connection ended before the host confirmed this request.',
          false,
          undefined,
          { operationId: id },
        ),
      );
    }
    for (const check of this.healthChecks.values()) {
      clearTimeout(check.timer);
      check.reject(error);
    }
    this.healthChecks.clear();
    this.pending.clear();
    this.listeners.clear();
    this.channel.destroy();
    for (const listener of this.closeListeners) listener();
    this.closeListeners.clear();
  }
}
