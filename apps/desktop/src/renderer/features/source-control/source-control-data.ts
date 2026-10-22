import type {
  GitBranch,
  GitBranchDivergence,
  GitCompareResult,
  GitHistoryContext,
  GitHistoryFilter,
  GitHistoryPage,
  GitHistoryScope,
  GitHistorySelection,
  GitRemote,
  GitStatusResult,
  WorkspaceId,
} from '@hearth/contracts';
import type { HearthGitApi } from '../../../preload';

type DataArea =
  'status' | 'branches' | 'remotes' | 'compare' | 'historyContext' | 'count' | 'divergence';
export type SourceControlRefreshKind = 'full' | 'files' | 'refs';
type StaleArea = 'files' | 'refs' | 'history';
type RefreshVersions = Record<StaleArea, number>;
export interface SourceControlSelection {
  targetBranch: string | null;
  historyFollowComparison: boolean;
  historyRefFilter: { mode: 'auto' | 'all' | 'custom'; refs?: string[] };
}
export interface SourceControlSnapshot {
  status?: GitStatusResult;
  branches?: GitBranch[];
  remotes?: GitRemote[];
  compare?: GitCompareResult;
  historyContext?: GitHistoryContext;
  count?: number;
  historyRevision: number;
  pending: ReadonlySet<DataArea>;
  stale: ReadonlySet<StaleArea>;
  errors: Partial<Record<DataArea, string>>;
  /** Core Git metadata is ready for mutations, independently of comparison rendering. */
  validated: boolean;
  divergence: ReadonlyMap<string, GitBranchDivergence>;
}

/** Resolves only verified targets, preserving the established preference order. */
export function resolveComparisonTarget(
  preferred: string | null,
  status: GitStatusResult,
  branches: readonly GitBranch[],
  remotes: readonly GitRemote[],
): string | null {
  const live = new Set(branches.flatMap((branch) => [branch.name, branch.fullName]));
  if (preferred && live.has(preferred)) return preferred;
  const remote =
    remotes.find((item) => item.name === 'origin' && item.headBranch) ??
    remotes.find((item) => item.headBranch);
  const head = remote?.headBranch ? `${remote.name}/${remote.headBranch}` : null;
  if (head && live.has(head)) return head;
  return status.upstream && live.has(status.upstream) ? status.upstream : null;
}

/** Creates an empty snapshot without presenting unknown counts as zero. */
function emptySnapshot(): SourceControlSnapshot {
  return {
    pending: new Set(),
    stale: new Set(['files', 'refs', 'history']),
    errors: {},
    validated: false,
    divergence: new Map(),
    historyRevision: 0,
  };
}

const REFRESH_PRIORITY: Record<SourceControlRefreshKind, number> = { files: 0, refs: 1, full: 2 };

/** Preserves the broadest request when several invalidations arrive together. */
function mergeRefreshKind(
  current: SourceControlRefreshKind | undefined,
  next: SourceControlRefreshKind,
): SourceControlRefreshKind {
  return !current || REFRESH_PRIORITY[next] > REFRESH_PRIORITY[current] ? next : current;
}

/** Compares only ref metadata that can change the selected history scope or its total. */
function historyInputsChanged(
  previousStatus: GitStatusResult | undefined,
  previousBranches: readonly GitBranch[] | undefined,
  previousRemotes: readonly GitRemote[] | undefined,
  status: GitStatusResult,
  branches: readonly GitBranch[],
  remotes: readonly GitRemote[],
): boolean {
  if (!previousStatus || !previousBranches || !previousRemotes) return true;
  if (
    previousStatus.head !== status.head ||
    previousStatus.branch !== status.branch ||
    previousStatus.upstream !== status.upstream
  )
    return true;
  const branchSignature = (items: readonly GitBranch[]) =>
    JSON.stringify(
      items.map((item) => [item.fullName, item.target, item.current, item.upstream]).toSorted(),
    );
  const remoteSignature = (items: readonly GitRemote[]) =>
    JSON.stringify(items.map((item) => [item.name, item.headBranch]).toSorted());
  return (
    branchSignature(previousBranches) !== branchSignature(branches) ||
    remoteSignature(previousRemotes) !== remoteSignature(remotes)
  );
}

