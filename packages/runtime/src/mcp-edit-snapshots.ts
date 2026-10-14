/** Bounded editor state with one expiry timer; normal dialog teardown releases it sooner. */
export class McpEditSnapshots<T> {
  private readonly snapshots = new Map<string, { value: T; expires: number }>();
  private timer?: ReturnType<typeof setTimeout>;

  constructor(
    private readonly lifetimeMs = 30 * 60_000,
    private readonly limit = 20,
  ) {}

  set(id: string, value: T): void {
    this.snapshots.delete(id);
    this.snapshots.set(id, { value, expires: Date.now() + this.lifetimeMs });
    if (this.snapshots.size > this.limit)
      this.snapshots.delete(this.snapshots.keys().next().value!);
    this.scheduleExpiry();
  }

  get(id: string): T | undefined {
    const entry = this.snapshots.get(id);
    if (entry && entry.expires <= Date.now()) {
      this.delete(id);
      return undefined;
    }
    return entry?.value;
  }

  delete(id: string): void {
    if (this.snapshots.delete(id)) this.scheduleExpiry();
  }

  *entries(): IterableIterator<[string, T]> {
    for (const [id, entry] of this.snapshots) yield [id, entry.value];
  }

  clear(): void {
    this.snapshots.clear();
    this.scheduleExpiry();
  }

  private scheduleExpiry(): void {
    clearTimeout(this.timer);
    this.timer = undefined;
    const first = this.snapshots.values().next().value;
    if (!first) return;
    // Insertion order is expiry order. The callback retains only the live store,
    // never an evicted snapshot or its credentials.
    this.timer = setTimeout(
      () => {
        const now = Date.now();
        for (const [id, entry] of this.snapshots) {
          if (entry.expires > now) break;
          this.snapshots.delete(id);
        }
        this.scheduleExpiry();
      },
      Math.max(0, first.expires - Date.now()),
    );
    this.timer.unref();
  }
}
