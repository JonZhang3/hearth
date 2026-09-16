export const TERMINAL_COLD_PARK_DELAY_MS = 30_000;
export const TERMINAL_HOT_RETAIN_MS = 10 * 60_000;
export const TERMINAL_TAB_HOT_RETAIN_LIMIT = 6;
export const TERMINAL_WORKSPACE_HOT_RETAIN_LIMIT = 4;

export interface TerminalRetentionView {
  key: string;
  workspaceId: string;
  parkReady: boolean;
}

export interface TerminalRetentionClock {
  hiddenSinceMs: number;
  lastActivatedSequence: number;
}

export interface TerminalRetentionClocks {
  tabs: ReadonlyMap<string, TerminalRetentionClock>;
  workspaces: ReadonlyMap<string, TerminalRetentionClock>;
}

export interface TerminalParkingSelection {
  parkedKeys: ReadonlySet<string>;
  parkedTabKeys: ReadonlySet<string>;
  parkedWorkspaceIds: ReadonlySet<string>;
  nextDeadlineMs?: number;
}

interface RetentionCandidate {
  id: string;
  hiddenSinceMs: number;
  lastActivatedSequence: number;
}

/** Sorts the most recently hidden or activated candidate first with a stable final tie-break. */
function compareRecency(left: RetentionCandidate, right: RetentionCandidate): number {
  if (left.hiddenSinceMs !== right.hiddenSinceMs) {
    return right.hiddenSinceMs - left.hiddenSinceMs;
  }
  const activationDelta = right.lastActivatedSequence - left.lastActivatedSequence;
  return activationDelta === 0 ? left.id.localeCompare(right.id) : activationDelta;
}

/** Selects expired or over-budget views while keeping the most recently hidden candidate warm. */
export function selectBeyondHotRetain(
  candidates: readonly RetentionCandidate[],
  nowMs: number,
  limit: number,
): Set<string> {
  if (candidates.length === 0) return new Set();
  const ordered = [...candidates].sort(compareRecency);
  const lastActiveId = ordered[0]!.id;
  const parked = new Set<string>();
  const retained: RetentionCandidate[] = [];

  for (const candidate of ordered) {
    if (candidate.id === lastActiveId) continue;
    if (nowMs - candidate.hiddenSinceMs >= TERMINAL_HOT_RETAIN_MS) {
      parked.add(candidate.id);
    } else {
      retained.push(candidate);
    }
  }

  const remainingLimit = Math.max(0, limit - 1);
  for (const candidate of retained.slice(remainingLimit)) parked.add(candidate.id);
  return parked;
}

/** Applies the initial hysteresis before a hidden view enters either retention budget. */
function eligibleCandidates(
  entries: IterableIterator<[string, TerminalRetentionClock]>,
  nowMs: number,
): RetentionCandidate[] {
  const candidates: RetentionCandidate[] = [];
  for (const [id, clock] of entries) {
    if (nowMs - clock.hiddenSinceMs < TERMINAL_COLD_PARK_DELAY_MS) continue;
    candidates.push({ id, ...clock });
  }
  return candidates;
}

/** Finds the next policy boundary so the Renderer can schedule one precise wake-up. */
function earliestFutureDeadline(
  current: number | undefined,
  clock: TerminalRetentionClock,
  nowMs: number,
): number | undefined {
  for (const deadline of [
    clock.hiddenSinceMs + TERMINAL_COLD_PARK_DELAY_MS,
    clock.hiddenSinceMs + TERMINAL_HOT_RETAIN_MS,
  ]) {
    if (deadline <= nowMs) continue;
    current = current === undefined ? deadline : Math.min(current, deadline);
  }
  return current;
}

/** Applies Workspace and per-Workspace tab budgets to snapshot-backed Terminal views. */
export function selectTerminalParking(input: {
  views: readonly TerminalRetentionView[];
  clocks: TerminalRetentionClocks;
  nowMs: number;
}): TerminalParkingSelection {
  const { views, clocks, nowMs } = input;
  const viewsByWorkspace = new Map<string, TerminalRetentionView[]>();
  for (const view of views) {
    const workspaceViews = viewsByWorkspace.get(view.workspaceId) ?? [];
    workspaceViews.push(view);
    viewsByWorkspace.set(view.workspaceId, workspaceViews);
  }

  const parkableWorkspaceClocks = new Map<string, TerminalRetentionClock>();
  for (const [workspaceId, clock] of clocks.workspaces) {
    const workspaceViews = viewsByWorkspace.get(workspaceId);
    if (workspaceViews?.length && workspaceViews.every((view) => view.parkReady)) {
      parkableWorkspaceClocks.set(workspaceId, clock);
    }
  }
  const parkedWorkspaceIds = selectBeyondHotRetain(
    eligibleCandidates(parkableWorkspaceClocks.entries(), nowMs),
    nowMs,
    TERMINAL_WORKSPACE_HOT_RETAIN_LIMIT,
  );

  const parkedKeys = new Set<string>();
  for (const workspaceId of parkedWorkspaceIds) {
    for (const view of viewsByWorkspace.get(workspaceId) ?? []) parkedKeys.add(view.key);
  }

  const parkedTabKeys = new Set<string>();
  for (const workspaceViews of viewsByWorkspace.values()) {
    const parkableTabClocks = new Map<string, TerminalRetentionClock>();
    for (const view of workspaceViews) {
      const clock = clocks.tabs.get(view.key);
      if (view.parkReady && clock) parkableTabClocks.set(view.key, clock);
    }
    for (const key of selectBeyondHotRetain(
      eligibleCandidates(parkableTabClocks.entries(), nowMs),
      nowMs,
      TERMINAL_TAB_HOT_RETAIN_LIMIT,
    )) {
      parkedTabKeys.add(key);
      parkedKeys.add(key);
    }
  }

  let nextDeadlineMs: number | undefined;
  for (const clock of clocks.tabs.values()) {
    nextDeadlineMs = earliestFutureDeadline(nextDeadlineMs, clock, nowMs);
  }
  for (const clock of clocks.workspaces.values()) {
    nextDeadlineMs = earliestFutureDeadline(nextDeadlineMs, clock, nowMs);
  }

  return { parkedKeys, parkedTabKeys, parkedWorkspaceIds, nextDeadlineMs };
}
