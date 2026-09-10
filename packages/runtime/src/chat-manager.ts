import { randomUUID } from 'node:crypto';
import {
  CHAT_ACTIVITY_DETAIL_MAX_LENGTH,
  ChatActivitySchema,
  ChatMessageIdSchema,
  ChatMessageSchema,
  ModelSelectionSchema,
  ProviderToolActivityPayloadSchema,
  ChatTabSchema,
  ChatThreadSchema,
  ThreadIdSchema,
  WorkspaceSessionSchema,
  type ApprovalResponseInput,
  type ChatManageInput, type ChatManageResult, type ArchivedChat, type ArchivedChatDeleteInput, type ArchivedChatDeleteResult,
  type ChatActivity,
  type ChatDraftUpdateInput,
  type ChatSendInput,
  type ChatTabOpenInput,
  type ChatTabCreateInput,
  type ChatTabCreateResult,
  type ChatThread,
  type ChatThreadConfigurationInput,
  type ChatThreadCreateInput,
  type ChatThreadSnapshot,
  type ChatThreadReadInput,
  type ChatThreadStatesResult,
  type ChatTurnStartResult,
  type ProviderRuntimeEvent,
  type ProviderToolActivityPayload,
  type ThreadId,
  type UserInputResponse,
  type WorkspaceAgentActivity,
  type WorkspaceAgentSummary,
  type WorkspaceSession,
} from '@hearth/contracts';
import { removeWorkspaceTabFromSession, getReasoningEffort, insertWorkspaceTab, normalizeModelSelection } from '@hearth/core';
import type { RuntimeEventBus } from './event-bus.ts';
import { HearthRuntimeError } from './errors.ts';
import type { ProviderRegistry } from './provider-registry.ts';
import { SessionManager } from './session-manager.ts';
import type { ChatNavigationRow } from './chat-navigation-storage.ts';
import type { RuntimeStorage } from './storage.ts';
import type { SessionSnapshotStore } from './session-store.ts';

const ACTIVITY_TYPES = new Set([
  'item.started', 'item.updated', 'item.completed',
  'approval.requested', 'approval.resolved', 'userInput.requested', 'userInput.resolved',
  'codex.plan.updated', 'codex.diff.updated',
  'claude.files.updated',
  'opencode.todo.updated', 'opencode.diff.updated', 'opencode.permission.updated', 'opencode.question.updated',
  'pi.queue.updated', 'pi.compaction.updated', 'pi.retry.updated', 'pi.extensionUi.requested', 'pi.extensionUi.updated',
  'runtime.warning', 'runtime.error',
]);

/** Bounds every default snapshot response to the newest conversation window. */
const DEFAULT_CHAT_TURN_LIMIT = 25;

/** Compares primitive model options without depending on object key insertion order. */
function modelOptionsEqual(left: ChatThread['modelOptions'], right: ChatThread['modelOptions']): boolean {
  const leftKeys = Object.keys(left);
  return leftKeys.length === Object.keys(right).length && leftKeys.every((key) => left[key] === right[key]);
}

/** Owns durable Thread projections while Provider adapters remain responsible for native sessions. */
export class ChatManager {
  /** Completion receipts exist only for turns observed by this Runtime. */
  private readonly completions = new Map<ThreadId, string>();

  private readonly operations = new Map<ThreadId, Promise<unknown>>();
  readonly sessions: SessionManager;

  /** Serializes user mutations for one Thread while allowing independent conversations to proceed. */
  private enqueue<T>(threadId: ThreadId, operation: () => Promise<T>): Promise<T> {
    const next = (this.operations.get(threadId) ?? Promise.resolve()).catch(() => undefined).then(operation);
    this.operations.set(threadId, next);
    void next.finally(() => { if (this.operations.get(threadId) === next) this.operations.delete(threadId); }).catch(() => undefined);
    return next;
  }

  /** Returns a conversation only when it can still accept normal user mutations. */
  private requireActiveThread(threadId: ThreadId): ChatThread {
    const thread = this.get(threadId).thread;
    if (thread.archivedAt || thread.archiveOperation) throw new HearthRuntimeError('CHAT_ARCHIVED', 'Restore this conversation before opening or sending messages.');
    return thread;
  }

  /** Provides archive rows grouped by project and configured Provider identity. */
  listArchived(): ArchivedChat[] {
    const projects = this.storage.listProjects();
    const providers = this.providers.listSettings();
    return this.storage.listArchivedChatThreads().map((thread) => {
      const project = projects.find((entry) => entry.workspaces.some((workspace) => workspace.id === thread.workspaceId));
      const workspace = project?.workspaces.find((entry) => entry.id === thread.workspaceId);
      const provider = providers.find((entry) => entry.config.instanceId === thread.providerInstanceId);
      return { thread, projectId: project?.project.id ?? thread.workspaceId, projectName: project?.project.name ?? '', workspaceName: workspace?.branch ?? workspace?.path ?? '', providerName: provider?.config.displayName ?? thread.providerInstanceId ?? '', providerKind: provider?.config.kind ?? null };
    });
  }

