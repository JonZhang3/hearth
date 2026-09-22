import type { GitDecorationEntry, GitDecorationResult, WorkspaceId } from '@hearth/contracts';

import type { HearthGitApi } from '../../../preload';

const REFRESH_DEBOUNCE_MS = 125;
const REFRESH_MIN_GAP_MS = 3_000;
const MAX_CACHED_WORKSPACES = 5;

export interface FileExplorerGitSnapshot {
  didHitLimit: boolean;
  entries: readonly GitDecorationEntry[];
  stale: boolean;
}

const EMPTY_SNAPSHOT: FileExplorerGitSnapshot = {
  didHitLimit: false,
  entries: [],
  stale: true,
};

export interface FileExplorerGitClock {
  clearTimer(timer: ReturnType<typeof setTimeout>): void;
  isVisible(): boolean;
  now(): number;
  setTimer(callback: () => void, delay: number): ReturnType<typeof setTimeout>;
}

const browserClock: FileExplorerGitClock = {
  clearTimer: (timer) => clearTimeout(timer),
  isVisible: () => typeof document === 'undefined' || document.visibilityState !== 'hidden',
  now: () => Date.now(),
  setTimer: (callback, delay) => setTimeout(callback, delay),
};

/** Compares bounded decoration entries without allocating serialized copies. */
function entriesEqual(
  left: readonly GitDecorationEntry[],
  right: readonly GitDecorationEntry[],
): boolean {
  return (
    left.length === right.length &&
    left.every((entry, index) => {
      const candidate = right[index];
      return (
        candidate !== undefined &&
        entry.path === candidate.path &&
        entry.previousPath === candidate.previousPath &&
        entry.area === candidate.area &&
        entry.status === candidate.status
      );
    })
  );
}

/** Owns one Workspace's bounded decoration snapshot and paced refresh lifecycle. */
export class FileExplorerGitData {
  private snapshot = EMPTY_SNAPSHOT;
  private readonly listeners = new Set<() => void>();
  private generation = 0;
  private invalidationVersion = 1;
  private refreshing = false;
  private trailingRefresh = false;
  private lastRunEndedAt = Number.NEGATIVE_INFINITY;
  private timer?: ReturnType<typeof setTimeout>;

  constructor(
    readonly workspaceId: WorkspaceId,
    private readonly api: Pick<HearthGitApi, 'decorations'>,
    private readonly clock: FileExplorerGitClock = browserClock,
  ) {}

  /** Exposes a stable snapshot for React external-store subscriptions. */
  getSnapshot = (): FileExplorerGitSnapshot => this.snapshot;

