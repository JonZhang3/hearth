import { create } from 'zustand';
import type {
  AgentActivity,
  AgentHistoryRead,
  AgentHistoryResult,
  AgentNavigationEnvelope,
  AgentNavigationSnapshot,
  WorkspaceAgentSummary,
  WorkspaceId,
} from '@hearth/contracts';

/** Keeps the default Workspace view compact while leaving the complete list virtualized. */
export const INITIAL_AGENT_HISTORY_LIMIT = 8;

export interface WorkspaceAgentNavigation {
  /** Runtime-owned entries, including active Chats and Terminal panes. */
  active: WorkspaceAgentSummary[];
  /** Complete non-archived Chat summaries loaded for this Workspace. */
  items: WorkspaceAgentSummary[];
  /** Whether the complete Chat list has been read for this Workspace. */
  loaded: boolean;
  /** Whether the Workspace currently shows the complete Chat list. */
  showAll: boolean;
  loading: boolean;
  error?: string;
}

export const EMPTY_AGENT_NAVIGATION: WorkspaceAgentNavigation = {
  active: [],
  items: [],
  loaded: false,
  showAll: false,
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
  if (navigation.showAll) return [...terminals, ...chats];
  const recent = chats.slice(0, INITIAL_AGENT_HISTORY_LIMIT);
  const recentKeys = new Set(recent.map(agentKey));
  const activeKeys = new Set(
    navigation.active.filter((summary) => summary.kind === 'chat').map(agentKey),
  );
  const activeOutsideRecent = chats.filter(
    (summary) => activeKeys.has(agentKey(summary)) && !recentKeys.has(agentKey(summary)),
  );
  return [...terminals, ...[...recent, ...activeOutsideRecent].sort(compareAgentChats)];
}

/** Merges complete history with live Terminal and Chat metadata without duplicates. */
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

/** Converts the current default or expanded projection into virtual-list rows. */
export function agentNavigationRows(navigation: WorkspaceAgentNavigation): AgentNavigationRow[] {
  const rows: AgentNavigationRow[] = agentNavigationVisibleSummaries(navigation).map((summary) => ({
    key: agentKey(summary),
    summary,
  }));
  const visibleKeys = new Set(rows.map((row) => row.key));
  const hasHiddenChats =
    !navigation.showAll &&
    navigation.loaded &&
    agentNavigationSummaries(navigation).some(
      (summary) => summary.kind === 'chat' && !visibleKeys.has(agentKey(summary)),
    );
  if (navigation.error || hasHiddenChats) rows.push({ key: 'history-footer', footer: true });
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

/** Owns Runtime races and one complete Chat projection per Workspace. */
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
                loaded: restarted ? false : previous.loaded,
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
    this.instance = undefined;
    this.sequence = 0;
    this.workspaces = Object.fromEntries(
      Object.entries(this.workspaces).map(([id, workspace]) => [
        id,
        {
          ...workspace,
          items: [],
          loaded: false,
          loading: false,
          error: undefined,
        },
      ]),
    );
    for (const [id, workspace] of Object.entries(this.workspaces))
      if (workspace.loaded || workspace.items.length > 0) this.invalidated.add(id);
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

  /** Loads complete Chat history and retries an invalidated response after its request slot is released. */
  load(workspaceId: WorkspaceId, force = false): Promise<void> {
    if (!this.canLoadHistory(workspaceId)) {
      this.invalidated.add(workspaceId);
      return Promise.resolve();
    }
    const key = `${workspaceId}:history`;
    const existing = this.requests.get(key);
    if (existing) return existing;
    const request = this.readHistory(workspaceId, force).finally(() => {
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

  /** Shows all loaded Chats after the initial complete read. */
  expandAll(workspaceId: WorkspaceId, force = false): Promise<void> {
    this.setShowAll(workspaceId, true);
    return this.load(workspaceId, force);
  }

  /** Resets or changes the display mode without touching the loaded data. */
  setShowAll(workspaceId: WorkspaceId, showAll: boolean): void {
    const workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
    if (workspace.showAll === showAll) return;
    this.workspaces = { ...this.workspaces, [workspaceId]: { ...workspace, showAll } };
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

  /** Reads and replaces one Workspace's complete history atomically. */
  private async readHistory(workspaceId: WorkspaceId, force: boolean): Promise<void> {
    try {
      await this.refreshIfNeeded();
    } catch (reason) {
      this.setError(workspaceId, reason);
      return;
    }
    let workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
    if (!force && workspace.loaded) return;
    if (!this.canLoadHistory(workspaceId)) {
      this.invalidated.add(workspaceId);
      return;
    }
    const epoch = this.epoch;
    this.workspaces = {
      ...this.workspaces,
      [workspaceId]: { ...workspace, loading: true, error: undefined },
    };
    this.commit();
    try {
      const result = await this.api().getAgentHistory({ workspaceId });
      if (epoch !== this.epoch || result.runtimeInstanceId !== this.instance) {
        const current = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
        this.workspaces = {
          ...this.workspaces,
          [workspaceId]: { ...current, loading: false, error: undefined },
        };
        if (epoch === this.epoch) this.invalidated.add(workspaceId);
        return;
      }
      workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
      this.invalidated.delete(workspaceId);
      this.workspaces = {
        ...this.workspaces,
        [workspaceId]: {
          ...workspace,
          items: this.uniqueSummaries(result.items),
          loaded: true,
          loading: false,
          error: undefined,
        },
      };
      this.replayJournal(workspaceId, result.sequence);
    } catch (reason) {
      this.setError(workspaceId, reason);
    } finally {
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
  private setError(workspaceId: WorkspaceId, reason: unknown): void {
    const workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
    this.workspaces = {
      ...this.workspaces,
      [workspaceId]: {
        ...workspace,
        loading: false,
        error: reason instanceof Error ? reason.message : String(reason),
      },
    };
    this.commit();
  }

  /** De-duplicates a complete history response while preserving descending order. */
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
        next[workspaceId] = { ...workspace };
        if (workspace.loaded || workspace.items.length > 0 || workspace.loading)
          this.invalidated.add(workspaceId);
        continue;
      }
      if (change.operation === 'remove') {
        next[workspaceId] = {
          ...workspace,
          active: removeSummary(workspace.active, change.key),
          items: removeSummary(workspace.items, change.key),
        };
        continue;
      }
      const key = agentKey(change.summary);
      const active = change.active
        ? upsertSummary(workspace.active, change.summary)
        : removeSummary(workspace.active, key);
      const items =
        change.summary.kind === 'chat'
          ? upsertSummary(workspace.items, change.summary)
          : workspace.items;
      next[workspaceId] = { ...workspace, active, items };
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
