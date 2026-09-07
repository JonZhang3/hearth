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
  type ChatActivity,
  type ChatDraftUpdateInput,
  type ChatSendInput,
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
} from '@hearth/contracts';
import { getReasoningEffort, insertWorkspaceTab, normalizeModelSelection } from '@hearth/core';
import type { RuntimeEventBus } from './event-bus.ts';
import { HearthRuntimeError } from './errors.ts';
import type { ProviderRegistry } from './provider-registry.ts';
import { SessionManager } from './session-manager.ts';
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
  readonly sessions: SessionManager;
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

  async start(): Promise<void> {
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

  updateConfiguration(input: ChatThreadConfigurationInput): ChatThreadSnapshot {
    const current = this.get(input.threadId).thread;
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

  async send(input: ChatSendInput): Promise<ChatTurnStartResult> {
    const before = this.get(input.threadId).thread;
    if (before.status === 'running') throw new HearthRuntimeError('TURN_ALREADY_ACTIVE', 'Wait for the current turn or stop it before sending another message.');
    const now = new Date().toISOString();
    const message = ChatMessageSchema.parse({
      id: input.messageId, threadId: before.id, role: 'user', content: input.content,
      ordinal: before.nextOrdinal, status: 'completed', createdAt: now, updatedAt: now,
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
        latestTurn: current.latestTurn ? { ...current.latestTurn, state: 'error', completedAt } : null,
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
    const message = ChatMessageSchema.parse(existing
      ? { ...existing, content: `${existing.content}${event.payload.delta}`, status: 'streaming', updatedAt: event.createdAt }
      : {
          id, threadId: thread.id, turnId: event.turnId, role: 'assistant', stream,
          ...(event.itemId ? { itemId: event.itemId } : {}), blockId,
          ordinal: thread.nextOrdinal, content: event.payload.delta, status: 'streaming',
          createdAt: event.createdAt, updatedAt: event.createdAt,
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
    this.publish(this.storage.getChatThread(thread.id)!);
  }

  private applyTurnState(thread: ChatThread, event: ProviderRuntimeEvent): void {
    const status = event.type === 'turn.completed' ? 'idle' : event.type === 'turn.interrupted' ? 'interrupted' : event.type === 'thread.recovery.failed' ? 'recovery-failed' : 'failed';
    const eventTurnId = event.turnId ?? thread.activeTurnId;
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
            state: status === 'idle' ? 'completed' : status === 'interrupted' ? 'interrupted' : 'error',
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
      const completed = ChatMessageSchema.parse({ ...message, status: status === 'failed' ? 'failed' : 'completed', updatedAt: event.createdAt });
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
        ? 'completed'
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
    this.publish(next);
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
      this.storage.saveChatMessageProjection(next, { ...message, status: 'completed', updatedAt: createdAt }, `${eventId}:message:${message.id}`, 'turn.interrupted');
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

  private publish(thread: ChatThread): void {
    this.events.publish({ eventId: randomUUID(), type: 'chat.updated', createdAt: new Date().toISOString(), workspaceId: thread.workspaceId, threadId: thread.id, revision: thread.revision, status: thread.status });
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
  return status;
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
