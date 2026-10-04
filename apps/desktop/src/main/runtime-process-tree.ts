import {
  readProcessSamples,
  type ProcessSample,
} from '../../../../packages/runtime/src/resource-process-sampler';

function processesByPid(rows: readonly ProcessSample[]): Map<number, ProcessSample> {
  const unique = new Map<number, ProcessSample>();
  const ambiguous = new Set<number>();
  for (const row of rows) {
    if (unique.has(row.pid)) ambiguous.add(row.pid);
    unique.set(row.pid, row);
  }
  for (const pid of ambiguous) unique.delete(pid);
  return unique;
}

/** Numeric OS counters require integer precision; formatted timestamps require chronological order. */
function createdAfterParent(child: ProcessSample, parent: ProcessSample): boolean {
  const childNumeric = /^\d+$/.test(child.startedAt);
  const parentNumeric = /^\d+$/.test(parent.startedAt);
  if (childNumeric || parentNumeric)
    return childNumeric && parentNumeric && BigInt(child.startedAt) >= BigInt(parent.startedAt);
  const childTime = Date.parse(child.startedAt);
  const parentTime = Date.parse(parent.startedAt);
  return Number.isFinite(childTime) && Number.isFinite(parentTime) && childTime >= parentTime;
}

function descendants(rows: readonly ProcessSample[], rootPid: number): ProcessSample[] {
  const byPid = processesByPid(rows);
  if (!byPid.has(rootPid)) return [];
  const result: ProcessSample[] = [];
  const owned = new Set([rootPid]);
  for (;;) {
    const children = [...byPid.values()].filter((row) => {
      if (owned.has(row.pid) || !owned.has(row.parentPid)) return false;
      const parent = byPid.get(row.parentPid);
      // A stale parent PID can refer to a newer process after PID reuse.
      return parent !== undefined && createdAfterParent(row, parent);
    });
    if (!children.length) return result;
    for (const child of children) {
      owned.add(child.pid);
      result.push(child);
    }
  }
}

/** Captures ownership before graceful shutdown can reparent children, then verifies OS identities. */
export async function prepareRuntimeForceKill(
  rootPid: number,
  read = () => readProcessSamples(process.platform),
  kill = (pid: number) => {
    process.kill(pid, 'SIGKILL');
  },
): Promise<(owns: () => boolean) => Promise<void>> {
  const before = await read().catch(() => [] as ProcessSample[]);
  const root = processesByPid(before).get(rootPid);
  const captured = descendants(before, rootPid);
  return async (owns) => {
    const current = await read();
    if (!owns()) return;
    const byPid = processesByPid(current);
    const currentRoot = byPid.get(rootPid);
    if (!currentRoot || (root && currentRoot.startedAt !== root.startedAt))
      throw new Error('Runtime process identity changed before forced shutdown.');
    const targets = new Map(
      [...captured, ...descendants(current, rootPid)].map((row) => [row.pid, row]),
    );
    // Children go first; detached survivors are included only when their creation identity matches.
    for (const row of [...targets.values()].reverse()) {
      if (byPid.get(row.pid)?.startedAt !== row.startedAt) continue;
      try {
        kill(row.pid);
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== 'ESRCH') throw error;
      }
    }
    try {
      kill(rootPid);
    } catch (error) {
      // Child cleanup may let an already shutting down Runtime exit on its own.
      if ((error as NodeJS.ErrnoException).code !== 'ESRCH') throw error;
    }
  };
}