/** Owns one worktree's independently published queries and bounded history cache. */
export class SourceControlData {
  private snapshot = emptySnapshot();
  private readonly listeners = new Set<() => void>();
  private generation = 0;
  private refsGeneration = 0;
  private selection?: SourceControlSelection;
  private queued: SourceControlRefreshKind | undefined;
  private refreshing?: Promise<void>;
  private activeRequest?: {
    kind: SourceControlRefreshKind;
    selectionKey: string;
    versions: RefreshVersions;
  };
  private readonly invalidationVersions: RefreshVersions = { files: 1, refs: 1, history: 1 };
  private readonly completedVersions: RefreshVersions = { files: 0, refs: 0, history: 0 };
  private readonly refreshedAt: RefreshVersions = { files: 0, refs: 0, history: 0 };
  private countGeneration = 0;
  private countScope?: string;
  private countHistoryVersion = 0;
  private contextJob?: Promise<void>;
  private contextQueue?: {
    selection: GitHistorySelection;
    generation: number;
    refsGeneration: number;
    historyVersion: number;
  };
  private divergenceJob?: Promise<void>;
  private visibleBranches: readonly GitBranch[] = [];
  private viewportGeneration = 0;
  private consumedViewportGeneration = 0;
  private page?: { key: string; value: GitHistoryPage };
  private readonly pagesInFlight = new Map<string, Promise<GitHistoryPage>>();

  constructor(
    readonly workspaceId: WorkspaceId,
    private readonly api: HearthGitApi,
  ) {}

  /** Exposes a stable snapshot for React's external-store subscription. */
  getSnapshot = (): SourceControlSnapshot => this.snapshot;

  /** Keeps subscriptions local to mounted consumers; hidden entries never poll. */
  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  /** Distinguishes an active subscriber from an inactive cache entry during Runtime recovery. */
  hasSubscribers(): boolean {
    return this.listeners.size > 0;
  }

  /** Invalidates all asynchronous owners before clearing cached data. */
  clear(): void {
    this.generation += 1;
    this.refsGeneration += 1;
    this.countGeneration += 1;
    this.invalidationVersions.files += 1;
    this.invalidationVersions.refs += 1;
    this.invalidationVersions.history += 1;
    this.countScope = undefined;
    this.countHistoryVersion = 0;
    this.page = undefined;
    this.pagesInFlight.clear();
    this.visibleBranches = [];
    this.contextQueue = undefined;
    this.queued = undefined;
    this.snapshot = emptySnapshot();
    this.publish({});
  }

  /** Publishes immutable containers so cached and mounted consumers see the same result. */
  private publish(patch: Partial<SourceControlSnapshot>): void {
    this.snapshot = { ...this.snapshot, ...patch };
    for (const listener of this.listeners) listener();
  }

  /** Updates one loading/error surface without disturbing unrelated results. */
  private mark(area: DataArea, pending: boolean, error?: string): void {
    const nextPending = new Set(this.snapshot.pending);
    if (pending) nextPending.add(area);
    else nextPending.delete(area);
    const errors = { ...this.snapshot.errors };
    if (error) errors[area] = error;
    else delete errors[area];
    this.publish({ pending: nextPending, errors });
  }

  /** Marks cached query groups stale without starting work while their surface is hidden. */
  invalidate(kind: SourceControlRefreshKind): void {
    this.invalidationVersions.files += 1;
    if (kind !== 'files') this.invalidationVersions.refs += 1;
    if (kind === 'full') this.invalidationVersions.history += 1;
    this.publishStale();
  }

  /** Reports whether an interaction needs validation because data changed, is missing, or aged out. */
  needsRefresh(kind: SourceControlRefreshKind, maxAgeMs = Number.POSITIVE_INFINITY): boolean {
    if (kind === 'files') return this.areaNeedsRefresh('files', maxAgeMs);
    if (kind === 'refs') return this.areaNeedsRefresh('refs', maxAgeMs);
    return (
      this.areaNeedsRefresh('files', maxAgeMs) ||
      this.areaNeedsRefresh('refs', maxAgeMs) ||
      this.areaNeedsRefresh('history', maxAgeMs)
    );
  }