  /** Deletes only local archive entries and reports individual failures for safe bulk retries. */
  async deleteArchived(input: ArchivedChatDeleteInput): Promise<ArchivedChatDeleteResult> {
    const result: ArchivedChatDeleteResult = { deleted: [], failures: [] };
    for (const threadId of new Set(input.threadIds)) {
      try { await this.enqueue(threadId, async () => this.storage.deleteArchivedChat(threadId)); this.completions.delete(threadId); result.deleted.push(threadId); }
      catch (error) { result.failures.push({ threadId, message: error instanceof Error ? error.message : String(error) }); }
    }
    return result;
  }

  /** Reconciles native archive work with the local Thread and Workspace projection. */
  manage(input: ChatManageInput, snapshots: SessionSnapshotStore): Promise<ChatManageResult> {
    return this.enqueue(input.threadId, async () => {
      let thread = this.get(input.threadId).thread;
      if (input.action === 'rename') {
        this.requireActiveThread(thread.id);
        thread = this.storage.saveChatThread({ ...thread, title: input.title, manualTitle: true, revision: thread.revision + 1 });
        this.publish(thread);
        return { thread, workspaceSession: null };
      }
      const archived = input.action === 'archive';
      if (thread.archiveOperation && thread.archiveOperation.archived !== archived) throw new HearthRuntimeError('CHAT_ARCHIVE_PENDING', 'Retry the pending archive operation first.');
      if (!thread.archiveOperation && Boolean(thread.archivedAt) === archived) return { thread, workspaceSession: null };
      const session = this.storage.getSession(thread.id);
      if (archived && thread.messageCount === 0) throw new HearthRuntimeError('CHAT_ARCHIVE_EMPTY', 'An empty conversation cannot be archived.');
      if (!thread.archiveOperation && (thread.activeTurnId || thread.status === 'running' || session?.status === 'starting' || (session?.status === 'running' && session.activeTurnId) || this.storage.listPendingChatActivities(thread.id).some((activity) => activity.kind === 'approval' || activity.kind === 'user-input'))) throw new HearthRuntimeError('CHAT_ARCHIVE_BUSY', 'Finish the active task before archiving.');
      if (!thread.archiveOperation) thread = this.storage.saveChatThread({ ...thread, archiveOperation: { archived, nativeDone: false } });
      if (!thread.archiveOperation!.nativeDone) {
        try {
          if (session?.resumeCursor) await this.providers.get(session.providerInstanceId).setSessionArchived?.(session, archived);
        } catch (error) {
          this.storage.saveChatThread({ ...this.get(thread.id).thread, archiveOperation: null });
          throw error;
        }
        thread = this.storage.saveChatThread({ ...this.get(thread.id).thread, archiveOperation: { archived, nativeDone: true } });
      }
      if (session && archived) await this.sessions.stop(thread.id);
      // Read the latest Workspace only after awaiting Provider work so concurrent Tab edits survive.
      let workspaceSession = snapshots.getWorkspace(thread.workspaceId);
      if (archived) for (const tab of workspaceSession.tabs) {
        if (tab.kind === 'chat' && tab.threadId === thread.id) workspaceSession = removeWorkspaceTabFromSession(workspaceSession, tab.id) ?? workspaceSession;
      }
      const latest = this.get(thread.id).thread;
      thread = { ...latest, archivedAt: archived ? latest.archivedAt ?? new Date().toISOString() : null, archiveOperation: null, revision: latest.revision + 1 };
      this.storage.commitChatArchive(thread, archived ? workspaceSession : undefined);
      if (archived) snapshots.adoptPersistedWorkspace(workspaceSession);
      this.completions.delete(thread.id);
      this.publish(thread);
      return { thread, workspaceSession: archived ? workspaceSession : null };
    });
  }

  private readonly unsubscribe: () => void;

  constructor(
    private readonly storage: RuntimeStorage,
    private readonly providers: ProviderRegistry,
    private readonly events: RuntimeEventBus,
  ) {
    this.sessions = new SessionManager(providers, storage, events);
    this.unsubscribe = events.on(({ event }) => {
      if ('payload' in event && event.threadId && event.type !== 'provider.changed') this.applyProviderEvent(event);
    });
  }

  async start(snapshots?: SessionSnapshotStore): Promise<void> {
    if (snapshots) for (const thread of this.storage.listArchivedChatThreads(true)) {
      if (thread.archiveOperation?.nativeDone) await this.manage({ threadId: thread.id, action: thread.archiveOperation.archived ? 'archive' : 'restore' }, snapshots).catch(() => undefined);
    }
    const results = await this.sessions.recoverAll();
    for (const result of results) {
      if (result.status !== 'recovered' || !result.interruptedTurnId) continue;
      this.settleInterruptedThread(result.threadId, result.interruptedTurnId, new Date().toISOString(), `recovery:${result.interruptedTurnId}:${randomUUID()}`);
    }
  }

