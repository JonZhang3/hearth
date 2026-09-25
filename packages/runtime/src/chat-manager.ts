import { isChatWriterConflict } from '@hearth/core';
import { projectChatInteraction, chatNotificationDetail } from './chat-interaction.ts';
import { createHash, randomUUID } from 'node:crypto';
import { posix, win32 } from 'node:path';
import type {
  ChatAction,
  ChatActionResult,
  ChatMcpServerStatus,
  ChatResource,
} from '@hearth/contracts';
import type { ChatAttachments } from './chat-attachments.ts';
import type { ChatCheckpoints } from './chat-checkpoints.ts';
import { mergeChatUsage, projectChatUsage } from './chat-usage.ts';
import { projectChatPlan } from './chat-plan.ts';
import { searchChatFiles } from './chat-resources.ts';
import { collectNamedRecords } from './record-walker.ts';
import {
  CHAT_ACTIVITY_DETAIL_MAX_LENGTH,
  ChatActivitySchema,
  ChatMessageIdSchema,
  ChatMessageSchema,
  GitDiffResultSchema,
  ModelSelectionSchema,
  ProviderSessionSchema,
  ProviderToolActivityPayloadSchema,
  ChatTabSchema,
  ChatThreadSchema,
  ChatTurnFileSummarySchema,
  FileRelativePathSchema,
  ThreadIdSchema,
  TurnIdSchema,
  WorkspaceSessionSchema,
  type ApprovalResponseInput,
  type ChatManageInput,
  type ChatManageResult,
  type ArchivedChat,
  type ArchivedChatDeleteInput,
  type ArchivedChatDeleteResult,
  type ChatEmptyTabMoveInput,
  type ChatEmptyTabMoveResult,
  type ChatActivity,
  type ChatMessageId,
  type ChatMessage,
  type ChatContext,
  type ChatFile,
  type ChatImage,
  type ChatDraftUpdateInput,
  type ChatSendInput,
  type ChatSessionAccessResult,
  type ChatTabOpenInput,
  type ChatTabCreateInput,
  type ChatTabCreateResult,
  type ChatThread,
  type ChatThreadConfigurationInput,
  type ChatThreadCreateInput,
  type ChatThreadSnapshot,
  type ChatTurnFileSummary,
  type ChatThreadReadInput,
  type ChatThreadStatesResult,
  type ChatTurnStartResult,
  type GitDiffResult,
  type GitDiffSource,
  type ProviderHistoryImportInput,
  type ProviderHistoryListResult,
  type ProviderHistoryPreviewInput,
  type ProviderHistoryPreviewResult,
  type ProviderHistorySession,
  type ProviderSession,
  type ProviderRuntimeEvent,
  type ProviderToolActivityPayload,
  type ThreadId,
  type TurnId,
  type UserInputResponse,
  type WorkspaceAgentActivity,
  type WorkspaceAgentSummary,
  type WorkspaceId,
  type WorkspaceSession,
} from '@hearth/contracts';
import {
  extractProposedPlan,
  removeWorkspaceTabFromSession,
  getReasoningEffort,
  insertWorkspacePreviewTab,
  insertWorkspaceTab,
  normalizeModelSelection,
} from '@hearth/core';
import type { RuntimeEventBus } from './event-bus.ts';
import { HearthRuntimeError } from './errors.ts';
import type { ProviderRegistry } from './provider-registry.ts';
import { SessionManager } from './session-manager.ts';
import type { ChatNavigationRow } from './chat-navigation-storage.ts';
import type { RuntimeStorage } from './storage.ts';
import type { SessionSnapshotStore } from './session-store.ts';
import type {
  NativeHistoryActivity,
  NativeHistorySession,
  NativeHistoryTranscript,
} from './provider-adapter.ts';
import {
  CHAT_CONTENT_FLUSH_INTERVAL_MS,
  ChatContentBuffer,
  type BufferedContentEvent,
} from './chat-content-buffer.ts';

/** Groups consecutive Browser feedback while preserving its order among other contexts. */
function safeBrowserUrl(raw: string): string {
  try {
    const url = new URL(raw);
    if (url.protocol === 'about:') return url.href === 'about:blank' ? 'about:blank' : '';
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return '';
    url.username = '';
    url.password = '';
    url.search = '';
    url.hash = '';
    return url.toString();
  } catch {
    return '';
  }
}

export function formatAgentContexts(
  contexts: readonly ChatContext[],
  images: readonly ChatImage[] = [],
): string[] {
  const output: string[] = [];
  let lastPage = '';
  let count = 0;
  for (const context of contexts) {
    const annotation = context.browserAnnotation;
    const pageUrl = annotation?.pageUrl ? safeBrowserUrl(annotation.pageUrl) : '';
    if (!annotation || !pageUrl) {
      output.push(
        annotation
          ? context.text.replace(
              /^URL:\s*(.+)$/m,
              (_, raw: string) => `URL: ${safeBrowserUrl(raw) || 'unavailable'}`,
            )
          : context.text,
      );
      lastPage = '';
      continue;
    }
    const pageKey = `${pageUrl}\0${annotation.pageTitle ?? ''}`;
    if (pageKey !== lastPage) {
      lastPage = pageKey;
      count = 0;
      let heading = pageUrl;
      try {
        heading = new URL(pageUrl).pathname || '/';
      } catch {
        /* A validated context can still contain an older URL. */
      }
      output.push(
        `## Browser feedback: ${heading}\nURL: ${pageUrl}${annotation.pageTitle ? `\nTitle: ${annotation.pageTitle}` : ''}${annotation.viewport ? `\nViewport: ${annotation.viewport.width}x${annotation.viewport.height}` : ''}`,
      );
    }
    count += 1;
    const imageNumber = annotation.imageId
      ? images.findIndex((image) => image.id === annotation.imageId) + 1
      : 0;
    output.push(
      `### ${count}. ${annotation.targetLabel}\n${context.text}${imageNumber ? `\nScreenshot: attached image ${imageNumber}` : ''}`,
    );
  }
  return output;
}

/** Formats Runtime-resolved file copies as local references readable by every Provider adapter. */
export function formatAgentFiles(files: readonly { file: ChatFile; path: string }[]): string[] {
  return files.map(
    ({ file, path }) =>
      `Uploaded file: ${file.name}\nPath: ${path}\nMIME: ${file.mimeType}\nSize: ${file.sizeBytes} bytes`,
  );
}

const ACTIVITY_TYPES = new Set([
  'item.started',
  'item.updated',
  'item.completed',
  'approval.requested',
  'approval.resolved',
  'userInput.requested',
  'userInput.resolved',
  'context.compaction.started',
  'context.compaction.completed',
  'context.compaction.failed',
  'context.compaction.resolved',
  'codex.plan.updated',
  'codex.diff.updated',
  'claude.files.updated',
  'opencode.todo.updated',
  'opencode.diff.updated',
  'opencode.permission.updated',
  'opencode.question.updated',
  'claude.task.updated',
  'claude.subagent.updated',
  'claude.hook.updated',
  'pi.queue.updated',
  'pi.compaction.updated',
  'pi.retry.updated',
  'pi.extensionUi.requested',
  'pi.extensionUi.updated',
  'runtime.warning',
  'runtime.error',
]);

const CONTENT_FLUSH_ACTIVITY_TYPES = new Set([
  'item.started',
  'approval.requested',
  'userInput.requested',
  'pi.extensionUi.requested',
]);

/** Identifies a UTF-16 leading surrogate so bounded text never ends with half an astral character. */
function isHighSurrogate(value: number): boolean {
  return value >= 0xd800 && value <= 0xdbff;
}

/** Bounds every default snapshot response to the newest conversation window. */
const DEFAULT_CHAT_TURN_LIMIT = 25;

/** Converts a Provider-reported file path into a non-empty Workspace-relative path. */
export function normalizeProviderChangedFilePath(
  workspacePath: string | undefined,
  filePath: string,
): string | null {
  const pathApi = win32.isAbsolute(filePath) ? win32 : posix;
  let relativePath = filePath;
  if (pathApi.isAbsolute(filePath)) {
    if (!workspacePath || !pathApi.isAbsolute(workspacePath)) return null;
    relativePath = pathApi.relative(workspacePath, filePath);
  }
  const normalizedPath = relativePath.replaceAll('\\', '/').replace(/^\.\/+/, '');
  if (!normalizedPath) return null;
  const parsed = FileRelativePathSchema.safeParse(normalizedPath);
  return parsed.success ? parsed.data : null;
}

/** Describes the file-change tool that a native approval references without exposing paths outside the Workspace. */
function describeFileChangeApproval(
  itemId: string,
  activities: readonly ChatActivity[],
  workspacePath?: string,
): string | undefined {
  const paths = activities.flatMap((activity) => {
    if (activity.kind !== 'tool' || (activity.itemId !== itemId && activity.toolCallId !== itemId))
      return [];
    const tool = ProviderToolActivityPayloadSchema.safeParse(activity.payload);
    if (!tool.success || tool.data.itemType !== 'file-change') return [];
    return (
      tool.data.changedFiles?.flatMap((filePath) => {
        const relativePath = normalizeProviderChangedFilePath(workspacePath, filePath);
        return relativePath ? [relativePath] : [];
      }) ?? []
    );
  });
  return [...new Set(paths)].sort().join('\n') || undefined;
}

type ProviderFilePatch = { path: string; diff: string };

/** Reads an object-shaped Provider value without trusting its native payload. */
function providerRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined;
}

/** Extracts path-scoped patches from current and historical Provider payload shapes. */
export function providerFilePatches(
  tool: ProviderToolActivityPayload,
  workspacePath?: string,
): ProviderFilePatch[] {
  const data = providerRecord(tool.data);
  const params = providerRecord(data?.params);
  const item = providerRecord(data?.item) ?? providerRecord(params?.item) ?? params;
  const changes = Array.isArray(item?.changes) ? item.changes : [];
  const patches = new Map<string, string>();
  for (const value of changes) {
    const change = providerRecord(value);
    if (typeof change?.path !== 'string' || typeof change.diff !== 'string' || !change.diff)
      continue;
    const path = normalizeProviderChangedFilePath(workspacePath, change.path);
    if (!path) continue;
    const existing = patches.get(path);
    patches.set(path, existing ? `${existing}\n${change.diff}` : change.diff);
  }
  if (patches.size === 0 && tool.changedFiles?.length === 1) {
    const path = normalizeProviderChangedFilePath(workspacePath, tool.changedFiles[0]!);
    const diff = tool.detail ?? tool.outputDelta;
    if (path && diff) patches.set(path, diff);
  }
  return [...patches].map(([path, diff]) => ({ path, diff }));
}

/** Counts source additions and deletions while excluding unified-diff headers. */
function summarizeProviderPatch(diff: string): { additions: number; deletions: number } {
  let additions = 0;
  let deletions = 0;
  for (const line of diff.split('\n')) {
    if (line.startsWith('+') && !line.startsWith('+++')) additions += 1;
    if (line.startsWith('-') && !line.startsWith('---')) deletions += 1;
  }
  return { additions, deletions };
}

/** Derives the file state represented by a unified patch. */
function providerPatchKind(diff: string): 'added' | 'modified' | 'deleted' {
  if (/^--- \/dev\/null$/m.test(diff)) return 'added';
  if (/^\+\+\+ \/dev\/null$/m.test(diff)) return 'deleted';
  return 'modified';
}

/** Compares primitive model options without depending on object key insertion order. */
function modelOptionsEqual(
  left: ChatThread['modelOptions'],
  right: ChatThread['modelOptions'],
): boolean {
  const leftKeys = Object.keys(left);
  return (
    leftKeys.length === Object.keys(right).length &&
    leftKeys.every((key) => left[key] === right[key])
  );
}

/** Best-effort normalization of a Provider's raw MCP status payload — no adapter publishes a typed schema for `mcpStatus()`, which returns `unknown`. */
function normalizeMcpStatus(candidate: unknown): ChatMcpServerStatus[] {
  const toStatus = (value: unknown): ChatMcpServerStatus['status'] => {
    const text = String(value ?? '').toLowerCase();
    if (['connected', 'ready', 'ok', 'online', 'success'].includes(text)) return 'connected';
    if (['connecting', 'starting', 'pending'].includes(text)) return 'connecting';
    if (['error', 'failed', 'failure'].includes(text)) return 'error';
    return 'disconnected';
  };
  return collectNamedRecords(candidate, (name, record) => {
    const statusValue =
      record.status ??
      record.state ??
      (record.connected === true
        ? 'connected'
        : record.connected === false
          ? 'disconnected'
          : undefined);
    return {
      name,
      status: toStatus(statusValue),
      ...(typeof record.error === 'string' ? { error: record.error } : {}),
    };
  });
}

/** Owns durable Thread projections while Provider adapters remain responsible for native sessions. */
export class ChatManager {
  /** Completion receipts exist only for turns observed by this Runtime. */
  private readonly completions = new Map<ThreadId, string>();
  private readonly contentBuffer = new ChatContentBuffer();
  private readonly contentFlushTimers = new Map<ThreadId, ReturnType<typeof setTimeout>>();

  private readonly planExecutions = new Set<string>();
  private readonly operations = new Map<ThreadId, Promise<unknown>>();
  private commandTail: Promise<unknown> = Promise.resolve();
  private readonly providerOperations = new Map<ThreadId, Promise<void>>();
  private readonly compactions = new Map<
    ThreadId,
    { activityId: string; cancelled: boolean; promise: Promise<void> }
  >();
  private readonly checkpointBegins = new Map<ChatMessageId, Promise<void>>();
  private readonly pendingCheckpointNativeTurns = new Map<ThreadId, string>();
  private readonly checkpointFinishes = new Map<ThreadId, Promise<void>>();
  private readonly revertingWorkspaces = new Set<string>();
  private readonly checkpointOverlaps = new Set<ThreadId>();
  readonly sessions: SessionManager;

  /** Serializes user mutations for one Thread while allowing independent conversations to proceed. */
  private enqueue<T>(threadId: ThreadId, operation: () => Promise<T>): Promise<T> {
    const next = (this.operations.get(threadId) ?? Promise.resolve())
      .catch(() => undefined)
      .then(operation);
    this.operations.set(threadId, next);
    void next
      .finally(() => {
        if (this.operations.get(threadId) === next) this.operations.delete(threadId);
      })
      .catch(() => undefined);
    return next;
  }

  /** Serializes durable Chat decisions while keeping external work outside the queue. */
  private enqueueCommand<T>(operation: () => T | Promise<T>): Promise<T> {
    const next = this.commandTail.catch(() => undefined).then(operation);
    this.commandTail = next;
    return next;
  }

  /** Starts one Provider operation per Thread without blocking command acceptance. */
  private enqueueProviderOperation(threadId: ThreadId, operation: () => Promise<void>): void {
    const next = (this.providerOperations.get(threadId) ?? Promise.resolve())
      .catch(() => undefined)
      .then(operation);
    this.providerOperations.set(threadId, next);
    void next
      .finally(() => {
        if (this.providerOperations.get(threadId) === next)
          this.providerOperations.delete(threadId);
      })
      .catch(() => undefined);
  }

  /** Returns a conversation only when it can still accept normal user mutations. */
  private requireActiveThread(threadId: ThreadId): ChatThread {
    const thread = this.get(threadId).thread;
    if (thread.archivedAt || thread.archiveOperation)
      throw new HearthRuntimeError(
        'CHAT_ARCHIVED',
        'Restore this conversation before opening or sending messages.',
      );
    return thread;
  }

  /** Provides archive rows grouped by project and configured Provider identity. */
  listArchived(): ArchivedChat[] {
    const projects = this.storage.listProjects();
    const providers = this.providers.listSettings();
    return this.storage.listArchivedChatThreads().map((thread) => {
      const project = projects.find((entry) =>
        entry.workspaces.some((workspace) => workspace.id === thread.workspaceId),
      );
      const workspace = project?.workspaces.find((entry) => entry.id === thread.workspaceId);
      const provider = providers.find(
        (entry) => entry.config.instanceId === thread.providerInstanceId,
      );
      return {
        thread,
        projectId: project?.project.id ?? thread.workspaceId,
        projectName: project?.project.name ?? '',
        workspaceName: workspace?.branch ?? workspace?.path ?? '',
        providerName: provider?.config.displayName ?? thread.providerInstanceId ?? '',
        providerKind: provider?.config.kind ?? null,
      };
    });
  }

