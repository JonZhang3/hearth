import { randomUUID } from 'node:crypto';
import {
  TerminalTabSchema,
  type AgentHistoryRead,
  type AgentHistoryResult,
  type AgentNavigationChange,
  type AgentNavigationSnapshot,
  type ThreadId,
  type WorkspaceAgentSummary,
  type WorkspaceId,
  type WorkspaceSession,
} from '@hearth/contracts';
import type { ChatManager } from './chat-manager';
import type { RuntimeStorage } from './storage';
import type { RuntimeEventBus } from './event-bus';
import type { SessionSnapshotStore } from './session-store';
import type { TerminalManager } from './terminal-manager';

/** Uses the same identity for event removal, cache ownership and Renderer navigation. */
export function agentNavigationKey(summary: WorkspaceAgentSummary): string {
  return summary.kind === 'chat'
    ? `chat:${summary.threadId}`
    : `terminal:${summary.workspaceId}:${summary.paneId}`;
}

/** Owns bounded summary projections and semantic changes independently of message streaming. */
export class AgentNavigation {
  private readonly active = new Map<string, WorkspaceAgentSummary>();
  private readonly recent = new Map<string, WorkspaceAgentSummary>();
  private readonly bindings = new Map<WorkspaceId, string>();
  private readonly chatBindings = new Map<WorkspaceId, string>();
  private readonly versions = new Map<WorkspaceId, number>();
  private readonly dirty = new Map<ThreadId, WorkspaceId>();
  private responseTimer?: ReturnType<typeof setTimeout>;
  private readonly dispose: (() => void)[] = [];
  private initialized = false;
  private readonly pending = new Map<string, AgentNavigationChange>();
  private batchTimer?: ReturnType<typeof setTimeout>;
  private pendingBytes = 0;

  constructor(
    private readonly storage: RuntimeStorage,
    private readonly events: RuntimeEventBus,
    private readonly sessions: SessionSnapshotStore,
    private readonly chat: ChatManager,
    private readonly terminals: TerminalManager,
  ) {}

  /** Subscribes before exposing the first snapshot, including recovered pending requests. */
  start(): void {
    if (this.initialized) return;
    this.initialized = true;
    for (const workspace of this.sessions.listWorkspaces()) this.updateWorkspace(workspace, false);
    for (const row of this.storage.navigation.listActive())
      this.retain(
        this.chat.projectAgentSummary(row, this.sessions.getWorkspace(row.thread.workspaceId)),
        true,
      );
    this.dispose.push(
      this.sessions.onWorkspaceChanged((workspace) => this.updateWorkspace(workspace, true)),
    );
    this.dispose.push(
      this.events.on(({ event }) => {
        if (event.type === 'chat.removed') {
          this.dirty.delete(event.threadId);
          this.emit(this.refreshThread(event.threadId, event.workspaceId), true);
        } else if (event.type === 'chat.updated') {
          if (event.summaryChange === 'none') return;
          if (event.summaryChange === 'response') {
            this.dirty.set(event.threadId, event.workspaceId);
            if (!this.responseTimer) {
              this.responseTimer = setTimeout(() => this.flushResponses(), 250);
              this.responseTimer.unref?.();
            }
            if (this.dirty.size >= 512) this.flushResponses();
          } else {
            this.dirty.delete(event.threadId);
            const previous =
              this.active.get(`chat:${event.threadId}`) ??
              this.recent.get(`chat:${event.threadId}`);
            this.storage.navigation.refreshFacts(event.threadId);
            this.storage.navigation.refreshResponse(
              event.threadId,
              event.thread.status !== 'running',
            );
            const changes = this.refreshThread(event.threadId, event.workspaceId);
            const critical = changes.some(
              (change) =>
                change.operation !== 'upsert' ||
                !previous ||
                change.summary.activity !== previous.activity ||
                change.summary.tabId !== previous.tabId,
            );
            this.emit(changes, critical);
          }
        } else if (
          (event.type === 'session.started' ||
            event.type === 'session.state.changed' ||
            event.type === 'session.exited') &&
          event.threadId
        ) {
          const cached =
            this.active.get(`chat:${event.threadId}`) ?? this.recent.get(`chat:${event.threadId}`);
          const workspaceId =
            cached?.workspaceId ?? this.storage.getChatThread(event.threadId)?.workspaceId;
          if (workspaceId) this.emit(this.refreshThread(event.threadId, workspaceId));
        } else if (event.type === 'terminal.sessionChanged') {
          const session = event.session;
          const workspace = this.sessions.getWorkspace(session.workspaceId);
          const key = `terminal:${session.workspaceId}:${session.paneId}`;
          const summary = this.terminals.listAgentSummaries([workspace], session.id)[0];
          const previous = this.active.get(key);
          if (!summary) {
            if (this.active.delete(key))
              this.emit([{ operation: 'remove', key, workspaceId: session.workspaceId }]);
          } else {
            const retained = this.retain(summary, true);
            if (retained !== previous)
              this.emit(
                [{ operation: 'upsert', summary: retained, active: true }],
                !previous || previous.activity !== retained.activity,
              );
          }
        }
      }),
    );
  }