  /** Stops pending work when the final visible consumer leaves. */
  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
      if (this.listeners.size === 0) this.cancelTimer();
    };
  };

  /** Reports whether a mounted File Explorer still owns this cache entry. */
  hasSubscribers(): boolean {
    return this.listeners.size > 0;
  }

  /** Marks cached decorations stale and coalesces active event bursts. */
  invalidate(): void {
    this.invalidationVersion += 1;
    if (!this.snapshot.stale) this.publish({ ...this.snapshot, stale: true });
    if (this.refreshing) this.trailingRefresh = true;
    else this.refreshIfNeeded(false);
  }

  /** Schedules one refresh while respecting visibility and minimum CPU spacing. */
  refreshIfNeeded(immediate: boolean): void {
    if (!this.snapshot.stale || this.listeners.size === 0 || !this.clock.isVisible()) return;
    if (this.refreshing) {
      this.trailingRefresh = true;
      return;
    }
    const now = this.clock.now();
    const debounce = immediate ? 0 : REFRESH_DEBOUNCE_MS;
    const delay = Math.max(debounce, this.lastRunEndedAt + REFRESH_MIN_GAP_MS - now, 0);
    if (this.timer !== undefined) {
      if (!immediate) return;
      this.cancelTimer();
    }
    this.timer = this.clock.setTimer(() => {
      this.timer = undefined;
      void this.runRefresh();
    }, delay);
  }

  /** Invalidates pending results while preserving active subscribers across Runtime recovery. */
  clear(): void {
    this.generation += 1;
    this.invalidationVersion += 1;
    this.trailingRefresh = false;
    this.lastRunEndedAt = Number.NEGATIVE_INFINITY;
    this.cancelTimer();
    this.publish(EMPTY_SNAPSHOT);
    this.refreshIfNeeded(true);
  }

  private cancelTimer(): void {
    if (this.timer === undefined) return;
    this.clock.clearTimer(this.timer);
    this.timer = undefined;
  }

  private publish(snapshot: FileExplorerGitSnapshot): void {
    if (this.snapshot === snapshot) return;
    this.snapshot = snapshot;
    for (const listener of this.listeners) listener();
  }

  /** Applies only the latest request and retains one trailing refresh for mid-flight changes. */
  private async runRefresh(): Promise<void> {
    if (this.refreshing || this.listeners.size === 0 || !this.clock.isVisible()) return;
    const generation = this.generation;
    const version = this.invalidationVersion;
    this.refreshing = true;
    this.trailingRefresh = false;
    try {
      const result: GitDecorationResult = await this.api.decorations(this.workspaceId);
      if (generation !== this.generation) return;
      const stale = version !== this.invalidationVersion;
      const entries = entriesEqual(this.snapshot.entries, result.entries)
        ? this.snapshot.entries
        : result.entries;
      if (
        entries !== this.snapshot.entries ||
        result.didHitLimit !== this.snapshot.didHitLimit ||
        stale !== this.snapshot.stale
      ) {
        this.publish({ entries, didHitLimit: result.didHitLimit, stale });
      }
    } catch {
      // A later filesystem, Git, or visibility signal retries without creating an error loop.
    } finally {
      if (generation === this.generation) {
        this.refreshing = false;
        this.lastRunEndedAt = this.clock.now();
        if (this.trailingRefresh || version !== this.invalidationVersion)
          this.refreshIfNeeded(false);
      } else {
        this.refreshing = false;
        this.refreshIfNeeded(true);
      }
    }
  }
}

const entries = new Map<WorkspaceId, FileExplorerGitData>();

/** Evicts only inactive owners while preserving the entry currently entering React's render cycle. */
function pruneInactiveEntries(protectedWorkspaceId: WorkspaceId): void {
  if (entries.size <= MAX_CACHED_WORKSPACES) return;
  for (const [workspaceId, entry] of entries) {
    if (workspaceId === protectedWorkspaceId || entry.hasSubscribers()) continue;
    entry.clear();
    entries.delete(workspaceId);
    if (entries.size <= MAX_CACHED_WORKSPACES) return;
  }
}

/** Returns the bounded Workspace owner used by the active File Explorer. */
export function getFileExplorerGitData(
  workspaceId: WorkspaceId,
  api: HearthGitApi,
): FileExplorerGitData {
  let entry = entries.get(workspaceId);
  if (!entry) entry = new FileExplorerGitData(workspaceId, api);
  entries.delete(workspaceId);
  entries.set(workspaceId, entry);
  pruneInactiveEntries(workspaceId);
  return entry;
}

/** Invalidates one cached Workspace without creating an inactive entry. */
export function invalidateFileExplorerGitData(workspaceId: WorkspaceId): void {
  entries.get(workspaceId)?.invalidate();
}

/** Clears removed Workspace entries or every inactive cache after Runtime replacement. */
export function clearFileExplorerGitData(liveWorkspaces?: ReadonlySet<WorkspaceId>): void {
  for (const [workspaceId, entry] of entries) {
    if (!liveWorkspaces?.has(workspaceId)) {
      entry.clear();
      if (liveWorkspaces || !entry.hasSubscribers()) entries.delete(workspaceId);
    }
  }
}