  /** Deletes only local archive entries and reports individual failures for safe bulk retries. */
  async deleteArchived(input: ArchivedChatDeleteInput): Promise<ArchivedChatDeleteResult> {
    const result: ArchivedChatDeleteResult = { deleted: [], failures: [] };
    for (const threadId of new Set(input.threadIds)) {
      try {
        await this.enqueue(threadId, async () => this.storage.deleteArchivedChat(threadId));
        this.completions.delete(threadId);
        result.deleted.push(threadId);
      } catch (error) {
        result.failures.push({
          threadId,
          message: error instanceof Error ? error.message : String(error),
        });
      }
    }
    return result;
  }

  /** Reconciles native archive work with the local Thread and Workspace projection. */
  manage(input: ChatManageInput, snapshots: SessionSnapshotStore): Promise<ChatManageResult> {
    return this.enqueue(input.threadId, async () => {
      let thread = this.get(input.threadId).thread;
      if (input.action === 'rename') {
        this.requireActiveThread(thread.id);
        thread = this.storage.saveChatThread({ ...thread, title: input.title, manualTitle: true });
        this.publish(thread);
        return { thread, workspaceSession: null };
      }
      const archived = input.action === 'archive';
      if (this.storage.listChatCheckpoints?.(thread.id).some((point) => point.operation))
        throw new HearthRuntimeError(
          'CHAT_REVERT_PENDING',
          'Complete the pending rollback before archiving.',
        );
      if (thread.archiveOperation && thread.archiveOperation.archived !== archived)
        throw new HearthRuntimeError(
          'CHAT_ARCHIVE_PENDING',
          'Retry the pending archive operation first.',
        );
      if (!thread.archiveOperation && Boolean(thread.archivedAt) === archived)
        return { thread, workspaceSession: null };
      const session = this.storage.getSession(thread.id);
      if (archived && thread.messageCount === 0)
        throw new HearthRuntimeError(
          'CHAT_ARCHIVE_EMPTY',
          'An empty conversation cannot be archived.',
        );
      if (
        !thread.archiveOperation &&
        (thread.activeTurnId ||
          thread.status === 'running' ||
          session?.status === 'starting' ||
          (session?.status === 'running' && session.activeTurnId) ||
          this.storage
            .listPendingChatActivities(thread.id)
            .some((activity) => activity.kind === 'approval' || activity.kind === 'user-input'))
      )
        throw new HearthRuntimeError(
          'CHAT_ARCHIVE_BUSY',
          'Finish the active task before archiving.',
        );
      if (!thread.archiveOperation)
        thread = this.storage.saveChatThread({
          ...thread,
          archiveOperation: { archived, nativeDone: false },
        });
      if (!thread.archiveOperation!.nativeDone) {
        try {
          if (session?.resumeCursor)
            await this.providers
              .get(session.providerInstanceId)
              .setSessionArchived?.(session, archived);
        } catch (error) {
          this.storage.saveChatThread({ ...this.get(thread.id).thread, archiveOperation: null });
          throw error;
        }
        thread = this.storage.saveChatThread({
          ...this.get(thread.id).thread,
          archiveOperation: { archived, nativeDone: true },
        });
      }
      if (session && archived) await this.sessions.stop(thread.id);
      // Read the latest Workspace only after awaiting Provider work so concurrent Tab edits survive.
      let workspaceSession = snapshots.getWorkspace(thread.workspaceId);
      if (archived)
        for (const tab of workspaceSession.tabs) {
          if (tab.kind === 'chat' && tab.threadId === thread.id)
            workspaceSession =
              removeWorkspaceTabFromSession(workspaceSession, tab.id) ?? workspaceSession;
        }
      const latest = this.get(thread.id).thread;
      thread = {
        ...latest,
        archivedAt: archived ? (latest.archivedAt ?? new Date().toISOString()) : null,
        archiveOperation: null,
      };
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
    private readonly attachments?: ChatAttachments,
    private readonly checkpoints?: ChatCheckpoints,
  ) {
    this.sessions = new SessionManager(providers, storage, events);
    this.unsubscribe = events.on(({ event }) => {
      if ('payload' in event && event.threadId && event.type !== 'provider.changed')
        this.applyProviderEvent(event);
    });
  }

  async start(snapshots?: SessionSnapshotStore): Promise<void> {
    await this.attachments?.collect(this.storage.listChatAttachmentReferences());
    await this.checkpoints?.backfill();
    await this.checkpoints?.collect();
    if (snapshots)
      for (const thread of this.storage.listArchivedChatThreads(true)) {
        if (thread.archiveOperation?.nativeDone)
          await this.manage(
            {
              threadId: thread.id,
              action: thread.archiveOperation.archived ? 'archive' : 'restore',
            },
            snapshots,
          ).catch(() => undefined);
      }
    await this.sessions.prepareForStartup(
      async ({ session, interruptedTurnId, recoveryStartedAt }) => {
        if (interruptedTurnId) {
          this.settleInterruptedThread(
            session.threadId,
            interruptedTurnId,
            recoveryStartedAt,
            `recovery:${interruptedTurnId}:${randomUUID()}`,
          );
        }
      },
    );
    for (const row of this.storage.navigation?.listActive() ?? []) {
      const stale = this.storage
        .listPendingChatActivities(row.thread.id)
        .find((activity) => activity.kind === 'compaction' && !activity.turnId);
      if (stale) this.settleCompaction(row.thread.id, stale.id, 'resolved', undefined, true);
    }
    if (this.checkpoints)
      for (const checkpoint of this.storage.listChatCheckpoints()) {
        if (!checkpoint.operation) continue;
        const thread = this.storage.getChatThread(checkpoint.threadId);
        if (thread)
          await this.action(thread.id, {
            action: 'revert.execute',
            messageId: checkpoint.messageId,
            basedOnSequence: this.storage.getChatThreadSequence(thread.id),
          }).catch(() => undefined);
      }
  }

  /** Lists native Provider sessions for one available Workspace with per-Provider failure isolation. */
  async listProviderHistory(
    workspaceId: ChatThread['workspaceId'],
  ): Promise<ProviderHistoryListResult> {
    const workspace = this.storage.getWorkspace(workspaceId);
    if (!workspace || workspace.availability !== 'available')
      throw new HearthRuntimeError(
        'WORKSPACE_NOT_AVAILABLE',
        'The selected Workspace is unavailable.',
      );
    const adapters = this.providers
      .listAdapters()
      .filter((adapter) => adapter.listHistory && adapter.readHistory);
    const results = await Promise.allSettled(
      adapters.map(async (adapter) => ({
        adapter,
        sessions: await adapter.listHistory!(workspace.path),
      })),
    );
    const sessions: ProviderHistorySession[] = [];
    const failures: ProviderHistoryListResult['failures'] = [];
    results.forEach((result, index) => {
      const adapter = adapters[index]!;
      if (result.status === 'rejected') {
        failures.push({
          providerInstanceId: adapter.config.instanceId,
          providerName: adapter.config.displayName,
          message: result.reason instanceof Error ? result.reason.message : String(result.reason),
        });
        return;
      }
      for (const session of result.value.sessions)
        sessions.push({
          sessionKey: this.encodeHistoryKey(session),
          providerInstanceId: adapter.config.instanceId,
          providerKind: adapter.kind,
          providerName: adapter.config.displayName,
          title: this.historyTitle(session.title),
          createdAt: session.createdAt,
          updatedAt: session.updatedAt,
          messageCount: session.messageCount,
          ...(session.modelId ? { modelId: session.modelId } : {}),
          ...(this.storage.getProviderHistoryThread(
            adapter.config.instanceId,
            session.nativeSessionId,
          )
            ? {
                importedThreadId: this.storage.getProviderHistoryThread(
                  adapter.config.instanceId,
                  session.nativeSessionId,
                ),
              }
            : {}),
        });
    });
    sessions.sort((left, right) => right.updatedAt.localeCompare(left.updatedAt));
    return { sessions, failures };
  }

  /** Reads a bounded preview for one selected native session without exposing native locators. */
  async previewProviderHistory(
    input: ProviderHistoryPreviewInput,
  ): Promise<ProviderHistoryPreviewResult> {
    const workspace = this.storage.getWorkspace(input.workspaceId);
    if (!workspace || workspace.availability !== 'available')
      throw new HearthRuntimeError(
        'WORKSPACE_NOT_AVAILABLE',
        'The selected Workspace is unavailable.',
      );
    const adapter = this.providers.get(input.providerInstanceId);
    if (!adapter.listHistory || !adapter.readHistory)
      throw new HearthRuntimeError(
        'PROVIDER_HISTORY_UNAVAILABLE',
        'This Agent does not expose resumable history.',
      );
    const selected = this.decodeHistoryKey(input.sessionKey);
    const native = (await adapter.listHistory(workspace.path)).find(
      ({ nativeSessionId }) => nativeSessionId === selected.nativeSessionId,
    );
    if (!native)
      throw new HearthRuntimeError(
        'PROVIDER_HISTORY_NOT_FOUND',
        'The selected Agent session is no longer available.',
      );
    const transcript = await adapter.readHistory(native, workspace.path);
    const visibleMessages = transcript.messages.flatMap((message) => {
      if (message.stream === 'reasoning') return [];
      const content = this.historyPreviewText(message.content);
      return content ? [{ role: message.role, content, createdAt: message.createdAt }] : [];
    });
    const firstPrompt = visibleMessages.find(({ role }) => role === 'user');
    return {
      ...(firstPrompt ? { firstPrompt } : {}),
      recentMessages: visibleMessages.slice(-3),
      messageCount: transcript.messages.length,
      ...(transcript.session.modelId ? { modelId: transcript.session.modelId } : {}),
    };
  }

  /** Synchronizes one native transcript, binds its resume cursor, and opens its single Hearth Thread. */
  async importProviderHistory(
    input: ProviderHistoryImportInput,
    snapshots: SessionSnapshotStore,
  ): Promise<ChatTabCreateResult> {
    const workspace = this.storage.getWorkspace(input.workspaceId);
    if (!workspace || workspace.availability !== 'available')
      throw new HearthRuntimeError(
        'WORKSPACE_NOT_AVAILABLE',
        'The selected Workspace is unavailable.',
      );
    const adapter = this.providers.get(input.providerInstanceId);
    if (!adapter.listHistory || !adapter.readHistory)
      throw new HearthRuntimeError(
        'PROVIDER_HISTORY_UNAVAILABLE',
        'This Agent does not expose resumable history.',
      );
    const selected = this.decodeHistoryKey(input.sessionKey);
    const native = (await adapter.listHistory(workspace.path)).find(
      ({ nativeSessionId }) => nativeSessionId === selected.nativeSessionId,
    );
    if (!native)
      throw new HearthRuntimeError(
        'PROVIDER_HISTORY_NOT_FOUND',
        'The selected Agent session is no longer available.',
      );
    const existingId = this.storage.getProviderHistoryThread(
      input.providerInstanceId,
      native.nativeSessionId,
    );
    const existing = existingId ? this.storage.getChatThread(existingId) : undefined;
    if (existing && existing.workspaceId !== input.workspaceId)
      throw new HearthRuntimeError(
        'CHAT_WORKSPACE_MISMATCH',
        'The imported conversation belongs to another Workspace.',
      );
    const binding = existing ? this.storage.getProviderHistoryBinding?.(existing.id) : undefined;
    if (existing && binding?.activatedAt) {
      return this.openTab(
        {
          workspaceId: input.workspaceId,
          threadId: existing.id,
          tabId: input.tabId,
          targetGroupId: input.targetGroupId,
          openMode: 'pinned',
        },
        snapshots,
      );
    }
    if (existing?.activeTurnId || existing?.status === 'running')
      throw new HearthRuntimeError(
        'TURN_ALREADY_ACTIVE',
        'Finish the active task before synchronizing Agent history.',
      );
    const transcript = await adapter.readHistory(native, workspace.path);
    const selection = this.historyModelSelection(
      input.providerInstanceId,
      transcript.session.modelId,
    );
    const now = new Date().toISOString();
    const threadId = existing?.id ?? ThreadIdSchema.parse(randomUUID());
    const providerSnapshot = this.providers
      .list()
      .find((candidate) => candidate.instanceId === input.providerInstanceId);
    const thread = ChatThreadSchema.parse({
      ...(existing ?? {}),
      id: threadId,
      workspaceId: input.workspaceId,
      title: existing?.manualTitle ? existing.title : this.historyTitle(transcript.session.title),
      manualTitle: existing?.manualTitle ?? false,
      providerInstanceId: input.providerInstanceId,
      modelId: selection.model,
      modelOptions: existing?.modelOptions ?? selection.options,
      runtimeMode:
        existing?.runtimeMode ?? providerSnapshot?.defaultRuntimeMode ?? 'provider-default',
      interactionMode: existing?.interactionMode ?? 'default',
      autoAcceptPermissions:
        existing?.autoAcceptPermissions === true &&
        providerSnapshot?.supportsAutoAcceptPermissions === true,
      configurationLocked: true,
      status: existing?.status ?? 'idle',
      activeTurnId: null,
      latestTurn: existing?.latestTurn ?? null,
      messageCount: existing?.messageCount ?? 0,
      nextOrdinal: existing?.nextOrdinal ?? 0,
      draft: existing?.draft ?? '',
      createdAt: existing?.createdAt ?? transcript.session.createdAt,
      updatedAt: now,
    });
    const projections = await this.projectProviderHistory(
      input.providerInstanceId,
      native.nativeSessionId,
      threadId,
      transcript,
    );
    const providerSession: ProviderSession = {
      threadId,
      providerInstanceId: input.providerInstanceId,
      provider: adapter.kind,
      status: 'interrupted',
      cwd: workspace.path,
      runtimeMode: thread.runtimeMode,
      autoAcceptPermissions: thread.autoAcceptPermissions,
      modelSelection: selection,
      resumeCursor: transcript.resumeCursor,
      createdAt: transcript.session.createdAt,
      updatedAt: now,
    };
    const imported = this.storage.importProviderHistory(
      input.providerInstanceId,
      native.nativeSessionId,
      thread,
      providerSession,
      projections.messages,
      projections.activities,
      transcript.session.updatedAt,
    );
    this.publish(imported, 'immediate', { invalidate: true });
    return this.openTab(
      {
        workspaceId: input.workspaceId,
        threadId,
        tabId: input.tabId,
        targetGroupId: input.targetGroupId,
        openMode: 'pinned',
      },
      snapshots,
    );
  }

  /** Reconciles a dormant imported transcript before Hearth accepts its first local message. */
  private async synchronizeImportedProviderHistory(
    threadId: ThreadId,
    required: boolean,
  ): Promise<ChatThreadSnapshot> {
    const binding = this.storage.getProviderHistoryBinding?.(threadId);
    if (!binding || binding.activatedAt !== null) return this.get(threadId);
    if (
      !required &&
      !binding.lastSyncError &&
      Date.now() - Date.parse(binding.synchronizedAt) < 2_000
    )
      return this.get(threadId);
    const existing = this.requireActiveThread(threadId);
    const startingSequence = this.storage.getChatThreadSequence(threadId);
    if (existing.activeTurnId || existing.status === 'running') {
      const error = new HearthRuntimeError(
        'TURN_ALREADY_ACTIVE',
        'Finish the active task before synchronizing Agent history.',
      );
      if (required) throw error;
      return this.get(threadId);
    }
    try {
      if (
        !existing.providerInstanceId ||
        existing.providerInstanceId !== binding.providerInstanceId
      )
        throw new HearthRuntimeError(
          'PROVIDER_MISMATCH',
          'The imported conversation Provider binding is invalid.',
        );
      const providerInstanceId = existing.providerInstanceId;
      const workspace = this.storage.getWorkspace(existing.workspaceId);
      if (!workspace || workspace.availability !== 'available')
        throw new HearthRuntimeError(
          'WORKSPACE_NOT_AVAILABLE',
          'The selected Workspace is unavailable.',
        );
      const adapter = this.providers.get(providerInstanceId);
      if (!adapter.listHistory || !adapter.readHistory)
        throw new HearthRuntimeError(
          'PROVIDER_HISTORY_UNAVAILABLE',
          'This Agent does not expose resumable history.',
        );
      const native = (await adapter.listHistory(workspace.path)).find(
        ({ nativeSessionId }) => nativeSessionId === binding.nativeSessionId,
      );
      if (!native)
        throw new HearthRuntimeError(
          'PROVIDER_HISTORY_NOT_FOUND',
          'The selected Agent session is no longer available.',
        );
      const transcript = await adapter.readHistory(native, workspace.path);
      const selection = this.historyModelSelection(providerInstanceId, transcript.session.modelId);
      const now = new Date().toISOString();
      const thread = ChatThreadSchema.parse({
        ...existing,
        title: existing.manualTitle ? existing.title : this.historyTitle(transcript.session.title),
        modelId: selection.model,
        modelOptions:
          existing.modelId === selection.model ? existing.modelOptions : selection.options,
        updatedAt: now,
      });
      const projections = await this.projectProviderHistory(
        providerInstanceId,
        binding.nativeSessionId,
        threadId,
        transcript,
      );
      const latest = this.requireActiveThread(threadId);
      if (
        this.storage.getChatThreadSequence(threadId) !== startingSequence ||
        latest.activeTurnId ||
        latest.status === 'running'
      ) {
        if (required)
          throw new HearthRuntimeError(
            'CHAT_THREAD_CHANGED',
            'The conversation changed while synchronizing Agent history.',
          );
        return this.get(threadId);
      }
      const storedSession = this.storage.getSession(threadId);
      const providerSession = ProviderSessionSchema.parse({
        ...(storedSession ?? {
          threadId,
          providerInstanceId,
          provider: adapter.kind,
          status: 'interrupted' as const,
          cwd: workspace.path,
          runtimeMode: thread.runtimeMode,
          createdAt: transcript.session.createdAt,
        }),
        modelSelection: selection,
        resumeCursor: transcript.resumeCursor,
        updatedAt: now,
      });
      const imported = this.storage.importProviderHistory(
        providerInstanceId,
        binding.nativeSessionId,
        thread,
        providerSession,
        projections.messages,
        projections.activities,
        transcript.session.updatedAt,
      );
      this.publish(imported, 'immediate', { invalidate: true });
      return this.get(threadId);
    } catch (error) {
      this.storage.recordProviderHistorySyncFailure?.(
        threadId,
        error instanceof Error ? error.message : String(error),
      );
      if (required) throw error;
      return this.get(threadId);
    }
  }

  /** Inspects native ownership without starting or resuming a Provider session. */
  async inspectSessionAccess(threadId: ThreadId): Promise<ChatSessionAccessResult> {
    const checkedAt = new Date().toISOString();
    const thread = this.requireActiveThread(threadId);
    const session = this.storage.getSession(threadId);
    if (!session?.resumeCursor || !thread.providerInstanceId)
      return { status: 'available', checkedAt };
    const adapter = this.providers.get(thread.providerInstanceId);
    if (adapter.hasSession(threadId)) return { status: 'available', checkedAt };
    if (!adapter.inspectSessionAccess) return { status: 'unknown', checkedAt };
    try {
      return await adapter.inspectSessionAccess(session);
    } catch {
      return { status: 'unknown', checkedAt };
    }
  }

  /** Acquires one Provider writer from the persisted cursor without replaying native history. */
  private async ensureProviderSession(
    thread: ChatThread,
    cwd: string,
    modelSelection: ProviderSession['modelSelection'],
  ): Promise<ProviderSession> {
    const providerInstanceId = thread.providerInstanceId!;
    return this.sessions.ensureReady({
      threadId: thread.id,
      providerInstanceId,
      cwd,
      runtimeMode: thread.runtimeMode,
      autoAcceptPermissions: thread.autoAcceptPermissions,
      modelSelection,
    });
  }

  /** Converts one native transcript into deterministic Message and Activity projections. */
  private async projectProviderHistory(
    instanceId: string,
    nativeSessionId: string,
    threadId: ThreadId,
    transcript: NativeHistoryTranscript,
  ): Promise<{
    messages: Array<{ nativeKey: string; value: ChatMessage }>;
    activities: Array<{ nativeKeys: string[]; value: ChatActivity }>;
  }> {
    const turnIds = new Map<string, TurnId>();
    const turnByItemKey = new Map<string, TurnId>();
    let inferredTurnKey: string | undefined;
    const orderedItems = [
      ...transcript.messages.map((value) => ({
        key: value.key,
        nativeTurnId: value.nativeTurnId,
        sourceOrdinal: value.sourceOrdinal,
        startsTurn: value.role === 'user',
      })),
      ...transcript.activities.map((value) => ({
        key: value.key,
        nativeTurnId: value.nativeTurnId,
        sourceOrdinal: value.sourceOrdinal,
        startsTurn: false,
      })),
    ].sort(
      (left, right) =>
        left.sourceOrdinal - right.sourceOrdinal || left.key.localeCompare(right.key),
    );
    for (const item of orderedItems) {
      if (item.startsTurn) inferredTurnKey = `message:${item.key}`;
      const nativeTurnKey = item.nativeTurnId || inferredTurnKey;
      if (!nativeTurnKey) continue;
      let turnId = turnIds.get(nativeTurnKey);
      if (!turnId) {
        const observedTurnId = item.nativeTurnId
          ? this.storage.getProviderTurnIdByNativeTurn(threadId, item.nativeTurnId)
          : undefined;
        turnId =
          observedTurnId ??
          TurnIdSchema.parse(
            this.historyProjectionId(instanceId, nativeSessionId, 'turn', nativeTurnKey),
          );
        turnIds.set(nativeTurnKey, turnId);
      }
      turnByItemKey.set(item.key, turnId);
    }
    const messages = await Promise.all(
      transcript.messages.map(async (message) => {
        const mappedId = this.storage.getProviderHistoryProjection?.(
          instanceId,
          nativeSessionId,
          message.key,
          'message',
        );
        const existing = mappedId
          ? this.storage.getChatMessage(ChatMessageIdSchema.parse(mappedId))
          : undefined;
        const existingImages = existing?.document?.images ?? [];
        const imageResults =
          existingImages.length > 0 || !this.attachments
            ? []
            : await Promise.allSettled(
                (message.images ?? []).map((image) =>
                  this.attachments!.import(threadId, image.name, image.data),
                ),
              );
        const images =
          existingImages.length > 0
            ? existingImages
            : imageResults.flatMap((result) =>
                result.status === 'fulfilled' ? [result.value] : [],
              );
        return {
          nativeKey: message.key,
          value: ChatMessageSchema.parse({
            id: ChatMessageIdSchema.parse(
              this.historyProjectionId(instanceId, nativeSessionId, 'message', message.key),
            ),
            threadId,
            ...(turnByItemKey.get(message.key) ? { turnId: turnByItemKey.get(message.key) } : {}),
            ordinal: message.sourceOrdinal,
            role: message.role,
            stream: message.stream ?? 'assistant',
            content: message.content.slice(0, 4 * 1024 * 1024),
            ...(message.proposedPlan
              ? { proposedPlan: true, interactionMode: 'plan' as const }
              : {}),
            ...(message.providerRefs?.itemId ? { itemId: message.providerRefs.itemId } : {}),
            ...(message.providerRefs?.blockId ? { blockId: message.providerRefs.blockId } : {}),
            ...(images.length > 0 ? { document: { version: 1, contexts: [], images } } : {}),
            status: 'done',
            createdAt: message.createdAt,
            updatedAt: message.updatedAt ?? message.createdAt,
          }),
        };
      }),
    );
    const activities = this.coalesceHistoryActivities(transcript.activities, turnByItemKey).map(
      ({ keys, activity }) => {
        const turnId = turnByItemKey.get(activity.key);
        const projectionKey =
          activity.kind === 'tool' && activity.toolCallId
            ? `${turnId ?? 'session'}:${activity.toolCallId}`
            : activity.key;
        const value = ChatActivitySchema.parse({
          id: this.historyProjectionId(instanceId, nativeSessionId, 'activity', projectionKey),
          threadId,
          ...(turnId ? { turnId } : {}),
          ordinal: activity.sourceOrdinal,
          kind: activity.kind,
          eventType: `history.${activity.kind}`,
          status: activity.status,
          title: activity.title.slice(0, 512),
          detail: activity.detail?.slice(0, CHAT_ACTIVITY_DETAIL_MAX_LENGTH),
          payload: activity.payload ?? {},
          ...(activity.steps?.length ? { steps: activity.steps } : {}),
          ...(activity.providerRefs?.itemId ? { itemId: activity.providerRefs.itemId } : {}),
          ...(activity.toolCallId ? { toolCallId: activity.toolCallId } : {}),
          createdAt: activity.createdAt,
          updatedAt: activity.createdAt,
        });
        return { nativeKeys: keys, value };
      },
    );
    return { messages, activities };
  }

  /** Encodes only the native identifier; file locators never cross the Runtime boundary. */
  private encodeHistoryKey(session: NativeHistorySession): string {
    return Buffer.from(JSON.stringify({ id: session.nativeSessionId }), 'utf8').toString(
      'base64url',
    );
  }

  /** Validates a Renderer-returned session key before any Provider access. */
  private decodeHistoryKey(sessionKey: string): NativeHistorySession {
    try {
      const value = JSON.parse(Buffer.from(sessionKey, 'base64url').toString('utf8')) as {
        id?: unknown;
      };
      if (typeof value.id !== 'string' || !value.id) throw new Error('missing id');
      const epoch = new Date(0).toISOString();
      return {
        nativeSessionId: value.id,
        title: '',
        createdAt: epoch,
        updatedAt: epoch,
        messageCount: 0,
      };
    } catch {
      throw new HearthRuntimeError(
        'PROVIDER_HISTORY_KEY_INVALID',
        'The selected Agent session is no longer valid.',
      );
    }
  }

  /** Resolves the native model when available and otherwise selects this Provider's default model. */
  private historyModelSelection(
    instanceId: string,
    nativeModel?: string,
  ): NonNullable<ProviderSession['modelSelection']> {
    const entry = this.providers
      .listSettings()
      .find(({ config }) => config.instanceId === instanceId);
    const availableModels =
      entry?.snapshot?.models.filter(({ availability }) => availability === 'available') ?? [];
    const model =
      availableModels.find(({ id }) => id === nativeModel)?.id ??
      availableModels.find(({ isDefault }) => isDefault)?.id ??
      availableModels[0]?.id;
    if (!model)
      throw new HearthRuntimeError(
        'PROVIDER_MODEL_NOT_FOUND',
        'The Agent has no model available for this conversation.',
      );
    return ModelSelectionSchema.parse({ instanceId, model, options: {} });
  }

  /** Produces deterministic projection identifiers for idempotent transcript synchronization. */
  private historyProjectionId(
    instanceId: string,
    nativeSessionId: string,
    kind: string,
    key: string,
  ): string {
    return `history:${createHash('sha256').update(`${instanceId}\0${nativeSessionId}\0${kind}\0${key}`).digest('hex')}`;
  }

  /** Correlates tool calls and results while retaining every native item mapping. */
  private coalesceHistoryActivities(
    activities: NativeHistoryActivity[],
    turnByItemKey: ReadonlyMap<string, TurnId>,
  ): Array<{ keys: string[]; activity: NativeHistoryActivity }> {
    const result: Array<{ keys: string[]; activity: NativeHistoryActivity }> = [];
    const tools = new Map<string, { keys: string[]; activity: NativeHistoryActivity }>();
    for (const activity of activities) {
      if (activity.kind !== 'tool' || !activity.toolCallId) {
        result.push({ keys: [activity.key], activity });
        continue;
      }
      const identity = `${turnByItemKey.get(activity.key) ?? 'session'}:${activity.toolCallId}`;
      const existing = tools.get(identity);
      if (!existing) {
        const entry = { keys: [activity.key], activity };
        tools.set(identity, entry);
        result.push(entry);
        continue;
      }
      existing.keys.push(activity.key);
      const earlierTool = ProviderToolActivityPayloadSchema.safeParse(existing.activity.payload);
      const laterTool = ProviderToolActivityPayloadSchema.safeParse(activity.payload);
      const mergedPayload =
        earlierTool.success && laterTool.success
          ? ProviderToolActivityPayloadSchema.parse({
              ...earlierTool.data,
              ...laterTool.data,
              toolName: earlierTool.data.toolName,
              itemType: earlierTool.data.itemType,
              action: earlierTool.data.action,
              title: earlierTool.data.title ?? laterTool.data.title,
              input: earlierTool.data.input ?? laterTool.data.input,
              result: laterTool.data.result ?? earlierTool.data.result,
              outputDelta:
                [earlierTool.data.outputDelta, laterTool.data.outputDelta]
                  .filter(Boolean)
                  .join('\n') || undefined,
              changedFiles: [
                ...new Set([
                  ...(earlierTool.data.changedFiles ?? []),
                  ...(laterTool.data.changedFiles ?? []),
                ]),
              ],
              status:
                earlierTool.data.status === 'failed' || laterTool.data.status === 'failed'
                  ? 'failed'
                  : 'completed',
            })
          : { ...existing.activity.payload, ...activity.payload };
      existing.activity = {
        ...existing.activity,
        title:
          existing.activity.title === 'Tool activity' ? activity.title : existing.activity.title,
        detail: [existing.activity.detail, activity.detail].filter(Boolean).join('\n') || undefined,
        status:
          existing.activity.status === 'failed' || activity.status === 'failed' ? 'failed' : 'done',
        payload: mergedPayload,
      };
    }
    return result;
  }

  /** Normalizes native titles to the Thread display contract. */
  private historyTitle(title: string): string {
    const normalized = title.replace(/\s+/gu, ' ').trim() || 'Imported Chat';
    if (normalized.length <= 160) return normalized;
    const end = isHighSurrogate(normalized.charCodeAt(159)) ? 159 : 160;
    return normalized.slice(0, end);
  }

  /** Produces compact preview text bounded by the transport contract's UTF-16 limit. */
  private historyPreviewText(content: string): string {
    const normalized = content.replace(/\s+/gu, ' ').trim();
    if (normalized.length <= 2_000) return normalized;
    const end = isHighSurrogate(normalized.charCodeAt(1_999)) ? 1_999 : 2_000;
    return normalized.slice(0, end);
  }

  /** Atomically creates one durable Thread and the only Tab initially bound to it. */
  createTab(input: ChatTabCreateInput, sessions: SessionSnapshotStore): ChatTabCreateResult {
    const thread = this.buildThread(input);
    const current = sessions.getWorkspace(input.workspaceId);
    if (current.tabs.some(({ id }) => id === input.tabId)) {
      throw new HearthRuntimeError(
        'WORKSPACE_TAB_ALREADY_EXISTS',
        `Tab ${input.tabId} already exists.`,
      );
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
      throw new HearthRuntimeError(
        'WORKSPACE_TAB_GROUP_NOT_FOUND',
        'The selected Tab Group is unavailable.',
      );
    }
    const workspaceSession = WorkspaceSessionSchema.parse(
      input.openMode === 'preview'
        ? insertWorkspacePreviewTab(current, tab, input.targetGroupId)
        : insertWorkspaceTab(current, tab, input.targetGroupId),
    );
    this.storage.createChatThreadWithWorkspaceSession(thread, workspaceSession);
    sessions.adoptPersistedWorkspace(workspaceSession);
    this.publish(thread);
    return {
      workspaceSession,
      snapshot: {
        snapshotSequence: this.storage.getChatThreadSequence(thread.id),
        thread,
        messages: [],
        activities: [],
      },
    };
  }

  /** Moves one unsent local Chat while preserving its stable Thread and Tab identities. */
  moveEmptyTab(
    input: ChatEmptyTabMoveInput,
    sessions: SessionSnapshotStore,
  ): Promise<ChatEmptyTabMoveResult> {
    return this.enqueue(input.threadId, async () => {
      const snapshot = this.get(input.threadId);
      const thread = snapshot.thread;
      if (thread.workspaceId === input.targetWorkspaceId)
        throw new HearthRuntimeError(
          'CHAT_MOVE_TARGET_UNCHANGED',
          'The Chat already belongs to the selected Workspace.',
        );
      if (
        thread.archivedAt ||
        thread.archiveOperation ||
        thread.messageCount !== 0 ||
        thread.configurationLocked ||
        thread.status !== 'idle' ||
        thread.activeTurnId ||
        thread.latestTurn ||
        snapshot.messages.length > 0 ||
        snapshot.activities.length > 0 ||
        this.storage.getSession(thread.id) ||
        this.storage.listChatCheckpoints(thread.id).length > 0
      ) {
        throw new HearthRuntimeError(
          'CHAT_MOVE_NOT_EMPTY',
          'Only an unsent local Chat can move to another Workspace.',
        );
      }
      const document = thread.draftDocument;
      if (
        document &&
        (document.contexts.length > 0 ||
          (document.inlineReferences?.ranges.length ?? 0) > 0 ||
          document.sourcePlan ||
          document.nativeCommand ||
          Object.keys(document.interactions ?? {}).length > 0)
      ) {
        throw new HearthRuntimeError(
          'CHAT_MOVE_CONTEXT_BOUND',
          'Remove Workspace context before moving this Chat.',
        );
      }
      const targetWorkspace = this.storage.getWorkspace(input.targetWorkspaceId);
      if (!targetWorkspace || targetWorkspace.availability !== 'available')
        throw new HearthRuntimeError(
          'WORKSPACE_NOT_AVAILABLE',
          'The selected Workspace is unavailable.',
        );

      const sourceWorkspaceSession = sessions.getWorkspace(thread.workspaceId);
      const sourceTab = sourceWorkspaceSession.tabs.find(
        (candidate) => candidate.id === input.tabId,
      );
      if (
        !sourceTab ||
        sourceTab.kind !== 'chat' ||
        sourceTab.status !== 'ready' ||
        sourceTab.threadId !== thread.id ||
        sourceTab.workspaceId !== thread.workspaceId
      ) {
        throw new HearthRuntimeError(
          'CHAT_MOVE_SOURCE_MISMATCH',
          'The Chat tab no longer belongs to its source Workspace.',
        );
      }
      const targetCurrent = sessions.getWorkspace(input.targetWorkspaceId);
      if (!targetCurrent.tabGroups.some((group) => group.id === input.targetGroupId))
        throw new HearthRuntimeError(
          'WORKSPACE_TAB_GROUP_NOT_FOUND',
          'The selected Tab Group is unavailable.',
        );
      if (targetCurrent.tabs.some((candidate) => candidate.id === sourceTab.id))
        throw new HearthRuntimeError(
          'WORKSPACE_TAB_ALREADY_EXISTS',
          'The Tab identifier is already used in the target Workspace.',
        );

      const sourceWasPreview = sourceWorkspaceSession.tabGroups.some(
        (group) => group.previewTabId === sourceTab.id,
      );
      const sourceNext = removeWorkspaceTabFromSession(sourceWorkspaceSession, sourceTab.id);
      if (!sourceNext)
        throw new HearthRuntimeError(
          'CHAT_MOVE_SOURCE_MISMATCH',
          'The Chat tab is unavailable in its source Workspace.',
        );
      const movedTab = ChatTabSchema.parse({ ...sourceTab, workspaceId: input.targetWorkspaceId });
      const targetGroup = targetCurrent.tabGroups.find(
        (group) => group.id === input.targetGroupId,
      )!;
      const replacedTargetTabId = sourceWasPreview
        ? (targetGroup.previewTabId ?? undefined)
        : undefined;
      const targetNext = sourceWasPreview
        ? insertWorkspacePreviewTab(targetCurrent, movedTab, input.targetGroupId)
        : insertWorkspaceTab(targetCurrent, movedTab, input.targetGroupId);
      const updatedAt = new Date().toISOString();
      const movedThread = ChatThreadSchema.parse({
        ...thread,
        workspaceId: input.targetWorkspaceId,
        updatedAt,
      });

      this.storage.moveEmptyChatThreadWithWorkspaceSessions(movedThread, sourceNext, targetNext);
      sessions.adoptPersistedWorkspace(sourceNext);
      sessions.adoptPersistedWorkspace(targetNext);
      this.publish(movedThread);
      return {
        sourceWorkspaceSession: sourceNext,
        targetWorkspaceSession: targetNext,
        snapshot: this.get(movedThread.id),
        ...(replacedTargetTabId ? { replacedTargetTabId } : {}),
      };
    });
  }

  /** Restores a view of a durable Thread, reusing an existing binding when available. */
  async openTab(
    input: ChatTabOpenInput,
    sessions: SessionSnapshotStore,
  ): Promise<ChatTabCreateResult> {
    const snapshot = this.get(input.threadId);
    if (snapshot.thread.workspaceId !== input.workspaceId)
      throw new HearthRuntimeError(
        'CHAT_WORKSPACE_MISMATCH',
        'The conversation belongs to another Workspace.',
      );
    const current = sessions.getWorkspace(input.workspaceId);
    const existing = current.tabs.find(
      (tab) => tab.kind === 'chat' && tab.threadId === input.threadId,
    );
    if (existing) return { workspaceSession: current, snapshot };
    if (!current.tabGroups.some((group) => group.id === input.targetGroupId))
      throw new HearthRuntimeError(
        'WORKSPACE_TAB_GROUP_NOT_FOUND',
        'The selected Tab Group is unavailable.',
      );
    if (current.tabs.some((tab) => tab.id === input.tabId))
      throw new HearthRuntimeError(
        'WORKSPACE_TAB_ALREADY_EXISTS',
        'The Tab identifier is already used.',
      );
    const tab = ChatTabSchema.parse({
      id: input.tabId,
      kind: 'chat',
      status: 'ready',
      title: snapshot.thread.title,
      workspaceId: input.workspaceId,
      threadId: input.threadId,
      createdAt: new Date().toISOString(),
    });
    const workspaceSession = WorkspaceSessionSchema.parse(
      input.openMode === 'preview'
        ? insertWorkspacePreviewTab(current, tab, input.targetGroupId)
        : insertWorkspaceTab(current, tab, input.targetGroupId),
    );
    sessions.updateWorkspace(workspaceSession);
    return { workspaceSession, snapshot };
  }

  /** Builds and validates an initial Thread without mutating persistence. */
  private buildThread(input: ChatThreadCreateInput): ChatThread {
    const workspace = this.storage.getWorkspace(input.workspaceId);
    if (!workspace || workspace.availability !== 'available')
      throw new HearthRuntimeError(
        'WORKSPACE_NOT_AVAILABLE',
        'The selected Workspace is unavailable.',
      );
    const selection =
      input.providerInstanceId && input.modelId
        ? this.resolveModelSelection(
            input.providerInstanceId,
            input.modelId,
            input.modelOptions ?? {},
            true,
          )
        : this.providers.resolveDefaultChatSelection();
    const provider = selection
      ? this.providers.list().find((candidate) => candidate.instanceId === selection.instanceId)
      : undefined;
    const requestedRuntimeMode = input.runtimeMode;
    const runtimeMode =
      requestedRuntimeMode === 'provider-default' ||
      !provider?.runtimeModes?.includes(requestedRuntimeMode)
        ? (provider?.defaultRuntimeMode ?? 'provider-default')
        : requestedRuntimeMode;
    const interactionMode =
      input.interactionMode === 'plan' && provider?.supportsPlan !== true
        ? 'default'
        : input.interactionMode;
    const autoAcceptPermissions =
      input.autoAcceptPermissions === true && provider?.supportsAutoAcceptPermissions === true;
    const now = new Date().toISOString();
    const thread = ChatThreadSchema.parse({
      id: ThreadIdSchema.parse(randomUUID()),
      workspaceId: input.workspaceId,
      title: 'New Chat',
      providerInstanceId: selection?.instanceId ?? null,
      modelId: selection?.model ?? null,
      modelOptions: selection?.options ?? {},
      runtimeMode,
      interactionMode,
      autoAcceptPermissions,
      messageCount: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      nextOrdinal: 0,
      draft: '',
      createdAt: now,
      updatedAt: now,
    });
    return thread;
  }

  get(
    threadId: ThreadId,
    page?: Pick<ChatThreadReadInput, 'turnLimit' | 'beforeCursor' | 'beforeActivityCursor'>,
  ): ChatThreadSnapshot {
    const snapshot = this.storage.getChatSnapshot(threadId, {
      turnLimit: page?.turnLimit ?? DEFAULT_CHAT_TURN_LIMIT,
      ...(page?.beforeCursor ? { beforeCursor: page.beforeCursor } : {}),
      ...(page?.beforeActivityCursor ? { beforeActivityCursor: page.beforeActivityCursor } : {}),
    });
    if (!snapshot)
      throw new HearthRuntimeError('CHAT_THREAD_NOT_FOUND', `Thread ${threadId} does not exist.`);
    if (this.checkpoints) {
      const checkpoints = this.storage.listChatCheckpoints(threadId);
      const available = new Set(
        checkpoints
          .filter((point) => point.after && !point.overlapped)
          .map((point) => point.messageId),
      );
      snapshot.messages = snapshot.messages.map((message) => ({
        ...message,
        canRevert: available.has(message.id),
      }));
      const messages = new Map(snapshot.messages.map((message) => [message.id, message]));
      snapshot.turnFileChanges = checkpoints
        .flatMap((checkpoint) => {
          const user =
            messages.get(checkpoint.messageId) ?? this.storage.getChatMessage(checkpoint.messageId);
          if (!user?.turnId || !checkpoint.files?.length) return [];
          const assistant = snapshot.messages.findLast(
            (message) =>
              message.turnId === user.turnId &&
              message.role === 'assistant' &&
              message.stream === 'assistant',
          );
          return [
            ChatTurnFileSummarySchema.parse({
              turnId: user.turnId,
              messageId: user.id,
              ...(assistant ? { assistantMessageId: assistant.id } : {}),
              source: 'checkpoint',
              files: checkpoint.files,
            }),
          ];
        })
        .slice(-100);
    }
    if ((this.attachments || this.checkpoints) && snapshot.thread.providerInstanceId) {
      const provider = this.providers
        .list()
        .find((item) => item.instanceId === snapshot.thread.providerInstanceId);
      snapshot.capabilities = {
        images: Boolean(provider && this.attachments),
        plan: provider?.supportsPlan === true,
        skills: provider?.kind === 'codex' || provider?.kind === 'pi',
        commands: Boolean(provider && provider.kind !== 'codex'),
        compact: Boolean(provider?.capabilities?.features?.includes('session.compact')),
        revert: Boolean(provider && this.checkpoints),
        mcp:
          provider?.capabilities?.provider !== 'pi' &&
          Boolean(provider?.capabilities?.features?.includes('mcp.status')),
      };
    }
    if (
      !snapshot.thread.composerBlock &&
      ['failed', 'recovery-failed'].includes(snapshot.thread.status)
    ) {
      const lastError = snapshot.activities.findLast((activity) => activity.kind === 'error');
      if (
        isChatWriterConflict(this.storage.getSession(threadId)?.lastError) ||
        isChatWriterConflict(lastError?.detail)
      )
        snapshot.thread = { ...snapshot.thread, composerBlock: 'active-writer' };
    }
    snapshot.activePlan = this.storage.getChatPlan?.(threadId);
    snapshot.pendingInteractions = this.storage
      .listPendingChatActivities(threadId)
      .filter((activity) => activity.kind === 'approval' || activity.kind === 'user-input')
      .map((activity) => ({
        ...activity,
        interaction:
          activity.interaction ??
          projectChatInteraction({
            eventId: activity.id,
            type: activity.kind === 'approval' ? 'approval.requested' : 'userInput.requested',
            createdAt: activity.createdAt,
            payload: activity.payload,
          }),
      }));
    const checkpointTurns = new Set(snapshot.turnFileChanges?.map(({ turnId }) => turnId) ?? []);
    const providerFiles = new Map<TurnId, Map<string, { activityId?: string; diff?: string }>>();
    const workspacePath = this.storage.getWorkspace?.(snapshot.thread.workspaceId)?.path;
    for (const activity of snapshot.activities ?? []) {
      if (!activity.turnId || checkpointTurns.has(activity.turnId)) continue;
      const tool = ProviderToolActivityPayloadSchema.safeParse(activity.payload);
      if (!tool.success || !tool.data.changedFiles?.length) continue;
      const patches = new Map(
        providerFilePatches(tool.data, workspacePath).map((patch) => [patch.path, patch.diff]),
      );
      for (const filePath of tool.data.changedFiles) {
        const relativePath = normalizeProviderChangedFilePath(workspacePath, filePath);
        if (!relativePath) continue;
        const files =
          providerFiles.get(activity.turnId) ??
          new Map<string, { activityId?: string; diff?: string }>();
        const diff = patches.get(relativePath);
        const existing = files.get(relativePath);
        if (diff) {
          files.set(relativePath, {
            activityId: existing?.activityId ?? activity.id,
            diff: [existing?.diff, diff].filter(Boolean).join('\n'),
          });
        } else if (!existing) {
          files.set(relativePath, {});
        }
        providerFiles.set(activity.turnId, files);
      }
    }
    for (const [turnId, files] of providerFiles) {
      const assistant = snapshot.messages.findLast(
        (message) =>
          message.turnId === turnId &&
          message.role === 'assistant' &&
          message.stream === 'assistant',
      );
      snapshot.turnFileChanges = [
        ...(snapshot.turnFileChanges ?? []),
        ChatTurnFileSummarySchema.parse({
          turnId,
          ...(assistant ? { assistantMessageId: assistant.id } : {}),
          source: 'provider',
          files: [...files]
            .sort(([left], [right]) => left.localeCompare(right))
            .map(([path, file]) => {
              const stats = file.diff ? summarizeProviderPatch(file.diff) : undefined;
              return {
                path,
                kind: file.diff ? providerPatchKind(file.diff) : 'modified',
                additions: stats?.additions ?? null,
                deletions: stats?.deletions ?? null,
                ...(file.activityId ? { activityId: file.activityId } : {}),
              };
            }),
        }),
      ].slice(-100);
    }
    return snapshot;
  }

  /** Reads a durable Turn checkpoint through the existing read-only Diff surface. */
  checkpointDiff(
    workspaceId: WorkspaceId,
    source: Extract<GitDiffSource, { kind: 'chat-checkpoint' }>,
  ): Promise<GitDiffResult> {
    if (!this.checkpoints)
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_UNAVAILABLE',
        'File checkpoints are unavailable.',
      );
    return this.checkpoints.diff(
      workspaceId,
      source.threadId,
      source.messageId,
      source.path,
      source.previousPath,
    );
  }

  /** Reads one immutable Provider patch through the shared Diff Editor surface. */
  activityDiff(
    workspaceId: WorkspaceId,
    source: Extract<GitDiffSource, { kind: 'chat-activity' }>,
  ): GitDiffResult {
    const thread = this.storage.getChatThread(source.threadId);
    const workspace = this.storage.getWorkspace(workspaceId);
    const activity = this.storage.getChatActivity(source.activityId);
    if (
      !thread ||
      thread.workspaceId !== workspaceId ||
      !workspace ||
      activity?.threadId !== source.threadId
    )
      throw new HearthRuntimeError(
        'CHAT_ACTIVITY_DIFF_UNAVAILABLE',
        'The selected Agent file change is unavailable.',
      );
    const activities = activity.turnId
      ? this.storage.listChatTurnActivities(source.threadId, activity.turnId)
      : [activity];
    const patch = activities
      .flatMap((candidate) => {
        const tool = ProviderToolActivityPayloadSchema.safeParse(candidate.payload);
        return tool.success ? providerFilePatches(tool.data, workspace.path) : [];
      })
      .filter(({ path }) => path === source.path)
      .map(({ diff }) => diff)
      .join('\n');
    return GitDiffResultSchema.parse({
      path: source.path,
      state: patch ? 'patch' : 'missing',
      ...(patch ? { patch } : {}),
    });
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
    const providerKindById = new Map(
      this.providers.listSettings().map((entry) => [entry.config.instanceId, entry.config.kind]),
    );
    return workspaces.flatMap((workspace) =>
      this.storage.listChatThreads(workspace.workspaceId).flatMap((thread) => {
        if (thread.archivedAt) return [];
        const tab = workspace.tabs.find(
          (candidate) => candidate.kind === 'chat' && candidate.threadId === thread.id,
        );
        if (!tab && thread.messageCount === 0) return [];
        const pending = this.storage.listPendingChatActivities(
          thread.id,
          thread.activeTurnId ?? undefined,
        );
        const session = this.storage.getSession(thread.id);
        const planReady =
          thread.interactionMode === 'plan' &&
          thread.latestTurn?.state === 'done' &&
          this.storage.hasCompletedChatPlan(thread.id, thread.latestTurn.turnId);
        return [
          this.projectAgentSummary(
            {
              thread,
              session,
              providerKind: thread.providerInstanceId
                ? (providerKindById.get(thread.providerInstanceId) ?? null)
                : null,
              permission: pending.some((item) => item.kind === 'approval'),
              input: pending.some((item) => item.kind === 'user-input'),
              planReady,
              lastResponseAt: this.storage.getLatestChatAssistantResponseAt(thread.id) ?? null,
              sortAt:
                this.storage.getLatestChatUserMessageAt(thread.id) ??
                thread.updatedAt ??
                thread.createdAt,
            },
            workspace,
          ),
        ];
      }),
    );
  }

  /** Projects one hydrated navigation row without further SQLite reads. */
  projectAgentSummary(row: ChatNavigationRow, workspace: WorkspaceSession): WorkspaceAgentSummary {
    const { thread, session } = row;
    const tab = workspace.tabs.find(
      (candidate) => candidate.kind === 'chat' && candidate.threadId === thread.id,
    );
    const planReady =
      row.planReady && thread.interactionMode === 'plan' && thread.latestTurn?.state === 'done';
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
      sortAt: row.sortAt,
      canArchive:
        thread.messageCount > 0 &&
        !thread.activeTurnId &&
        thread.status !== 'running' &&
        session?.status !== 'starting' &&
        !(session?.status === 'running' && session.activeTurnId) &&
        !row.permission &&
        !row.input,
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
      sequence: this.storage.getChatThreadSequence(thread.id),
    };
  }

