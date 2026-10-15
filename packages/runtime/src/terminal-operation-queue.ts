import { splitTerminalOutput } from './terminal-output-flow';

/** Serializes one Terminal session's output mutations and explicit buffer operations. */
export class TerminalOperationQueue {
  private tail = Promise.resolve();
  private sliceStartedAt = 0;
  private pendingOutput: { data: string; bytes: number } | undefined;

  /** Batches adjacent PTY chunks without crossing an explicit session operation. */
  enqueueOutput(
    data: string,
    bytes: number,
    apply: (data: string, bytes: number) => Promise<void>,
  ): void {
    if (bytes > 64 * 1024) {
      for (const part of splitTerminalOutput(data))
        this.enqueueOutput(part, Buffer.byteLength(part, 'utf8'), apply);
      return;
    }
    if (this.pendingOutput && this.pendingOutput.bytes + bytes <= 64 * 1024) {
      this.pendingOutput.data += data;
      this.pendingOutput.bytes += bytes;
      return;
    }
    const batch = { data, bytes };
    this.enqueue(async () => {
      // Only waiting output is mutable; arrivals during parsing form the next batch.
      if (this.pendingOutput === batch) this.pendingOutput = undefined;
      if (performance.now() - this.sliceStartedAt >= 4) {
        await new Promise<void>((resolve) => setImmediate(resolve));
        this.sliceStartedAt = performance.now();
      }
      await apply(batch.data, batch.bytes);
    });
    this.pendingOutput = batch;
  }

  /** Enqueues a background operation while keeping later operations live after a failure. */
  enqueue(operation: () => void | Promise<void>): void {
    void this.run(operation).catch(() => undefined);
  }

  /** Runs an operation after every previously observed Terminal mutation. */
  run<T>(operation: () => T | Promise<T>): Promise<T> {
    this.pendingOutput = undefined;
    const result = this.tail.then(operation, operation);
    this.tail = result.then(
      () => undefined,
      () => undefined,
    );
    return result;
  }
}
