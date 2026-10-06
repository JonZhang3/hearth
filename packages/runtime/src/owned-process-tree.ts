import { readProcessSamples, type ProcessSample } from './resource-process-sampler';

/** Retains creation identities so reparented descendants remain owned during shutdown retries. */
export class OwnedProcessTree {
  private readonly captured = new Map<number, ProcessSample>();

  constructor(
    private readonly rootPid: number,
    private readonly read = () => readProcessSamples(process.platform),
  ) {}

  get hasCapturedRoot(): boolean {
    return this.captured.has(this.rootPid);
  }

  /** Establishes ownership only while the spawn handle still reports a live child. */
  async initialize(ownsRoot: () => boolean): Promise<void> {
    if (this.hasCapturedRoot || !ownsRoot()) return;
    const rows = await this.read();
    if (!ownsRoot()) return;
    const root = rows.find((row) => row.pid === this.rootPid);
    if (!root) throw new Error('Unable to capture the owned process identity.');
    this.captured.set(root.pid, root);
    this.collect(rows);
  }

  async live(): Promise<ProcessSample[]> {
    if (!this.hasCapturedRoot) return [];
    return this.collect(await this.read());
  }

  private collect(rows: ProcessSample[]): ProcessSample[] {
    const current = new Map(rows.map((row) => [row.pid, row]));
    // Expand only from identities that still match, never from a recycled PID.
    const owned = new Set(
      [...this.captured.values()]
        .filter((row) => current.get(row.pid)?.startedAt === row.startedAt)
        .map((row) => row.pid),
    );
    for (;;) {
      const children = rows.filter((row) => !owned.has(row.pid) && owned.has(row.parentPid));
      if (!children.length) break;
      for (const child of children) {
        const parent = current.get(child.parentPid)!;
        const numeric = /^\d+$/.test(parent.startedAt) && /^\d+$/.test(child.startedAt);
        const valid = numeric
          ? BigInt(child.startedAt) >= BigInt(parent.startedAt)
          : Date.parse(child.startedAt) >= Date.parse(parent.startedAt);
        if (!valid) continue;
        owned.add(child.pid);
        this.captured.set(child.pid, child);
      }
      if (!children.some((child) => owned.has(child.pid))) break;
    }
    return [...this.captured.values()].filter(
      (row) => current.get(row.pid)?.startedAt === row.startedAt,
    );
  }
}