  /** Atomically creates one durable Thread and the only Tab initially bound to it. */
  createTab(input: ChatTabCreateInput, sessions: SessionSnapshotStore): ChatTabCreateResult {
    const thread = this.buildThread(input);
    const current = sessions.getWorkspace(input.workspaceId);
    if (current.tabs.some(({ id }) => id === input.tabId)) {
      throw new HearthRuntimeError('WORKSPACE_TAB_ALREADY_EXISTS', `Tab ${input.tabId} already exists.`);
    }
    const tab = ChatTabSchema.parse({
      id: input.tabId,
      kind: 'chat',
      title: thread.title,
      status: 'ready',
      workspaceId: input.workspaceId,
      threadId: thread.id,
      createdAt: thread.createdAt,
    });
    if (!current.tabGroups.some((group) => group.id === input.targetGroupId)) {
      throw new HearthRuntimeError('WORKSPACE_TAB_GROUP_NOT_FOUND', 'The selected Tab Group is unavailable.');
    }
    const workspaceSession = WorkspaceSessionSchema.parse(insertWorkspaceTab(current, tab, input.targetGroupId));
    this.storage.createChatThreadWithWorkspaceSession(thread, workspaceSession);
    sessions.adoptPersistedWorkspace(workspaceSession);
    this.publish(thread);
    return { workspaceSession, snapshot: { thread, messages: [], activities: [] } };
  }

  /** Restores a view of a durable Thread, reusing an existing binding when available. */
  openTab(input: ChatTabOpenInput, sessions: SessionSnapshotStore): ChatTabCreateResult {
    this.requireActiveThread(input.threadId);
    const snapshot = this.get(input.threadId);
    if (snapshot.thread.workspaceId !== input.workspaceId) throw new HearthRuntimeError('CHAT_WORKSPACE_MISMATCH', 'The conversation belongs to another Workspace.');
    const current = sessions.getWorkspace(input.workspaceId);
    const existing = current.tabs.find((tab) => tab.kind === 'chat' && tab.threadId === input.threadId);
    if (existing) return { workspaceSession: current, snapshot };
    if (!current.tabGroups.some((group) => group.id === input.targetGroupId)) throw new HearthRuntimeError('WORKSPACE_TAB_GROUP_NOT_FOUND', 'The selected Tab Group is unavailable.');
    if (current.tabs.some((tab) => tab.id === input.tabId)) throw new HearthRuntimeError('WORKSPACE_TAB_ALREADY_EXISTS', 'The Tab identifier is already used.');
    const tab = ChatTabSchema.parse({ id: input.tabId, kind: 'chat', status: 'ready', title: snapshot.thread.title, workspaceId: input.workspaceId, threadId: input.threadId, createdAt: new Date().toISOString() });
    const workspaceSession = WorkspaceSessionSchema.parse(insertWorkspaceTab(current, tab, input.targetGroupId));
    sessions.updateWorkspace(workspaceSession);
    return { workspaceSession, snapshot };
  }

  /** Builds and validates an initial Thread without mutating persistence. */
  private buildThread(input: ChatThreadCreateInput): ChatThread {
    const workspace = this.storage.getWorkspace(input.workspaceId);
    if (!workspace || workspace.availability !== 'available') throw new HearthRuntimeError('WORKSPACE_NOT_AVAILABLE', 'The selected Workspace is unavailable.');
    const selection = input.providerInstanceId && input.modelId
      ? this.resolveModelSelection(input.providerInstanceId, input.modelId, input.modelOptions ?? {}, true)
      : this.providers.resolveDefaultChatSelection();
    const now = new Date().toISOString();
    const thread = ChatThreadSchema.parse({
      id: ThreadIdSchema.parse(randomUUID()), workspaceId: input.workspaceId, title: 'New Chat',
      providerInstanceId: selection?.instanceId ?? null, modelId: selection?.model ?? null,
      modelOptions: selection?.options ?? {},
      runtimeMode: input.runtimeMode, interactionMode: input.interactionMode,
      messageCount: 0, configurationLocked: false, status: 'idle', activeTurnId: null,
      nextOrdinal: 0, revision: 0, draft: '', createdAt: now, updatedAt: now,
    });
    return thread;
  }

  get(threadId: ThreadId, page?: Pick<ChatThreadReadInput, 'turnLimit' | 'beforeCursor'>): ChatThreadSnapshot {
    const snapshot = this.storage.getChatSnapshot(threadId, {
      turnLimit: page?.turnLimit ?? DEFAULT_CHAT_TURN_LIMIT,
      ...(page?.beforeCursor ? { beforeCursor: page.beforeCursor } : {}),
    });
    if (!snapshot) throw new HearthRuntimeError('CHAT_THREAD_NOT_FOUND', `Thread ${threadId} does not exist.`);
    return snapshot;
  }

  /** Returns lightweight durable Thread state without loading Timeline projections. */
  getStates(threadIds: readonly ThreadId[]): ChatThreadStatesResult {
    return threadIds.flatMap((threadId) => {
      const thread = this.storage.getChatThread(threadId);
      return thread ? [thread] : [];
    });
  }

  /** Projects durable Chat Threads into lightweight Sidebar navigation summaries. */
  listAgentSummaries(workspaces: readonly WorkspaceSession[]): WorkspaceAgentSummary[] {
    const providerKindById = new Map(this.providers.listSettings().map((entry) => [entry.config.instanceId, entry.config.kind]));
    return workspaces.flatMap((workspace) => this.storage.listChatThreads(workspace.workspaceId).flatMap((thread) => {
      if (thread.archivedAt) return [];
      const tab = workspace.tabs.find((candidate) => candidate.kind === 'chat' && candidate.threadId === thread.id);
      if (!tab && thread.messageCount === 0) return [];
      const pending = this.storage.listPendingChatActivities(thread.id, thread.activeTurnId ?? undefined);
      const session = this.storage.getSession(thread.id);
      const planReady = thread.interactionMode === 'plan'
        && thread.latestTurn?.state === 'done'
        && this.storage.hasCompletedChatPlan(thread.id, thread.latestTurn.turnId);
      return [this.projectAgentSummary({ thread, session, providerKind: thread.providerInstanceId ? providerKindById.get(thread.providerInstanceId) ?? null : null, permission: pending.some((item) => item.kind === 'approval'), input: pending.some((item) => item.kind === 'user-input'), planReady, lastResponseAt: this.storage.getLatestChatAssistantResponseAt(thread.id) ?? null, sortAt: thread.createdAt }, workspace)];
    }));
  }

