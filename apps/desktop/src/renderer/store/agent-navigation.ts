import { create } from 'zustand';
import { AGENT_HISTORY_PAGE_SIZE } from '@hearth/contracts';
import type {
  AgentActivity,
  AgentHistoryCursor,
  AgentHistoryRead,
  AgentHistoryResult,
  AgentNavigationEnvelope,
  AgentNavigationSnapshot,
  WorkspaceAgentSummary,
  WorkspaceId,
} from '@hearth/contracts';

/** Keeps the default Workspace view compact while virtualizing expanded pages. */
export const INITIAL_AGENT_HISTORY_LIMIT = AGENT_HISTORY_PAGE_SIZE;

export interface WorkspaceAgentNavigation {
  /** Runtime-owned entries, including active Chats and Terminal panes. */
  active: WorkspaceAgentSummary[];
  /** Cached pages and live Chat summaries for this Workspace. */
  items: WorkspaceAgentSummary[];
  /** Whether the first Chat page has been read for this Workspace. */
  loaded: boolean;
  /** Number of recent Chats to show, independently from cached pages and active rows. */
  visibleCount: number;
  /** Live arrivals that extended this view; removing one releases its extra row. */
  liveHistoryKeys?: string[];
  nextCursor: AgentHistoryCursor | null;
  /** Holds removed recent-row space until its replacement page is reconciled. */
  pendingHistoryCount?: number;
  errorOperation?: 'refresh' | 'more';
  loading: boolean;
  error?: string;
}

export const EMPTY_AGENT_NAVIGATION: WorkspaceAgentNavigation = {
  active: [],
  items: [],
  loaded: false,
  visibleCount: INITIAL_AGENT_HISTORY_LIMIT,
  nextCursor: null,
  loading: false,
};
export const useAgentNavigation = create<{ workspaces: Record<string, WorkspaceAgentNavigation> }>(
  () => ({ workspaces: {} }),
);

/** Matches Runtime identities without depending on the application store lifecycle. */
export function agentKey(summary: WorkspaceAgentSummary): string {
  return summary.kind === 'chat'
    ? `chat:${summary.threadId}`
    : `terminal:${summary.workspaceId}:${summary.paneId}`;
}

/** Uses the same descending timestamp and identity order as the Runtime navigation query. */
export function compareAgentChats(
  left: WorkspaceAgentSummary,
  right: WorkspaceAgentSummary,
): number {
  const leftTime = left.kind === 'chat' ? left.sortAt : left.updatedAt;
  const rightTime = right.kind === 'chat' ? right.sortAt : right.updatedAt;
  if (leftTime !== rightTime) return leftTime < rightTime ? 1 : -1;
  const leftKey = agentKey(left);
  const rightKey = agentKey(right);
  return leftKey === rightKey ? 0 : leftKey < rightKey ? 1 : -1;
}

/** Keeps actionable states ahead of routine, completed, and idle Agent surfaces. */
export const COLLAPSED_AGENT_ACTIVITY_PRIORITY: readonly AgentActivity[] = [
  'waiting-permission',
  'waiting-input',
  'plan-ready',
  'failed',
  'interrupted',
  'working',
  'connecting',
  'done',
  'unknown',
  'idle',
];

export const COLLAPSED_AGENT_GROUP_LIMIT = 3;

export interface CollapsedAgentGroup {
  activity: AgentActivity;
  keys: string[];
}

/** Hides acknowledged completions without altering durable Thread results. */
export function visibleAgentActivity(
  summary: WorkspaceAgentSummary,
  receipts: Readonly<Record<string, string>>,
): AgentActivity {
  return summary.activity === 'done' &&
    (!summary.completionId || receipts[agentKey(summary)] === summary.completionId)
    ? 'idle'
    : summary.activity;
}

/** Groups compact active Agents by priority, selection, and recent activity. */
export function collapsedAgentGroups(
  summaries: readonly WorkspaceAgentSummary[],
  receipts: Readonly<Record<string, string>>,
  activeKey?: string,
): CollapsedAgentGroup[] {
  const ordered = [...summaries].sort((left, right) => {
    const selectionOrder =
      Number(agentKey(right) === activeKey) - Number(agentKey(left) === activeKey);
    return selectionOrder || compareAgentChats(left, right);
  });
  return COLLAPSED_AGENT_ACTIVITY_PRIORITY.map((activity) => ({
    activity,
    keys: ordered
      .filter((summary) => visibleAgentActivity(summary, receipts) === activity)
      .map(agentKey),
  })).filter((group) => group.keys.length > 0);
}