  /** Checks one cache group without broadening a caller's requested refresh scope. */
  private areaNeedsRefresh(area: StaleArea, maxAgeMs: number): boolean {
    const now = Date.now();
    if (area === 'files') {
      return (
        !this.snapshot.status ||
        this.completedVersions.files < this.invalidationVersions.files ||
        now - this.refreshedAt.files > maxAgeMs
      );
    }
    if (area === 'refs') {
      return (
        !this.snapshot.branches ||
        !this.snapshot.remotes ||
        this.completedVersions.refs < this.invalidationVersions.refs ||
        now - this.refreshedAt.refs > maxAgeMs
      );
    }
    return (
      !this.snapshot.historyContext ||
      this.completedVersions.history < this.invalidationVersions.history ||
      now - this.refreshedAt.history > maxAgeMs
    );
  }

  /** Refreshes only stale data so remounts and repeated popover opens reuse a valid snapshot. */
  refreshIfNeeded(
    selection: SourceControlSelection,
    kind: SourceControlRefreshKind = 'full',
    maxAgeMs = Number.POSITIVE_INFINITY,
  ): Promise<void> {
    const selectionKey = JSON.stringify(selection);
    const selectionChanged = JSON.stringify(this.selection) !== selectionKey;
    if (!selectionChanged && !this.needsRefresh(kind, maxAgeMs))
      return this.refreshing ?? Promise.resolve();
    const requested = selectionChanged
      ? 'full'
      : kind === 'full'
        ? this.areaNeedsRefresh('history', maxAgeMs)
          ? 'full'
          : this.areaNeedsRefresh('refs', maxAgeMs)
            ? 'refs'
            : 'files'
        : kind;
    if (
      !selectionChanged &&
      this.refreshing &&
      !this.queued &&
      this.activeRequest?.selectionKey === selectionKey
    ) {
      const coveredAreas: readonly StaleArea[] =
        requested === 'files'
          ? ['files']
          : requested === 'refs'
            ? ['files', 'refs']
            : ['files', 'refs', 'history'];
      if (
        REFRESH_PRIORITY[this.activeRequest.kind] >= REFRESH_PRIORITY[requested] &&
        coveredAreas.every(
          (area) => this.activeRequest!.versions[area] >= this.invalidationVersions[area],
        )
      ) {
        return this.refreshing;
      }
    }
    return this.enqueue(selection, requested);
  }

  /** Publishes immutable stale flags derived from request completion versions. */
  private publishStale(): void {
    const stale = new Set<StaleArea>();
    if (this.completedVersions.files < this.invalidationVersions.files) stale.add('files');
    if (this.completedVersions.refs < this.invalidationVersions.refs) stale.add('refs');
    if (this.completedVersions.history < this.invalidationVersions.history) stale.add('history');
    this.publish({ stale });
  }

  /** Forces one refresh while retaining cached content for silent and manual callers. */
  refresh(
    selection: SourceControlSelection,
    kind: SourceControlRefreshKind = 'full',
  ): Promise<void> {
    this.invalidate(kind);
    return this.enqueue(selection, kind);
  }

  /** Serializes refresh waves and coalesces invalidations to one latest follow-up. */
  private enqueue(
    selection: SourceControlSelection,
    kind: SourceControlRefreshKind,
  ): Promise<void> {
    if (JSON.stringify(this.selection) !== JSON.stringify(selection)) this.generation += 1;
    this.selection = selection;
    this.queued = mergeRefreshKind(this.queued, kind);
    if (!this.snapshot.status) this.publish({ validated: false });
    // Same-selection invalidations queue a follow-up without cancelling unrelated readers.
    if (!this.refreshing) {
      this.refreshing = this.drain().finally(() => {
        this.refreshing = undefined;
        // A caller may enqueue work after drain returns but before this finalizer runs.
        if (this.queued) return this.enqueue(this.selection!, this.queued);
      });
    }
    return this.refreshing;
  }