  /** Projects one hydrated navigation row without further SQLite reads. */
  projectAgentSummary(row: ChatNavigationRow, workspace: WorkspaceSession): WorkspaceAgentSummary {
      const { thread, session } = row;
      const tab = workspace.tabs.find((candidate) => candidate.kind === 'chat' && candidate.threadId === thread.id);
      const planReady = row.planReady && thread.interactionMode === 'plan' && thread.latestTurn?.state === 'done';
      const activity: WorkspaceAgentActivity = row.permission
        ? 'waiting-permission'
        : row.input
          ? 'waiting-input'
          : session?.status === 'starting'
            ? 'connecting'
            : thread.status === 'running'
            ? 'working'
            : planReady
              ? 'plan-ready'
            : thread.status === 'failed' || thread.status === 'recovery-failed'
              ? 'failed'
              : thread.status === 'interrupted'
                ? 'interrupted'
                : this.completions.has(thread.id)
                  ? 'done'
                  : 'idle';
      const providerKind = session?.provider ?? row.providerKind ?? null;
      const completionId = this.completions.get(thread.id) ?? null;
      return {
        kind: 'chat' as const,
        canArchive: thread.messageCount > 0 && !thread.activeTurnId && thread.status !== 'running' && session?.status !== 'starting' && !(session?.status === 'running' && session.activeTurnId) && !row.permission && !row.input,
        workspaceId: workspace.workspaceId,
        tabId: tab?.id ?? null,
        threadId: thread.id,
        title: thread.title,
        modelId: thread.modelId,
        providerKind,
        providerInstanceId: thread.providerInstanceId,
        activity,
        createdAt: thread.createdAt,
        updatedAt: thread.updatedAt,
        lastResponseAt: row.lastResponseAt,
        completionId,
        revision: thread.revision,
      };
  }

  updateConfiguration(input: ChatThreadConfigurationInput): ChatThreadSnapshot {
    const current = this.requireActiveThread(input.threadId);
    const requestedOptions = input.modelOptions ?? current.modelOptions;
    const sameSelection = current.providerInstanceId === input.providerInstanceId
      && current.modelId === input.modelId
      && modelOptionsEqual(current.modelOptions, requestedOptions);
    const selection = sameSelection
      ? { instanceId: input.providerInstanceId, model: input.modelId, options: current.modelOptions }
      : this.resolveModelSelection(input.providerInstanceId, input.modelId, requestedOptions, true);
    const thread = this.storage.updateChatThreadConfiguration(input.threadId, input.expectedRevision, {
      providerInstanceId: selection.instanceId,
      modelId: selection.model,
      modelOptions: selection.options ?? {},
      runtimeMode: input.runtimeMode ?? current.runtimeMode,
      interactionMode: input.interactionMode ?? current.interactionMode,
    });
    this.publish(thread);
    return this.get(thread.id);
  }

  updateDraft(input: ChatDraftUpdateInput): ChatThreadSnapshot {
    const thread = this.storage.updateChatDraft(input.threadId, input.draft);
    this.publish(thread);
    return this.get(thread.id);
  }

  send(input: ChatSendInput): Promise<ChatTurnStartResult> {
    return this.enqueue(input.threadId, () => this.sendActive(input));
  }

