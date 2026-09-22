import {
  RuntimeEventSchema,
  type RuntimeEvent,
  type RuntimeEventEnvelope,
  type RuntimeInstanceId,
} from '@hearth/contracts';
import { AsyncQueue } from './async-queue';

export class RuntimeEventBus {
  private readonly subscribers = new Set<AsyncQueue<RuntimeEventEnvelope>>();
  private readonly listeners = new Set<(envelope: RuntimeEventEnvelope) => void>();
  private sequence = 0;

  constructor(private readonly runtimeInstanceId: RuntimeInstanceId) {}

  /** Captures the event watermark synchronously with a navigation snapshot. */
  watermark(): { runtimeInstanceId: RuntimeInstanceId; sequence: number } {
    return { runtimeInstanceId: this.runtimeInstanceId, sequence: this.sequence };
  }

  publish(event: RuntimeEvent): RuntimeEventEnvelope {
    const validatedEvent = RuntimeEventSchema.parse(event);
    const envelope = {
      kind: 'event' as const,
      runtimeInstanceId: this.runtimeInstanceId,
      sequence: ++this.sequence,
      event: validatedEvent,
    };
    for (const subscriber of this.subscribers) subscriber.push(envelope);
    for (const listener of this.listeners) listener(envelope);
    return envelope;
  }

  subscribe(): AsyncIterable<RuntimeEventEnvelope> {
    const queue = new AsyncQueue<RuntimeEventEnvelope>();
    this.subscribers.add(queue);
    return queue;
  }

  /** Registers a disposable listener for bounded internal request/response coordination. */
  on(listener: (envelope: RuntimeEventEnvelope) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  close(): void {
    for (const subscriber of this.subscribers) subscriber.close();
    this.subscribers.clear();
    this.listeners.clear();
  }
}