  /** Returns protected entries with the exact Runtime event watermark. */
  snapshot(): AgentNavigationSnapshot {
    this.start();
    return { ...this.events.watermark(), items: [...this.active.values()] };
  }

  /** Hydrates every eligible Chat in one Workspace and keeps active metadata authoritative. */
  list(input: AgentHistoryRead): AgentHistoryResult {
    this.start();
    const rows = this.storage.navigation.list(input.workspaceId);
    const workspace = this.sessions.getWorkspace(input.workspaceId);
    const items = rows.map((row) =>
      this.retain(
        this.chat.projectAgentSummary(row, workspace),
        this.active.has(`chat:${row.thread.id}`),
      ),
    );
    this.versions.set(input.workspaceId, this.storage.navigation.version(input.workspaceId));
    return { ...this.events.watermark(), workspaceId: input.workspaceId, items };
  }

  /** Stops owned timers and subscriptions before SQLite shutdown. */
  close(): void {
    if (this.responseTimer) clearTimeout(this.responseTimer);
    if (this.batchTimer) clearTimeout(this.batchTimer);
    for (const dispose of this.dispose) dispose();
    this.dispose.length = 0;
    this.dirty.clear();
    this.active.clear();
    this.recent.clear();
    this.bindings.clear();
    this.chatBindings.clear();
    this.versions.clear();
    this.pending.clear();
  }

  /** Exposes only cardinalities for deterministic memory-bound tests. */
  diagnostics(): { active: number; recent: number; dirty: number } {
    return { active: this.active.size, recent: this.recent.size, dirty: this.dirty.size };
  }

  /** Evicts every cached projection owned by removed Workspaces. */
  forgetWorkspaces(workspaceIds: readonly WorkspaceId[]): void {
    const removed = new Set(workspaceIds);
    const changes: AgentNavigationChange[] = [];
    for (const collection of [this.active, this.recent]) {
      for (const [key, summary] of collection) {
        if (!removed.has(summary.workspaceId)) continue;
        collection.delete(key);
        changes.push({ operation: 'remove', key, workspaceId: summary.workspaceId });
      }
    }
    for (const workspaceId of removed) {
      this.bindings.delete(workspaceId);
      this.chatBindings.delete(workspaceId);
      this.versions.delete(workspaceId);
    }
    for (const [threadId, workspaceId] of this.dirty)
      if (removed.has(workspaceId)) this.dirty.delete(threadId);
    this.emit(changes);
  }

  /** Preserves unchanged references and evicts only nonactive projections. */
  private retain(summary: WorkspaceAgentSummary, active: boolean): WorkspaceAgentSummary {
    const key = agentNavigationKey(summary);
    const previous = this.active.get(key) ?? this.recent.get(key);
    const value =
      previous && JSON.stringify(previous) === JSON.stringify(summary) ? previous : summary;
    if (!active) this.active.delete(key);
    this.recent.delete(key);
    (active ? this.active : this.recent).set(key, value);
    while (this.recent.size > 500) this.recent.delete(this.recent.keys().next().value!);
    return value;
  }

  /** Reprojects a changed Thread and its history membership from current source state. */
  private refreshThread(threadId: ThreadId, workspaceId: WorkspaceId): AgentNavigationChange[] {
    const key = `chat:${threadId}`;
    const row = this.storage.navigation.get(threadId);
    const changes: AgentNavigationChange[] = [];
    if (!row) {
      this.active.delete(key);
      this.recent.delete(key);
      changes.push({ operation: 'remove', key, workspaceId });
    } else {
      const summary = this.chat.projectAgentSummary(row, this.sessions.getWorkspace(workspaceId));
      const active =
        summary.tabId !== null ||
        ['working', 'connecting', 'waiting-permission', 'waiting-input', 'plan-ready'].includes(
          summary.activity,
        );
      const previous = this.active.get(key) ?? this.recent.get(key);
      const wasActive = this.active.has(key);
      const retained = this.retain(summary, active);
      if (retained !== previous || active !== wasActive)
        changes.push({ operation: 'upsert', summary: retained, active });
    }
    this.invalidate(workspaceId, changes);
    return changes;
  }

  /** Emits one invalidation per observed membership or ranking generation. */
  private invalidate(workspaceId: WorkspaceId, changes: AgentNavigationChange[]): void {
    const version = this.storage.navigation.version(workspaceId);
    if (this.versions.get(workspaceId) === version) return;
    this.versions.set(workspaceId, version);
    changes.push({ operation: 'invalidate', workspaceId, version });
  }

