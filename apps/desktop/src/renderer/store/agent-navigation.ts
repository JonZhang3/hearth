import { create } from 'zustand';
import type { AgentHistoryPage, AgentHistoryRead, AgentNavigationEnvelope, AgentNavigationSnapshot, WorkspaceAgentSummary, WorkspaceId } from '@hearth/contracts';

type Cursor = AgentHistoryPage['nextCursor'];
export interface AgentHistorySlot {
  id: number;
  cursor: Cursor;
  nextCursor: Cursor;
  count: number;
  items?: WorkspaceAgentSummary[];
  version: number;
  touched: number;
  anchorCursor?: NonNullable<Cursor>;
}
export interface WorkspaceAgentNavigation {
  active: WorkspaceAgentSummary[];
  pages: AgentHistorySlot[];
  loading: boolean;
  error?: string;
  version?: number;
}
export const EMPTY_AGENT_NAVIGATION: WorkspaceAgentNavigation = { active: [], pages: [], loading: false };
export const useAgentNavigation = create<{ workspaces: Record<string, WorkspaceAgentNavigation> }>(() => ({ workspaces: {} }));

/** Matches Runtime identities without depending on the application store lifecycle. */
export function agentKey(summary: WorkspaceAgentSummary): string {
  return summary.kind === 'chat' ? `chat:${summary.threadId}` : `terminal:${summary.workspaceId}:${summary.paneId}`;
}

interface NavigationApi {
  getAgentNavigationSnapshot(): Promise<AgentNavigationSnapshot>;
  getAgentHistory(input: AgentHistoryRead): Promise<AgentHistoryPage>;
}

/** Owns snapshot races, a bounded page cache and the only history request queue. */
export class AgentNavigationClient {
  private instance?: string;
  private sequence = 0;
  private epoch = 0;
  private snapshot?: Promise<void>;
  private journal: AgentNavigationEnvelope[] = [];
  private journalSize = 0;
  private overflow = false;
  private nextSlot = 0;
  private tick = 0;
  private readonly pinned = new Set<number>();
  private readonly requests = new Map<string, Promise<void>>();
  private running = 0;
  private readonly queue: (() => void)[] = [];

  constructor(private readonly api: () => NavigationApi, private readonly publish: (workspaces: Record<string, WorkspaceAgentNavigation>) => void, private workspaces: Record<string, WorkspaceAgentNavigation> = {}) {}

  /** Coalesces callers into one active snapshot and replays only newer subscribed events. */
  refresh(): Promise<void> {
    if (this.snapshot) return this.snapshot;
    const epoch = this.epoch;
    this.snapshot = this.api().getAgentNavigationSnapshot().then((snapshot) => {
      if (epoch !== this.epoch) return;
      const restarted = this.instance !== undefined && this.instance !== snapshot.runtimeInstanceId;
      this.instance = snapshot.runtimeInstanceId;
      this.sequence = snapshot.sequence;
      const next: Record<string, WorkspaceAgentNavigation> = {};
      const activeByWorkspace = new Map<string, WorkspaceAgentSummary[]>();
      for (const item of snapshot.items) {
        const active = activeByWorkspace.get(item.workspaceId) ?? [];
        active.push(item);
        activeByWorkspace.set(item.workspaceId, active);
      }
      for (const id of new Set([...Object.keys(this.workspaces), ...activeByWorkspace.keys()])) {
        const workspace = this.workspaces[id] ?? EMPTY_AGENT_NAVIGATION;
        const previous = new Map(workspace.active.map((item) => [agentKey(item), item]));
        const active = (activeByWorkspace.get(id) ?? []).map((item) => {
          const old = previous.get(agentKey(item));
          return old && JSON.stringify(old) === JSON.stringify(item) ? old : item;
        });
        const unchanged = !restarted && active.length === workspace.active.length && active.every((item, index) => item === workspace.active[index]);
        next[id] = unchanged ? workspace : { ...workspace, active, pages: restarted ? [] : workspace.pages };
      }
      this.workspaces = next;
      for (const envelope of this.journal) if (envelope.runtimeInstanceId === this.instance && envelope.sequence > this.sequence) this.apply(envelope);
      this.commit();
    }).finally(() => {
      this.snapshot = undefined;
      if (this.running === 0) { this.journal = []; this.journalSize = 0; }
      if (this.overflow) { this.overflow = false; void this.refresh().catch(() => undefined); }
    });
    return this.snapshot;
  }