export interface AgentNavigationRow {
  key: string;
  summary?: WorkspaceAgentSummary;
  footer?: boolean;
}

interface RankedSummary {
  summary: WorkspaceAgentSummary;
  source: number;
}

/** Chooses the newest metadata and lets live Runtime state win equal sequences. */
function preferSummary(
  existing: RankedSummary | undefined,
  candidate: WorkspaceAgentSummary,
  source: number,
): RankedSummary {
  if (!existing) return { summary: candidate, source };
  if (candidate.kind === 'chat' && existing.summary.kind === 'chat') {
    if (
      candidate.sequence > existing.summary.sequence ||
      (candidate.sequence === existing.summary.sequence && source >= existing.source)
    )
      return { summary: candidate, source };
    return existing;
  }
  return source >= existing.source ? { summary: candidate, source } : existing;
}

/** Inserts one summary into a keyed list without retaining stale metadata. */
function upsertSummary(
  items: readonly WorkspaceAgentSummary[],
  candidate: WorkspaceAgentSummary,
): WorkspaceAgentSummary[] {
  const key = agentKey(candidate);
  let found = false;
  const next = items.map((item) => {
    if (agentKey(item) !== key) return item;
    found = true;
    if (item.kind === 'chat' && candidate.kind === 'chat' && candidate.sequence < item.sequence)
      return item;
    return candidate;
  });
  if (!found) next.push(candidate);
  return next;
}

/** Removes one navigation identity from a summary list. */
function removeSummary(
  items: readonly WorkspaceAgentSummary[],
  key: string,
): WorkspaceAgentSummary[] {
  return items.filter((item) => agentKey(item) !== key);
}

/** Builds the canonical Chat and Terminal projections from one Workspace state. */
function canonicalSummaries(navigation: WorkspaceAgentNavigation): {
  terminals: WorkspaceAgentSummary[];
  chats: WorkspaceAgentSummary[];
} {
  const terminals = new Map<string, RankedSummary>();
  const chats = new Map<string, RankedSummary>();
  for (const summary of navigation.items) {
    const target = summary.kind === 'chat' ? chats : terminals;
    target.set(agentKey(summary), preferSummary(target.get(agentKey(summary)), summary, 1));
  }
  for (const summary of navigation.active) {
    const target = summary.kind === 'chat' ? chats : terminals;
    target.set(agentKey(summary), preferSummary(target.get(agentKey(summary)), summary, 2));
  }
  return {
    terminals: [...terminals.values()].map(({ summary }) => summary),
    chats: [...chats.values()].map(({ summary }) => summary).sort(compareAgentChats),
  };
}

/** Returns the default Chat projection with active Chats outside the recent window included. */
export function agentNavigationVisibleSummaries(
  navigation: WorkspaceAgentNavigation,
): WorkspaceAgentSummary[] {
  const { terminals, chats } = canonicalSummaries(navigation);
  const recent = chats.slice(0, navigation.visibleCount);
  const recentKeys = new Set(recent.map(agentKey));
  const activeKeys = new Set(
    navigation.active.filter((summary) => summary.kind === 'chat').map(agentKey),
  );
  const activeOutsideRecent = chats.filter(
    (summary) => activeKeys.has(agentKey(summary)) && !recentKeys.has(agentKey(summary)),
  );
  return [...terminals, ...[...recent, ...activeOutsideRecent].sort(compareAgentChats)];
}

/** Merges cached history with live Terminal and Chat metadata without duplicates. */
export function agentNavigationSummaries(
  navigation: WorkspaceAgentNavigation,
): WorkspaceAgentSummary[] {
  const { terminals, chats } = canonicalSummaries(navigation);
  return [...terminals, ...chats];
}