  updateConfiguration(input: ChatThreadConfigurationInput): ChatThreadSnapshot {
    const current = this.requireActiveThread(input.threadId);
    const requestedOptions = input.modelOptions ?? current.modelOptions;
    const sameSelection =
      current.providerInstanceId === input.providerInstanceId &&
      current.modelId === input.modelId &&
      modelOptionsEqual(current.modelOptions, requestedOptions);
    const selection = sameSelection
      ? {
          instanceId: input.providerInstanceId,
          model: input.modelId,
          options: current.modelOptions,
        }
      : this.resolveModelSelection(input.providerInstanceId, input.modelId, requestedOptions, true);
    const provider = this.providers
      .list()
      .find((candidate) => candidate.instanceId === selection.instanceId);
    const requestedRuntimeMode = input.runtimeMode ?? current.runtimeMode;
    const runtimeMode =
      requestedRuntimeMode === 'provider-default' ||
      !provider?.runtimeModes?.includes(requestedRuntimeMode)
        ? (provider?.defaultRuntimeMode ?? 'provider-default')
        : requestedRuntimeMode;
    const requestedInteractionMode = input.interactionMode ?? current.interactionMode;
    const interactionMode =
      requestedInteractionMode === 'plan' && provider?.supportsPlan !== true
        ? 'default'
        : requestedInteractionMode;
    const autoAcceptPermissions =
      (input.autoAcceptPermissions ?? current.autoAcceptPermissions) === true &&
      provider?.supportsAutoAcceptPermissions === true;
    const thread = this.storage.updateChatThreadConfiguration(input.threadId, {
      providerInstanceId: selection.instanceId,
      modelId: selection.model,
      modelOptions: selection.options ?? {},
      runtimeMode,
      interactionMode,
      autoAcceptPermissions,
    });
    this.publish(thread);
    return this.get(thread.id);
  }

