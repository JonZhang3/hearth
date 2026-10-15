/** Content-free timing fields shared by terminal diagnostics in separate processes. */
export interface TerminalTraceFields {
  sessionId?: string;
  id?: string;
  sequence?: number;
  count?: number;
  bytes?: number;
  pending?: number;
  elapsedMs?: number;
  sync?: boolean;
  visible?: boolean;
}

/** Batches bounded diagnostic records; timestamps are local to the named process. */
export class TerminalPerformanceTrace {
  private records: Array<TerminalTraceFields & { stage: string; at: number }> = [];
  private dropped = 0;
  private readonly streamId = crypto.randomUUID();
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor(
    private readonly source: 'renderer' | 'runtime',
    private readonly sink: (message: string) => void,
  ) {}

  record(stage: string, fields: TerminalTraceFields = {}): void {
    // Explicitly copy the allowed fields. A caller cannot accidentally log a data payload.
    const { sessionId, id, sequence, count, bytes, pending, elapsedMs, sync, visible } = fields;
    if (this.records.length < 1024)
      this.records.push({
        stage,
        at: performance.now(),
        sessionId,
        id,
        sequence,
        count,
        bytes,
        pending,
        elapsedMs,
        sync,
        visible,
      });
    else this.dropped++;
    this.timer ??= setTimeout(() => this.flush(), 1000);
  }

  flush(): void {
    if (this.timer !== undefined) clearTimeout(this.timer);
    this.timer = undefined;
    if (!this.records.length && !this.dropped) return;
    const records = this.records;
    const dropped = this.dropped;
    this.records = [];
    this.dropped = 0;
    this.sink(JSON.stringify({ source: this.source, streamId: this.streamId, dropped, records }));
  }
}