  /** Sends only after archive and rename mutations ahead of this request have settled. */
  private async sendActive(input: ChatSendInput): Promise<ChatTurnStartResult> {
    this.requireActiveThread(input.threadId);
    const before = this.get(input.threadId).thread;
    if (before.status === 'running') throw new HearthRuntimeError('TURN_ALREADY_ACTIVE', 'Wait for the current turn or stop it before sending another message.');
    const now = new Date().toISOString();
    const message = ChatMessageSchema.parse({
      id: input.messageId, threadId: before.id, role: 'user', content: input.content,
      ordinal: before.nextOrdinal, status: 'done', createdAt: now, updatedAt: now,
    });
    let thread = this.storage.appendUserChatMessage(before.id, input.expectedRevision, message);
    this.publish(thread);
    try {
      const workspace = this.storage.getWorkspace(thread.workspaceId);
      if (!workspace || workspace.availability !== 'available') throw new HearthRuntimeError('WORKSPACE_NOT_AVAILABLE', 'The selected Workspace is unavailable.');
      if (!thread.providerInstanceId || !thread.modelId) throw new HearthRuntimeError('CHAT_THREAD_CONFIGURATION_REQUIRED', 'Select a Provider and model before sending.');
      const modelSelection = this.resolveModelSelection(thread.providerInstanceId, thread.modelId, thread.modelOptions, false);
      await this.sessions.ensureReady({
        threadId: thread.id, providerInstanceId: thread.providerInstanceId, cwd: workspace.path,
        runtimeMode: thread.runtimeMode,
        modelSelection,
      });
      const result = await this.sessions.sendTurn({
        threadId: thread.id, input: input.content,
        modelSelection,
        runtimeMode: thread.runtimeMode,
        interactionMode: thread.interactionMode,
      });
      const current = this.get(thread.id).thread;
      if (current.status === 'running' && current.activeTurnId === null) {
        const startedAt = new Date().toISOString();
        thread = ChatThreadSchema.parse({
          ...current,
          activeTurnId: result.turnId,
          latestTurn: {
            turnId: result.turnId,
            state: 'running',
            requestedAt: message.createdAt,
            startedAt,
            completedAt: null,
            assistantMessageId: null,
          },
          revision: current.revision + 1,
          updatedAt: startedAt,
        });
        this.storage.saveChatThread(thread);
        this.storage.saveChatMessageProjection(thread, { ...message, turnId: result.turnId }, `${result.turnId}:user-message`, 'message.turn-assigned');
        this.publish(thread);
      }
      return { snapshot: this.get(thread.id), turnId: result.turnId };
    } catch (error) {
      const current = this.get(thread.id).thread;
      const completedAt = new Date().toISOString();
      const failed = ChatThreadSchema.parse({
        ...current,
        status: current.status === 'recovery-failed' ? 'recovery-failed' : 'failed',
        activeTurnId: null,
        latestTurn: current.latestTurn ? { ...current.latestTurn, state: 'failed', completedAt } : null,
        revision: current.revision + 1,
        updatedAt: completedAt,
      });
      this.storage.saveChatThread(failed);
      this.storage.saveChatMessageProjection(failed, { ...message, status: 'failed', updatedAt: failed.updatedAt }, randomUUID(), 'message.failed');
      this.publish(failed);
      throw error;
    }
  }

  async interrupt(threadId: ThreadId): Promise<ChatThreadSnapshot> {
    const current = this.get(threadId).thread;
    if (current.status === 'running') await this.sessions.interrupt(threadId, current.activeTurnId ?? undefined);
    const latest = this.get(threadId).thread;
    const completedAt = new Date().toISOString();
    const thread = ChatThreadSchema.parse({
      ...latest,
      status: 'interrupted',
      activeTurnId: null,
      latestTurn: latest.latestTurn ? { ...latest.latestTurn, state: 'interrupted', completedAt } : null,
      revision: latest.revision + 1,
      updatedAt: completedAt,
    });
    this.storage.saveChatThread(thread);
    this.publish(thread);
    return this.get(threadId);
  }

  async respondApproval(input: ApprovalResponseInput): Promise<ChatThreadSnapshot> {
    const session = this.requireSession(input.threadId);
    if (session.provider === 'codex') await this.providers.getCodex(session.providerInstanceId).respondApproval(input);
    else if (session.provider === 'claude') await this.providers.getClaude(session.providerInstanceId).respondPermission(input);
    else if (session.provider === 'opencode') await this.providers.getOpenCode(session.providerInstanceId).respondPermission(input);
    else throw new HearthRuntimeError('CHAT_INTERACTION_UNSUPPORTED', 'This Provider cannot respond to tool approvals.');
    return this.get(input.threadId);
  }

  async respondUserInput(input: UserInputResponse): Promise<ChatThreadSnapshot> {
    const session = this.requireSession(input.threadId);
    if (session.provider === 'codex') await this.providers.getCodex(session.providerInstanceId).respondUserInput(input);
    else if (session.provider === 'claude') await this.providers.getClaude(session.providerInstanceId).respondUserInput(input);
    else if (session.provider === 'opencode') await this.providers.getOpenCode(session.providerInstanceId).respondQuestion(input);
    else throw new HearthRuntimeError('CHAT_INTERACTION_UNSUPPORTED', 'This Provider cannot respond to structured questions.');
    return this.get(input.threadId);
  }

  close(): void {
    this.unsubscribe();
  }

  private applyProviderEvent(event: ProviderRuntimeEvent): void {
    if (!event.threadId) return;
    const current = this.storage.getChatThread(event.threadId);
    if (!current) return;
    if (event.type === 'thread.metadata.updated') {
      const title = !current.manualTitle && typeof event.payload.title === 'string' ? Array.from(event.payload.title.replace(/\s+/gu, ' ').trim()).slice(0, 80).join('') : undefined;
      const modelId = typeof event.payload.modelId === 'string' && event.payload.modelId.trim() ? event.payload.modelId : undefined;
      if ((!title || title === current.title) && (!modelId || modelId === current.modelId)) return;
      const next = this.storage.saveChatThread({ ...current, ...(title ? { title } : {}), ...(modelId ? { modelId } : {}), revision: current.revision + 1 });
      this.publish(next);
      return;
    }
    if (event.type === 'turn.started' && event.turnId) {
      this.applyTurnStarted(current, event as ProviderRuntimeEvent & { turnId: NonNullable<ProviderRuntimeEvent['turnId']> });
      return;
    }
    if (event.type === 'content.delta' && event.turnId && typeof event.payload.delta === 'string') {
      this.applyContentDelta(current, event as ProviderRuntimeEvent & { turnId: NonNullable<ProviderRuntimeEvent['turnId']> });
      return;
    }
    if (event.type === 'turn.completed' || event.type === 'turn.interrupted' || event.type === 'turn.failed' || event.type === 'thread.recovery.failed') {
      this.applyTurnState(current, event);
      return;
    }
    if (event.type === 'session.exited') {
      const turnId = current.activeTurnId ?? event.turnId;
      if (current.status === 'running' || turnId) {
        this.settleInterruptedThread(current.id, turnId, event.createdAt, event.eventId);
      }
      return;
    }
    if (ACTIVITY_TYPES.has(event.type)) this.applyActivity(current, event);
  }