  /** Runs independent readers immediately, then only their true dependent queries. */
  private async drain(): Promise<void> {
    while (this.queued) {
      const kind = this.queued;
      const selection = this.selection!;
      this.queued = undefined;
      const generation = this.generation;
      const requestedVersions = { ...this.invalidationVersions };
      this.activeRequest = {
        kind,
        selectionKey: JSON.stringify(selection),
        versions: requestedVersions,
      };
      const current = () => generation === this.generation;
      const read = async <T>(
        area: DataArea,
        request: () => Promise<T>,
        apply: (value: T) => void,
      ): Promise<T | undefined> => {
        this.mark(area, true);
        try {
          const value = await request();
          if (current()) {
            apply(value);
            this.mark(area, false);
          }
          return value;
        } catch (error) {
          if (current())
            this.mark(area, false, error instanceof Error ? error.message : String(error));
          return undefined;
        }
      };
      const previous = this.snapshot.status;
      const previousBranches = this.snapshot.branches;
      const previousRemotes = this.snapshot.remotes;
      const statusRequest = read(
        'status',
        () => this.api.status(this.workspaceId),
        (status) => this.publish({ status }),
      );
      const needsRefs = kind !== 'files' || !this.snapshot.branches || !this.snapshot.remotes;
      if (needsRefs) {
        this.refsGeneration += 1;
        this.visibleBranches = [];
        this.mark('divergence', false);
        this.mark('historyContext', false);
        this.publish({ divergence: new Map() });
      }
      const [status, branches, remotes] = await Promise.all([
        statusRequest,
        needsRefs
          ? read(
              'branches',
              () => this.api.branches(this.workspaceId, false),
              (branches) => this.publish({ branches }),
            )
          : this.snapshot.branches,
        needsRefs
          ? read(
              'remotes',
              () => this.api.remotes(this.workspaceId),
              (remotes) => this.publish({ remotes }),
            )
          : this.snapshot.remotes,
      ]);
      if (!current()) continue;
      if (!status || !branches || !remotes) {
        this.publish({ validated: false });
        continue;
      }
      if (
        !needsRefs &&
        (!previous ||
          previous.head !== status.head ||
          previous.branch !== status.branch ||
          previous.upstream !== status.upstream)
      ) {
        this.queued = 'full';
        continue;
      }
      const target = resolveComparisonTarget(selection.targetBranch, status, branches, remotes);
      const compareRequest = read(
        'compare',
        () => (target ? this.api.compare(this.workspaceId, target) : Promise.resolve(undefined)),
        (compare) => this.publish({ compare: compare ?? undefined }),
      );
      const historySelection: GitHistorySelection = selection.historyFollowComparison
        ? { mode: 'comparison', target }
        : selection.historyRefFilter.mode === 'custom'
          ? { mode: 'custom', refs: selection.historyRefFilter.refs ?? [] }
          : { mode: selection.historyRefFilter.mode };
      let historyVersion = requestedVersions.history;
      const refsChanged =
        needsRefs &&
        historyInputsChanged(
          previous,
          previousBranches,
          previousRemotes,
          status,
          branches,
          remotes,
        );
      if (kind === 'refs' && refsChanged) {
        // A cheap refs validation can discover a missed checkout or ref movement. Reuse its
        // results and validate history metadata without repeating status/branches/remotes.
        this.invalidationVersions.history += 1;
        historyVersion = this.invalidationVersions.history;
      }
      if (kind === 'full' || (kind === 'refs' && refsChanged))
        void this.loadHistoryContext(historySelection, historyVersion);
      await compareRequest;
      if (current() && status && !this.snapshot.errors.status && !this.snapshot.errors.compare) {
        this.completedVersions.files = Math.max(
          this.completedVersions.files,
          requestedVersions.files,
        );
        this.refreshedAt.files = Date.now();
      }
      if (
        current() &&
        needsRefs &&
        branches &&
        remotes &&
        !this.snapshot.errors.branches &&
        !this.snapshot.errors.remotes
      ) {
        this.completedVersions.refs = Math.max(this.completedVersions.refs, requestedVersions.refs);
        this.refreshedAt.refs = Date.now();
      }
      if (current()) this.publishStale();
      if (current() && !this.queued) {
        this.publish({
          validated: !['status', 'branches', 'remotes'].some(
            (area) => this.snapshot.errors[area as DataArea],
          ),
        });
      }
    }
    this.activeRequest = undefined;
    // Superseded requests may leave loading flags behind, but independent count/detail work owns its own flags.
    this.publish({
      pending: new Set(
        [...this.snapshot.pending].filter(
          (area) => area === 'historyContext' || area === 'count' || area === 'divergence',
        ),
      ),
    });
  }