  updateDraft(input: ChatDraftUpdateInput): ChatThreadSnapshot {
    const thread = this.storage.updateChatDraft(
      input.threadId,
      input.expectedDraftRevision,
      input.draft,
      input.document,
    );
    this.publish(thread);
    return this.get(thread.id);
  }

  send(input: ChatSendInput): Promise<ChatTurnStartResult> {
    const previous = this.storage.getChatCommandReceipt?.(input.commandId);
    if (previous) {
      if (previous.threadId !== input.threadId)
        return Promise.reject(
          new HearthRuntimeError(
            'CHAT_COMMAND_ID_CONFLICT',
            'The command identifier is already owned by another Thread.',
          ),
        );
      return Promise.resolve({ commandId: previous.commandId, sequence: previous.sequence });
    }
    const planId = input.document?.sourcePlan?.messageId;
    if (planId && this.planExecutions.has(planId))
      return Promise.reject(
        new HearthRuntimeError('CHAT_PLAN_BUSY', 'This plan is already being submitted.'),
      );
    if (planId) this.planExecutions.add(planId);
    return this.enqueue(input.threadId, async () => {
      const binding = this.storage.getProviderHistoryBinding?.(input.threadId);
      if (binding && binding.activatedAt === null)
        await this.synchronizeImportedProviderHistory(input.threadId, true);
      return this.enqueueCommand(() => this.acceptTurn(input));
    }).catch((error) => {
      if (planId) this.planExecutions.delete(planId);
      throw error;
    });
  }