  /** Keeps the visible list during restart; in-flight pages cannot cross Runtime epochs. */
  restart(): Promise<void> {
    this.epoch += 1;
    this.instance = undefined;
    this.sequence = 0;
    this.workspaces = Object.fromEntries(Object.entries(this.workspaces).map(([id, workspace]) => [id, { ...workspace, version: -1, pages: workspace.pages.map((page) => ({ ...page, version: -1 })) }]));
    return this.snapshot ? this.snapshot.then(() => this.refresh()) : this.refresh();
  }

  /** Buffers only during snapshots, with explicit entry and byte ceilings. */
  receive(envelope: AgentNavigationEnvelope): void {
    if (this.snapshot || !this.instance || this.running > 0) {
      this.journal.push(envelope);
      this.journalSize += JSON.stringify(envelope).length * 2;
      if (this.journal.reduce((count, item) => count + item.event.changes.length, 0) > 512 || this.journalSize > 1_048_576) {
        this.journal = []; this.journalSize = 0; this.overflow = true;
        if (!this.snapshot) { this.overflow = false; void this.restart().catch(() => undefined); }
      }
    }
    if (!this.instance) return;
    if (envelope.runtimeInstanceId !== this.instance) { void this.restart().catch(() => undefined); return; }
    if (envelope.sequence <= this.sequence) return;
    this.apply(envelope);
    this.commit();
  }

  /** Loads a first page, the next page, or an evicted slot with at most two concurrent RPCs. */
  load(workspaceId: WorkspaceId, slotId?: number, more = false, force = false): Promise<void> {
    const requestKey = `${workspaceId}:${slotId ?? (more ? 'more' : 'first')}:${force}`;
    const existing = this.requests.get(requestKey);
    if (existing) return existing;
    const request = new Promise<void>((resolve, reject) => {
      const run = () => {
        this.running += 1;
        const finish = (error?: unknown) => {
          this.running -= 1;
          this.requests.delete(requestKey);
          this.queue.shift()?.();
          if (this.running === 0 && !this.snapshot) { this.journal = []; this.journalSize = 0; }
          const workspace = this.workspaces[workspaceId];
          if (workspace) { this.workspaces = { ...this.workspaces, [workspaceId]: { ...workspace, loading: false } }; this.commit(); }
          if (error) reject(error); else resolve();
        };
        void this.readPage(workspaceId, slotId, more, force).then(() => finish(), finish);
      };
      if (this.running < 2) run(); else this.queue.push(run);
    });
    this.requests.set(requestKey, request);
    return request;
  }

  /** Visible, focused and menu-owned pages stay resident until their component releases them. */
  protect(slotId: number, protect: boolean): void {
    if (protect) this.pinned.add(slotId); else this.pinned.delete(slotId);
    if (!protect) { this.evict(); this.commit(); }
  }

  /** Reports navigation-owned cardinalities without retaining message or measurement payloads. */
  diagnostics(): { pages: number; rows: number; requests: number; buffered: number } {
    const pages = Object.values(this.workspaces).flatMap((workspace) => workspace.pages).filter((page) => page.items);
    return { pages: pages.length, rows: pages.reduce((count, page) => count + page.items!.length, 0), requests: this.running, buffered: this.journal.length };
  }

