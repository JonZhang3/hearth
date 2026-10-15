interface WheelThrottleOptions {
  canSend(): boolean;
  send(count: number): void;
  discard(): void;
  now?(): number;
  schedule?(callback: () => void, delay: number): ReturnType<typeof setTimeout>;
  cancel?(timer: ReturnType<typeof setTimeout>): void;
}

/** Bounds transient scroll work so stale gestures never queue behind a slow PTY. */
export class TerminalWheelThrottle {
  private pending = 0;
  private direction = 0;
  private lastSent = -Infinity;
  private lastOffered = -Infinity;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private readonly now;
  private readonly schedule: NonNullable<WheelThrottleOptions['schedule']>;
  private readonly cancel: NonNullable<WheelThrottleOptions['cancel']>;

  constructor(private readonly options: WheelThrottleOptions) {
    this.now = options.now ?? (() => performance.now());
    this.schedule = options.schedule ?? ((callback, delay) => setTimeout(callback, delay));
    this.cancel = options.cancel ?? clearTimeout;
  }

  offer(count: number, direction: number): void {
    if (direction !== this.direction) this.reset();
    this.direction = direction;
    this.lastOffered = this.now();
    this.pending = Math.min(16, this.pending + count);
    this.drain();
  }

  reset(): void {
    if (this.timer !== undefined) this.cancel(this.timer);
    this.timer = undefined;
    this.pending = 0;
    this.direction = 0;
    this.options.discard();
    // Keep the last-send time: reversing cannot bypass the rate limit.
  }

  private drain(): void {
    if (this.timer !== undefined) return;
    const now = this.now();
    if (now - this.lastOffered >= 50) {
      this.reset();
      return;
    }
    if (this.pending && now - this.lastSent >= 8 && this.options.canSend()) {
      const count = Math.min(8, this.pending);
      this.pending -= count;
      this.lastSent = now;
      this.options.send(count);
    }
    if (this.pending) {
      this.timer = this.schedule(
        () => {
          this.timer = undefined;
          this.drain();
        },
        this.now() - this.lastSent >= 8 ? 8 : Math.max(1, 8 - (this.now() - this.lastSent)),
      );
    }
  }
}
