import type { ProviderRuntimeEvent } from '@hearth/contracts';

export type BufferedContentEvent = ProviderRuntimeEvent & {
  turnId: NonNullable<ProviderRuntimeEvent['turnId']>;
  payload: ProviderRuntimeEvent['payload'] & { delta: string };
};

export const CHAT_CONTENT_BUFFER_LIMIT = 24_000;
export const CHAT_CONTENT_FLUSH_INTERVAL_MS = 80;
export const CHAT_CONTENT_PUBLISH_THRESHOLD = 2_048;

export interface ChatContentBufferResult {
  events: BufferedContentEvent[];
  pending: boolean;
}

/** Publishes the first chunk immediately and coalesces later text per logical stream. */
export class ChatContentBuffer {
  private readonly pending = new Map<string, BufferedContentEvent>();
  private readonly published = new Set<string>();
  private readonly seen = new Map<string, Set<string>>();

  accept(event: BufferedContentEvent): ChatContentBufferResult {
    const turnKey = `${event.threadId}\0${event.agentId ?? ''}\0${event.turnId}\0${event.agentRunId ?? ''}`;
    const seen = this.seen.get(turnKey) ?? new Set<string>();
    if (seen.has(event.eventId)) return { events: [], pending: false };
    seen.add(event.eventId);
    this.seen.set(turnKey, seen);

    const block = event.payload.blockId ?? event.itemId ?? event.payload.stream ?? 'assistant';
    const key = `${turnKey}\0${event.type.startsWith('plan.') ? 'plan' : 'content'}\0${event.payload.stream ?? 'assistant'}\0${block}`;
    const previous = this.pending.get(key);
    if (event.type.endsWith('.completed')) {
      this.pending.delete(key);
      this.published.add(key);
      return {
        events: event.payload.delta.length > 0 ? [event] : [...(previous ? [previous] : []), event],
        pending: false,
      };
    }

    if (!this.published.has(key) && event.payload.delta.length > 0) {
      this.published.add(key);
      return { events: [event], pending: false };
    }
    if (event.payload.delta.length === 0) return { events: [], pending: false };
    const delta = `${previous?.payload.delta ?? ''}${event.payload.delta}`;
    const buffered = { ...event, payload: { ...event.payload, delta } };
    if (
      delta.length >= CHAT_CONTENT_PUBLISH_THRESHOLD ||
      delta.length > CHAT_CONTENT_BUFFER_LIMIT
    ) {
      this.pending.delete(key);
      this.published.add(key);
      return { events: [buffered], pending: false };
    }
    this.pending.set(key, buffered);
    return { events: [], pending: true };
  }

  drain(threadId?: string, turnId?: string): BufferedContentEvent[] {
    const result: BufferedContentEvent[] = [];
    for (const [key, event] of this.pending) {
      if ((threadId && event.threadId !== threadId) || (turnId && event.turnId !== turnId))
        continue;
      result.push(event);
      this.pending.delete(key);
    }
    return result;
  }

  forget(threadId: string, turnId?: string): void {
    const matches = (key: string) => {
      const [thread, , turn] = key.split('\0');
      return thread === threadId && (!turnId || turn === turnId);
    };
    for (const key of this.pending.keys()) if (matches(key)) this.pending.delete(key);
    for (const key of this.published) if (matches(key)) this.published.delete(key);
    for (const key of this.seen.keys()) {
      const [thread, , turn] = key.split('\0');
      if (thread === threadId && (!turnId || turn === turnId)) this.seen.delete(key);
    }
  }
}