/** Projects all Workspace summaries from the same canonical navigation data. */
export function workspaceAgentNavigationSummaries(
  workspaces: Record<string, WorkspaceAgentNavigation>,
): WorkspaceAgentSummary[] {
  return Object.values(workspaces).flatMap(agentNavigationSummaries);
}

/** Reports cached hidden rows or a remaining Runtime page. */
export function agentNavigationCanExpand(navigation: WorkspaceAgentNavigation): boolean {
  const visibleKeys = new Set(agentNavigationVisibleSummaries(navigation).map(agentKey));
  return (
    navigation.loaded &&
    (navigation.nextCursor !== null ||
      agentNavigationSummaries(navigation).some(
        (summary) => summary.kind === 'chat' && !visibleKeys.has(agentKey(summary)),
      ))
  );
}

/** Converts the current default or expanded projection into virtual-list rows. */
export function agentNavigationRows(navigation: WorkspaceAgentNavigation): AgentNavigationRow[] {
  const rows: AgentNavigationRow[] = agentNavigationVisibleSummaries(navigation).map((summary) => ({
    key: agentKey(summary),
    summary,
  }));
  const chatCount = rows.filter((row) => row.summary?.kind === 'chat').length;
  const heldCount = Math.min(navigation.pendingHistoryCount ?? 0, navigation.visibleCount);
  for (let index = chatCount; index < heldCount; index++)
    rows.push({ key: `history-gap:${index}` });
  if (
    navigation.error ||
    agentNavigationCanExpand(navigation) ||
    navigation.visibleCount > INITIAL_AGENT_HISTORY_LIMIT
  )
    rows.push({ key: 'history-footer', footer: true });
  return rows;
}

/** Counts the same rows that the Sidebar virtual list renders. */
export function agentNavigationRowCount(navigation: WorkspaceAgentNavigation): number {
  return agentNavigationRows(navigation).length;
}

/** Estimates an unloaded Workspace height while reserving the default Chat window and active rows. */
export function agentNavigationEstimatedRowCount(navigation: WorkspaceAgentNavigation): number {
  if (navigation.loaded) return agentNavigationRowCount(navigation);
  const terminals = navigation.active.filter((summary) => summary.kind === 'terminal').length;
  const activeChats = navigation.active.filter((summary) => summary.kind === 'chat').length;
  return terminals + INITIAL_AGENT_HISTORY_LIMIT + activeChats + 1;
}

interface NavigationApi {
  getAgentNavigationSnapshot(): Promise<AgentNavigationSnapshot>;
  getAgentHistory(input: AgentHistoryRead): Promise<AgentHistoryResult>;
}

/** Owns Runtime races and paged Chat projections per Workspace. */
export class AgentNavigationClient {
  private instance?: string;
  private sequence = 0;
  private epoch = 0;
  private snapshot?: Promise<void>;
  private journal: AgentNavigationEnvelope[] = [];
  private journalSize = 0;
  private overflow = false;
  private refreshQueued = false;
  private readonly invalidated = new Set<string>();
  // Event sequences act as per-Workspace generations; journal replay cannot invalidate twice.
  private readonly historyVersions = new Map<string, number>();
  private readonly requests = new Map<string, Promise<void>>();
  private canLoadHistory: (workspaceId: WorkspaceId) => boolean = () => true;

  constructor(
    private readonly api: () => NavigationApi,
    private readonly publish: (workspaces: Record<string, WorkspaceAgentNavigation>) => void,
    private workspaces: Record<string, WorkspaceAgentNavigation> = {},
  ) {}

  /** Defers host reads until the application can present authentication for that Workspace. */
  setHistoryLoadPolicy(policy: (workspaceId: WorkspaceId) => boolean): void {
    this.canLoadHistory = policy;
  }

  /** Resumes deferred and invalidated history after the user's Workspace selection changes. */
  resumeHistoryLoads(): void {
    this.commit();
  }