  /** Updates navigation only when Tab bindings or Agent titles change. */
  private updateWorkspace(workspace: WorkspaceSession, publish: boolean): void {
    const ids = workspace.tabs.flatMap((tab) =>
      tab.kind === 'chat' && tab.status === 'ready' && 'threadId' in tab ? [tab.threadId] : [],
    );
    const binding = JSON.stringify(
      workspace.tabs.flatMap((tab) => {
        if (tab.kind === 'chat') return [[tab.id, tab.threadId]];
        const terminal = TerminalTabSchema.safeParse(tab);
        return terminal.success
          ? [
              [
                tab.id,
                terminal.data.customTitle,
                terminal.data.panes.map((pane) => [pane.id, pane.providerInstanceId]),
              ],
            ]
          : [];
      }),
    );
    if (this.bindings.get(workspace.workspaceId) === binding) return;
    this.bindings.set(workspace.workspaceId, binding);
    const previous = [...this.active.values()].filter(
      (item) => item.workspaceId === workspace.workspaceId && item.kind === 'chat',
    );
    const chatBinding = JSON.stringify(ids.toSorted());
    if (this.chatBindings.get(workspace.workspaceId) !== chatBinding) {
      this.chatBindings.set(workspace.workspaceId, chatBinding);
      this.storage.navigation.setOpen(workspace.workspaceId, ids);
    }
    const changes = [
      ...new Set([
        ...ids,
        ...previous.flatMap((item) => (item.kind === 'chat' ? [item.threadId] : [])),
      ]),
    ].flatMap((id) => this.refreshThread(id, workspace.workspaceId));
    changes.push(...this.refreshTerminals(workspace));
    this.invalidate(workspace.workspaceId, changes);
    if (publish) this.emit(changes);
  }

  /** Reconciles all panes only for initial hydration and Workspace binding changes. */
  private refreshTerminals(workspace: WorkspaceSession): AgentNavigationChange[] {
    const summaries = this.terminals.listAgentSummaries([workspace]);
    const keys = new Set(summaries.map(agentNavigationKey));
    const changes: AgentNavigationChange[] = [];
    for (const [key, summary] of this.active)
      if (
        summary.workspaceId === workspace.workspaceId &&
        summary.kind === 'terminal' &&
        !keys.has(key)
      ) {
        this.active.delete(key);
        changes.push({ operation: 'remove', key, workspaceId: workspace.workspaceId });
      }
    for (const summary of summaries) {
      const previous = this.active.get(agentNavigationKey(summary));
      const retained = this.retain(summary, true);
      if (retained !== previous)
        changes.push({ operation: 'upsert', summary: retained, active: true });
    }
    return changes;
  }

  /** Projects each dirty Thread once and discards intermediate streamed timestamps. */
  private flushResponses(): void {
    if (this.responseTimer) clearTimeout(this.responseTimer);
    this.responseTimer = undefined;
    const changes: AgentNavigationChange[] = [];
    for (const [threadId, workspaceId] of this.dirty) {
      this.storage.navigation.refreshResponse(threadId, false);
      changes.push(...this.refreshThread(threadId, workspaceId));
    }
    this.dirty.clear();
    this.emit(changes, false);
  }

  /** Bounds individual transport payloads while preserving lifecycle event order. */
  private emit(changes: AgentNavigationChange[], immediate = true): void {
    for (const change of changes) {
      const key =
        change.operation === 'invalidate'
          ? `workspace:${change.workspaceId}`
          : change.operation === 'remove'
            ? change.key
            : agentNavigationKey(change.summary);
      const previous = this.pending.get(key);
      this.pendingBytes +=
        JSON.stringify(change).length * 2 - (previous ? JSON.stringify(previous).length * 2 : 0);
      this.pending.set(key, change);
      if (this.pending.size >= 512 || this.pendingBytes >= 1_048_576) this.flushBatch();
    }
    if (immediate) this.flushBatch();
    else if (this.pending.size && !this.batchTimer) {
      this.batchTimer = setTimeout(() => this.flushBatch(), 50);
      this.batchTimer.unref?.();
    }
  }

  /** Drains a bounded change map; newer critical events include queued ordinary updates. */
  private flushBatch(): void {
    if (this.batchTimer) clearTimeout(this.batchTimer);
    this.batchTimer = undefined;
    const changes = [...this.pending.values()];
    this.pending.clear();
    this.pendingBytes = 0;
    for (let offset = 0; offset < changes.length; offset += 128)
      this.events.publish({
        type: 'agent.navigation.changed',
        eventId: randomUUID(),
        createdAt: new Date().toISOString(),
        changes: changes.slice(offset, offset + 128),
      });
  }
}