  /** Binds the latest pending user message to the Provider Turn before streamed output arrives. */
  private applyTurnStarted(thread: ChatThread, event: ProviderRuntimeEvent & { turnId: NonNullable<ProviderRuntimeEvent['turnId']> }): void {
    this.completions.delete(thread.id);
    if (thread.activeTurnId === event.turnId && thread.latestTurn?.turnId === event.turnId) return;
    const snapshot = this.storage.getChatSnapshot(thread.id)!;
    const userMessage = snapshot.messages.findLast((message) => message.role === 'user' && !message.turnId);
    const next = ChatThreadSchema.parse({
      ...thread,
      status: 'running',
      activeTurnId: event.turnId,
      latestTurn: {
        turnId: event.turnId,
        state: 'running',
        requestedAt: userMessage?.createdAt ?? event.createdAt,
        startedAt: event.createdAt,
        completedAt: null,
        assistantMessageId: null,
      },
      revision: thread.revision + 1,
      updatedAt: event.createdAt,
    });
    if (userMessage) {
      this.storage.saveChatMessageProjection(next, { ...userMessage, turnId: event.turnId }, `${event.eventId}:user-message`, 'message.turn-assigned');
    } else {
      this.storage.saveChatThread(next);
    }
    this.publish(this.storage.getChatThread(thread.id)!);
  }

  private applyContentDelta(thread: ChatThread, event: ProviderRuntimeEvent & { turnId: NonNullable<ProviderRuntimeEvent['turnId']> }): void {
    const stream = event.payload.stream === 'reasoning' ? 'reasoning' : 'assistant';
    const blockId = typeof event.payload.blockId === 'string'
      ? event.payload.blockId
      : event.itemId ?? stream;
    const id = ChatMessageIdSchema.parse(`${event.turnId}:${stream}:${blockId}`);
    const existing = this.storage.getChatMessage(id);
    const delta = typeof event.payload.delta === 'string' ? event.payload.delta : '';
    const lastContentAt = delta.length > 0 ? event.createdAt : existing?.lastContentAt;
    const message = ChatMessageSchema.parse(existing
      ? { ...existing, content: `${existing.content}${delta}`, status: 'streaming', updatedAt: event.createdAt, ...(lastContentAt ? { lastContentAt } : {}) }
      : {
          id, threadId: thread.id, turnId: event.turnId, role: 'assistant', stream,
          ...(event.itemId ? { itemId: event.itemId } : {}), blockId,
          ordinal: thread.nextOrdinal, content: delta, status: 'streaming',
          createdAt: event.createdAt, updatedAt: event.createdAt, ...(lastContentAt ? { lastContentAt } : {}),
        });
    const next = ChatThreadSchema.parse({
      ...thread,
      nextOrdinal: existing ? thread.nextOrdinal : thread.nextOrdinal + 1,
      status: 'running', activeTurnId: event.turnId,
      latestTurn: thread.latestTurn?.turnId === event.turnId
        ? thread.latestTurn
        : {
            turnId: event.turnId,
            state: 'running',
            requestedAt: event.createdAt,
            startedAt: event.createdAt,
            completedAt: null,
            assistantMessageId: null,
          },
      revision: thread.revision + 1, updatedAt: event.createdAt,
    });
    this.storage.saveChatMessageProjection(next, message, event.eventId, event.type);
    this.publish(this.storage.getChatThread(thread.id)!, stream === 'reasoning' || !delta ? 'none' : 'response');
  }

  private applyTurnState(thread: ChatThread, event: ProviderRuntimeEvent): void {
    const status = event.type === 'turn.completed' ? 'idle' : event.type === 'turn.interrupted' ? 'interrupted' : event.type === 'thread.recovery.failed' ? 'recovery-failed' : 'failed';
    const eventTurnId = event.turnId ?? thread.activeTurnId;
    if (event.type === 'turn.completed' && eventTurnId) this.completions.set(thread.id, `${eventTurnId}:${event.createdAt}`);
    else this.completions.delete(thread.id);
    const assistantMessageId = eventTurnId
      ? this.storage.getChatSnapshot(thread.id)?.messages.findLast((message) => message.turnId === eventTurnId && message.role === 'assistant' && message.stream === 'assistant')?.id ?? null
      : null;
    let next = ChatThreadSchema.parse({
      ...thread,
      status,
      activeTurnId: null,
      latestTurn: eventTurnId
        ? {
            turnId: eventTurnId,
            state: status === 'idle' ? 'done' : status === 'interrupted' ? 'interrupted' : 'failed',
            requestedAt: thread.latestTurn?.turnId === eventTurnId ? thread.latestTurn.requestedAt : event.createdAt,
            startedAt: thread.latestTurn?.turnId === eventTurnId ? thread.latestTurn.startedAt : null,
            completedAt: event.createdAt,
            assistantMessageId,
          }
        : thread.latestTurn,
      revision: thread.revision + 1,
      updatedAt: event.createdAt,
    });
    const snapshot = this.storage.getChatSnapshot(thread.id)!;
    for (const message of snapshot.messages) {
      if (message.status !== 'streaming' || (event.turnId && message.turnId !== event.turnId)) continue;
      const completed = ChatMessageSchema.parse({ ...message, status: status === 'failed' ? 'failed' : 'done', updatedAt: event.createdAt });
      this.storage.saveChatMessageProjection(next, completed, `${event.eventId}:${message.id}`, event.type);
      next = this.storage.getChatThread(thread.id)!;
    }
    this.storage.saveChatThread(next);
    if (status === 'failed' || status === 'recovery-failed') this.applyActivity(next, event);
    this.publish(next);
  }