  /** Rejects stale generations and replays changes delivered after the page watermark. */
  private async readPage(workspaceId: WorkspaceId, slotId?: number, more = false, force = false): Promise<void> {
    try { await this.refreshIfNeeded(); }
    catch (reason) {
      this.workspaces = { ...this.workspaces, [workspaceId]: { ...(this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION), loading: false, error: reason instanceof Error ? reason.message : String(reason) } };
      this.commit();
      return;
    }
    let workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
    let slot = workspace.pages.find((page) => page.id === slotId);
    if (!force && slot?.items && slot.version === workspace.version) return;
    if (!force && !slotId && !more && workspace.pages[0]?.items && workspace.pages[0].version === workspace.version) return;
    const cursor = slot?.cursor ?? (more ? workspace.pages.at(-1)?.nextCursor : undefined);
    if (more && workspace.pages.length && !cursor) return;
    const anchor = slot?.items?.find((item) => item.kind === 'chat');
    const epoch = this.epoch;
    const observedVersion = workspace.version;
    this.workspaces = { ...this.workspaces, [workspaceId]: { ...workspace, loading: true, error: undefined } };
    this.commit();
    try {
      const result = await this.api().getAgentHistory({ workspaceId, limit: 50, ...(cursor ? { cursor } : {}), ...(slot?.anchorCursor ? { anchorCursor: slot.anchorCursor, anchorId: slot.anchorCursor.threadId } : anchor?.kind === 'chat' ? { anchorId: anchor.threadId } : {}) });
      if (epoch !== this.epoch || result.runtimeInstanceId !== this.instance) return;
      workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
      // An invalidation delivered after this request makes its page unusable, even if it arrived last.
      if (workspace.version !== observedVersion && workspace.version !== result.version) {
        this.workspaces = { ...this.workspaces, [workspaceId]: { ...workspace, loading: false } };
        return;
      }
      const first = result.items.find((item) => item.kind === 'chat');
      slot = { id: slot?.id ?? ++this.nextSlot, cursor: result.startCursor, nextCursor: result.nextCursor, count: result.items.length, items: result.items, version: result.version, touched: ++this.tick,
        ...(first?.kind === 'chat' ? { anchorCursor: { version: result.version, threadId: first.threadId, sortAt: first.lastResponseAt ?? first.createdAt } } : {}) };
      const sameVersion = workspace.pages.every((page) => page.version === result.version);
      const pages = result.reset || !sameVersion ? [slot] : slotId ? workspace.pages.map((page) => page.id === slotId ? slot! : page) : more ? [...workspace.pages, slot] : [slot];
      this.workspaces = { ...this.workspaces, [workspaceId]: { ...workspace, pages, version: result.version, loading: false, error: undefined } };
      for (const envelope of this.journal) if (envelope.runtimeInstanceId === this.instance && envelope.sequence > result.sequence) {
        const changes = envelope.event.changes.filter((change) => (change.operation === 'upsert' ? change.summary.workspaceId : change.workspaceId) === workspaceId);
        if (changes.length) this.apply({ ...envelope, event: { ...envelope.event, changes } });
      }
      this.evict();
    } catch (reason) {
      workspace = this.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
      this.workspaces = { ...this.workspaces, [workspaceId]: { ...workspace, loading: false, error: reason instanceof Error ? reason.message : String(reason) } };
    } finally { this.commit(); }
  }

  /** Establishes a Runtime identity before issuing history reads. */
  private async refreshIfNeeded(): Promise<void> { if (!this.instance) await this.refresh(); }

  /** Copies only affected Workspace arrays and preserves every unrelated subscriber reference. */
  private apply(envelope: AgentNavigationEnvelope): void {
    this.sequence = Math.max(this.sequence, envelope.sequence);
    const next = { ...this.workspaces };
    for (const change of envelope.event.changes) {
      const workspaceId = change.operation === 'upsert' ? change.summary.workspaceId : change.workspaceId;
      const workspace = next[workspaceId] ?? EMPTY_AGENT_NAVIGATION;
      if (change.operation === 'invalidate') {
        if (workspace.version !== change.version) next[workspaceId] = { ...workspace, version: change.version };
        continue;
      }
      const key = change.operation === 'upsert' ? agentKey(change.summary) : change.key;
      const existing = workspace.active.findIndex((item) => agentKey(item) === key);
      const active = existing < 0 ? [...workspace.active] : workspace.active.flatMap((item) => agentKey(item) !== key ? [item] : change.operation === 'upsert' && change.active ? [change.summary] : []);
      if (change.operation === 'upsert' && change.active && existing < 0) active.push(change.summary);
      const pages = workspace.pages.map((page) => {
        if (!page.items?.some((item) => agentKey(item) === key)) return page;
        const items = page.items.flatMap((item) => agentKey(item) !== key ? [item] : change.operation === 'upsert' && !change.active ? [change.summary] : []);
        return { ...page, items, count: items.length };
      });
      next[workspaceId] = { ...workspace, active, pages };
    }
    this.workspaces = next;
  }

  /** Replaces least-recent pages with cursors and row counts while retaining protected pages. */
  private evict(): void {
    const resident = Object.entries(this.workspaces).flatMap(([workspaceId, workspace]) => workspace.pages.filter((page) => page.items).map((page) => ({ workspaceId, page }))).sort((a, b) => a.page.touched - b.page.touched);
    let excess = resident.length - 20;
    for (const { workspaceId, page } of resident) {
      if (excess <= 0) break;
      if (this.pinned.has(page.id)) continue;
      const workspace = this.workspaces[workspaceId]!;
      this.workspaces = { ...this.workspaces, [workspaceId]: { ...workspace, pages: workspace.pages.map((item) => item.id === page.id ? { ...item, items: undefined } : item) } };
      excess -= 1;
    }
  }

  /** Publishes metadata after a coherent snapshot, event batch or page mutation. */
  private commit(): void { this.publish(this.workspaces); }
}

export const agentNavigation = new AgentNavigationClient(() => window.hearth, (workspaces) => useAgentNavigation.setState({ workspaces }));