  /** Coalesces history context independently so a slow graph never holds up later status refreshes. */
  private loadHistoryContext(
    selection: GitHistorySelection,
    historyVersion: number,
  ): Promise<void> {
    this.contextQueue = {
      selection,
      generation: this.generation,
      refsGeneration: this.refsGeneration,
      historyVersion,
    };
    this.mark('historyContext', true);
    if (!this.contextJob)
      this.contextJob = this.drainHistoryContext().finally(() => {
        this.contextJob = undefined;
        if (this.contextQueue)
          return this.loadHistoryContext(
            this.contextQueue.selection,
            this.contextQueue.historyVersion,
          );
      });
    return this.contextJob;
  }

  /** Publishes only the newest selected refs snapshot and starts its count without awaiting it. */
  private async drainHistoryContext(): Promise<void> {
    while (this.contextQueue) {
      const job = this.contextQueue;
      this.contextQueue = undefined;
      const current = () =>
        job.generation === this.generation && job.refsGeneration === this.refsGeneration;
      try {
        const historyContext = await this.api.historyContext(this.workspaceId, job.selection);
        if (!current()) continue;
        const changed =
          JSON.stringify(historyContext.scope) !==
          JSON.stringify(this.snapshot.historyContext?.scope);
        const refsChanged =
          JSON.stringify(historyContext.refs) !==
          JSON.stringify(this.snapshot.historyContext?.refs);
        if (changed || refsChanged) this.page = undefined;
        this.publish({
          historyContext,
          ...(changed ? { count: undefined } : {}),
          historyRevision: this.snapshot.historyRevision + (changed || refsChanged ? 1 : 0),
        });
        this.mark('historyContext', false);
        if (changed || this.snapshot.count === undefined || this.snapshot.errors.count)
          void this.loadCount(historyContext, job.historyVersion);
        else this.markHistoryComplete(job.historyVersion);
      } catch (error) {
        if (current())
          this.mark(
            'historyContext',
            false,
            error instanceof Error ? error.message : String(error),
          );
      }
    }
  }

  /** Counts in the background; history pages and mutation readiness never await this query. */
  private async loadCount(context: GitHistoryContext, historyVersion: number): Promise<void> {
    const key = JSON.stringify(context.scope);
    this.countHistoryVersion = Math.max(this.countHistoryVersion, historyVersion);
    if (this.countScope === key && this.snapshot.pending.has('count')) return;
    this.countScope = key;
    const generation = ++this.countGeneration;
    this.mark('count', true);
    try {
      const hasHistory =
        context.scope.mode === 'all' ? context.refs.length > 0 : context.scope.heads.length > 0;
      const result = hasHistory
        ? await this.api.historyCount(this.workspaceId, context.scope)
        : { count: 0, snapshotScope: context.scope };
      if (
        generation !== this.countGeneration ||
        JSON.stringify(result.snapshotScope) !== JSON.stringify(this.snapshot.historyContext?.scope)
      )
        return;
      this.publish({ count: result.count });
      this.mark('count', false);
      this.markHistoryComplete(this.countHistoryVersion);
    } catch (error) {
      if (generation === this.countGeneration)
        this.mark('count', false, error instanceof Error ? error.message : String(error));
    }
  }

  /** Completes only the history invalidation covered by the resolved context and count. */
  private markHistoryComplete(historyVersion: number): void {
    this.completedVersions.history = Math.max(this.completedVersions.history, historyVersion);
    this.refreshedAt.history = Date.now();
    this.publishStale();
  }

  /** Retrieves only a first page belonging to the exact immutable scope and filter. */
  cachedPage(scope: GitHistoryScope, filter: GitHistoryFilter): GitHistoryPage | undefined {
    return this.page?.key === JSON.stringify([scope, filter]) ? this.page.value : undefined;
  }

  /** Deduplicates page reads without retaining accumulated history or commit file details. */
  history(
    scope: GitHistoryScope,
    filter: GitHistoryFilter,
    cursor?: string,
  ): Promise<GitHistoryPage> {
    const historyVersion = this.invalidationVersions.history;
    const key = JSON.stringify([this.refsGeneration, historyVersion, scope, filter, cursor]);
    const existing = this.pagesInFlight.get(key);
    if (existing) return existing;
    const generation = this.refsGeneration;
    const request = this.api
      .history(this.workspaceId, scope, filter, cursor)
      .then((page) => {
        if (
          !cursor &&
          generation === this.refsGeneration &&
          historyVersion === this.invalidationVersions.history &&
          JSON.stringify(page.snapshotScope) === JSON.stringify(this.snapshot.historyContext?.scope)
        ) {
          this.page = {
            key: JSON.stringify([scope, filter]),
            value: { ...page, items: page.items.slice(0, 50) },
          };
        }
        return page;
      })
      .finally(() => {
        if (this.pagesInFlight.get(key) === request) this.pagesInFlight.delete(key);
      });
    this.pagesInFlight.set(key, request);
    return request;
  }

