import { randomUUID } from 'node:crypto';
import type { MessagePortMain } from 'electron';
import {
  parseRuntimeResult,
  RuntimeEventEnvelopeSchema,
  RuntimeResponseSchema,
  type RuntimeError,
  type RuntimeEventEnvelope,
  type RuntimeMethod,
  type RuntimeRequest,
  type RuntimeResult,
  type ExecutionHost,
} from '@hearth/contracts';

interface PendingRequest {
  readonly method: RuntimeMethod;
  readonly timeout: ReturnType<typeof setTimeout> | undefined;
  readonly resolve: (value: any) => void;
  readonly reject: (error: Error) => void;
}

export class RuntimeRequestError extends Error {
  constructor(readonly runtimeError: RuntimeError) {
    super(`${runtimeError.code}: ${runtimeError.message}`);
    this.name = 'RuntimeRequestError';
  }
}

export class RuntimeClient {
  private readonly pending = new Map<string, PendingRequest>();
  private readonly eventListeners = new Set<(event: RuntimeEventEnvelope) => void>();
  private lastSequence = -1;

  constructor(private readonly port: MessagePortMain) {
    port.on('message', (event) => this.handleMessage(event.data));
    port.on('close', () => this.rejectAll(new Error('Hearth runtime connection closed.')));
    port.start();
  }

  request<M extends RuntimeMethod>(
    method: M,
    params: Extract<RuntimeRequest, { method: M }>['params'],
    timeoutMs: number | null = 30_000,
    host?: ExecutionHost,
  ): Promise<RuntimeResult<M>> {
    const id = randomUUID();
    return new Promise((resolve, reject) => {
      // Null delegates deadlines to the Runtime operation; disconnects still reject the request.
      const timeout =
        timeoutMs === null
          ? undefined
          : setTimeout(() => {
              this.pending.delete(id);
              reject(new Error(`Runtime request ${method} timed out.`));
            }, timeoutMs);
      this.pending.set(id, { method, timeout, resolve, reject });
      this.port.postMessage({ kind: 'request', id, method, params, ...(host ? { host } : {}) });
    });
  }

  subscribe(listener: (event: RuntimeEventEnvelope) => void): () => void {
    this.eventListeners.add(listener);
    return () => this.eventListeners.delete(listener);
  }

  close(): void {
    this.port.close();
    this.rejectAll(new Error('Hearth runtime client closed.'));
  }

  private handleMessage(value: unknown): void {
    const response = RuntimeResponseSchema.safeParse(value);
    if (response.success) {
      const pending = this.pending.get(response.data.id);
      if (!pending) return;
      clearTimeout(pending.timeout);
      this.pending.delete(response.data.id);
      if (response.data.ok) {
        try {
          pending.resolve(parseRuntimeResult(pending.method, response.data.result));
        } catch (error) {
          pending.reject(error instanceof Error ? error : new Error(String(error)));
        }
      } else pending.reject(new RuntimeRequestError(response.data.error));
      return;
    }
    const event = RuntimeEventEnvelopeSchema.safeParse(value);
    if (event.success && event.data.sequence > this.lastSequence) {
      this.lastSequence = event.data.sequence;
      for (const listener of this.eventListeners) listener(event.data);
    }
  }

  private rejectAll(error: Error): void {
    for (const pending of this.pending.values()) {
      clearTimeout(pending.timeout);
      pending.reject(error);
    }
    this.pending.clear();
  }
}