  /** Coalesces callers into one active snapshot and replays newer subscribed events. */
  refresh(): Promise<void> {
    if (this.snapshot) return this.snapshot;
    const epoch = this.epoch;
    this.snapshot = this.api()
      .getAgentNavigationSnapshot()
      .then((snapshot) => {
        if (epoch !== this.epoch) return;
        const restarted =
          this.instance !== undefined && this.instance !== snapshot.runtimeInstanceId;
        if (restarted) this.historyVersions.clear();
        this.instance = snapshot.runtimeInstanceId;
        this.sequence = snapshot.sequence;
        const activeByWorkspace = new Map<string, WorkspaceAgentSummary[]>();
        for (const item of snapshot.items)
          activeByWorkspace.set(item.workspaceId, [
            ...(activeByWorkspace.get(item.workspaceId) ?? []),
            item,
          ]);
        const next: Record<string, WorkspaceAgentNavigation> = {};
        for (const id of new Set([...Object.keys(this.workspaces), ...activeByWorkspace.keys()])) {
          const previous = this.workspaces[id] ?? EMPTY_AGENT_NAVIGATION;
          const previousActive = new Map(previous.active.map((item) => [agentKey(item), item]));
          const active = (activeByWorkspace.get(id) ?? []).map((item) => {
            const old = previousActive.get(agentKey(item));
            return old && JSON.stringify(old) === JSON.stringify(item) ? old : item;
          });
          const unchanged =
            !restarted &&
            active.length === previous.active.length &&
            active.every((item, index) => item === previous.active[index]);
          next[id] = unchanged
            ? previous
            : {
                ...previous,
                active,
                items: restarted ? [] : previous.items,
                pendingHistoryCount: restarted ? undefined : previous.pendingHistoryCount,
                loaded: restarted ? false : previous.loaded,
                nextCursor: restarted ? null : previous.nextCursor,
                loading: false,
                error: undefined,
              };
          if (restarted && (previous.loaded || previous.items.length > 0)) this.invalidated.add(id);
        }
        this.workspaces = next;
        for (const envelope of this.journal) {
          if (envelope.runtimeInstanceId === this.instance && envelope.sequence > this.sequence)
            this.apply(envelope);
        }
        this.commit();
      })
      .finally(() => {
        this.snapshot = undefined;
        if (this.requests.size === 0) {
          this.journal = [];
          this.journalSize = 0;
        }
        if (this.overflow) {
          this.overflow = false;
          void this.refresh().catch(() => undefined);
        }
      });
    return this.snapshot;
  }

  /** Clears history projections across a Runtime epoch so archived rows cannot remain clickable. */
  restart(): Promise<void> {
    this.epoch += 1;
    this.historyVersions.clear();
    this.instance = undefined;
    this.sequence = 0;
    for (const [id, workspace] of Object.entries(this.workspaces))
      if (workspace.loaded || workspace.items.length > 0 || workspace.loading)
        this.invalidated.add(id);
    this.workspaces = Object.fromEntries(
      Object.entries(this.workspaces).map(([id, workspace]) => [
        id,
        {
          ...workspace,
          items: [],
          pendingHistoryCount: undefined,
          loaded: false,
          nextCursor: null,
          loading: false,
          error: undefined,
        },
      ]),
    );
    return this.snapshot ? this.snapshot.then(() => this.refresh()) : this.refresh();
  }

  /** Buffers events during snapshots or history reads with explicit size ceilings. */
  receive(envelope: AgentNavigationEnvelope): void {
    if (this.snapshot || this.requests.size > 0 || !this.instance) {
      this.journal.push(envelope);
      this.journalSize += JSON.stringify(envelope).length * 2;
      if (this.journal.length > 512 || this.journalSize > 1_048_576) {
        this.journal = [];
        this.journalSize = 0;
        this.overflow = true;
        if (!this.snapshot) {
          this.overflow = false;
          void this.restart().catch(() => undefined);
        }
      }
    }
    if (!this.instance) return;
    if (envelope.runtimeInstanceId !== this.instance) {
      void this.restart().catch(() => undefined);
      return;
    }
    if (envelope.sequence <= this.sequence) return;
    this.apply(envelope);
    this.commit();
  }