  private applyActivity(thread: ChatThread, event: ProviderRuntimeEvent): void {
    const normalizedTool = ProviderToolActivityPayloadSchema.safeParse(event.payload);
    const identity = event.requestId ?? normalizedTool.data?.toolCallId ?? event.itemId ?? event.eventId;
    const existing = this.storage.getChatActivity(identity);
    const kind = activityKind(event.type);
    const status = normalizedTool.success
      ? normalizedActivityStatus(normalizedTool.data.status)
      : event.type.endsWith('.resolved') || event.type === 'item.completed'
        ? 'done'
        : event.type.includes('failed') || kind === 'error'
          ? 'failed'
          : event.type.endsWith('.requested')
            ? 'pending'
            : 'running';
    const payload = { ...(existing?.payload ?? {}), ...event.payload };
    const detail = normalizedTool.success
      ? normalizedTool.data.detail ?? normalizedTool.data.target ?? existing?.detail
      : formatBoundedActivityDetail(payload);
    const activity = ChatActivitySchema.parse({
      id: identity, threadId: thread.id, ...(event.turnId ? { turnId: event.turnId } : {}),
      ...(event.itemId ? { itemId: event.itemId } : {}), ...(event.requestId ? { requestId: event.requestId } : {}),
      ...(normalizedTool.success && normalizedTool.data.toolCallId ? { toolCallId: normalizedTool.data.toolCallId } : {}),
      ordinal: existing?.ordinal ?? thread.nextOrdinal,
      kind, eventType: event.type, status,
      title: normalizedTool.success
        ? normalizedTool.data.title ?? activityTitleForItem(normalizedTool.data.itemType)
        : activityTitle(event.type, payload),
      ...(detail ? { detail } : {}), payload,
      createdAt: existing?.createdAt ?? event.createdAt, updatedAt: event.createdAt,
    });
    const next = ChatThreadSchema.parse({
      ...thread,
      nextOrdinal: existing ? thread.nextOrdinal : thread.nextOrdinal + 1,
      revision: thread.revision + 1,
      updatedAt: event.createdAt,
    });
    this.storage.saveChatActivityProjection(next, activity, event.eventId);
    this.publish(next, ['approval', 'user-input', 'plan'].includes(kind) && existing?.status !== status ? 'immediate' : 'none');
  }

  /** Settles Chat projections when recovery or a native Session exit interrupts a Turn. */
  private settleInterruptedThread(threadId: ThreadId, turnId: ProviderRuntimeEvent['turnId'], createdAt: string, eventId: string): void {
    const current = this.storage.getChatThread(threadId);
    if (!current) return;
    let next = ChatThreadSchema.parse({
      ...current,
      status: current.status === 'running' ? 'interrupted' : current.status,
      activeTurnId: null,
      latestTurn: turnId
        ? {
            turnId,
            state: 'interrupted',
            requestedAt: current.latestTurn?.turnId === turnId ? current.latestTurn.requestedAt : createdAt,
            startedAt: current.latestTurn?.turnId === turnId ? current.latestTurn.startedAt : null,
            completedAt: createdAt,
            assistantMessageId: current.latestTurn?.turnId === turnId ? current.latestTurn.assistantMessageId : null,
          }
        : current.latestTurn,
      revision: current.revision + 1,
      updatedAt: createdAt,
    });
    const snapshot = this.storage.getChatSnapshot(threadId)!;
    for (const message of snapshot.messages) {
      if (message.status !== 'streaming' || (turnId && message.turnId !== turnId)) continue;
      this.storage.saveChatMessageProjection(next, { ...message, status: 'done', updatedAt: createdAt }, `${eventId}:message:${message.id}`, 'turn.interrupted');
      next = this.storage.getChatThread(threadId)!;
    }
    for (const activity of this.storage.listPendingChatActivities(threadId, turnId)) {
      this.storage.saveChatActivityProjection(next, { ...activity, status: 'failed', updatedAt: createdAt }, `${eventId}:activity:${activity.id}`);
      next = this.storage.getChatThread(threadId)!;
    }
    this.storage.saveChatThread(next);
    this.publish(next);
  }