  /** Resolves trusted Composer resources and conversation-owned images through Runtime. */
  async action(threadId: ThreadId, input: ChatAction): Promise<ChatActionResult> {
    const thread = this.requireActiveThread(threadId);
    if (input.action === 'session.compact')
      return this.enqueue(threadId, async () => {
        const current = this.requireActiveThread(threadId);
        if (current.status === 'running' || this.compactions.has(threadId))
          throw new HearthRuntimeError(
            'COMPACTION_ALREADY_ACTIVE',
            'Wait for the active task before compacting context.',
          );
        if (!current.providerInstanceId || !current.modelId)
          throw new HearthRuntimeError(
            'CHAT_THREAD_CONFIGURATION_REQUIRED',
            'Select a Provider and model before compacting context.',
          );
        if (current.messageCount === 0)
          throw new HearthRuntimeError(
            'COMPACTION_UNAVAILABLE',
            'There is no conversation context to compact.',
          );
        const workspace = this.storage.getWorkspace(current.workspaceId);
        if (!workspace || workspace.availability !== 'available')
          throw new HearthRuntimeError(
            'WORKSPACE_NOT_AVAILABLE',
            'The selected Workspace is unavailable.',
          );
        const adapter = this.providers.get(current.providerInstanceId);
        if (!adapter.capabilities.features.includes('session.compact') || !adapter.compact)
          throw new HearthRuntimeError(
            'COMPACTION_UNSUPPORTED',
            'This Provider does not support manual context compaction.',
          );
        const selection = this.resolveModelSelection(
          current.providerInstanceId,
          current.modelId,
          current.modelOptions,
          false,
        );
        await this.ensureProviderSession(current, workspace.path, selection);
        const ready = this.get(threadId).thread;
        const createdAt = new Date().toISOString();
        const activityId = `compaction:${threadId}:${randomUUID()}`;
        const next = ChatThreadSchema.parse({
          ...ready,
          status: 'running',
          activeTurnId: null,
          nextOrdinal: ready.nextOrdinal + 1,
          updatedAt: createdAt,
        });
        const activity = ChatActivitySchema.parse({
          id: activityId,
          threadId,
          ordinal: ready.nextOrdinal,
          kind: 'compaction',
          eventType: 'context.compaction.started',
          status: 'running',
          title: 'Compacting context',
          payload: { trigger: 'manual' },
          createdAt,
          updatedAt: createdAt,
        });
        this.storage.saveChatActivityProjection(next, activity, activityId);
        this.publish(next, 'immediate', { activities: [activity] });
        const operation = { activityId, cancelled: false, promise: Promise.resolve() };
        operation.promise = adapter.compact({ threadId });
        this.compactions.set(threadId, operation);
        void operation.promise
          .then(() => this.settleCompaction(threadId, activityId, 'done'))
          .catch((error: unknown) =>
            this.settleCompaction(
              threadId,
              activityId,
              operation.cancelled ? 'resolved' : 'failed',
              operation.cancelled
                ? undefined
                : error instanceof Error
                  ? error.message
                  : String(error),
            ),
          );
        return { action: 'session.compact', status: 'accepted' };
      });
    if (input.action === 'session.retry')
      return this.enqueue(threadId, async () => {
        const current = this.get(threadId).thread;
        if (current.composerBlock !== 'active-writer' || current.status === 'running')
          throw new HearthRuntimeError(
            'CHAT_RETRY_UNAVAILABLE',
            'This conversation is not waiting for writer access.',
          );
        try {
          const workspace = this.storage.getWorkspace(current.workspaceId);
          if (!workspace || !current.providerInstanceId || !current.modelId)
            throw new HearthRuntimeError(
              'CHAT_THREAD_CONFIGURATION_REQUIRED',
              'Select a Provider and model before retrying.',
            );
          const selection = this.resolveModelSelection(
            current.providerInstanceId,
            current.modelId,
            current.modelOptions,
            false,
          );
          await this.ensureProviderSession(current, workspace.path, selection);
          const latest = this.storage.getChatThread(threadId)!;
          this.publish(
            this.storage.saveChatThread({
              ...latest,
              composerBlock: undefined,
              status: 'idle',
              activeTurnId: null,
            }),
          );
        } catch (error) {
          const latest = this.storage.getChatThread(threadId)!;
          this.publish(this.storage.saveChatThread({ ...latest, composerBlock: 'active-writer' }));
          if (isChatWriterConflict(error)) return { action: 'session.retry', status: 'blocked' };
          throw error;
        }
        return { action: 'session.retry', status: 'ready' };
      });
    if (input.action === 'plan.dismiss')
      return this.enqueue(threadId, async () => {
        const current = this.requireActiveThread(threadId);
        const messageId = ChatMessageIdSchema.parse(input.messageId);
        if (current.status === 'running')
          throw new HearthRuntimeError(
            'TURN_ALREADY_ACTIVE',
            'Stop the current turn before dismissing its plan.',
          );
        if (current.dismissedPlanMessageIds?.includes(messageId)) {
          return { action: 'plan.dismiss', sequence: this.storage.getChatThreadSequence(threadId) };
        }
        const plan = this.storage.getChatPlan(threadId);
        if (plan?.id !== messageId)
          throw new HearthRuntimeError(
            'CHAT_PLAN_UNAVAILABLE',
            'This plan is no longer available.',
          );
        const next = this.storage.saveChatThread(
          ChatThreadSchema.parse({
            ...current,
            dismissedPlanMessageIds: [...(current.dismissedPlanMessageIds ?? []), plan.id].slice(
              -100,
            ),
            updatedAt: new Date().toISOString(),
          }),
        );
        this.publish(next);
        return { action: 'plan.dismiss', sequence: this.storage.getChatThreadSequence(threadId) };
      });
    if (input.action === 'revert.preview' || input.action === 'revert.execute')
      return this.enqueue(threadId, async () => {
        if (this.revertingWorkspaces.has(thread.workspaceId))
          throw new HearthRuntimeError('CHAT_REVERT_BUSY', 'Another rollback is in progress.');
        this.revertingWorkspaces.add(thread.workspaceId);
        try {
          return await this.revert(threadId, input);
        } finally {
          this.revertingWorkspaces.delete(thread.workspaceId);
        }
      });
    if (input.action === 'image.import' || input.action === 'image.read') {
      if (!this.attachments)
        throw new HearthRuntimeError('CHAT_IMAGES_UNAVAILABLE', 'Image storage is unavailable.');
      return input.action === 'image.import'
        ? {
            action: input.action,
            image: await this.attachments.import(threadId, input.name, input.data),
          }
        : { action: input.action, image: await this.attachments.read(threadId, input.id) };
    }
    const workspace = this.storage.getWorkspace(thread.workspaceId);
    if (input.action === 'files.search') {
      if (!workspace || workspace.availability !== 'available')
        throw new HearthRuntimeError(
          'WORKSPACE_NOT_AVAILABLE',
          'The selected Workspace is unavailable.',
        );
      const entries = await searchChatFiles(workspace.path, input.query);
      return { action: 'files.search', paths: entries.map(({ path }) => path), entries };
    }
    if (input.action === 'mcp.status') {
      if (!thread.providerInstanceId) return { action: 'mcp.status', servers: [] };
      const adapter = this.providers.get(thread.providerInstanceId);
      if (!adapter.hasSession(threadId)) return { action: 'mcp.status', servers: [] };
      return {
        action: 'mcp.status',
        servers: normalizeMcpStatus(await adapter.mcpStatus?.(threadId)),
      };
    }
    if (!workspace || !thread.providerInstanceId || !thread.modelId)
      return { action: 'resources', resources: [] };
    const adapter = this.providers.get(thread.providerInstanceId);
    let value: unknown;
    if (adapter.discoverResources)
      value = await adapter.discoverResources(workspace.path, new AbortController().signal);
    else if (!adapter.hasSession(threadId)) return { action: 'resources', resources: [] };
    else if (adapter.kind === 'codex')
      value = await this.providers.getCodex(thread.providerInstanceId).listSkills({ threadId });
    else if (adapter.kind === 'claude')
      value = await this.providers.getClaude(thread.providerInstanceId).commands(threadId);
    else if (adapter.kind === 'opencode')
      value = await this.providers.getOpenCode(thread.providerInstanceId).listCommands(threadId);
    else value = this.providers.getPi(thread.providerInstanceId).listCommands(threadId);
    const resources: ChatResource[] = [];
    const collect = (candidate: unknown, kind: ChatResource['kind']): void => {
      if (Array.isArray(candidate)) {
        for (const item of candidate) collect(item, kind);
        return;
      }
      if (!candidate || typeof candidate !== 'object') return;
      const record = candidate as Record<string, unknown>;
      if (typeof record.name === 'string')
        resources.push({
          kind:
            record.kind === 'skill' || record.kind === 'command' || record.kind === 'agent'
              ? record.kind
              : kind,
          name: record.name,
          description: typeof record.description === 'string' ? record.description : '',
        });
      else
        for (const [key, item] of Object.entries(record))
          collect(item, key === 'skills' ? 'skill' : kind);
    };
    collect(value, adapter.kind === 'codex' ? 'skill' : 'command');
    return { action: 'resources', resources };
  }

  /** Imports Main-selected native paths without exposing them to the sandboxed Renderer. */
  async importAttachments(threadId: ThreadId, paths: readonly string[], imageCapacity: number) {
    this.requireActiveThread(threadId);
    if (!this.attachments)
      throw new HearthRuntimeError(
        'CHAT_ATTACHMENTS_UNAVAILABLE',
        'Attachment storage is unavailable.',
      );
    return this.attachments.importPaths(threadId, paths, imageCapacity);
  }