  /** Serializes page reads and retries invalidations after the request slot is released. */
  load(workspaceId: WorkspaceId, force = false, more = false): Promise<void> {
    if (!this.canLoadHistory(workspaceId)) {
      this.invalidated.add(workspaceId);
      return Promise.resolve();
    }
    const key = `${workspaceId}:history`;
    const existing = this.requests.get(key);
    if (existing) return existing;
    const request = this.readHistory(workspaceId, force, more).finally(() => {
      this.requests.delete(key);
      if (this.requests.size === 0 && !this.snapshot) {
        this.journal = [];
        this.journalSize = 0;
      }
      if (this.invalidated.has(workspaceId)) {
        this.invalidated.delete(workspaceId);
        void this.load(workspaceId, true).catch(() => undefined);
      }
    });
    this.requests.set(key, request);
    return request;
  }

  /** Reveals one cached page or requests the next page, without duplicating in-flight reads. */
  expand(workspaceId: WorkspaceId): Promise<void> {
    const workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
    if (workspace.loading || this.requests.has(`${workspaceId}:history`))
      return this.load(workspaceId);
    if (workspace.error) return this.retry(workspaceId);
    if (!agentNavigationCanExpand(workspace)) return Promise.resolve();
    const visibleCount = workspace.visibleCount + INITIAL_AGENT_HISTORY_LIMIT;
    this.workspaces = { ...this.workspaces, [workspaceId]: { ...workspace, visibleCount } };
    this.commit();
    if (workspace.items.length >= visibleCount || !workspace.nextCursor) return Promise.resolve();
    return this.load(workspaceId, false, true);
  }

  /** Retries the failed operation without advancing the visible page count or cursor. */
  retry(workspaceId: WorkspaceId): Promise<void> {
    const workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
    return this.load(
      workspaceId,
      workspace.errorOperation !== 'more',
      workspace.errorOperation === 'more',
    );
  }

  /** Hides appended pages while retaining their cache, including any response still in flight. */
  collapse(workspaceId: WorkspaceId): void {
    const workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
    if (workspace.visibleCount === INITIAL_AGENT_HISTORY_LIMIT) return;
    this.workspaces = {
      ...this.workspaces,
      [workspaceId]: {
        ...workspace,
        visibleCount: INITIAL_AGENT_HISTORY_LIMIT,
        liveHistoryKeys: undefined,
      },
    };
    this.commit();
  }

  /** Reports navigation-owned cardinalities for diagnostics and tests. */
  diagnostics(): { rows: number; requests: number; buffered: number } {
    return {
      rows: Object.values(this.workspaces).reduce(
        (count, workspace) => count + agentNavigationSummaries(workspace).length,
        0,
      ),
      requests: this.requests.size,
      buffered: this.journal.length,
    };
  }

