/** Serializes one Terminal session's output mutations and explicit buffer operations. */
export class TerminalOperationQueue {
  private tail = Promise.resolve();

  /** Enqueues a background operation while keeping later operations live after a failure. */
  enqueue(operation: () => void | Promise<void>): void {
    void this.run(operation).catch(() => undefined);
  }

  /** Runs an operation after every previously observed Terminal mutation. */
  run<T>(operation: () => T | Promise<T>): Promise<T> {
    const result = this.tail.then(operation, operation);
    this.tail = result.then(
      () => undefined,
      () => undefined,
    );
    return result;
  }
}