  /** Coordinates a confirmed rollback and preserves its recovery record across partial failures. */
  private async revert(
    threadId: ThreadId,
    input: Extract<ChatAction, { action: 'revert.preview' | 'revert.execute' }>,
  ): Promise<ChatActionResult> {
    const thread = this.requireActiveThread(threadId);
    const workspace = this.storage.getWorkspace(thread.workspaceId);
    if (!workspace || !this.checkpoints)
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_UNAVAILABLE',
        'File checkpoints are unavailable.',
      );
    const threads = this.storage.listChatThreads(thread.workspaceId);
    if (threads.some((item) => item.status === 'running'))
      throw new HearthRuntimeError(
        'CHAT_REVERT_BUSY',
        'Stop running conversations in this Workspace before reverting.',
      );
    if (this.storage.getChatCheckpoint(input.messageId)?.threadId !== threadId)
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_UNAVAILABLE',
        'This conversation does not own the checkpoint.',
      );
    if (
      this.storage.latestIncompleteChatCheckpointOrdinal(threadId) >=
      this.storage.getChatCheckpoint(input.messageId)!.ordinal
    )
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_UNAVAILABLE',
        'The selected history includes a turn without a complete checkpoint.',
      );
    await Promise.all(threads.map((item) => this.checkpointFinishes.get(item.id)));
    const preview = await this.checkpoints.preview(
      input.messageId as ChatMessageId,
      workspace.path,
    );
    const persisted = this.storage.getWorkspaceSession(thread.workspaceId);
    const dirty =
      persisted?.tabs
        .filter((tab) => 'dirtyDraftContent' in tab && tab.dirtyDraftContent !== undefined)
        .map((tab) => tab.title) ?? [];
    const conflicts = [...preview.conflicts, ...dirty];
    if (input.action === 'revert.preview')
      return {
        action: input.action,
        paths: preview.paths,
        conflicts,
        basedOnSequence: this.storage.getChatThreadSequence(threadId),
      };
    if (input.basedOnSequence !== this.storage.getChatThreadSequence(threadId))
      throw new HearthRuntimeError(
        'CHAT_THREAD_CHANGED',
        'The conversation changed. Review the rollback again.',
      );
    if (conflicts.length)
      throw new HearthRuntimeError(
        'CHAT_REVERT_CONFLICT',
        `Resolve modified files before reverting: ${conflicts.join(', ')}`,
      );
    const checkpoint = preview.checkpoint;
    try {
      if (!checkpoint.operation)
        throw new HearthRuntimeError(
          'CHAT_REVERT_NOT_PREPARED',
          'The rollback preview is unavailable.',
        );
      this.storage.saveChatCheckpoint(checkpoint);
      const session = this.storage.getSession(threadId);
      if (!session)
        throw new HearthRuntimeError(
          'SESSION_NOT_READY',
          'Restore the Provider session before reverting.',
        );
      const adapter = this.providers.get(session.providerInstanceId);
      if (!adapter.restoreHistory)
        throw new HearthRuntimeError(
          'CHAT_REVERT_UNSUPPORTED',
          'This Provider cannot restore a conversation checkpoint.',
        );
      if (checkpoint.operation.phase === 'prepared') {
        const restored = await adapter.restoreHistory(threadId, checkpoint.native);
        this.storage.saveSession({ ...restored, activeTurnId: undefined, status: 'ready' });
        checkpoint.operation.phase = 'native-done';
        this.storage.saveChatCheckpoint(checkpoint);
      }
      await this.checkpoints.restoreFiles(workspace.path, checkpoint);
      const retiredCheckpoints = this.storage
        .listChatCheckpoints(threadId)
        .filter((item) => item.ordinal >= checkpoint.ordinal);
      const next = this.storage.completeChatRevert(checkpoint);
      await this.checkpoints.release(retiredCheckpoints, workspace.path).catch(() => undefined);
      this.completions.delete(threadId);
      this.publish(next, 'immediate', { invalidate: true });
      this.events.publish({
        type: 'files.changed',
        eventId: randomUUID(),
        createdAt: new Date().toISOString(),
        workspaceId: thread.workspaceId,
        overflow: true,
        changes: [],
      });
      this.events.publish({
        type: 'git.changed',
        eventId: randomUUID(),
        createdAt: new Date().toISOString(),
        workspaceId: thread.workspaceId,
        origin: 'mutation',
      });
      return { action: input.action };
    } catch (error) {
      this.publish(
        this.storage.saveChatThread({ ...this.get(threadId).thread, status: 'recovery-failed' }),
      );
      throw error;
    }
  }

  /** Accepts a turn durably before starting any external work. */
  private acceptTurn(input: ChatSendInput): ChatTurnStartResult {
    const previous = this.storage.getChatCommandReceipt?.(input.commandId);
    if (previous) {
      if (previous.threadId !== input.threadId)
        throw new HearthRuntimeError(
          'CHAT_COMMAND_ID_CONFLICT',
          'The command identifier is already owned by another Thread.',
        );
      return { commandId: previous.commandId, sequence: previous.sequence };
    }
    const before = this.requireActiveThread(input.threadId);
    if (before.composerBlock)
      throw new HearthRuntimeError(
        'CHAT_WRITER_CONFLICT',
        'This conversation already has an active writer.',
        true,
      );
    if (
      this.revertingWorkspaces.has(before.workspaceId) ||
      this.storage
        .listChatCheckpoints?.()
        .some((point) => point.workspaceId === before.workspaceId && point.operation)
    )
      throw new HearthRuntimeError(
        'CHAT_REVERT_PENDING',
        'Complete the pending Workspace rollback before sending.',
      );
    if (
      this.storage
        .listPendingChatActivities(before.id)
        .some((activity) => activity.kind === 'approval' || activity.kind === 'user-input')
    )
      throw new HearthRuntimeError(
        'CHAT_REQUEST_PENDING',
        'Answer the pending request or stop the turn.',
      );
    if (before.status === 'running')
      throw new HearthRuntimeError(
        'TURN_ALREADY_ACTIVE',
        'Wait for the current turn or stop it before sending another message.',
      );
    if (input.document?.sourcePlan) {
      const source = this.storage.getChatMessage(
        ChatMessageIdSchema.parse(input.document.sourcePlan.messageId),
      );
      const owner = this.storage.getChatThread(
        ThreadIdSchema.parse(input.document.sourcePlan.threadId),
      );
      const markdown = source?.proposedPlan
        ? source.content.trim()
        : extractProposedPlan(source?.content ?? '');
      if (
        !source ||
        !owner ||
        source.threadId !== owner.id ||
        owner.workspaceId !== before.workspaceId ||
        owner.dismissedPlanMessageIds?.includes(source.id) ||
        (this.storage.getChatPlan?.(owner.id)?.id ?? source.id) !== source.id ||
        source.status !== 'done' ||
        source.interrupted ||
        !markdown ||
        owner.status === 'running' ||
        owner.implementedPlans?.some((plan) => plan.messageId === source.id)
      )
        throw new HearthRuntimeError(
          'CHAT_PLAN_UNAVAILABLE',
          'This plan is no longer available for execution.',
        );
      // Continuing the same Thread keeps the Plan in the live session's own history; only a fresh Thread needs the full markdown restated.
      input = {
        ...input,
        content:
          owner.id === before.id
            ? 'Proceed with the plan above.'
            : `Implement the following plan:\n\n${markdown}`,
      };
    }
    const content = [
      input.content,
      ...formatAgentContexts(input.document?.contexts ?? [], input.document?.images ?? []),
    ]
      .filter(Boolean)
      .join('\n\n');
    if (!content.trim() && !input.document?.images.length && !input.document?.files?.length)
      throw new HearthRuntimeError(
        'CHAT_MESSAGE_EMPTY',
        'Add text, context, or an image before sending.',
      );
    if (this.revertingWorkspaces.has(before.workspaceId))
      throw new HearthRuntimeError('CHAT_REVERT_BUSY', 'A Workspace rollback is in progress.');
    if (before.providerInstanceId && before.modelId)
      this.resolveModelSelection(
        before.providerInstanceId,
        before.modelId,
        before.modelOptions,
        false,
        true,
      );
    const message = ChatMessageSchema.parse({
      id: input.messageId,
      threadId: before.id,
      role: 'user',
      content: input.content,
      document: input.document,
      interactionMode: before.interactionMode,
      ordinal: before.nextOrdinal,
      status: 'done',
      createdAt: input.createdAt,
      updatedAt: input.createdAt,
    });
    const accepted = this.storage.acceptChatTurnCommand({
      commandId: input.commandId,
      messageEventId: randomUUID(),
      requestEventId: randomUUID(),
      message,
    });
    if (accepted.replayed)
      return { commandId: accepted.receipt.commandId, sequence: accepted.receipt.sequence };
    const thread = accepted.thread;
    if (this.checkpoints) {
      for (const other of this.storage.listChatThreads(before.workspaceId))
        if (other.id !== thread.id && other.status === 'running') {
          this.checkpointOverlaps.add(other.id);
          this.checkpointOverlaps.add(thread.id);
        }
    }
    this.publish(thread, 'immediate', { messages: [message] });
    this.enqueueProviderOperation(thread.id, () => this.runAcceptedTurn(input, message, content));
    return { commandId: accepted.receipt.commandId, sequence: accepted.receipt.sequence };
  }

  /** Dispatches an accepted turn while slow setup continues outside the command queue. */
  private async runAcceptedTurn(
    input: ChatSendInput,
    message: ChatMessage,
    content: string,
  ): Promise<void> {
    let thread = this.requireActiveThread(input.threadId);
    let checkpointWorkspacePath: string | undefined;
    try {
      const workspace = this.storage.getWorkspace(thread.workspaceId);
      if (!workspace || workspace.availability !== 'available')
        throw new HearthRuntimeError(
          'WORKSPACE_NOT_AVAILABLE',
          'The selected Workspace is unavailable.',
        );
      checkpointWorkspacePath = workspace.path;
      if (!thread.providerInstanceId || !thread.modelId)
        throw new HearthRuntimeError(
          'CHAT_THREAD_CONFIGURATION_REQUIRED',
          'Select a Provider and model before sending.',
        );
      const provider = this.providers
        .list()
        .find((candidate) => candidate.instanceId === thread.providerInstanceId);
      if (thread.interactionMode === 'plan' && provider?.supportsPlan !== true)
        throw new HearthRuntimeError(
          'PROVIDER_MODE_UNSUPPORTED',
          'The selected Provider does not support Plan mode.',
          false,
          provider?.kind,
        );
      const images = await Promise.all(
        (input.document?.images ?? []).map(async (image) => {
          if (!this.attachments)
            throw new HearthRuntimeError(
              'CHAT_IMAGES_UNAVAILABLE',
              'Image storage is unavailable.',
            );
          return this.attachments.read(input.threadId, image.id);
        }),
      );
      if (input.document?.files?.length && !this.attachments)
        throw new HearthRuntimeError(
          'CHAT_ATTACHMENTS_UNAVAILABLE',
          'Attachment storage is unavailable.',
        );
      const files = await this.attachments?.resolveFiles(
        input.threadId,
        input.document?.files ?? [],
      );
      const providerContent = [content, ...formatAgentFiles(files ?? [])]
        .filter(Boolean)
        .join('\n\n');
      const modelSelection = this.resolveModelSelection(
        thread.providerInstanceId,
        thread.modelId,
        thread.modelOptions,
        false,
        true,
      );
      await this.ensureProviderSession(thread, workspace.path, modelSelection);
      if (this.checkpoints) {
        const adapter = this.providers.get(thread.providerInstanceId);
        if (adapter.captureHistory) {
          this.startCheckpoint(thread, message, workspace.path, adapter);
        }
      }
      const result = await this.sessions.sendTurn({
        threadId: thread.id,
        input: providerContent,
        ...(input.document?.nativeCommand &&
        (input.content === `/${input.document.nativeCommand}` ||
          input.content.startsWith(`/${input.document.nativeCommand} `))
          ? { command: input.document.nativeCommand }
          : {}),
        ...(images.length ? { images } : {}),
        modelSelection,
        runtimeMode: thread.runtimeMode,
        interactionMode: thread.interactionMode,
        autoAcceptPermissions: thread.autoAcceptPermissions,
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
          updatedAt: startedAt,
        });
        this.storage.saveChatThread(thread);
        const assignedMessage = ChatMessageSchema.parse({ ...message, turnId: result.turnId });
        this.storage.saveChatMessageProjection(
          thread,
          assignedMessage,
          `${result.turnId}:user-message`,
          'message.turn-assigned',
        );
        this.publish(thread, 'immediate', { messages: [assignedMessage] });
      }
      if (input.document?.sourcePlan) {
        const source = this.storage.getChatThread(
          ThreadIdSchema.parse(input.document.sourcePlan.threadId),
        )!;
        this.publish(
          this.storage.saveChatThread({
            ...source,
            implementedPlans: [
              ...(source.implementedPlans ?? []),
              {
                messageId: input.document.sourcePlan.messageId,
                targetThreadId: thread.id,
                targetMessageId: input.messageId,
              },
            ],
          }),
        );
      }
    } catch (error) {
      const current = this.get(thread.id).thread;
      const completedAt = new Date().toISOString();
      const failed = ChatThreadSchema.parse({
        ...current,
        ...(isChatWriterConflict(error) ? { composerBlock: 'active-writer' } : {}),
        status: current.status === 'recovery-failed' ? 'recovery-failed' : 'failed',
        activeTurnId: null,
        latestTurn: current.latestTurn
          ? { ...current.latestTurn, state: 'failed', completedAt }
          : null,
        updatedAt: completedAt,
      });
      this.storage.saveChatThread(failed);
      const failedMessage = ChatMessageSchema.parse({
        ...message,
        status: 'failed',
        updatedAt: failed.updatedAt,
      });
      this.storage.saveChatMessageProjection(failed, failedMessage, randomUUID(), 'message.failed');
      this.publish(failed, 'immediate', { messages: [failedMessage] });
      if (this.checkpoints && checkpointWorkspacePath) {
        const completion = (this.checkpointBegins.get(message.id) ?? Promise.resolve())
          .then(() => this.checkpoints!.finish(message.id, checkpointWorkspacePath!))
          .catch(() => undefined);
        this.checkpointFinishes.set(thread.id, completion);
        void completion.finally(() => {
          this.pendingCheckpointNativeTurns.delete(thread.id);
          if (this.checkpointFinishes.get(thread.id) === completion)
            this.checkpointFinishes.delete(thread.id);
        });
      }
    } finally {
      const planId = input.document?.sourcePlan?.messageId;
      if (planId) this.planExecutions.delete(planId);
    }
  }

  /** Captures rollback state without delaying Provider dispatch. */
  private startCheckpoint(
    thread: ChatThread,
    message: ChatMessage,
    cwd: string,
    adapter: ReturnType<ProviderRegistry['get']>,
  ): void {
    if (!this.checkpoints || !adapter.captureHistory) return;
    const operation = (async () => {
      try {
        const native = await adapter.captureHistory!(thread.id);
        await this.checkpoints!.begin(
          {
            messageId: message.id,
            threadId: thread.id,
            workspaceId: thread.workspaceId,
            ordinal: message.ordinal,
            native,
          },
          cwd,
        );
        const beforeTurnId = this.pendingCheckpointNativeTurns.get(thread.id);
        const checkpoint = this.storage.getChatCheckpoint(message.id);
        if (beforeTurnId && checkpoint) {
          this.storage.saveChatCheckpoint({ ...checkpoint, native: { beforeTurnId } });
          this.pendingCheckpointNativeTurns.delete(thread.id);
        }
      } catch (error) {
        this.applyActivity(this.get(thread.id).thread, {
          type: 'runtime.warning',
          eventId: randomUUID(),
          createdAt: new Date().toISOString(),
          threadId: thread.id,
          providerInstanceId: thread.providerInstanceId!,
          provider: adapter.kind,
          payload: {
            message: `File checkpoint unavailable: ${error instanceof Error ? error.message : String(error)}`,
          },
        });
      }
    })();
    this.checkpointBegins.set(message.id, operation);
    void operation
      .finally(() => {
        if (this.checkpointBegins.get(message.id) === operation)
          this.checkpointBegins.delete(message.id);
      })
      .catch(() => undefined);
  }

  async interrupt(threadId: ThreadId): Promise<ChatThreadSnapshot> {
    const current = this.get(threadId).thread;
    const compaction = this.compactions.get(threadId);
    if (compaction) {
      compaction.cancelled = true;
      const adapter = current.providerInstanceId
        ? this.providers.get(current.providerInstanceId)
        : undefined;
      await adapter?.cancelCompaction?.(threadId);
      this.settleCompaction(threadId, compaction.activityId, 'resolved');
      return this.get(threadId);
    }
    if (current.status === 'running')
      await this.sessions.interrupt(threadId, current.activeTurnId ?? undefined);
    this.settleInterruptedThread(
      threadId,
      current.activeTurnId ?? undefined,
      new Date().toISOString(),
      randomUUID(),
    );
    return this.get(threadId);
  }

  private settleCompaction(
    threadId: ThreadId,
    activityId: string,
    status: 'done' | 'failed' | 'resolved',
    detail?: string,
    stale = false,
  ): void {
    const operation = this.compactions.get(threadId);
    if (!stale && (!operation || operation.activityId !== activityId)) return;
    this.compactions.delete(threadId);
    const existing = this.storage.getChatActivity(activityId);
    const current = this.storage.getChatThread(threadId);
    if (!existing || !current) return;
    const updatedAt = new Date().toISOString();
    const next = ChatThreadSchema.parse({
      ...current,
      status: status === 'resolved' ? 'interrupted' : 'idle',
      activeTurnId: null,
      updatedAt,
    });
    const activity = ChatActivitySchema.parse({
      ...existing,
      eventType: status === 'done' ? 'context.compaction.completed' : 'context.compaction.failed',
      status,
      title:
        status === 'done'
          ? 'Context compacted'
          : status === 'resolved'
            ? 'Context compaction stopped'
            : 'Context compaction failed',
      ...(detail ? { detail } : {}),
      updatedAt,
    });
    this.storage.saveChatActivityProjection(next, activity, `${activityId}:${status}`);
    this.publish(next, 'immediate', { activities: [activity] });
  }

  async respondApproval(input: ApprovalResponseInput): Promise<ChatThreadSnapshot> {
    const pending = this.storage
      .listPendingChatActivities(input.threadId)
      .find((activity) => activity.requestId === input.requestId && activity.kind === 'approval');
    if (!pending)
      throw new HearthRuntimeError('APPROVAL_NOT_FOUND', 'This request is no longer active.');
    if (
      pending.interaction?.options &&
      !pending.interaction.options.some((option) => option.id === input.decision)
    )
      throw new HearthRuntimeError('APPROVAL_DECISION_INVALID', 'This option is unavailable.');
    const session = this.requireSession(input.threadId);
    if (session.provider === 'codex')
      await this.providers.getCodex(session.providerInstanceId).respondApproval(input);
    else if (session.provider === 'claude')
      await this.providers.getClaude(session.providerInstanceId).respondPermission(input);
    else if (session.provider === 'opencode')
      await this.providers.getOpenCode(session.providerInstanceId).respondPermission(input);
    else
      throw new HearthRuntimeError(
        'CHAT_INTERACTION_UNSUPPORTED',
        'This Provider cannot respond to tool approvals.',
      );
    return this.get(input.threadId);
  }

  async respondUserInput(input: UserInputResponse): Promise<ChatThreadSnapshot> {
    const pending = this.storage
      .listPendingChatActivities(input.threadId)
      .find((activity) => activity.requestId === input.requestId && activity.kind === 'user-input');
    if (!pending)
      throw new HearthRuntimeError('USER_INPUT_NOT_FOUND', 'This request is no longer active.');
    for (const question of pending.interaction?.questions ?? []) {
      const answer = input.answers[question.id];
      if (!answer?.length && question.required === false) continue;
      if (
        !answer?.length ||
        answer.some((value) => !value.trim()) ||
        (!question.multiple && answer.length > 1) ||
        (question.allowCustom === false &&
          answer.some((value) => !question.options?.some((option) => option.value === value)))
      )
        throw new HearthRuntimeError(
          'CHAT_ANSWER_INVALID',
          'Answer every question using the available choices.',
        );
    }
    // Validate display metadata against the exact response sent to the provider.
    for (const [id, detail] of Object.entries(input.answerDetails ?? {})) {
      const question = pending.interaction?.questions?.find((question) => question.id === id);
      const values = detail.custom?.trim() ? [detail.custom.trim()] : detail.selected;
      if (
        !question ||
        JSON.stringify(values) !== JSON.stringify(input.answers[id] ?? []) ||
        detail.selected.some(
          (value) => !question.options?.some((option) => option.value === value),
        ) ||
        (Boolean(detail.custom?.trim()) &&
          (question.allowCustom === false || detail.selected.length > 0))
      ) {
        throw new HearthRuntimeError(
          'CHAT_ANSWER_INVALID',
          'Answer display details do not match the submitted response.',
        );
      }
    }
    const providerInput = {
      threadId: input.threadId,
      requestId: input.requestId,
      answers: input.answers,
    };
    const session = this.requireSession(input.threadId);
    if (session.provider === 'codex')
      await this.providers.getCodex(session.providerInstanceId).respondUserInput(providerInput);
    else if (session.provider === 'claude')
      await this.providers.getClaude(session.providerInstanceId).respondUserInput(providerInput);
    else if (session.provider === 'opencode')
      await this.providers.getOpenCode(session.providerInstanceId).respondQuestion(providerInput);
    else if (session.provider === 'pi') {
      const activity = this.storage
        .listPendingChatActivities(input.threadId)
        .find((activity) => activity.requestId === input.requestId);
      if (!activity)
        throw new HearthRuntimeError('USER_INPUT_NOT_FOUND', 'This request is no longer active.');
      const answer = Object.values(input.answers)[0]?.[0];
      this.providers.getPi(session.providerInstanceId).respondExtensionUi({
        threadId: input.threadId,
        requestId: input.requestId,
        value: activity.payload.operation === 'confirm' ? answer === 'true' : answer,
      });
      this.applyProviderEvent({
        eventId: randomUUID(),
        type: 'userInput.resolved',
        threadId: input.threadId,
        requestId: input.requestId,
        createdAt: new Date().toISOString(),
        payload: { answers: input.answers },
      });
    } else
      throw new HearthRuntimeError(
        'CHAT_INTERACTION_UNSUPPORTED',
        'This Provider cannot respond to structured questions.',
      );
    // Only successful submissions acquire answer metadata; later native echoes retain it.
    this.applyProviderEvent({
      eventId: randomUUID(),
      type: 'userInput.resolved',
      threadId: input.threadId,
      requestId: input.requestId,
      createdAt: new Date().toISOString(),
      payload: {
        answers: input.answers,
        ...(input.answerDetails ? { answerDetails: input.answerDetails } : {}),
      },
    });
    return this.get(input.threadId);
  }

  close(): void {
    this.flushContent();
    this.unsubscribe();
  }

  private flushContent(threadId?: ThreadId, turnId?: ProviderRuntimeEvent['turnId']): void {
    if (threadId) {
      clearTimeout(this.contentFlushTimers.get(threadId));
      this.contentFlushTimers.delete(threadId);
    } else {
      for (const timer of this.contentFlushTimers.values()) clearTimeout(timer);
      this.contentFlushTimers.clear();
    }
    for (const event of this.contentBuffer.drain(threadId, turnId)) {
      const thread = event.threadId ? this.storage.getChatThread(event.threadId) : undefined;
      if (thread) this.applyContentDelta(thread, event);
    }
  }

  private scheduleContentFlush(threadId: ThreadId): void {
    if (this.contentFlushTimers.has(threadId)) return;
    const timer = setTimeout(() => {
      this.contentFlushTimers.delete(threadId);
      this.flushContent(threadId);
    }, CHAT_CONTENT_FLUSH_INTERVAL_MS);
    this.contentFlushTimers.set(threadId, timer);
  }

  private applyBufferedContent(events: readonly BufferedContentEvent[]): void {
    for (const event of events) {
      const thread = event.threadId ? this.storage.getChatThread(event.threadId) : undefined;
      if (thread) this.applyContentDelta(thread, event);
    }
  }

  private applyProviderEvent(event: ProviderRuntimeEvent): void {
    if (!event.threadId || this.storage.hasChatEvent?.(event.eventId)) return;
    if (event.type === 'claude.task.updated' || event.type === 'claude.subagent.updated') {
      const native =
        event.payload.message && typeof event.payload.message === 'object'
          ? (event.payload.message as Record<string, unknown>)
          : event.payload;
      const toolCallId = native.task_id ?? native.taskId ?? native.tool_use_id ?? native.agentId;
      if (typeof toolCallId === 'string')
        event = {
          ...event,
          type: 'item.updated',
          itemId: toolCallId,
          payload: {
            toolName: 'agent',
            toolCallId,
            itemType: 'subagent',
            action: 'tool',
            title: typeof native.description === 'string' ? native.description : 'Agent',
            detail: typeof native.summary === 'string' ? native.summary : undefined,
            status:
              native.status === 'failed'
                ? 'failed'
                : native.status === 'completed' || native.subtype === 'task_notification'
                  ? 'completed'
                  : 'inProgress',
          },
        };
    }
    if (!event.threadId) return;
    let current = this.storage.getChatThread(event.threadId);
    if (!current) return;
    if (event.turnId && current.retiredTurnIds?.includes(event.turnId)) return;
    // Late events from a previous turn must not replace the active turn or its requests.
    if (
      event.turnId &&
      current.activeTurnId &&
      event.turnId !== current.activeTurnId &&
      event.type !== 'turn.started'
    )
      return;
    if (
      event.type === 'runtime.error' &&
      isChatWriterConflict(chatNotificationDetail(event.payload))
    ) {
      this.applyTurnState(current, { ...event, type: 'turn.failed' });
      return;
    }
    const usage = projectChatUsage(event);
    if (usage) {
      this.publish(
        this.storage.saveChatThread({
          ...current,
          usage: mergeChatUsage(current.usage, usage, current.modelId),
        }),
      );
      return;
    }
    if (event.type === 'thread.metadata.updated') {
      const title =
        !current.manualTitle && typeof event.payload.title === 'string'
          ? Array.from(event.payload.title.replace(/\s+/gu, ' ').trim()).slice(0, 80).join('')
          : undefined;
      const modelId =
        typeof event.payload.modelId === 'string' && event.payload.modelId.trim()
          ? event.payload.modelId
          : undefined;
      if ((!title || title === current.title) && (!modelId || modelId === current.modelId)) return;
      const next = this.storage.saveChatThread({
        ...current,
        ...(title ? { title } : {}),
        ...(modelId ? { modelId } : {}),
      });
      this.publish(next);
      return;
    }
    if (event.type === 'turn.started' && event.turnId) {
      if (this.checkpoints && event.provider === 'codex' && event.providerRefs?.turnId) {
        const checkpoint = this.storage
          .listChatCheckpoints(current.id)
          .findLast((point) => !point.after && point.native.beforeTurnId === null);
        if (checkpoint)
          this.storage.saveChatCheckpoint({
            ...checkpoint,
            native: { beforeTurnId: event.providerRefs.turnId },
          });
        else this.pendingCheckpointNativeTurns.set(current.id, event.providerRefs.turnId);
      }
      this.applyTurnStarted(
        current,
        event as ProviderRuntimeEvent & { turnId: NonNullable<ProviderRuntimeEvent['turnId']> },
      );
      return;
    }
    if (
      ['content.delta', 'content.completed', 'plan.delta', 'plan.completed'].includes(event.type) &&
      event.turnId &&
      typeof event.payload.delta === 'string'
    ) {
      const result = this.contentBuffer.accept(event as BufferedContentEvent);
      this.applyBufferedContent(result.events);
      if (result.pending) this.scheduleContentFlush(current.id);
      return;
    }
    if (
      event.type === 'turn.completed' ||
      event.type === 'turn.interrupted' ||
      event.type === 'turn.failed' ||
      event.type === 'thread.recovery.failed'
    ) {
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
    if (CONTENT_FLUSH_ACTIVITY_TYPES.has(event.type)) {
      this.flushContent(current.id, event.turnId);
      current = this.storage.getChatThread(current.id)!;
    }
    if (ACTIVITY_TYPES.has(event.type)) this.applyActivity(current, event);
  }

  /** Binds the latest pending user message to the Provider Turn before streamed output arrives. */
  private applyTurnStarted(
    thread: ChatThread,
    event: ProviderRuntimeEvent & { turnId: NonNullable<ProviderRuntimeEvent['turnId']> },
  ): void {
    this.completions.delete(thread.id);
    if (thread.activeTurnId === event.turnId && thread.latestTurn?.turnId === event.turnId) return;
    const snapshot = this.storage.getChatSnapshot(thread.id)!;
    const userMessage = snapshot.messages.findLast(
      (message) => message.role === 'user' && !message.turnId,
    );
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
      updatedAt: event.createdAt,
    });
    const assignedMessage = userMessage ? { ...userMessage, turnId: event.turnId } : undefined;
    if (assignedMessage) {
      this.storage.saveChatMessageProjection(
        next,
        assignedMessage,
        `${event.eventId}:user-message`,
        'message.turn-assigned',
      );
    } else {
      this.storage.saveChatThread(next);
    }
    this.publish(
      this.storage.getChatThread(thread.id)!,
      'immediate',
      assignedMessage ? { messages: [assignedMessage] } : undefined,
    );
  }

  private applyContentDelta(
    thread: ChatThread,
    event: ProviderRuntimeEvent & { turnId: NonNullable<ProviderRuntimeEvent['turnId']> },
  ): void {
    const stream = event.payload.stream === 'reasoning' ? 'reasoning' : 'assistant';
    const blockId =
      typeof event.payload.blockId === 'string' ? event.payload.blockId : (event.itemId ?? stream);
    const id = ChatMessageIdSchema.parse(`${event.turnId}:${stream}:${blockId}`);
    const existing = this.storage.getChatMessage(id);
    const complete = event.type.endsWith('.completed');
    const plan = event.type.startsWith('plan.');
    const delta = typeof event.payload.delta === 'string' ? event.payload.delta : '';
    const lastContentAt = delta.length > 0 ? event.createdAt : existing?.lastContentAt;
    const message = ChatMessageSchema.parse(
      existing
        ? {
            ...existing,
            content: complete ? delta || existing.content : `${existing.content}${delta}`,
            proposedPlan: plan || existing.proposedPlan,
            phase: event.payload.phase ?? existing.phase,
            status: complete ? 'done' : 'streaming',
            updatedAt: event.createdAt,
            ...(lastContentAt ? { lastContentAt } : {}),
          }
        : {
            id,
            threadId: thread.id,
            turnId: event.turnId,
            role: 'assistant',
            stream,
            ...(event.itemId ? { itemId: event.itemId } : {}),
            blockId,
            ordinal: thread.nextOrdinal,
            content: delta,
            proposedPlan: plan,
            phase: event.payload.phase,
            status: complete ? 'done' : 'streaming',
            interactionMode: thread.interactionMode,
            createdAt: event.createdAt,
            updatedAt: event.createdAt,
            ...(lastContentAt ? { lastContentAt } : {}),
          },
    );
    const settled =
      thread.latestTurn?.turnId === event.turnId && thread.latestTurn.state !== 'running';
    if (settled) {
      message.status = thread.latestTurn?.state === 'failed' ? 'failed' : 'done';
      message.interrupted = thread.latestTurn?.state === 'interrupted';
    }
    const next = ChatThreadSchema.parse({
      ...thread,
      nextOrdinal: existing ? thread.nextOrdinal : thread.nextOrdinal + 1,
      status: settled ? thread.status : 'running',
      activeTurnId: settled ? thread.activeTurnId : event.turnId,
      latestTurn:
        thread.latestTurn?.turnId === event.turnId
          ? thread.latestTurn
          : {
              turnId: event.turnId,
              state: 'running',
              requestedAt: event.createdAt,
              startedAt: event.createdAt,
              completedAt: null,
              assistantMessageId: null,
            },
      updatedAt: event.createdAt,
    });
    this.storage.saveChatMessageProjection(next, message, event.eventId, event.type);
    this.publish(
      this.storage.getChatThread(thread.id)!,
      stream === 'reasoning' || !delta ? 'none' : 'response',
      { messages: [message] },
    );
  }

  private applyTurnState(thread: ChatThread, event: ProviderRuntimeEvent): void {
    this.flushContent(thread.id, event.turnId ?? thread.activeTurnId ?? undefined);
    this.contentBuffer.forget(thread.id, event.turnId ?? thread.activeTurnId ?? undefined);
    thread = this.storage.getChatThread(thread.id)!;
    const status =
      event.type === 'turn.completed'
        ? 'idle'
        : event.type === 'turn.interrupted'
          ? 'interrupted'
          : event.type === 'thread.recovery.failed'
            ? 'recovery-failed'
            : 'failed';
    const eventTurnId = event.turnId ?? thread.activeTurnId;
    if (event.type === 'turn.completed' && eventTurnId)
      this.completions.set(thread.id, `${eventTurnId}:${event.createdAt}`);
    else this.completions.delete(thread.id);
    const assistantMessageId = eventTurnId
      ? (this.storage
          .getChatSnapshot(thread.id)
          ?.messages.findLast(
            (message) =>
              message.turnId === eventTurnId &&
              message.role === 'assistant' &&
              message.stream === 'assistant',
          )?.id ?? null)
      : null;
    let next = ChatThreadSchema.parse({
      ...thread,
      ...(isChatWriterConflict(chatNotificationDetail(event.payload))
        ? { composerBlock: 'active-writer' }
        : {}),
      status,
      activeTurnId: null,
      latestTurn: eventTurnId
        ? {
            turnId: eventTurnId,
            state: status === 'idle' ? 'done' : status === 'interrupted' ? 'interrupted' : 'failed',
            requestedAt:
              thread.latestTurn?.turnId === eventTurnId
                ? thread.latestTurn.requestedAt
                : event.createdAt,
            startedAt:
              thread.latestTurn?.turnId === eventTurnId ? thread.latestTurn.startedAt : null,
            completedAt: event.createdAt,
            assistantMessageId,
          }
        : thread.latestTurn,
      updatedAt: event.createdAt,
    });
    const snapshot = this.storage.getChatSnapshot(thread.id)!;
    const updatedMessages: ChatMessage[] = [];
    const updatedActivities: ChatActivity[] = [];
    if (eventTurnId) {
      for (const message of snapshot.messages) {
        if (
          message.role === 'user' ||
          message.turnId !== eventTurnId ||
          (message.status !== 'streaming' &&
            !message.proposedPlan &&
            !extractProposedPlan(message.content))
        )
          continue;
        const failed = status === 'failed' || status === 'recovery-failed';
        const completed = ChatMessageSchema.parse({
          ...message,
          status: failed ? 'failed' : 'done',
          interrupted: status === 'interrupted',
          updatedAt: event.createdAt,
        });
        this.storage.saveChatMessageProjection(
          next,
          completed,
          `${event.eventId}:${message.id}`,
          event.type,
        );
        updatedMessages.push(completed);
        next = this.storage.getChatThread(thread.id)!;
      }
      for (const activity of this.storage.listPendingChatActivities(thread.id, eventTurnId)) {
        const completed = ChatActivitySchema.parse({
          ...activity,
          status: 'resolved',
          payload: { ...activity.payload, status: 'stopped' },
          updatedAt: event.createdAt,
        });
        this.storage.saveChatActivityProjection(
          next,
          completed,
          `${event.eventId}:settled:${activity.id}`,
        );
        updatedActivities.push(completed);
      }
    }
    this.storage.saveChatThread(next);
    if (status === 'failed' || status === 'recovery-failed') {
      updatedActivities.push(this.applyActivity(next, event, false));
      next = this.storage.getChatThread(thread.id)!;
    }
    if (this.checkpoints) {
      const message = eventTurnId
        ? snapshot.messages.findLast((item) => item.role === 'user' && item.turnId === eventTurnId)
        : undefined;
      const workspace = this.storage.getWorkspace(thread.workspaceId);
      if (message && workspace) {
        const completion = (this.checkpointBegins.get(message.id) ?? Promise.resolve())
          .then(() => this.checkpoints!.finish(message.id, workspace.path))
          .then(() => {
            this.pendingCheckpointNativeTurns.delete(thread.id);
            if (this.checkpointOverlaps.delete(thread.id)) {
              const checkpoint = this.storage.getChatCheckpoint(message.id);
              if (checkpoint) this.storage.saveChatCheckpoint({ ...checkpoint, overlapped: true });
            }
            const current = this.storage.getChatThread(thread.id);
            if (current) this.publish(this.storage.saveChatThread(current));
          })
          .catch(() => undefined);
        this.checkpointFinishes.set(thread.id, completion);
        void completion.finally(() => {
          if (this.checkpointFinishes.get(thread.id) === completion)
            this.checkpointFinishes.delete(thread.id);
        });
      }
    }
    this.publish(next, 'immediate', {
      messages: updatedMessages,
      activities: updatedActivities,
      turnFileChanges: this.get(thread.id).turnFileChanges ?? [],
    });
  }

  private applyActivity(
    thread: ChatThread,
    event: ProviderRuntimeEvent,
    publishUpdate = true,
  ): ChatActivity {
    const currentTool = ProviderToolActivityPayloadSchema.safeParse(event.payload);
    const rawIdentity = event.type.startsWith('context.compaction.')
      ? `${event.turnId ?? thread.id}:compaction`
      : event.type === 'codex.plan.updated' || event.type === 'opencode.todo.updated'
        ? `${event.turnId ?? thread.id}:plan`
        : (event.requestId ?? currentTool.data?.toolCallId ?? event.itemId ?? event.eventId);
    const identity = `${thread.id}:${event.requestId ? 'request' : (event.turnId ?? 'session')}:${rawIdentity}`;
    const legacy = this.storage.getChatActivity(rawIdentity);
    const existing =
      this.storage.getChatActivity(identity) ??
      (legacy?.threadId === thread.id ? legacy : undefined) ??
      (event.requestId
        ? this.storage
            .listPendingChatActivities(thread.id)
            .find((activity) => activity.requestId === event.requestId)
        : undefined);
    const payload = { ...(existing?.payload ?? {}), ...event.payload };
    const existingTool = existing
      ? ProviderToolActivityPayloadSchema.safeParse(existing.payload)
      : undefined;
    const changedFiles = [
      ...new Set([
        ...(existingTool?.success ? (existingTool.data.changedFiles ?? []) : []),
        ...(currentTool.success ? (currentTool.data.changedFiles ?? []) : []),
      ]),
    ];
    if (changedFiles.length > 0) payload.changedFiles = changedFiles;
    const normalizedTool = ProviderToolActivityPayloadSchema.safeParse(payload);
    const kind = normalizedTool.success ? 'tool' : activityKind(event.type);
    const nextStatus = normalizedTool.success
      ? normalizedActivityStatus(normalizedTool.data.status)
      : event.type === 'context.compaction.resolved'
        ? 'resolved'
        : event.type.endsWith('.resolved') || event.type.endsWith('.completed')
          ? 'done'
          : event.type.includes('failed') || kind === 'error'
            ? 'failed'
            : kind === 'warning' || kind === 'status' || kind === 'diff'
              ? 'done'
              : event.type.endsWith('.requested')
                ? 'pending'
                : 'running';
    // Later progress notifications cannot overwrite a stronger terminal outcome.
    const terminalRank = { pending: 0, running: 0, resolved: 1, done: 2, failed: 3 } as const;
    const status =
      existing && terminalRank[existing.status] > terminalRank[nextStatus]
        ? existing.status
        : nextStatus;
    const projectedInteraction = projectChatInteraction(event);
    const fileChangeApprovalDescription =
      event.type === 'approval.requested' &&
      event.payload.method === 'item/fileChange/requestApproval' &&
      event.itemId &&
      !projectedInteraction?.description
        ? describeFileChangeApproval(
            event.itemId,
            this.storage.listPendingChatActivities(thread.id, event.turnId),
            this.storage.getWorkspace?.(thread.workspaceId)?.path,
          )
        : undefined;
    const interaction = projectedInteraction
      ? {
          ...projectedInteraction,
          ...(fileChangeApprovalDescription ? { description: fileChangeApprovalDescription } : {}),
        }
      : existing?.interaction;
    if (
      payload.answers &&
      typeof payload.answers === 'object' &&
      interaction?.questions?.some((question) => question.secret)
    ) {
      const privateIds = new Set(
        interaction.questions.filter((question) => question.secret).map((question) => question.id),
      );
      payload.answers = Object.fromEntries(
        Object.entries(payload.answers).map(([id, answer]) => [
          id,
          privateIds.has(id) ? [] : answer,
        ]),
      );
    }
    const answerDetails =
      payload.answerDetails && typeof payload.answerDetails === 'object'
        ? Object.fromEntries(
            Object.entries(payload.answerDetails).filter(
              ([id]) =>
                !interaction?.questions?.some((question) => question.id === id && question.secret),
            ),
          )
        : existing?.answerDetails;
    if (answerDetails) payload.answerDetails = answerDetails;
    const detail = currentTool.success
      ? currentTool.data.outputDelta !== undefined
        ? `${existing?.detail ?? ''}${currentTool.data.outputDelta}`
        : (currentTool.data.detail ?? existing?.detail)
      : (interaction?.description ?? chatNotificationDetail(payload));
    if (detail && detail.length > CHAT_ACTIVITY_DETAIL_MAX_LENGTH) payload.detailTruncated = true;
    const activity = ChatActivitySchema.parse({
      id: existing?.id ?? identity,
      threadId: thread.id,
      ...((event.turnId ?? existing?.turnId) ? { turnId: event.turnId ?? existing?.turnId } : {}),
      ...((event.itemId ?? existing?.itemId) ? { itemId: event.itemId ?? existing?.itemId } : {}),
      ...(event.requestId ? { requestId: event.requestId } : {}),
      ...(normalizedTool.success && normalizedTool.data.toolCallId
        ? { toolCallId: normalizedTool.data.toolCallId }
        : {}),
      ordinal: existing?.ordinal ?? thread.nextOrdinal,
      kind,
      eventType: event.type,
      status,
      title: normalizedTool.success
        ? (normalizedTool.data.title ?? activityTitleForItem(normalizedTool.data.itemType))
        : (existing?.title ?? activityTitle(event.type, payload)),
      ...(detail ? { detail: detail.slice(-CHAT_ACTIVITY_DETAIL_MAX_LENGTH) } : {}),
      payload,
      interaction,
      answerDetails,
      steps: projectChatPlan(event) ?? existing?.steps,
      createdAt: existing?.createdAt ?? event.createdAt,
      updatedAt: event.createdAt,
    });
    const next = ChatThreadSchema.parse({
      ...thread,
      nextOrdinal: existing ? thread.nextOrdinal : thread.nextOrdinal + 1,
      updatedAt: event.createdAt,
    });
    this.storage.saveChatActivityProjection(next, activity, event.eventId);
    if (publishUpdate)
      this.publish(
        next,
        ['approval', 'user-input', 'plan'].includes(kind) && existing?.status !== status
          ? 'immediate'
          : 'none',
        { activities: [activity] },
      );
    return activity;
  }

  /** Settles Chat projections when recovery or a native Session exit interrupts a Turn. */
  private settleInterruptedThread(
    threadId: ThreadId,
    turnId: ProviderRuntimeEvent['turnId'],
    createdAt: string,
    eventId: string,
  ): void {
    this.flushContent(threadId, turnId);
    this.contentBuffer.forget(threadId, turnId);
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
            requestedAt:
              current.latestTurn?.turnId === turnId ? current.latestTurn.requestedAt : createdAt,
            startedAt: current.latestTurn?.turnId === turnId ? current.latestTurn.startedAt : null,
            completedAt: createdAt,
            assistantMessageId:
              current.latestTurn?.turnId === turnId ? current.latestTurn.assistantMessageId : null,
          }
        : current.latestTurn,
      updatedAt: createdAt,
    });
    const snapshot = this.storage.getChatSnapshot(threadId)!;
    const updatedMessages: ChatMessage[] = [];
    const updatedActivities: ChatActivity[] = [];
    if (turnId) {
      for (const message of snapshot.messages) {
        if (
          message.role === 'user' ||
          message.turnId !== turnId ||
          (message.status !== 'streaming' &&
            !message.proposedPlan &&
            !extractProposedPlan(message.content))
        )
          continue;
        const completed = ChatMessageSchema.parse({
          ...message,
          status: 'done',
          interrupted: true,
          updatedAt: createdAt,
        });
        this.storage.saveChatMessageProjection(
          next,
          completed,
          `${eventId}:message:${message.id}`,
          'turn.interrupted',
        );
        updatedMessages.push(completed);
        next = this.storage.getChatThread(threadId)!;
      }
      for (const activity of this.storage.listPendingChatActivities(threadId, turnId)) {
        const completed = ChatActivitySchema.parse({
          ...activity,
          status: 'failed',
          updatedAt: createdAt,
        });
        this.storage.saveChatActivityProjection(
          next,
          completed,
          `${eventId}:activity:${activity.id}`,
        );
        updatedActivities.push(completed);
        next = this.storage.getChatThread(threadId)!;
      }
    }
    this.storage.saveChatThread(next);
    this.publish(next, 'immediate', { messages: updatedMessages, activities: updatedActivities });
  }

  /** Validates one model and normalizes its effort against the current Provider catalog. */
  private resolveModelSelection(
    instanceId: ChatThreadConfigurationInput['providerInstanceId'],
    modelId: string,
    modelOptions: NonNullable<ChatThreadConfigurationInput['modelOptions']>,
    rejectUnsupportedEffort: boolean,
    requireReady = false,
  ) {
    const snapshot = this.providers.list().find((candidate) => candidate.instanceId === instanceId);
    if (!snapshot)
      throw new HearthRuntimeError(
        'PROVIDER_NOT_FOUND',
        `Provider instance ${instanceId} is unavailable.`,
      );
    if (requireReady && (snapshot.status !== 'ready' || snapshot.modelsStale))
      throw new HearthRuntimeError(
        'PROVIDER_NOT_READY',
        `Provider instance ${instanceId} has not completed a live model check.`,
      );
    const model = snapshot.models.find(
      (candidate) => candidate.id === modelId && candidate.availability !== 'unavailable',
    );
    if (!model) throw new HearthRuntimeError('MODEL_NOT_FOUND', `Model ${modelId} is unavailable.`);
    const selection = ModelSelectionSchema.parse({
      instanceId,
      model: modelId,
      ...(Object.keys(modelOptions).length > 0 ? { options: modelOptions } : {}),
    });
    const effort = getReasoningEffort(selection);
    if (rejectUnsupportedEffort && effort && !model.reasoningEfforts.includes(effort)) {
      throw new HearthRuntimeError(
        'MODEL_NOT_FOUND',
        `Reasoning effort ${effort} is unavailable for model ${modelId}.`,
      );
    }
    return normalizeModelSelection(selection, model);
  }

  private requireSession(threadId: ThreadId) {
    const session = this.storage.getSession(threadId);
    if (!session)
      throw new HearthRuntimeError(
        'SESSION_NOT_FOUND',
        `Thread ${threadId} has no Provider session.`,
      );
    return session;
  }

  private publish(
    thread: ChatThread,
    summaryChange: 'immediate' | 'response' | 'none' = 'immediate',
    patch?: {
      messages?: ChatMessage[];
      activities?: ChatActivity[];
      turnFileChanges?: ChatTurnFileSummary[];
      invalidate?: boolean;
    },
  ): void {
    this.events.publish({
      eventId: randomUUID(),
      type: 'chat.updated',
      createdAt: new Date().toISOString(),
      workspaceId: thread.workspaceId,
      threadId: thread.id,
      sequence: this.storage.getChatThreadSequence(thread.id),
      thread,
      ...patch,
      summaryChange,
    });
  }
}