  /** Reads bounded pages atomically; refreshes rebuild only the current visible range. */
  private async readHistory(
    workspaceId: WorkspaceId,
    force: boolean,
    more: boolean,
  ): Promise<void> {
    try {
      await this.refreshIfNeeded();
    } catch (reason) {
      this.setError(workspaceId, reason);
      return;
    }
    let workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
    // An invalidation may arrive during refreshIfNeeded's await, before the request starts.
    force ||= this.invalidated.has(workspaceId);
    more &&= !force;
    if (!force && !more && workspace.loaded) return;
    if (!this.canLoadHistory(workspaceId)) {
      this.invalidated.add(workspaceId);
      return;
    }
    const epoch = this.epoch;
    const historyVersion = this.historyVersions.get(workspaceId) ?? 0;
    // Consume only the invalidation this read handles; later generations must trigger a rebuild.
    this.invalidated.delete(workspaceId);
    this.workspaces = {
      ...this.workspaces,
      [workspaceId]: { ...workspace, loading: true, error: undefined },
    };
    this.commit();
    try {
      let cursor = more ? workspace.nextCursor : null;
      let items = more ? workspace.items : [];
      const target = workspace.visibleCount;
      // Appended responses do not re-read cached pages: replay all intervening cache changes.
      let watermark: number | undefined = more ? this.sequence : undefined;
      const cursors = new Set(cursor ? [JSON.stringify(cursor)] : []);
      do {
        // Pausing between pages keeps the old projection intact and queues a complete rebuild.
        if (!this.canLoadHistory(workspaceId)) {
          this.invalidated.add(workspaceId);
          return;
        }
        const result = await this.api().getAgentHistory({
          workspaceId,
          cursor: cursor ?? undefined,
        });
        // Old Runtime responses cannot alter a newer epoch's state, even its loading flag.
        if (epoch !== this.epoch) return;
        if (
          result.runtimeInstanceId !== this.instance ||
          (this.historyVersions.get(workspaceId) ?? 0) !== historyVersion
        ) {
          const current = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
          this.workspaces = {
            ...this.workspaces,
            [workspaceId]: { ...current, loading: false, error: undefined },
          };
          this.invalidated.add(workspaceId);
          return;
        }
        watermark ??= result.sequence;
        if (result.nextCursor) {
          const key = JSON.stringify(result.nextCursor);
          if (cursors.has(key)) throw new Error('Chat history cursor did not advance');
          cursors.add(key);
        }
        items = this.uniqueSummaries([...items, ...result.items]);
        cursor = result.nextCursor;
      } while (cursor && items.length < (this.workspaces[workspaceId]?.visibleCount ?? target));
      workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
      this.invalidated.delete(workspaceId);
      this.workspaces = {
        ...this.workspaces,
        [workspaceId]: {
          ...workspace,
          items,
          pendingHistoryCount: undefined,
          nextCursor: cursor,
          loaded: true,
          loading: false,
          error: undefined,
          errorOperation: undefined,
        },
      };
      this.replayJournal(workspaceId, watermark!);
    } catch (reason) {
      if (epoch === this.epoch) {
        if ((this.historyVersions.get(workspaceId) ?? 0) !== historyVersion)
          this.invalidated.add(workspaceId);
        else this.setError(workspaceId, reason, more ? 'more' : 'refresh');
      }
    } finally {
      // The request slot is about to be released even when a stale failure cannot reload yet.
      const current = this.workspaces[workspaceId];
      if (epoch === this.epoch && current?.loading)
        this.workspaces = {
          ...this.workspaces,
          [workspaceId]: { ...current, loading: false },
        };
      this.commit();
    }
  }

  /** Establishes a Runtime identity before issuing a history read. */
  private async refreshIfNeeded(): Promise<void> {
    if (!this.instance) await this.refresh();
  }

  /** Replays events newer than a history response watermark for one Workspace. */
  private replayJournal(workspaceId: WorkspaceId, sequence: number): void {
    for (const envelope of this.journal) {
      if (envelope.runtimeInstanceId !== this.instance || envelope.sequence <= sequence) continue;
      const changes = envelope.event.changes.filter(
        (change) =>
          (change.operation === 'upsert' ? change.summary.workspaceId : change.workspaceId) ===
          workspaceId,
      );
      if (changes.length) this.apply({ ...envelope, event: { ...envelope.event, changes } });
    }
  }

  /** Stores a readable failure while leaving already loaded rows available for retry. */
  private setError(
    workspaceId: WorkspaceId,
    reason: unknown,
    operation: 'refresh' | 'more' = 'refresh',
  ): void {
    const workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
    this.workspaces = {
      ...this.workspaces,
      [workspaceId]: {
        ...workspace,
        loading: false,
        error: reason instanceof Error ? reason.message : String(reason),
        errorOperation: operation,
        pendingHistoryCount: undefined,
      },
    };
    this.commit();
  }

  /** De-duplicates cached pages and live updates while preserving descending order. */
  private uniqueSummaries(items: readonly WorkspaceAgentSummary[]): WorkspaceAgentSummary[] {
    const map = new Map<string, WorkspaceAgentSummary>();
    for (const item of items) {
      const previous = map.get(agentKey(item));
      if (
        !previous ||
        (item.kind === 'chat' && previous.kind === 'chat' && item.sequence >= previous.sequence)
      )
        map.set(agentKey(item), item);
    }
    return [...map.values()].sort(compareAgentChats);
  }

