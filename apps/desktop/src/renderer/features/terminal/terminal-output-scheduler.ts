interface OutputTarget {
  write(data: string, callback: () => void): void;
}
interface OutputOptions {
  isVisible(): boolean;
  onFailure(reason: unknown): void;
  observe?(stage: string, fields: { pending: number; bytes?: number }): void;
}

/** Submits ordered output directly to xterm; Runtime owns batching and backpressure. */
export class TerminalOutputScheduler {
  private pending = 0;
  private generation = 0;
  private disposed = false;
  private failure: unknown;
  private watchdog: ReturnType<typeof setTimeout> | undefined;
  private waiters: Array<{ resolve(): void; reject(reason: unknown): void }> = [];

  constructor(
    private readonly target: OutputTarget,
    private readonly options: OutputOptions,
  ) {}

  write(data: string, done?: () => void): void {
    if (this.disposed || this.failure) return;
    const generation = this.generation;
    this.pending++;
    this.armWatchdog();
    try {
      this.options.observe?.('renderer-parse-start', {
        pending: this.pending,
        bytes: new TextEncoder().encode(data).length,
      });
      this.target.write(data, () => {
        if (generation !== this.generation || this.disposed) return;
        this.pending--;
        clearTimeout(this.watchdog);
        this.watchdog = undefined;
        if (this.pending) this.armWatchdog();
        done?.();
        if (!this.pending) for (const waiter of this.waiters.splice(0)) waiter.resolve();
      });
    } catch (reason) {
      this.fail(reason);
    }
  }

  flush(): Promise<void> {
    if (this.failure) return Promise.reject(this.failure);
    if (!this.pending) return Promise.resolve();
    return new Promise((resolve, reject) => this.waiters.push({ resolve, reject }));
  }

  /** Invalidates credits before a snapshot; callers still drain xterm before resetting it. */
  reset(): void {
    this.generation++;
    this.pending = 0;
    this.failure = undefined;
    clearTimeout(this.watchdog);
    this.watchdog = undefined;
    for (const waiter of this.waiters.splice(0)) waiter.resolve();
  }

  dispose(): void {
    this.disposed = true;
    this.reset();
  }

  private fail(reason: unknown): void {
    for (const waiter of this.waiters.splice(0)) waiter.reject(reason);
    this.reset();
    this.failure = reason;
    this.options.onFailure(reason);
  }

  private armWatchdog(): void {
    if (this.watchdog !== undefined) return;
    this.watchdog = setTimeout(() => {
      this.watchdog = undefined;
      // Chromium may suspend parsing in a hidden document.
      if (!this.options.isVisible()) this.armWatchdog();
      else this.fail(new Error('Terminal output parser stopped responding.'));
    }, 2000);
  }
}