function activityKind(type: string): ChatActivity['kind'] {
  if (type.startsWith('context.compaction.')) return 'compaction';
  if (type.startsWith('approval.')) return 'approval';
  if (type === 'pi.extensionUi.requested') return 'user-input';
  if (type.startsWith('userInput.') || type.includes('question')) return 'user-input';
  if (type.includes('plan') || type.includes('todo')) return 'plan';
  if (type.includes('diff') || type.includes('fileChange') || type.includes('files.'))
    return 'diff';
  if (type === 'runtime.warning') return 'warning';
  if (type === 'runtime.error' || type.includes('failed')) return 'error';
  if (
    type.startsWith('item.') ||
    type.includes('command') ||
    type.includes('task') ||
    type.includes('subagent')
  )
    return 'tool';
  return 'status';
}

function activityTitle(type: string, payload: Record<string, unknown>): string {
  const toolName = findNestedString(payload, ['toolName', 'tool', 'name']);
  if (toolName) return toolName;
  if (type === 'approval.requested') return 'Approval required';
  if (type === 'userInput.requested') return 'Input required';
  if (type === 'context.compaction.started') return 'Compacting context';
  if (type === 'context.compaction.completed') return 'Context compacted';
  if (type === 'context.compaction.failed') return 'Context compaction failed';
  if (type === 'context.compaction.resolved') return 'Context compaction stopped';
  if (type.includes('plan') || type.includes('todo')) return 'Plan updated';
  if (type.includes('diff') || type.includes('files.')) return 'Files changed';
  if (type === 'runtime.warning') return 'Warning';
  if (type === 'runtime.error' || type.includes('failed')) return 'Request failed';
  return type.replaceAll('.', ' ');
}

/** Maps transport lifecycle states onto persisted Chat activity states. */
function normalizedActivityStatus(
  status: 'inProgress' | 'completed' | 'failed' | 'declined' | 'stopped',
): ChatActivity['status'] {
  if (status === 'inProgress') return 'running';
  if (status === 'declined' || status === 'stopped') return 'resolved';
  return status === 'completed' ? 'done' : status;
}

/** Provides consistent concise labels without exposing Provider tool names. */
function activityTitleForItem(itemType: ProviderToolActivityPayload['itemType']): string {
  switch (itemType) {
    case 'command':
      return 'Ran command';
    case 'file-read':
      return 'Read file';
    case 'file-change':
      return 'Changed files';
    case 'search':
      return 'Searched files';
    case 'mcp':
      return 'Used MCP tool';
    case 'subagent':
      return 'Used agent';
    case 'web-search':
      return 'Searched the web';
    case 'image-view':
      return 'Viewed image';
    case 'plan':
      return 'Updated plan';
    case 'compaction':
      return 'Compacted context';
    default:
      return 'Used tool';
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
