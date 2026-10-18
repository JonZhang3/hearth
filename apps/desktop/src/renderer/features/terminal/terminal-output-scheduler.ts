import { splitTerminalInput } from './terminal-input';

interface OutputTarget {
  write(data: string, callback: () => void): void;
}
interface OutputOptions {
  isVisible(): boolean;
  onFailure(reason: unknown): void;
  observe?(stage: string, fields: { pending: number; bytes?: number }): void;
}
interface PendingWrite {
  data: string;
  done?: () => void;
}

const ready = new Set<TerminalOutputScheduler>();
let channel: MessageChannel | undefined;
let scheduled = false;

function schedule(scheduler: TerminalOutputScheduler): void {
  ready.add(scheduler);
  if (scheduled) return;
  scheduled = true;
  channel ??= new MessageChannel();
  channel.port1.onmessage = () => {
    scheduled = false;
    const start = performance.now();
    let writes = 0;
    while (ready.size && writes < 8 && performance.now() - start < 4) {
      const next = [...ready].find((item) => item.isVisible()) ?? ready.values().next().value!;
      ready.delete(next);
      next.drain();
      writes++;
    }
    if (ready.size) schedule(ready.values().next().value!);
    else if (!scheduled) {
      channel?.port1.close();
      channel?.port2.close();
      channel = undefined;
    }
  };
  channel.port2.postMessage(null);
}

/** Shares a cooperative foreground-first drain; credits follow parsing, never enqueueing. */
export class TerminalOutputScheduler {
  private pending: PendingWrite[] = [];
  private inFlightBytes = 0;
  private generation = 0;
  private disposed = false;
  private watchdog: ReturnType<typeof setTimeout> | undefined;
  private waiters: Array<{ resolve(): void; reject(reason: unknown): void }> = [];

  constructor(
    private readonly target: OutputTarget,
    private readonly options: OutputOptions,
  ) {}

  isVisible(): boolean {
    return this.options.isVisible();
  }

  write(data: string, done?: () => void): void {
    if (this.disposed) return;
    const parts = splitTerminalInput(data, 16 * 1024);
    parts.forEach((part, index) =>
      this.pending.push({ data: part, done: index === parts.length - 1 ? done : undefined }),
    );
    this.options.observe?.('renderer-queued', { pending: this.pending.length });
    if (!parts.length) done?.();
    if (this.pending.length && this.inFlightBytes < 128 * 1024) schedule(this);
  }

  flush(): Promise<void> {
    if (!this.pending.length && !this.inFlightBytes) return Promise.resolve();
    return new Promise((resolve, reject) => this.waiters.push({ resolve, reject }));
  }

  /** Cancels stale credits before a snapshot or terminal lifetime replaces the stream. */
  reset(): void {
    this.generation++;
    this.pending = [];
    this.inFlightBytes = 0;
    ready.delete(this);
    clearTimeout(this.watchdog);
    this.watchdog = undefined;
    for (const waiter of this.waiters.splice(0)) waiter.resolve();
  }

  dispose(): void {
    this.disposed = true;
    this.reset();
  }

  drain(): void {
    if (this.disposed || this.inFlightBytes >= 128 * 1024 || !this.pending.length) return;
    const first = this.pending.shift()!;
    let data = first.data;
    let bytes = new TextEncoder().encode(data).length;
    const completed = first.done ? [first.done] : [];
    while (this.pending.length) {
      const next = this.pending[0]!;
      const length = new TextEncoder().encode(next.data).length;
      if (bytes + length > 16 * 1024) break;
      this.pending.shift();
      data += next.data;
      bytes += length;
      if (next.done) completed.push(next.done);
    }
    const generation = this.generation;
    this.inFlightBytes += bytes;
    const fail = (reason: unknown) => {
      if (generation !== this.generation || this.disposed) return;
      for (const waiter of this.waiters.splice(0)) waiter.reject(reason);
      this.reset();
      this.options.onFailure(reason);
    };
    const watch = () => {
      // Hidden surfaces may be intentionally suspended by Chromium.
      if (!this.isVisible()) {
        this.watchdog = setTimeout(watch, 2000);
        return;
      }
      fail(new Error('Terminal output parser stopped responding.'));
    };
    if (this.watchdog === undefined) this.watchdog = setTimeout(watch, 2000);
    try {
      this.options.observe?.('renderer-parse-start', { pending: this.pending.length, bytes });
      this.target.write(data, () => {
        if (generation !== this.generation || this.disposed) return;
        clearTimeout(this.watchdog);
        this.watchdog = undefined;
        this.inFlightBytes -= bytes;
        if (this.inFlightBytes) this.watchdog = setTimeout(watch, 2000);
        for (const done of completed) done();
        if (this.pending.length) schedule(this);
        else if (!this.inFlightBytes) for (const waiter of this.waiters.splice(0)) waiter.resolve();
      });
      if (generation === this.generation && this.pending.length && this.inFlightBytes < 128 * 1024)
        schedule(this);
    } catch (reason) {
      fail(reason);
    }
  }
}
