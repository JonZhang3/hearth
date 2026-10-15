const INPUT_LIMIT_BYTES = 64 * 1024;

/** Splits terminal input with one linear Unicode pass while preserving write order at the caller. */
export function splitTerminalInput(value: string, limitBytes = INPUT_LIMIT_BYTES): string[] {
  // Three bytes per UTF-16 code unit bounds UTF-8 size, including unpaired surrogates.
  if (value.length * 3 <= limitBytes) return value ? [value] : [];
  const chunks: string[] = [];
  let current: string[] = [];
  let currentBytes = 0;
  for (const character of value) {
    const characterBytes = utf8CodePointBytes(character.codePointAt(0)!);
    if (currentBytes + characterBytes > limitBytes && current.length > 0) {
      chunks.push(current.join(''));
      current = [];
      currentBytes = 0;
    }
    current.push(character);
    currentBytes += characterBytes;
  }
  if (current.length > 0) chunks.push(current.join(''));
  return chunks;
}

/** Returns the UTF-8 width of one Unicode code point without allocating an encoded prefix. */
function utf8CodePointBytes(codePoint: number): number {
  if (codePoint <= 0x7f) return 1;
  if (codePoint <= 0x7ff) return 2;
  if (codePoint <= 0xffff) return 3;
  return 4;
}

/** Coalesces input and bounds outstanding RPCs without pacing every event by round-trip time. */
export class TerminalInputQueue {
  private pending: Array<{ sessionId: string; data: string; transient?: boolean }> = [];
  private readonly inFlight = new Map<Promise<void>, string>();
  private readonly failedSessions = new Set<string>();
  private scheduled = false;
  private disposed = false;
  private readonly waiters = new Set<() => void>();

  constructor(
    private readonly write: (sessionId: string, data: string) => Promise<unknown>,
    private readonly isWritable: (sessionId: string) => boolean,
    private readonly onError: (sessionId: string, reason: unknown) => void,
    private readonly maxInFlight = 1,
    private readonly observe?: (pending: number, inFlight: number) => void,
  ) {}

  enqueue(sessionId: string, data: string): void {
    if (!data || this.disposed || this.failedSessions.has(sessionId) || !this.isWritable(sessionId))
      return;
    for (const chunk of splitTerminalInput(data)) this.pending.push({ sessionId, data: chunk });
    this.observe?.(this.pending.length, this.inFlight.size);
    this.schedule();
  }

  /** Transient gestures may not accumulate behind keyboard input or an outstanding RPC. */
  canAcceptTransient(): boolean {
    return !this.disposed && !this.pending.length && !this.inFlight.size;
  }

  enqueueTransient(sessionId: string, data: string): void {
    if (
      !this.canAcceptTransient() ||
      !data ||
      this.failedSessions.has(sessionId) ||
      !this.isWritable(sessionId)
    )
      return;
    for (const chunk of splitTerminalInput(data))
      this.pending.push({ sessionId, data: chunk, transient: true });
    this.observe?.(this.pending.length, this.inFlight.size);
    this.schedule();
  }

  discardTransient(): void {
    this.pending = this.pending.filter((item) => !item.transient);
    this.settleWaiters();
  }

  async waitForDrain(): Promise<void> {
    if (!this.pending.length && !this.inFlight.size) return;
    await new Promise<void>((resolve) => this.waiters.add(resolve));
  }

  dispose(): void {
    this.disposed = true;
    this.pending.length = 0;
    this.settleWaiters();
  }

  private schedule(): void {
    if (this.scheduled || this.disposed) return;
    this.scheduled = true;
    queueMicrotask(() => {
      this.scheduled = false;
      this.drain();
    });
  }

  private drain(): void {
    while (!this.disposed && this.pending.length && this.inFlight.size < this.maxInFlight) {
      const first = this.pending.shift()!;
      if (!this.isWritable(first.sessionId) || this.failedSessions.has(first.sessionId)) continue;
      let data = first.data;
      let bytes = new TextEncoder().encode(data).byteLength;
      while (this.pending[0]?.sessionId === first.sessionId) {
        const nextBytes = new TextEncoder().encode(this.pending[0].data).byteLength;
        if (bytes + nextBytes > INPUT_LIMIT_BYTES) break;
        data += this.pending.shift()!.data;
        bytes += nextBytes;
      }
      // Invoke synchronously in FIFO order; only completion is concurrent.
      let result: Promise<unknown>;
      try {
        result = this.write(first.sessionId, data);
      } catch (reason) {
        result = Promise.reject(reason);
      }
      const task = Promise.resolve(result)
        .then(
          () => undefined,
          (reason) => {
            if (this.failedSessions.has(first.sessionId)) return;
            this.failedSessions.add(first.sessionId);
            this.pending = this.pending.filter((item) => item.sessionId !== first.sessionId);
            if (!this.disposed) this.onError(first.sessionId, reason);
          },
        )
        .finally(() => {
          this.inFlight.delete(task);
          if (![...this.inFlight.values()].includes(first.sessionId))
            this.failedSessions.delete(first.sessionId);
          this.schedule();
          this.settleWaiters();
        });
      this.inFlight.set(task, first.sessionId);
      this.observe?.(this.pending.length, this.inFlight.size);
    }
    this.settleWaiters();
  }

  private settleWaiters(): void {
    if (!this.disposed && (this.pending.length || this.inFlight.size)) return;
    for (const resolve of this.waiters) resolve();
    this.waiters.clear();
  }
}
