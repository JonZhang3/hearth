/** Serializes operations by key without coupling independent keys. */
export class KeyedOperationQueue<K> {
  private readonly tails = new Map<K, Promise<unknown>>();

  enqueue<T>(key: K, operation: () => T | Promise<T>): Promise<T> {
    const next = (this.tails.get(key) ?? Promise.resolve()).catch(() => undefined).then(operation);
    this.tails.set(key, next);
    void next
      .finally(() => {
        if (this.tails.get(key) === next) this.tails.delete(key);
      })
      .catch(() => undefined);
    return next;
  }
}