  /** Replaces the pending viewport instead of queuing every range crossed during a fast scroll. */
  loadDivergence(visible: readonly GitBranch[]): Promise<void> {
    this.visibleBranches = visible;
    this.viewportGeneration += 1;
    if (!this.divergenceJob)
      this.divergenceJob = this.drainDivergence().finally(() => {
        this.divergenceJob = undefined;
        // Only a new viewport can restart a failed batch; an unchanged failed viewport never loops.
        if (this.viewportGeneration !== this.consumedViewportGeneration)
          return this.loadDivergence(this.visibleBranches);
      });
    return this.divergenceJob;
  }

  /** Runs one bounded viewport batch at a time and discards work for superseded refs. */
  private async drainDivergence(): Promise<void> {
    while (true) {
      this.consumedViewportGeneration = this.viewportGeneration;
      const batch = this.visibleBranches
        .filter(
          (branch) =>
            branch.upstream &&
            branch.ahead === null &&
            !this.snapshot.divergence.has(branch.fullName),
        )
        .slice(0, 64);
      if (!batch.length) return;
      const generation = this.refsGeneration;
      this.mark('divergence', true);
      try {
        const result = await this.api.branchDivergence({
          workspaceId: this.workspaceId,
          refs: batch.map((branch) => branch.fullName),
        });
        if (generation !== this.refsGeneration) continue;
        const divergence = new Map(this.snapshot.divergence);
        for (const branch of batch) {
          const detail = result.find((item) => item.fullName === branch.fullName);
          const upstream = this.snapshot.branches?.find(
            (item) => item.name === branch.upstream || item.fullName === branch.upstream,
          );
          // Changed or deleted refs are unavailable until the next refs refresh, never an automatic retry loop.
          const matches =
            detail &&
            branch.target === detail.target &&
            (detail.unavailable || !upstream || upstream.target === detail.upstreamTarget);
          divergence.set(
            branch.fullName,
            matches
              ? detail
              : {
                  fullName: branch.fullName,
                  target: branch.target,
                  upstreamTarget: null,
                  ahead: null,
                  behind: null,
                  unavailable: true,
                },
          );
        }
        this.publish({ divergence });
        this.mark('divergence', false);
      } catch (error) {
        if (generation === this.refsGeneration) {
          this.mark('divergence', false, error instanceof Error ? error.message : String(error));
          return;
        }
      }
    }
  }
}

/** Bounds inactive worktree snapshots without sharing mutable state across linked worktrees. */
const entries = new Map<WorkspaceId, SourceControlData>();
export function getSourceControlData(
  workspaceId: WorkspaceId,
  api: HearthGitApi,
): SourceControlData {
  let entry = entries.get(workspaceId);
  if (!entry) entry = new SourceControlData(workspaceId, api);
  entries.delete(workspaceId);
  entries.set(workspaceId, entry);
  while (entries.size > 5) {
    const oldest = entries.keys().next().value!;
    entries.get(oldest)!.clear();
    entries.delete(oldest);
  }
  return entry;
}

/** Records every event before mounted surfaces decide when its stale data should be refreshed. */
export function invalidateSourceControlData(
  workspaceId: WorkspaceId,
  kind: SourceControlRefreshKind,
): void {
  entries.get(workspaceId)?.invalidate(kind);
}

/** Preserves mutation invalidations for cached worktrees without racing an active mutation refresh. */
export function invalidateInactiveSourceControlData(
  workspaceId: WorkspaceId,
  kind: SourceControlRefreshKind,
): void {
  const entry = entries.get(workspaceId);
  if (entry && !entry.hasSubscribers()) entry.invalidate(kind);
}

/** Clears removed workspaces, or every entry after Runtime replacement. */
export function clearSourceControlData(liveWorkspaces?: ReadonlySet<WorkspaceId>): void {
  for (const [id, entry] of entries) {
    if (!liveWorkspaces?.has(id)) {
      entry.clear();
      if (liveWorkspaces || !entry.hasSubscribers()) entries.delete(id);
    }
  }
}