  /** Applies lifecycle changes without coupling history visibility to Tab bindings. */
  private apply(envelope: AgentNavigationEnvelope): void {
    this.sequence = Math.max(this.sequence, envelope.sequence);
    const next = { ...this.workspaces };
    for (const change of envelope.event.changes) {
      const workspaceId =
        change.operation === 'upsert' ? change.summary.workspaceId : change.workspaceId;
      const workspace = next[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
      if (change.operation === 'invalidate') {
        if (envelope.sequence <= (this.historyVersions.get(workspaceId) ?? 0)) continue;
        this.historyVersions.set(workspaceId, envelope.sequence);
        next[workspaceId] = { ...workspace };
        if (workspace.loaded || workspace.items.length > 0 || workspace.loading)
          this.invalidated.add(workspaceId);
        continue;
      }
      if (change.operation === 'remove') {
        const chats = canonicalSummaries(workspace).chats;
        const recent = chats.slice(0, workspace.visibleCount);
        // Remove stale interactions immediately, but keep the footer steady during page refill.
        const liveRemoval = workspace.liveHistoryKeys?.includes(change.key) ?? false;
        const holdSpace =
          !liveRemoval &&
          workspace.loaded &&
          workspace.nextCursor !== null &&
          chats.length <= workspace.visibleCount &&
          recent.some((item) => agentKey(item) === change.key);
        next[workspaceId] = {
          ...workspace,
          visibleCount: liveRemoval
            ? Math.max(INITIAL_AGENT_HISTORY_LIMIT, workspace.visibleCount - 1)
            : workspace.visibleCount,
          liveHistoryKeys: workspace.liveHistoryKeys?.filter((key) => key !== change.key),
          pendingHistoryCount: holdSpace
            ? Math.max(workspace.pendingHistoryCount ?? 0, recent.length)
            : workspace.pendingHistoryCount,
          active: removeSummary(workspace.active, change.key),
          items: removeSummary(workspace.items, change.key),
        };
        continue;
      }
      const key = agentKey(change.summary);
      const active = change.active
        ? upsertSummary(workspace.active, change.summary)
        : removeSummary(workspace.active, key);
      const summary = change.summary;
      const boundary = workspace.nextCursor;
      // Live events outside the loaded prefix must not masquerade as a cached history page.
      const withinHistory =
        summary.kind === 'chat' &&
        (workspace.items.some((item) => agentKey(item) === key) ||
          (workspace.loaded &&
            (!boundary ||
              summary.sortAt > boundary.sortAt ||
              (summary.sortAt === boundary.sortAt && summary.threadId >= boundary.threadId))));
      const items = withinHistory ? upsertSummary(workspace.items, summary) : workspace.items;
      const chats = canonicalSummaries(workspace).chats;
      // Live arrivals extend a full history window instead of evicting its last visible Chat.
      // Known Chats only change rank, and journal replay cannot extend the window twice.
      const extendsHistory =
        withinHistory &&
        change.active &&
        !chats.some((item) => agentKey(item) === key) &&
        chats.length >= workspace.visibleCount;
      const promotesVisibleChat =
        summary.kind === 'chat' &&
        chats.findIndex((item) => agentKey(item) === key) >= workspace.visibleCount &&
        workspace.active.some((item) => agentKey(item) === key) &&
        compareAgentChats(summary, chats[workspace.visibleCount - 1]!) < 0;
      next[workspaceId] = {
        ...workspace,
        active,
        items,
        visibleCount: promotesVisibleChat
          ? agentNavigationVisibleSummaries(workspace).filter((item) => item.kind === 'chat').length
          : workspace.visibleCount + Number(extendsHistory),
        liveHistoryKeys: extendsHistory
          ? [...(workspace.liveHistoryKeys ?? []), key]
          : workspace.liveHistoryKeys,
      };
    }
    this.workspaces = next;
  }

  /** Publishes state immediately and schedules one reload for each invalidated Workspace not already loading. */
  private commit(): void {
    this.publish(this.workspaces);
    if (this.refreshQueued) return;
    this.refreshQueued = true;
    queueMicrotask(() => {
      this.refreshQueued = false;
      for (const workspaceId of this.invalidated) {
        const workspace = this.workspaces[workspaceId];
        if (
          !this.canLoadHistory(workspaceId as WorkspaceId) ||
          workspace?.loading ||
          this.requests.has(`${workspaceId}:history`)
        )
          continue;
        this.invalidated.delete(workspaceId);
        void this.load(workspaceId as WorkspaceId, true).catch(() => undefined);
      }
    });
  }
}

export const agentNavigation = new AgentNavigationClient(
  () => window.hearth,
  (workspaces) => useAgentNavigation.setState({ workspaces }),
);