  /** Validates one model and normalizes its effort against the current Provider catalog. */
  private resolveModelSelection(
    instanceId: ChatThreadConfigurationInput['providerInstanceId'],
    modelId: string,
    modelOptions: NonNullable<ChatThreadConfigurationInput['modelOptions']>,
    rejectUnsupportedEffort: boolean,
  ) {
    const snapshot = this.providers.list().find((candidate) => candidate.instanceId === instanceId);
    if (!snapshot) throw new HearthRuntimeError('PROVIDER_NOT_FOUND', `Provider instance ${instanceId} is unavailable.`);
    const model = snapshot.models.find((candidate) => candidate.id === modelId && candidate.availability !== 'unavailable');
    if (!model) throw new HearthRuntimeError('MODEL_NOT_FOUND', `Model ${modelId} is unavailable.`);
    const selection = ModelSelectionSchema.parse({ instanceId, model: modelId, ...(Object.keys(modelOptions).length > 0 ? { options: modelOptions } : {}) });
    const effort = getReasoningEffort(selection);
    if (rejectUnsupportedEffort && effort && !model.reasoningEfforts.includes(effort)) {
      throw new HearthRuntimeError('MODEL_NOT_FOUND', `Reasoning effort ${effort} is unavailable for model ${modelId}.`);
    }
    return normalizeModelSelection(selection, model);
  }

  private requireSession(threadId: ThreadId) {
    const session = this.storage.getSession(threadId);
    if (!session) throw new HearthRuntimeError('SESSION_NOT_FOUND', `Thread ${threadId} has no Provider session.`);
    return session;
  }

  private publish(thread: ChatThread, summaryChange: 'immediate' | 'response' | 'none' = 'immediate'): void {
    this.events.publish({ eventId: randomUUID(), type: 'chat.updated', createdAt: new Date().toISOString(), workspaceId: thread.workspaceId, threadId: thread.id, revision: thread.revision, status: thread.status, summaryChange });
  }
}

function activityKind(type: string): ChatActivity['kind'] {
  if (type.startsWith('approval.')) return 'approval';
  if (type.startsWith('userInput.') || type.includes('question')) return 'user-input';
  if (type.includes('plan') || type.includes('todo')) return 'plan';
  if (type.includes('diff') || type.includes('fileChange') || type.includes('files.')) return 'diff';
  if (type === 'runtime.warning') return 'warning';
  if (type === 'runtime.error' || type.includes('failed')) return 'error';
  if (type.startsWith('item.') || type.includes('command') || type.includes('task') || type.includes('subagent')) return 'tool';
  return 'status';
}

function activityTitle(type: string, payload: Record<string, unknown>): string {
  const toolName = findNestedString(payload, ['toolName', 'tool', 'name']);
  if (toolName) return toolName;
  if (type === 'approval.requested') return 'Approval required';
  if (type === 'userInput.requested') return 'Input required';
  if (type.includes('plan') || type.includes('todo')) return 'Plan updated';
  if (type.includes('diff') || type.includes('files.')) return 'Files changed';
  if (type === 'runtime.warning') return 'Warning';
  if (type === 'runtime.error' || type.includes('failed')) return 'Request failed';
  return type.replaceAll('.', ' ');
}

/** Maps transport lifecycle states onto persisted Chat activity states. */
function normalizedActivityStatus(status: 'inProgress' | 'completed' | 'failed' | 'declined' | 'stopped'): ChatActivity['status'] {
  if (status === 'inProgress') return 'running';
  if (status === 'declined' || status === 'stopped') return 'resolved';
  return status === 'completed' ? 'done' : status;
}

/** Provides consistent concise labels without exposing Provider tool names. */
function activityTitleForItem(itemType: ProviderToolActivityPayload['itemType']): string {
  switch (itemType) {
    case 'command': return 'Ran command';
    case 'file-read': return 'Read file';
    case 'file-change': return 'Changed files';
    case 'search': return 'Searched files';
    case 'mcp': return 'Used MCP tool';
    case 'subagent': return 'Used agent';
    case 'web-search': return 'Searched the web';
    case 'image-view': return 'Viewed image';
    case 'plan': return 'Updated plan';
    case 'compaction': return 'Compacted context';
    default: return 'Used tool';
  }
}

/** Finds legacy Provider labels without requiring historical Activity rewrites. */
function findNestedString(value: unknown, keys: readonly string[], depth = 0): string | undefined {
  if (depth > 3 || !value || typeof value !== 'object') return undefined;
  const record = value as Record<string, unknown>;
  for (const key of keys) {
    const candidate = record[key];
    if (typeof candidate === 'string' && candidate.trim()) return candidate.trim();
  }
  for (const candidate of Object.values(record)) {
    const nested = findNestedString(candidate, keys, depth + 1);
    if (nested) return nested;
  }
  return undefined;
}

/** Serializes Activity payloads without exceeding the shared Contract limit. */
export function formatBoundedActivityDetail(payload: Record<string, unknown>): string | undefined {
  try {
    const value = JSON.stringify(payload, null, 2);
    const marker = '\n…';
    return value.length > CHAT_ACTIVITY_DETAIL_MAX_LENGTH
      ? `${value.slice(0, CHAT_ACTIVITY_DETAIL_MAX_LENGTH - marker.length)}${marker}`
      : value;
  } catch {
    return undefined;
  }
}
