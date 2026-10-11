import {
  RuntimeEventSchema,
  type RuntimeEvent,
  type RuntimeEventEnvelope,
  type RuntimeInstanceId,
} from '@hearth/contracts';
import { AsyncQueue } from './async-queue.ts';

export class RuntimeEventBus {
  private readonly subscribers = new Set<AsyncQueue<RuntimeEventEnvelope>>();
  private readonly listeners = new Set<(envelope: RuntimeEventEnvelope) => void>();
  private sequence = 0;
  private readonly pendingEvents: RuntimeEventEnvelope[] = [];
  private publishing = false;
  private readonly runtimeInstanceId: RuntimeInstanceId;

  constructor(runtimeInstanceId: RuntimeInstanceId) {
    this.runtimeInstanceId = runtimeInstanceId;
  }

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
    // Nested projections must reach every consumer in sequence order, including live relay pumps.
    this.pendingEvents.push(envelope);
    if (!this.publishing) {
      this.publishing = true;
      try {
        while (this.pendingEvents.length) {
          const next = this.pendingEvents.shift()!;
          for (const subscriber of this.subscribers) subscriber.push(next);
          for (const listener of this.listeners) listener(next);
        }
      } finally {
        this.publishing = false;
      }
    }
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
    this.pendingEvents.length = 0;
    for (const subscriber of this.subscribers) subscriber.close();
    this.subscribers.clear();
    this.listeners.clear();
  }
}
