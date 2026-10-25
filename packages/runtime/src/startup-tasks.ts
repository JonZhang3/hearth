/** Runs optional startup work serially after the workbench is usable. */
export class StartupTasks {
  private timer?: ReturnType<typeof setTimeout>;
  private running?: Promise<void>;
  private scheduled = false;
  private readonly controller = new AbortController();

  constructor(
    private readonly tasks: Array<(signal: AbortSignal) => Promise<void>>,
    private readonly delayMs = 3_000,
    private readonly reportError: (error: unknown) => void = (error) =>
      console.error('Background startup task failed.', error),
  ) {}

  ready(): void {
    if (this.scheduled || this.controller.signal.aborted) return;
    this.scheduled = true;
    this.timer = setTimeout(() => {
      this.timer = undefined;
      this.running = this.run();
    }, this.delayMs);
    this.timer.unref?.();
  }

  private async run(): Promise<void> {
    for (const [index, task] of this.tasks.entries()) {
      if (this.controller.signal.aborted) break;
      const started = performance.now();
      traceStartup(`maintenance.${index}.start`, started);
      try {
        await task(this.controller.signal);
      } catch (error) {
        if (!this.controller.signal.aborted) this.reportError(error);
      }
      traceStartup(`maintenance.${index}.end`, started);
      await new Promise<void>((resolve) => setImmediate(resolve));
    }
  }

  /** Stop before closing any resources used by a task. */
  async close(): Promise<void> {
    this.controller.abort();
    clearTimeout(this.timer);
    await this.running;
  }
}

/** Diagnostic output deliberately excludes workspace paths, environments and content. */
export function traceStartup(phase: string, startedAt: number): void {
  if (process.env.HEARTH_STARTUP_TRACE === '1')
    console.info('[startup]', JSON.stringify({ phase, elapsedMs: performance.now() - startedAt }));
}
