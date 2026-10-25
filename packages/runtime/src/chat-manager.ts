import { setTimeout as waitForTitle } from 'node:timers/promises';
import type { ChatTitleGenerator } from './chat-title-generator.ts';
import { nativeSessionTitle } from './agent-session-title.ts';
import { openCodeSkillInstructions } from './providers/opencode.ts';
import type { TurnChangeCapture } from './turn-change-capture.ts';
import { createTwoFilesPatch } from 'diff';
import { quoteGitPatchPath } from './turn-patch-export.ts';
import {
  mergeTurnEvidence,
  reverseToolEdits,
  reverseFilePatch,
  splitTurnPatch,
} from './turn-diff-evidence.ts';
import type { StoredTurnDiff } from './turn-diff-store.ts';
import type {
  GitExportPatchInput,
  GitExportPatchResult,
  TurnChangesInput,
  TurnChangesResult,
  FileReadResult,
} from '@hearth/contracts';
import { chatVersions, resolveChatVersion } from './chat-versions.ts';
import {
  assertNativePrefix,
  branchImageDigest,
  chatUserGroups,
  nativeUserGroups,
  remapInheritedUserRefs,
} from './chat-branch-boundary.ts';
import type {
  ChatBranchInput,
  ChatVersionSelectInput,
  ChatEditDraftInput,
} from '@hearth/contracts';
import type { ChatAttachmentUploadInput } from '@hearth/contracts';
import { hasChatDraftContent } from '@hearth/core/chat-draft';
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
import { mergeChatUsage, projectChatUsage } from './chat-usage.ts';
import { projectChatPlan, projectClaudeTurnTasks, isChatTaskListEvent } from './chat-plan.ts';
import { invokedSkillNames, parseLeadingSlashCommand, searchChatFiles } from './chat-resources.ts';
import { formatChatSystemMessage } from './chat-system-message.ts';
import { collectNamedRecords } from './record-walker.ts';
import {
  CHAT_ACTIVITY_DETAIL_MAX_LENGTH,
  ChatActivitySchema,
  ChatAgentDescriptorSchema,
  ChatCommandIdSchema,
  ChatMessageIdSchema,
  ChatMessageSchema,
  ChatResourceSchema,
  GitDiffResultSchema,
  ModelSelectionSchema,
  ProviderAccountIdSchema,
  ProviderSessionSchema,
  ProviderToolActivityPayloadSchema,
  ChatTabSchema,
  ChatThreadSchema,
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
  type ChatAgentActionInput,
  type ChatAgentCreateInput,
  type ChatAgentDetailSnapshot,
  type ChatAgentPageOptions,
  type ChatAgentWatchInput,
  type ChatUpdatedEvent,
  type ChatAgentDescriptor,
  type ChatAgentPromptInput,
  type ChatMessageId,
  type ChatMessage,
  type ChatContext,
  type ChatFile,
  type ChatImage,
  type ChatDraftDocument,
  type ChatDraftUpdateInput,
  type ChatSendInput,
  type ChatQueueActionInput,
  type ChatSessionAccessResult,
  type ChatTabOpenInput,
  type ChatTabCreateInput,
  type ChatTabCreateResult,
  type ChatThread,
  type ChatThreadConfigurationInput,
  type ProviderAccountId,
  type ProviderInstanceId,
  type ChatThreadCreateInput,
  type ChatThreadSnapshot,
  type ChatThreadReadInput,
  type ChatThreadStatesResult,
  type ChatTurnStartResult,
  type ChatSubmissionKey,
  type ChatSubmissionRestoreInput,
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
  parseUserAttachmentEnvelope,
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
import { providerHistoryAccountScope } from './provider-history-scope.ts';
import type { ChatAgentCommand, RuntimeStorage } from './storage.ts';
import type { SessionSnapshotStore } from './session-store.ts';
import type {
  NativeHistoryActivity,
  NativeHistorySession,
  NativeHistoryTranscript,
  ProviderAdapter,
} from './provider-adapter.ts';
import {
  CHAT_CONTENT_FLUSH_INTERVAL_MS,
  ChatContentBuffer,
  type BufferedContentEvent,
} from './chat-content-buffer.ts';

const AGENT_PARENT_INVALIDATE_MS = 250;
const AGENT_TITLE_MAX_LENGTH = 160;
const AGENT_SUMMARY_MAX_LENGTH = 2_000;
const SESSION_CLEANUP_INTERVAL_MS = 5_000;
const CLOSED_SESSION_GRACE_MS = 60_000;
const SESSION_CLEANUP_RETRY_MS = 60_000;
const IDLE_SESSION_TIMEOUT_MS = 5 * 60_000;

/** Resolves persisted command metadata only while it still matches the submitted text. */
export function activeNativeCommand(
  content: string,
  nativeCommand: string | undefined,
): string | undefined {
  if (!nativeCommand) return undefined;
  return content === `/${nativeCommand}` || content.startsWith(`/${nativeCommand} `)
    ? nativeCommand
    : undefined;
}

/** Bounds Provider-owned presentation text without splitting Unicode code points. */
function limitAgentText(value: string | null | undefined, maximum: number): string | null {
  if (!value) return null;
  const points = Array.from(value.trim());
  return points.length > maximum ? points.slice(0, maximum).join('') : points.join('');
}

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
  'claude.todo.updated',
  'opencode.todo.updated',
  'opencode.diff.updated',
  'opencode.permission.updated',
  'opencode.question.updated',
  'claude.task.updated',
  'claude.subagent.updated',
  'pi.queue.updated',
  'pi.compaction.updated',
  'pi.retry.updated',
  'pi.extensionUi.requested',
  'pi.extensionUi.updated',
  'runtime.warning',
  'runtime.error',
]);

const CONTENT_FLUSH_ACTIVITY_TYPES = new Set([
  'claude.todo.updated',
  'codex.plan.updated',
  'opencode.todo.updated',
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
  private readonly committedMessages = new Map<
    string,
    { message: ChatMessage; sequence: number; bytes: number }
  >();
  private committedMessageBytes = 0;

  private readonly planExecutions = new Set<string>();
  private readonly operations = new Map<ThreadId, Promise<unknown>>();
  private commandTail: Promise<unknown> = Promise.resolve();
  private readonly providerOperations = new Map<ThreadId, Promise<void>>();
  private readonly compactions = new Map<
    ThreadId,
    { activityId: string; cancelled: boolean; promise: Promise<void> }
  >();
  private closed = false;
  private idleCleanupTimer?: ReturnType<typeof setInterval>;
  private idleCleanup?: Promise<number>;
  private workspaceSnapshots?: SessionSnapshotStore;
  private unsubscribeWorkspaces?: () => void;
  private readonly closedSessionCandidates = new Map<
    ThreadId,
    { eligibleSince: number; activityAt: string; retryAfter: number }
  >();
  private readonly pendingMessageDrains = new Set<ThreadId>();
  private readonly messageQueueWakeups = new Set<ThreadId>();
  private readonly agentParentInvalidations = new Map<ThreadId, ReturnType<typeof setTimeout>>();
  private readonly branching = new Set<ThreadId>();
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

  /** Serializes durable Chat decisions. When both queues are needed, enter the Thread queue first. */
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
        await this.enqueue(threadId, async () => {
          const thread = this.storage.getChatThread(threadId);
          const members = thread?.branch
            ? this.storage
                .listChatThreads(thread.workspaceId)
                .filter((member) => member.branch?.rootThreadId === thread.branch!.rootThreadId)
            : thread
              ? [thread]
              : [];
          const sessions = thread?.branch
            ? members.flatMap((member) => {
                const session = this.storage.getSession(member.id);
                return session ? [session] : [];
              })
            : [];
          this.storage.deleteArchivedChat(threadId);
          for (const session of sessions)
            void this.sessions.releaseRemoved(session).catch(() => undefined);
          this.forgetRemovedChats(members);
        });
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

  /** Invalidates every backing version so deleted conversations cannot retain Renderer drafts. */
  private forgetRemovedChats(members: ChatThread[]): void {
    for (const member of members) {
      this.titleGenerations.get(member.id)?.controller.abort();
      clearTimeout(this.contentFlushTimers.get(member.id));
      this.contentFlushTimers.delete(member.id);
      this.contentBuffer.forget(member.id);
      this.forgetCommittedMessages(member.id);
      this.completions.delete(member.id);
      this.events.publish({
        type: 'chat.removed',
        eventId: randomUUID(),
        createdAt: new Date().toISOString(),
        workspaceId: member.workspaceId,
        threadId: member.id,
      });
    }
  }

  /** Applies local management and reconciles native archive work with Workspace views. */
  manage(input: ChatManageInput, snapshots: SessionSnapshotStore): Promise<ChatManageResult> {
    return this.enqueue(input.threadId, async () => {
      let thread = this.get(input.threadId).thread;
      if (input.action === 'remove') {
        const members = thread.branch
          ? this.storage
              .listChatThreads(thread.workspaceId)
              .filter((member) => member.branch?.rootThreadId === thread.branch!.rootThreadId)
          : [thread];
        const removedIds = new Set<string>(members.map((member) => member.id));
        let workspaceSession = snapshots.getWorkspace(thread.workspaceId);
        for (const tab of workspaceSession.tabs) {
          if (
            (tab.kind === 'chat' &&
              typeof tab.threadId === 'string' &&
              removedIds.has(tab.threadId)) ||
            (tab.kind === 'subagent' &&
              typeof tab.parentThreadId === 'string' &&
              removedIds.has(tab.parentThreadId))
          )
            workspaceSession =
              removeWorkspaceTabFromSession(workspaceSession, tab.id) ?? workspaceSession;
        }
        // Native archive/delete calls must never gate local removal.
        const removedSessions = thread.branch
          ? members.flatMap((member) => {
              const session = this.storage.getSession(member.id);
              return session ? [session] : [];
            })
          : [];
        const children = members.flatMap(
          (member) => this.storage.listChatChildThreads?.(member.id) ?? [],
        );
        this.storage.removeChat(thread.id, workspaceSession);
        for (const session of removedSessions)
          void this.sessions.releaseRemoved(session).catch(() => undefined);
        for (const child of children) {
          const detached = this.storage.getChatThread(child.id);
          if (detached) this.publish(detached);
        }
        snapshots.adoptPersistedWorkspace(workspaceSession);
        this.forgetRemovedChats(members);
        return { thread, workspaceSession };
      }

      if (input.action === 'rename') {
        this.requireActiveThread(thread.id);
        thread = this.storage.saveChatThread({ ...thread, title: input.title, manualTitle: true });
        if (thread.branch)
          for (const member of this.storage.listChatThreads(thread.workspaceId)) {
            if (
              member.id !== thread.id &&
              member.branch?.rootThreadId === thread.branch.rootThreadId
            )
              this.publish(
                this.storage.saveChatThread({ ...member, title: input.title, manualTitle: true }),
              );
          }
        this.publish(thread);
        const renamed = thread.branch
          ? this.storage
              .listChatThreads(thread.workspaceId)
              .filter(
                (member) =>
                  member.id === thread.id ||
                  member.branch?.rootThreadId === thread.branch!.rootThreadId,
              )
          : [thread];
        const nativeTargets = new Set<string>();
        for (const member of renamed) {
          const session = this.storage.getSession(member.id);
          if (!session?.resumeCursor) continue;
          const identity = this.titleSessionIdentity(session);
          if (nativeTargets.has(identity)) continue;
          nativeTargets.add(identity);
          this.syncTitle(member.id);
        }
        return { thread, workspaceSession: null };
      }
      const archived = input.action === 'archive';
      if (thread.archiveOperation && thread.archiveOperation.archived !== archived)
        throw new HearthRuntimeError(
          'CHAT_ARCHIVE_PENDING',
          'Retry the pending archive operation first.',
        );
      if (!thread.archiveOperation && Boolean(thread.archivedAt) === archived)
        return { thread, workspaceSession: null };
      const session = this.storage.getSession(thread.id);
      if (archived && thread.messageCount === 0 && !thread.parentThreadId)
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
          this.hasBlockingInteraction(thread.id))
      )
        throw new HearthRuntimeError(
          'CHAT_ARCHIVE_BUSY',
          'Finish the active task before archiving.',
        );
      if (archived && !thread.archiveOperation)
        await this.settleManagedChildrenForArchive(thread, snapshots);
      if (!thread.archiveOperation)
        thread = this.storage.saveChatThread({
          ...thread,
          archiveOperation: { archived, nativeDone: false },
        });
      if (!thread.archiveOperation!.nativeDone) {
        try {
          if (session?.resumeCursor)
            await this.sessionAdapter(
              session.providerInstanceId,
              session.providerAccountId,
            )?.setSessionArchived?.(session, archived);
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
          if (
            (tab.kind === 'chat' && tab.threadId === thread.id) ||
            (tab.kind === 'subagent' && tab.parentThreadId === thread.id)
          )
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

  private async settleManagedChildrenForArchive(
    parent: ChatThread,
    snapshots: SessionSnapshotStore,
  ): Promise<void> {
    for (const child of this.storage.listChatChildThreads?.(parent.id) ?? []) {
      const workspaceSession = snapshots.getWorkspace(child.workspaceId);
      const remainsOpen = workspaceSession.tabs.some(
        (tab) => tab.kind === 'chat' && tab.status === 'ready' && tab.threadId === child.id,
      );
      const busy =
        child.status === 'running' ||
        Boolean(child.activeTurnId) ||
        this.hasBlockingInteraction(child.id);
      if (child.workspaceId !== parent.workspaceId || remainsOpen || busy) {
        this.detachAgent(child);
        continue;
      }
      await this.manage({ action: 'archive', threadId: child.id }, snapshots);
    }
  }

  private readonly unsubscribe: () => void;
  private readonly unsubscribeAgentProjection?: () => void;
  private readonly agentWatches = new Map<
    string,
    ChatAgentWatchInput & { sequence: number; sourceThreadId: ThreadId; expiresAt: number }
  >();

  /** Leases a child subscription so disconnected clients cannot retain it indefinitely. */
  watchAgent(input: ChatAgentWatchInput): void {
    const detail = this.readAgent(input.parentThreadId, input.agentId, { limit: 1 });
    const previous = this.agentWatches.get(input.subscriptionId);
    if (
      previous &&
      (previous.parentThreadId !== input.parentThreadId || previous.agentId !== input.agentId)
    )
      throw new HearthRuntimeError('INVALID_AGENT_WATCH', 'Subscription identity cannot change.');
    this.agentWatches.set(input.subscriptionId, {
      ...input,
      sequence: previous?.sequence ?? detail.snapshotSequence,
      sourceThreadId: detail.agent.threadId ?? input.parentThreadId,
      expiresAt: Date.now() + 90_000,
    });
  }

  unwatchAgent(input: ChatAgentWatchInput): void {
    const watch = this.agentWatches.get(input.subscriptionId);
    if (watch?.parentThreadId === input.parentThreadId && watch.agentId === input.agentId)
      this.agentWatches.delete(input.subscriptionId);
  }

  private publishAgentUpdate(
    agent: ChatAgentDescriptor,
    item?: ChatMessage | ChatActivity,
    patch?: {
      messages?: ChatMessage[];
      activities?: ChatActivity[];
      invalidate?: boolean;
      reset?: boolean;
    },
  ): void {
    const sequence = this.storage.getChatThreadSequence(agent.threadId ?? agent.parentThreadId);
    for (const [id, watch] of this.agentWatches) {
      if (watch.expiresAt < Date.now()) {
        this.agentWatches.delete(id);
        continue;
      }
      if (watch.parentThreadId !== agent.parentThreadId || watch.agentId !== agent.id) continue;
      const baseSequence = watch.sequence;
      watch.sequence = sequence;
      this.events.publish({
        type: 'chat.agent.updated',
        eventId: randomUUID(),
        createdAt: agent.updatedAt,
        workspaceId: agent.workspaceId,
        threadId: agent.parentThreadId,
        agentId: agent.id,
        subscriptionId: id,
        baseSequence,
        sequence,
        agent,
        ...(patch ??
          (item && 'role' in item
            ? { messages: [item] }
            : item
              ? { activities: [item] }
              : { invalidate: true })),
      });
    }
  }

  private publishManagedAgentUpdate(event: ChatUpdatedEvent): void {
    const published = new Set<string>();
    for (const watch of this.agentWatches.values()) {
      if (watch.sourceThreadId !== event.threadId || watch.agentId !== event.threadId) continue;
      if (published.has(watch.parentThreadId)) continue;
      published.add(watch.parentThreadId);
      const child = this.storage.getChatThread(event.threadId);
      if (child) {
        const messages = [...(event.messages ?? [])];
        for (const append of event.messageAppends ?? []) {
          const message = this.storage.getChatMessage(append.messageId);
          if (message?.threadId === child.id) messages.push(message);
        }
        const reset = Boolean(
          event.invalidate || event.removedMessageIds?.length || event.removedActivityIds?.length,
        );
        this.publishAgentUpdate(this.agentDescriptor(watch.parentThreadId, child), undefined, {
          messages,
          activities: event.activities,
          invalidate: reset || Boolean(event.agents?.length),
          reset,
        });
      }
    }
  }

  constructor(
    private readonly storage: RuntimeStorage,
    private readonly providers: ProviderRegistry,
    private readonly events: RuntimeEventBus,
    private readonly attachments?: ChatAttachments,
    private readonly readDiffFile?: (
      workspaceId: WorkspaceId,
      path: string,
    ) => Promise<FileReadResult>,
    private readonly turnCapture?: TurnChangeCapture,
    private readonly titleGenerator?: ChatTitleGenerator,
  ) {
    this.sessions = new SessionManager(providers, storage, events);
    this.unsubscribeAgentProjection = storage.onAgentProjection?.((agent, item) => {
      this.publishAgentUpdate(agent, item);
      if (agent.parentAgentId) {
        const parent = storage.getChatProviderAgent(agent.parentThreadId, agent.parentAgentId);
        if (parent) this.publishAgentUpdate(parent);
      } else {
        const parent = storage.getChatThread(agent.parentThreadId);
        if (parent?.parentThreadId)
          this.publishAgentUpdate(this.agentDescriptor(parent.parentThreadId, parent));
      }
    });
    this.unsubscribe = events.on(({ event }) => {
      if ('threadId' in event && event.threadId) {
        const titleTask = this.titleGenerations.get(event.threadId);
        const bound = titleTask ? this.storage.getSession(event.threadId) : undefined;
        if (titleTask && (!bound || this.titleSessionIdentity(bound) !== titleTask.identity))
          titleTask.controller.abort();
      }
      if (event.type === 'chat.updated') this.publishManagedAgentUpdate(event);
      if ('payload' in event && event.threadId && event.type !== 'provider.changed')
        this.applyProviderEvent(event);
    });
  }

  async start(snapshots?: SessionSnapshotStore): Promise<void> {
    if (snapshots && snapshots !== this.workspaceSnapshots) {
      this.unsubscribeWorkspaces?.();
      this.workspaceSnapshots = snapshots;
      this.closedSessionCandidates.clear();
      this.unsubscribeWorkspaces = snapshots.onWorkspaceChanged((workspace) => {
        // A brief reopen must cancel reclamation even if it happens between cleanup sweeps.
        for (const tab of workspace.tabs)
          if (tab.kind === 'chat' && tab.status === 'ready')
            this.closedSessionCandidates.delete(tab.threadId);
      });
    }
    if (!this.idleCleanupTimer) {
      this.idleCleanupTimer = setInterval(() => {
        for (const [id, watch] of this.agentWatches)
          if (watch.expiresAt < Date.now()) this.agentWatches.delete(id);
        void this.cleanupIdleSessions().catch(() => undefined);
      }, SESSION_CLEANUP_INTERVAL_MS);
      this.idleCleanupTimer.unref?.();
    }
    // Restoring pending messages never authorizes unattended execution after a Runtime restart.
    const localProjects = this.storage.listProjects().map((project) => ({
      ...project,
      workspaces: project.workspaces.filter(
        (workspace) =>
          !project.hostBindings?.some(
            (binding) => binding.id === workspace.bindingId && binding.host.kind === 'ssh',
          ),
      ),
    }));
    const localWorkspaceIds = new Set(
      localProjects.flatMap((project) => project.workspaces.map((workspace) => workspace.id)),
    );
    const startupThreads = new Map(
      localProjects.flatMap((project) =>
        project.workspaces.map(
          (workspace) =>
            [
              workspace.id,
              this.storage.listStartupChatThreads?.(workspace.id) ??
                this.storage.listChatThreads(workspace.id),
            ] as const,
        ),
      ),
    );
    for (const project of localProjects)
      for (const workspace of project.workspaces)
        for (const candidate of startupThreads.get(workspace.id) ?? [])
          if (candidate.messageQueue?.items.length)
            this.pauseMessageQueue(candidate.id, 'restarted');
    for (const project of localProjects) {
      for (const workspace of project.workspaces) {
        for (const candidate of startupThreads.get(workspace.id) ?? []) {
          const thread = this.storage.getChatThread(candidate.id);
          if (!thread) continue;
          for (const submission of this.storage.listComposerSubmissions?.(thread.id) ?? []) {
            if (!['preparing', 'starting'].includes(submission.status)) continue;
            this.storage.updateComposerSubmission(submission.commandId, {
              status: 'cancelled',
              recovery: submission.dispatched ? 'retained' : 'pending',
              error: submission.dispatched
                ? 'Provider startup was interrupted. Check the conversation before sending again.'
                : undefined,
            });
            if (thread.status === 'running' && !thread.activeTurnId)
              this.settleInterruptedThread(
                thread.id,
                undefined,
                new Date().toISOString(),
                randomUUID(),
              );
          }
        }
      }
    }
    for (const project of localProjects)
      for (const workspace of project.workspaces) {
        for (const candidate of startupThreads.get(workspace.id) ?? []) {
          const thread = this.storage.getChatThread(candidate.id);
          if (!thread) continue;
          const pending = thread.branchSubmission;
          if (!pending) continue;
          const submitted = this.storage.getChatMessage(pending.messageId);
          const source = this.storage.getChatThread(pending.sourceThreadId);
          if (source && !submitted?.turnId && !pending.dispatched && thread.branch && snapshots) {
            this.restoreUnstartedEdit(thread.id, snapshots);
          } else {
            if (!submitted?.turnId && pending.dispatched && thread.status === 'running')
              this.settleInterruptedThread(
                thread.id,
                undefined,
                new Date().toISOString(),
                randomUUID(),
              );
            this.storage.saveChatThread({
              ...this.storage.getChatThread(thread.id)!,
              branchSubmission: undefined,
            });
            if (source && submitted?.turnId)
              this.storage.saveChatThread({ ...source, editDraft: undefined });
          }
        }
      }
    if (snapshots)
      for (const thread of this.storage.listStartupArchivedChatThreads?.() ??
        this.storage.listArchivedChatThreads(true)) {
        if (!localWorkspaceIds.has(thread.workspaceId)) continue;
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
          const owner = this.storage.getChatThread(session.threadId);
          if (owner?.agentTurn) {
            this.storage.saveChatThread({
              ...owner,
              agentTurn: { ...owner.agentTurn, phase: 'stopping' },
            });
            await this.cancelOwnedAgentWork(owner.id, owner.agentTurn.logicalTurnId).catch(
              () => undefined,
            );
          }
          this.settleInterruptedThread(
            session.threadId,
            interruptedTurnId,
            recoveryStartedAt,
            `recovery:${interruptedTurnId}:${randomUUID()}`,
          );
        }
      },
    );
    for (const thread of this.storage.listWaitingChatAgentTurns?.() ?? []) {
      if (!localWorkspaceIds.has(thread.workspaceId)) continue;
      const logicalTurnId = thread.agentTurn?.logicalTurnId;
      if (!logicalTurnId) continue;
      this.storage.saveChatThread({
        ...thread,
        agentTurn: { logicalTurnId, phase: 'stopping' },
      });
      await this.cancelOwnedAgentWork(thread.id, logicalTurnId).catch(() => undefined);
      this.settleInterruptedThread(
        thread.id,
        logicalTurnId,
        new Date().toISOString(),
        `recovery:${logicalTurnId}:${randomUUID()}`,
      );
    }
    for (const threadId of this.storage.prepareChatAgentCommandsForStartup?.() ?? [])
      void this.drainAgentQueue(threadId);
    for (const row of this.storage.navigation?.listActive() ?? []) {
      const stale = this.storage
        .listPendingChatActivities(row.thread.id)
        .find((activity) => activity.kind === 'compaction' && !activity.turnId);
      if (stale) this.settleCompaction(row.thread.id, stale.id, 'resolved', undefined, true);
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
      const providerAccountId = this.providers.activeAccountId(adapter.config.instanceId);
      const historyScope = providerHistoryAccountScope(adapter.kind, providerAccountId);
      for (const session of result.value.sessions)
        sessions.push({
          sessionKey: this.encodeHistoryKey(session, providerAccountId),
          providerInstanceId: adapter.config.instanceId,
          providerAccountId,
          providerKind: adapter.kind,
          providerName: adapter.config.displayName,
          title: this.historyTitle(session.title),
          createdAt: session.createdAt,
          updatedAt: session.updatedAt,
          messageCount: session.messageCount,
          ...(session.modelId ? { modelId: session.modelId } : {}),
          ...optionalImportedThread(
            this.storage.getProviderHistoryThread(
              adapter.config.instanceId,
              historyScope,
              session.nativeSessionId,
            ),
          ),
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
    const selected = this.decodeHistoryKey(input.sessionKey);
    const adapter = this.providers.get(
      input.providerInstanceId,
      selected.providerAccountId ?? null,
    );
    if (!adapter.listHistory || !adapter.readHistory)
      throw new HearthRuntimeError(
        'PROVIDER_HISTORY_UNAVAILABLE',
        'This Agent does not expose resumable history.',
      );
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
    const selected = this.decodeHistoryKey(input.sessionKey);
    const adapter = this.providers.get(
      input.providerInstanceId,
      selected.providerAccountId ?? null,
    );
    if (!adapter.listHistory || !adapter.readHistory)
      throw new HearthRuntimeError(
        'PROVIDER_HISTORY_UNAVAILABLE',
        'This Agent does not expose resumable history.',
      );
    const native = (await adapter.listHistory(workspace.path)).find(
      ({ nativeSessionId }) => nativeSessionId === selected.nativeSessionId,
    );
    if (!native)
      throw new HearthRuntimeError(
        'PROVIDER_HISTORY_NOT_FOUND',
        'The selected Agent session is no longer available.',
      );
    const historyScope = providerHistoryAccountScope(adapter.kind, selected.providerAccountId);
    const existingId = this.storage.getProviderHistoryThread(
      input.providerInstanceId,
      historyScope,
      native.nativeSessionId,
    );
    const existing = existingId ? this.storage.getChatThread(existingId) : undefined;
    const existingSession = existing ? this.storage.getSession?.(existing.id) : undefined;
    // A shared transcript keeps the account that first imported it instead of being duplicated.
    const providerAccountId =
      existingSession?.providerInstanceId === input.providerInstanceId
        ? (existingSession.providerAccountId ?? null)
        : (selected.providerAccountId ?? null);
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
      existing?.providerInstanceId === input.providerInstanceId && existing.modelId
        ? ModelSelectionSchema.parse({
            instanceId: input.providerInstanceId,
            model: existing.modelId,
            options: existing.modelOptions,
          })
        : undefined,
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
      providerAccountId,
      modelId: selection.model,
      modelOptions:
        existing?.modelId === selection.model ? existing.modelOptions : selection.options,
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
      pendingPlanRequest: undefined,
      messageCount: existing?.messageCount ?? 0,
      nextOrdinal: existing?.nextOrdinal ?? 0,
      draft: existing?.draft ?? '',
      createdAt: existing?.createdAt ?? transcript.session.createdAt,
      updatedAt: now,
    });
    const projections = await this.projectProviderHistory(
      input.providerInstanceId,
      historyScope,
      native.nativeSessionId,
      threadId,
      transcript,
    );
    const providerSession: ProviderSession = {
      threadId,
      providerInstanceId: input.providerInstanceId,
      providerAccountId,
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
      const boundSession = this.storage.getSession?.(threadId);
      const adapter = this.providers.get(
        providerInstanceId,
        boundSession?.providerAccountId ?? null,
      );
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
      const storedSession = this.storage.getSession(threadId);
      const selection = this.historyModelSelection(
        providerInstanceId,
        transcript.session.modelId,
        storedSession?.modelSelection ??
          (existing.modelId
            ? ModelSelectionSchema.parse({
                instanceId: providerInstanceId,
                model: existing.modelId,
                options: existing.modelOptions,
              })
            : undefined),
      );
      const now = new Date().toISOString();
      const thread = ChatThreadSchema.parse({
        ...existing,
        title: existing.manualTitle ? existing.title : this.historyTitle(transcript.session.title),
        pendingPlanRequest: undefined,
        modelId: selection.model,
        modelOptions:
          existing.modelId === selection.model ? existing.modelOptions : selection.options,
        updatedAt: now,
      });
      const projections = await this.projectProviderHistory(
        providerInstanceId,
        providerHistoryAccountScope(adapter.kind, boundSession?.providerAccountId),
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
    if (session.providerInstanceId !== thread.providerInstanceId)
      return { status: 'available', checkedAt };
    if (
      !this.providers.accountExists(session.providerInstanceId, session.providerAccountId ?? null)
    )
      return { status: 'account_missing', checkedAt };
    const adapter = this.providers.get(
      thread.providerInstanceId,
      session.providerAccountId ?? null,
    );
    if (adapter.hasSession(threadId)) return { status: 'available', checkedAt };
    if (!adapter.inspectSessionAccess) return { status: 'unknown', checkedAt };
    try {
      return await adapter.inspectSessionAccess(session);
    } catch {
      return { status: 'unknown', checkedAt };
    }
  }

  private readonly titleGenerations = new Map<
    ThreadId,
    { controller: AbortController; identity: string }
  >();
  private readonly titleTasks = new Set<Promise<void>>();

  private readonly titleWrites = new Map<string, Promise<void>>();

  /** Local names are authoritative; serialize native writes and discard superseded requests. */
  private syncTitle(threadId: ThreadId, automatic = false): void {
    const thread = this.storage.getChatThread(threadId);
    const session = this.storage.getSession(threadId);
    if (!thread || (!automatic && !thread.manualTitle) || !session?.resumeCursor || this.closed)
      return;
    const identity = this.titleSessionIdentity(session);
    const title = thread.title;
    const previous = this.titleWrites.get(identity) ?? Promise.resolve();
    const task = previous
      .catch(() => undefined)
      .then(async () => {
        const current = this.storage.getChatThread(threadId);
        const bound = this.storage.getSession(threadId);
        if (
          this.closed ||
          !current ||
          (automatic
            ? current.manualTitle || current.nativeTitle || current.archivedAt
            : !current.manualTitle) ||
          current.title !== title ||
          !bound ||
          this.titleSessionIdentity(bound) !== identity
        )
          return;
        await this.providers
          .get(bound.providerInstanceId, bound.providerAccountId ?? null)
          .renameSession?.(bound, title);
      })
      .catch((error) => {
        console.warn(
          'Provider title write failed',
          session.provider,
          error instanceof Error ? (automatic ? error.name : error.message) : 'Unknown error',
        );
      })
      .finally(() => {
        if (this.titleWrites.get(identity) === task) this.titleWrites.delete(identity);
      });
    this.titleWrites.set(identity, task);
  }

  private titleSessionIdentity(session: ProviderSession): string {
    const cursor = session.resumeCursor;
    // Message positions can advance while metadata I/O is pending for the same native session.
    return JSON.stringify([
      session.providerInstanceId,
      session.providerAccountId ?? null,
      cursor?.provider,
      cursor?.provider === 'codex' ? cursor.threadId : cursor?.sessionId,
    ]);
  }

  /** Start after native acceptance; a failed attempt can retry on one later successful turn. */
  private async scheduleChatTitle(
    threadId: ThreadId,
    turnId: TurnId,
    trigger: 'accepted' | 'completed',
  ): Promise<void> {
    const thread = this.storage.getChatThread(threadId);
    const state = thread?.titleRead;
    if (
      this.closed ||
      !thread ||
      !state ||
      state.consumed ||
      state.status === 'completed' ||
      thread.manualTitle ||
      thread.nativeTitle ||
      thread.archivedAt ||
      this.titleGenerations.has(threadId)
    )
      return;
    const firstMessage = this.storage.getChatMessage?.(state.messageId);
    const firstTurnId = state.turnId ?? firstMessage?.logicalTurnId ?? firstMessage?.turnId;
    const attempts = state.attempts ?? 0;
    if (!firstMessage?.content || attempts >= 2) return;
    if (trigger === 'accepted') {
      if (attempts !== 0 || turnId !== firstTurnId) return;
    } else if (turnId === firstTurnId || turnId === state.lastAttemptTurnId) {
      // Completion of the same interaction must not turn one failure into an immediate retry.
      return;
    }
    const session = this.storage.getSession(threadId);
    if (!session?.resumeCursor) return;
    const identity = this.titleSessionIdentity(session);
    const controller = new AbortController();
    this.titleGenerations.set(threadId, { controller, identity });
    const attemptState = {
      ...state,
      // A startup rejection leaves the first message unbound. Anchor its first title
      // attempt to a later completed interaction so duplicate completions cannot retry it.
      turnId: firstTurnId ?? turnId,
      status: 'generating' as const,
      attempts: attempts + 1,
      lastAttemptTurnId: turnId,
    };
    // Persist scheduling without publishing a loading state to Renderer.
    this.storage.saveChatThread({ ...thread, titleRead: attemptState });
    const eligible = () => {
      const current = this.storage.getChatThread(threadId);
      const bound = this.storage.getSession(threadId);
      return !controller.signal.aborted &&
        !this.closed &&
        current &&
        !current.archivedAt &&
        !current.manualTitle &&
        !current.nativeTitle &&
        bound &&
        this.titleSessionIdentity(bound) === identity
        ? current
        : undefined;
    };
    const task = (async () => {
      try {
        const adapter = this.providers.get(
          session.providerInstanceId,
          session.providerAccountId ?? null,
        );
        let title: string | undefined;
        if (adapter.nativeTitleGeneration !== 'none') {
          // Native events can settle the title during this grace period without another model call.
          if (trigger === 'accepted')
            await waitForTitle(2_000, undefined, { signal: controller.signal, ref: false });
          if (!eligible()) return;
          const readController = new AbortController();
          const signal = AbortSignal.any([controller.signal, readController.signal]);
          try {
            title = nativeSessionTitle(
              await Promise.race([
                adapter.readSessionTitle?.(session),
                waitForTitle(1_000, undefined, { signal, ref: false }),
              ]),
            );
          } catch {
            if (controller.signal.aborted) return;
            // Native metadata failures remain eligible for the bounded fallback.
          } finally {
            readController.abort();
          }
        }
        let current = eligible();
        if (!current) return;
        if (title) {
          this.publish(
            this.storage.saveChatThread({
              ...current,
              title,
              nativeTitle: true,
              titleRead: { ...attemptState, status: 'completed', consumed: true },
            }),
          );
          return;
        }
        if (!this.titleGenerator) return;
        title = await this.titleGenerator.generate(
          session,
          firstMessage.content,
          controller.signal,
        );
        current = eligible();
        if (!title || !current) return;
        this.publish(
          this.storage.saveChatThread({
            ...current,
            title,
            titleRead: { ...attemptState, status: 'completed', consumed: true },
          }),
        );
        this.syncTitle(threadId, true);
      } catch (error) {
        if (!controller.signal.aborted)
          console.warn(
            'Chat title generation failed',
            session.provider,
            error instanceof Error ? error.name : 'UnknownError',
          );
      } finally {
        if (this.titleGenerations.get(threadId)?.controller === controller) {
          this.titleGenerations.delete(threadId);
          const current = this.storage.getChatThread(threadId);
          if (current?.titleRead?.status === 'generating')
            this.storage.saveChatThread({
              ...current,
              titleRead: {
                ...current.titleRead,
                status: current.manualTitle || current.nativeTitle ? 'completed' : 'pending',
                consumed: Boolean(current.manualTitle || current.nativeTitle),
              },
            });
        }
      }
    })();
    this.titleTasks.add(task);
    try {
      await task;
    } finally {
      this.titleTasks.delete(task);
    }
  }

  /** Acquires one Provider writer from the persisted cursor without replaying native history. */
  private async ensureProviderSession(
    thread: ChatThread,
    cwd: string,
    modelSelection: ProviderSession['modelSelection'],
  ): Promise<ProviderSession> {
    const providerInstanceId = thread.providerInstanceId!;
    const providerAccountId = this.requestedProviderAccount(thread);
    const adapter = this.providers.get(providerInstanceId, providerAccountId);
    const wasResident = adapter.isSessionReady?.(thread.id) ?? adapter.hasSession(thread.id);
    const session = await this.sessions.ensureReady({
      ...(thread.manualTitle ? { title: thread.title } : {}),
      threadId: thread.id,
      providerInstanceId,
      cwd,
      runtimeMode: thread.runtimeMode,
      autoAcceptPermissions: thread.autoAcceptPermissions,
      modelSelection,
      ...(providerAccountId === undefined ? {} : { providerAccountId }),
    });
    // Record the account the session actually uses so the conversation stays pinned to it.
    const boundAccountId = session.providerAccountId;
    const supportsAccounts = session.provider === 'codex' || session.provider === 'claude';
    const latest =
      supportsAccounts &&
      boundAccountId !== undefined &&
      thread.providerAccountId !== boundAccountId
        ? this.storage.getChatThread(thread.id)
        : undefined;
    if (latest && latest.providerAccountId !== boundAccountId)
      this.publish(this.storage.saveChatThread({ ...latest, providerAccountId: boundAccountId }));
    if (!wasResident && (latest ?? thread).manualTitle) this.syncTitle(thread.id);
    return session;
  }

  /**
   * Returns the account a thread asks for. Undefined keeps an existing session's account or
   * follows the Provider's active account; a removed account falls back only before first use.
   */
  private requestedProviderAccount(thread: ChatThread): ProviderAccountId | null | undefined {
    const requested = thread.providerAccountId;
    if (!requested || !thread.providerInstanceId) return requested;
    if (this.providers.accountExists(thread.providerInstanceId, requested)) return requested;
    const session = this.storage.getSession?.(thread.id);
    return session?.providerInstanceId === thread.providerInstanceId ? requested : undefined;
  }

  /** Converts one native transcript into deterministic Message and Activity projections. */
  private async projectProviderHistory(
    instanceId: string,
    providerAccountId: ProviderSession['providerAccountId'],
    nativeSessionId: string,
    threadId: ThreadId,
    transcript: NativeHistoryTranscript,
  ): Promise<{
    messages: Array<{ nativeKey: string; value: ChatMessage }>;
    activities: Array<{ nativeKeys: string[]; value: ChatActivity }>;
  }> {
    const excluded = new Set(this.storage.getChatThread(threadId)?.historyExcludedMessageKeys);
    transcript = {
      ...transcript,
      messages: transcript.messages.filter((message) => !excluded.has(message.key)),
    };
    const turnIds = new Map<string, TurnId>();
    const turnByItemKey = new Map<string, TurnId>();
    const continuationNativeTurnIds = new Set(
      transcript.messages.flatMap((message) =>
        message.source === 'agent-notification' && message.nativeTurnId
          ? [message.nativeTurnId]
          : [],
      ),
    );
    let inferredTurnKey: string | undefined;
    const orderedItems = [
      ...transcript.messages.map((value) => ({
        key: value.key,
        nativeTurnId: value.nativeTurnId,
        sourceOrdinal: value.sourceOrdinal,
        startsTurn: value.role === 'user' && value.source !== 'agent-notification',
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
      if (item.startsTurn) inferredTurnKey = item.nativeTurnId || `message:${item.key}`;
      const nativeTurnKey =
        item.nativeTurnId && continuationNativeTurnIds.has(item.nativeTurnId)
          ? (inferredTurnKey ?? item.nativeTurnId)
          : item.nativeTurnId || inferredTurnKey;
      if (!nativeTurnKey) continue;
      let turnId = turnIds.get(nativeTurnKey);
      if (!turnId) {
        const observedTurnId = item.nativeTurnId
          ? this.storage.getProviderTurnIdByNativeTurn(threadId, item.nativeTurnId)
          : undefined;
        turnId =
          observedTurnId ??
          TurnIdSchema.parse(
            this.historyProjectionId(
              instanceId,
              providerAccountId ?? null,
              nativeSessionId,
              'turn',
              nativeTurnKey,
            ),
          );
        turnIds.set(nativeTurnKey, turnId);
      }
      turnByItemKey.set(item.key, turnId);
    }
    const editBoundaries = new Map<string, ChatMessage['editBoundary']>();
    const nativeRows = [...transcript.messages, ...transcript.activities].sort(
      (a, b) => a.sourceOrdinal - b.sourceOrdinal,
    );
    for (const [index, group] of nativeUserGroups(
      transcript.messages,
      transcript.resumeCursor.provider,
    ).entries()) {
      const first = group[0]!;
      const provider = transcript.resumeCursor.provider;
      const previous = nativeRows.findLast((row) => row.sourceOrdinal < first.sourceOrdinal);
      const nativeId =
        provider === 'codex'
          ? first.nativeTurnId
          : provider === 'pi'
            ? first.providerRefs?.entryId
            : provider === 'opencode'
              ? first.providerRefs?.messageId
              : previous?.providerRefs?.messageId;
      const boundary: ChatMessage['editBoundary'] =
        index === 0 && !previous
          ? { provider, sourceThreadId: threadId, sessionId: nativeSessionId, kind: 'empty' }
          : nativeId
            ? {
                provider,
                sourceThreadId: threadId,
                sessionId: nativeSessionId,
                nativeId,
                kind:
                  provider === 'codex'
                    ? 'before-turn'
                    : provider === 'pi'
                      ? 'before-entry'
                      : provider === 'opencode'
                        ? 'before-message'
                        : 'through-message',
              }
            : undefined;
      for (const block of group)
        editBoundaries.set(block.key, boundary ? { ...boundary, groupId: first.key } : undefined);
    }
    const messages = await Promise.all(
      transcript.messages.map(async (message) => {
        const mappedId = this.storage.getProviderHistoryProjection?.(
          instanceId,
          providerAccountId ?? null,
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
                [
                  ...(message.images ?? []).map((image) => ({ ...image, kind: 'data' as const })),
                  ...(message.localImages ?? []).map((image) => ({
                    ...image,
                    kind: 'path' as const,
                  })),
                ]
                  .slice(0, 8)
                  .map((image) =>
                    image.kind === 'data'
                      ? this.attachments!.import(threadId, image.name, image.data)
                      : this.attachments!.importHistoryImage(threadId, image.name, image.path),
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
              this.historyProjectionId(
                instanceId,
                providerAccountId ?? null,
                nativeSessionId,
                'message',
                message.key,
              ),
            ),
            threadId,
            ...(turnByItemKey.get(message.key) ? { turnId: turnByItemKey.get(message.key) } : {}),
            ...(turnByItemKey.get(message.key)
              ? { logicalTurnId: turnByItemKey.get(message.key) }
              : {}),
            ordinal: message.sourceOrdinal,
            role: message.role,
            source: message.source ?? 'user',
            stream: message.stream ?? 'assistant',
            content: message.content.slice(0, 4 * 1024 * 1024),
            ...(message.proposedPlan
              ? { proposedPlan: true, interactionMode: 'plan' as const }
              : {}),
            ...(message.providerRefs?.itemId ? { itemId: message.providerRefs.itemId } : {}),
            ...(message.providerRefs?.blockId ? { blockId: message.providerRefs.blockId } : {}),
            editBoundary: existing?.editBoundary ?? editBoundaries.get(message.key),
            nativeRefs: {
              provider: transcript.resumeCursor.provider,
              ...message.providerRefs,
              sessionId: nativeSessionId,
              ...(message.nativeTurnId ? { turnId: message.nativeTurnId } : {}),
            },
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
          id: this.historyProjectionId(
            instanceId,
            providerAccountId ?? null,
            nativeSessionId,
            'activity',
            projectionKey,
          ),
          threadId,
          ...(turnId ? { turnId } : {}),
          ...(turnId ? { logicalTurnId: turnId } : {}),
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
  private encodeHistoryKey(
    session: NativeHistorySession,
    providerAccountId: ProviderSession['providerAccountId'],
  ): string {
    return Buffer.from(
      JSON.stringify({ id: session.nativeSessionId, accountId: providerAccountId ?? null }),
      'utf8',
    ).toString('base64url');
  }

  /** Validates a Renderer-returned session key before any Provider access. */
  private decodeHistoryKey(
    sessionKey: string,
  ): NativeHistorySession & { providerAccountId?: ProviderSession['providerAccountId'] } {
    try {
      const value = JSON.parse(Buffer.from(sessionKey, 'base64url').toString('utf8')) as {
        id?: unknown;
        accountId?: unknown;
      };
      if (typeof value.id !== 'string' || !value.id) throw new Error('missing id');
      const epoch = new Date(0).toISOString();
      return {
        nativeSessionId: value.id,
        ...(value.accountId === null
          ? { providerAccountId: null }
          : value.accountId === undefined
            ? {}
            : { providerAccountId: ProviderAccountIdSchema.parse(value.accountId) }),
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

  /** Resolves an imported model without making transcript access depend on live discovery. */
  private historyModelSelection(
    instanceId: string,
    nativeModel?: string,
    existingSelection?: NonNullable<ProviderSession['modelSelection']>,
  ): NonNullable<ProviderSession['modelSelection']> {
    const entry = this.providers
      .listSettings()
      .find(({ config }) => config.instanceId === instanceId);
    const catalogModels = entry?.snapshot?.models ?? [];
    const availableModels = catalogModels.filter(
      ({ availability }) => availability === 'available',
    );
    const normalizedNativeModel = nativeModel?.trim() || undefined;
    const model =
      availableModels.find(({ id }) => id === normalizedNativeModel)?.id ??
      availableModels.find(({ isDefault }) => isDefault)?.id ??
      availableModels[0]?.id ??
      (catalogModels.length === 0 ? normalizedNativeModel : undefined);
    let fallback = existingSelection?.instanceId === instanceId ? existingSelection : undefined;
    if (!model && catalogModels.length === 0 && !fallback) {
      const configured = this.providers.getApplicationSettings?.().defaultChatModel;
      if (configured?.instanceId === instanceId) fallback = configured;
    }
    const resolvedModel = model ?? (catalogModels.length === 0 ? fallback?.model : undefined);
    if (!resolvedModel)
      throw new HearthRuntimeError(
        'PROVIDER_MODEL_NOT_FOUND',
        'The Agent history model is unavailable and no usable fallback exists.',
      );
    return ModelSelectionSchema.parse({
      instanceId,
      model: resolvedModel,
      options: fallback?.model === resolvedModel ? fallback.options : {},
    });
  }

  /** Produces deterministic projection identifiers for idempotent transcript synchronization. */
  private historyProjectionId(
    instanceId: string,
    providerAccountId: ProviderSession['providerAccountId'],
    nativeSessionId: string,
    kind: string,
    key: string,
  ): string {
    return `history:${createHash('sha256')
      .update(`${instanceId}\0${providerAccountId ?? ''}\0${nativeSessionId}\0${kind}\0${key}`)
      .digest('hex')}`;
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

  /** Editing is isolated from Composer ownership and never truncates a transcript. */
  updateEditDraft(input: ChatEditDraftInput): ChatThreadSnapshot {
    const thread = this.requireActiveThread(input.threadId);
    if (input.draft) {
      this.assertBranchIdle(thread);
      const last = this.storage
        .readChatPrefix(thread.id)
        .messages.findLast(
          (message) =>
            message.role === 'user' &&
            message.source !== 'agent-notification' &&
            (message.status !== 'failed' || Boolean(message.turnId)),
        );
      if (last?.id !== input.draft.messageId)
        throw new HearthRuntimeError(
          'CHAT_EDIT_STALE',
          'Only the latest user message can be edited.',
        );
    }
    this.publish(this.storage.saveChatThread({ ...thread, editDraft: input.draft ?? undefined }));
    return this.get(thread.id);
  }

  private cloneBranchDocument(
    source: ThreadId,
    target: ThreadId,
    document?: ChatDraftDocument,
  ): Promise<ChatDraftDocument | undefined> {
    if (this.attachments) return this.attachments.cloneDocument(source, target, document);
    if (document?.images.length || document?.files?.length)
      throw new HearthRuntimeError(
        'CHAT_ATTACHMENTS_UNAVAILABLE',
        'Attachment storage is unavailable.',
      );
    return Promise.resolve(document ? structuredClone(document) : undefined);
  }

  private assertBranchIdle(thread: ChatThread): void {
    if (
      thread.status === 'running' ||
      thread.activeTurnId ||
      thread.agentTurn ||
      thread.composerBlock ||
      thread.messageQueue?.items.length ||
      this.compactions.has(thread.id) ||
      this.storage
        .listComposerSubmissions(thread.id)
        .some((submission) => ['preparing', 'starting'].includes(submission.status)) ||
      this.storage
        .listPendingChatActivities(thread.id)
        .some((activity) => activity.kind === 'approval' || activity.kind === 'user-input')
    )
      throw new HearthRuntimeError(
        'CHAT_BRANCH_BUSY',
        'Stop the active task before changing the conversation.',
      );
    if (thread.branch && !thread.branch.active)
      throw new HearthRuntimeError(
        'CHAT_VERSION_CHANGED',
        'The selected conversation version changed.',
      );
  }

  /** Selects a complete saved continuation, preserving the stable Tab identity. */
  selectVersion(
    input: ChatVersionSelectInput,
    sessions: SessionSnapshotStore,
  ): Promise<ChatTabCreateResult> {
    const source = this.requireActiveThread(input.threadId);
    const root = source.branch?.rootThreadId ?? source.id;
    return this.enqueue(root, async () => {
      const current = this.requireActiveThread(input.threadId);
      this.assertBranchIdle(current);
      const group = this.storage
        .listChatThreads(current.workspaceId)
        .filter((thread) => thread.branch?.rootThreadId === root);
      const target = resolveChatVersion(group, root, input.messageKey, input.variantThreadId);
      if (!target || !current.branch?.path[input.messageKey])
        throw new HearthRuntimeError(
          'CHAT_VERSION_NOT_FOUND',
          'The selected message version is unavailable.',
        );
      if (target.status === 'running' || target.activeTurnId || target.agentTurn)
        throw new HearthRuntimeError(
          'CHAT_BRANCH_BUSY',
          'Stop the active task before changing the conversation.',
        );
      const workspace = this.rebindVersion(
        sessions.getWorkspace(current.workspaceId),
        current.id,
        target.id,
      );
      const now = new Date().toISOString();
      const updated = group.map((thread) => ({
        ...thread,
        branch: {
          ...thread.branch!,
          active: thread.id === target.id,
          selectedAt: thread.id === target.id ? now : thread.branch!.selectedAt,
        },
      }));
      this.storage.commitChatBranch({ updatedThreads: updated, workspaceSession: workspace });
      sessions.adoptPersistedWorkspace(workspace);
      for (const thread of updated) this.publish(thread);
      return { workspaceSession: workspace, snapshot: this.get(target.id) };
    });
  }

  /** Restores a rejected edit without deleting its alternate transcript or ordinary draft. */
  private restoreUnstartedEdit(childId: ThreadId, snapshots: SessionSnapshotStore): boolean {
    const child = this.storage.getChatThread(childId);
    const pending = child?.branchSubmission;
    const source = pending && this.storage.getChatThread(pending.sourceThreadId);
    const message = pending && this.storage.getChatMessage(pending.messageId);
    if (!child?.branch || !pending || !source || message?.turnId) return false;
    if (
      !child.branch.active ||
      !snapshots
        .getWorkspace(child.workspaceId)
        .tabs.some((tab) => tab.kind === 'chat' && tab.threadId === childId)
    ) {
      this.publish(this.storage.saveChatThread({ ...child, branchSubmission: undefined }));
      return false;
    }
    const group = this.storage
      .listChatThreads(child.workspaceId)
      .filter((member) => member.branch?.rootThreadId === child.branch!.rootThreadId);
    const workspace = this.rebindVersion(
      snapshots.getWorkspace(child.workspaceId),
      child.id,
      source.id,
    );
    const updatedAt = new Date().toISOString();
    const updated = group.map((member) => ({
      ...member,
      branchSubmission: member.id === childId ? undefined : member.branchSubmission,
      branch: { ...member.branch!, active: member.id === source.id },
      ...(member.id === childId
        ? {
            status: 'failed' as const,
            activeTurnId: null,
            agentTurn: null,
            latestTurn: member.latestTurn
              ? { ...member.latestTurn, state: 'failed' as const, completedAt: updatedAt }
              : null,
          }
        : {}),
    }));
    this.storage.commitChatBranch({ updatedThreads: updated, workspaceSession: workspace });
    const current = this.storage.getChatThread(child.id)!;
    const failed = ChatMessageSchema.parse({
      ...message,
      id: pending.messageId,
      threadId: child.id,
      versionKey: pending.messageKey,
      role: 'user',
      source: 'user',
      content: pending.content,
      document: pending.document,
      ordinal: message?.ordinal ?? current.nextOrdinal,
      status: 'failed',
      createdAt: message?.createdAt ?? child.createdAt,
      updatedAt,
    });
    this.storage.saveChatMessageProjection(
      message ? current : { ...current, nextOrdinal: current.nextOrdinal + 1 },
      failed,
      randomUUID(),
      'message.failed',
    );
    snapshots.adoptPersistedWorkspace(workspace);
    for (const thread of updated) this.publish(thread);
    return true;
  }

  private rebindVersion(
    workspace: WorkspaceSession,
    source: ThreadId,
    target: ThreadId,
  ): WorkspaceSession {
    return WorkspaceSessionSchema.parse({
      ...workspace,
      updatedAt: new Date().toISOString(),
      tabs: workspace.tabs.map((tab) =>
        tab.kind === 'chat' && tab.threadId === source ? { ...tab, threadId: target } : tab,
      ),
    });
  }

  /** Uses durable boundaries and local projections without hydrating native transcripts. */
  private async editFromBoundary(
    input: ChatBranchInput,
    sessions: SessionSnapshotStore,
    current: ChatThread,
    user: ChatMessage,
    requestKey: string,
    queuedAt: number,
  ): Promise<ChatTabCreateResult> {
    const startedAt = performance.now();
    const phases: Record<string, number> = { queue: Math.round(startedAt - queuedAt) };
    let phaseAt = startedAt;
    const phase = (name: string) => {
      const now = performance.now();
      phases[name] = Math.round(now - phaseAt);
      phaseAt = now;
    };
    const boundary = user.editBoundary;
    if (!boundary || (boundary.kind !== 'empty' && !boundary.nativeId))
      throw new HearthRuntimeError(
        'CHAT_EDIT_BOUNDARY_UNAVAILABLE',
        'The message has no confirmed native edit boundary.',
      );
    const expectedKind =
      boundary.provider === 'codex'
        ? 'before-turn'
        : boundary.provider === 'claude'
          ? 'through-message'
          : boundary.provider === 'pi'
            ? 'before-entry'
            : 'before-message';
    if (boundary.kind !== 'empty' && boundary.kind !== expectedKind)
      throw new HearthRuntimeError(
        'CHAT_EDIT_BOUNDARY_UNAVAILABLE',
        'The edit boundary type does not match the Provider.',
      );
    const root = current.branch?.rootThreadId ?? current.id;
    const origin = this.storage.getChatThread(boundary.sourceThreadId);
    const originSession = origin && this.storage.getSession(origin.id);
    const cursor = originSession?.resumeCursor;
    const nativeId = cursor?.provider === 'codex' ? cursor.threadId : cursor?.sessionId;
    if (
      !origin ||
      !originSession ||
      origin.providerInstanceId !== current.providerInstanceId ||
      origin.workspaceId !== current.workspaceId ||
      (origin.branch?.rootThreadId ?? origin.id) !== root ||
      originSession.provider !== boundary.provider ||
      nativeId !== boundary.sessionId
    )
      throw new HearthRuntimeError(
        'CHAT_EDIT_BOUNDARY_UNAVAILABLE',
        'The native edit boundary no longer belongs to this conversation.',
      );
    const workspace = this.storage.getWorkspace(current.workspaceId)!;
    const selection = this.resolveModelSelection(
      current.providerInstanceId!,
      current.modelId!,
      current.modelOptions,
      false,
    );
    const childId = ThreadIdSchema.parse(randomUUID());
    let childSession: ProviderSession | undefined;
    let committed = false;
    let ownsChild = false;
    this.branching.add(root);
    try {
      await this.ensureProviderSession(origin, workspace.path, selection);
      const sourceCursor = JSON.stringify(this.storage.getSession(origin.id)?.resumeCursor);
      const readyCursor = this.storage.getSession(origin.id)?.resumeCursor;
      if (
        (readyCursor?.provider === 'codex' ? readyCursor.threadId : readyCursor?.sessionId) !==
        boundary.sessionId
      )
        throw new HearthRuntimeError(
          'CHAT_EDIT_STALE',
          'The native session changed before the fork.',
        );
      const adapter = this.providers.get(
        current.providerInstanceId!,
        originSession.providerAccountId ?? null,
      );
      const start = {
        threadId: childId,
        providerInstanceId: current.providerInstanceId!,
        cwd: workspace.path,
        runtimeMode: current.runtimeMode,
        autoAcceptPermissions: current.autoAcceptPermissions,
        modelSelection: selection,
      };
      phase('prepare');
      if (boundary.kind !== 'empty' && !adapter.forkContext)
        throw new HearthRuntimeError(
          'CHAT_BRANCH_UNSUPPORTED',
          'This Provider does not support conversation branching.',
        );
      childSession =
        boundary.kind === 'empty'
          ? await adapter.startSession(start)
          : await adapter.forkContext!({
              threadId: origin.id,
              targetThreadId: childId,
              ...(boundary.kind === 'before-turn' ? { beforeTurnId: boundary.nativeId } : {}),
              ...(boundary.kind === 'before-message'
                ? { exclusiveMessageId: boundary.nativeId }
                : {}),
              ...(boundary.kind === 'through-message'
                ? { inclusiveMessageId: boundary.nativeId }
                : {}),
              ...(boundary.kind === 'before-entry'
                ? { entryId: boundary.nativeId, position: 'before' as const }
                : {}),
            });
      childSession = { ...childSession, providerAccountId: originSession.providerAccountId };
      const childCursor = childSession.resumeCursor;
      const childNativeId =
        childCursor?.provider === 'codex' ? childCursor.threadId : childCursor?.sessionId;
      if (
        !childNativeId ||
        childNativeId === boundary.sessionId ||
        childSession.threadId !== childId ||
        childSession.provider !== boundary.provider
      )
        throw new HearthRuntimeError(
          'CHAT_BRANCH_BOUNDARY',
          'The Provider returned an invalid fork identity.',
        );
      ownsChild = true;
      phase('fork');
      const prefix = this.storage.readChatPrefix(current.id);
      const sameBoundary = prefix.messages.filter(
        (message) =>
          message.role === 'user' &&
          message.ordinal <= user.ordinal &&
          (message.id === user.id ||
            (boundary.groupId &&
              message.editBoundary?.groupId === boundary.groupId &&
              message.editBoundary.sourceThreadId === boundary.sourceThreadId &&
              message.editBoundary.sessionId === boundary.sessionId)),
      );
      const firstOrdinal = sameBoundary[0]?.ordinal ?? user.ordinal;
      const retained = sameBoundary.filter((message) => message.ordinal < user.ordinal);
      const editedContent = [
        ...retained.map((message) => parseUserAttachmentEnvelope(message.content).content),
        input.edit!.content,
      ]
        .filter(Boolean)
        .join('\n');
      const documents = [
        ...retained.flatMap((message) => (message.document ? [message.document] : [])),
        ...(input.edit!.document ? [input.edit!.document] : []),
      ];
      const availableFiles = new Set(
        documents.flatMap((doc) => [...doc.images, ...(doc.files ?? [])]).map((file) => file.name),
      );
      if (
        retained.some((message) =>
          parseUserAttachmentEnvelope(message.content).mentionedFiles.some(
            (file) => !availableFiles.has(file.name),
          ),
        )
      )
        throw new HearthRuntimeError(
          'CHAT_EDIT_ATTACHMENTS_UNAVAILABLE',
          'Attach the original files again before editing this imported message.',
        );
      const editedDocument =
        retained.length && documents.length
          ? {
              ...input.edit!.document,
              version: 1 as const,
              contexts: [
                ...new Map(
                  documents.flatMap((doc) => doc.contexts).map((value) => [value.id, value]),
                ).values(),
              ],
              images: [
                ...new Map(
                  documents.flatMap((doc) => doc.images).map((value) => [value.id, value]),
                ).values(),
              ],
              files: [
                ...new Map(
                  documents.flatMap((doc) => doc.files ?? []).map((value) => [value.id, value]),
                ).values(),
              ],
              inlineReferences: undefined,
              inlineSkills: undefined,
              nativeCommand: undefined,
            }
          : input.edit!.document;
      const originals = prefix.messages.filter((message) => message.ordinal < firstOrdinal);
      const originalActivities = prefix.activities.filter(
        (activity) => activity.ordinal < firstOrdinal,
      );
      const turns = new Map<string, TurnId>();
      const turn = (id?: string) => {
        if (!id) return undefined;
        if (!turns.has(id)) turns.set(id, TurnIdSchema.parse(randomUUID()));
        return turns.get(id);
      };
      const copiedDocuments = new Map<string, Promise<ChatDraftDocument | undefined>>();
      const copies = { images: new Map(), files: new Map() };
      const clone = (document?: ChatDraftDocument) => {
        const key = JSON.stringify(document);
        if (!copiedDocuments.has(key))
          copiedDocuments.set(
            key,
            this.attachments
              ? this.attachments.cloneDocument(current.id, childId, document, copies)
              : this.cloneBranchDocument(current.id, childId, document),
          );
        return copiedDocuments.get(key)!;
      };
      const messages: Array<{ value: ChatMessage }> = [];
      // Keep session-scoped provenance so later forks can verify and rebind rewritten IDs.
      for (const original of originals) {
        messages.push({
          value: {
            ...original,
            id: ChatMessageIdSchema.parse(randomUUID()),
            threadId: childId,
            turnId: turn(original.turnId),
            logicalTurnId: turn(original.logicalTurnId ?? original.turnId),
            itemId: undefined,
            blockId: undefined,
            versionKey: original.versionKey ?? original.id,
            document: await clone(original.document),
          },
        });
      }
      const activities = originalActivities.map((activity) => ({
        nativeKeys: [] as string[],
        value: {
          ...activity,
          id: randomUUID(),
          threadId: childId,
          turnId: turn(activity.turnId),
          logicalTurnId: turn(activity.logicalTurnId ?? activity.turnId),
        },
      }));
      const document = await clone(editedDocument);
      if (document) {
        delete document.sourcePlan;
        delete document.interactions;
      }
      phase('copy');
      const latest = this.requireActiveThread(current.id);
      this.assertBranchIdle(latest);
      if (
        this.closed ||
        JSON.stringify(this.storage.getSession(origin.id)?.resumeCursor) !== sourceCursor ||
        this.storage
          .readChatPrefix(current.id)
          .messages.findLast(
            (message) => message.role === 'user' && message.source !== 'agent-notification',
          )?.id !== user.id
      )
        throw new HearthRuntimeError(
          'CHAT_EDIT_STALE',
          'The conversation changed while preparing the edit.',
        );
      const workspaceSession = sessions.getWorkspace(current.workspaceId);
      if (
        !workspaceSession.tabs.some(
          (tab) => tab.kind === 'chat' && tab.id === input.tabId && tab.threadId === current.id,
        )
      )
        throw new HearthRuntimeError(
          'CHAT_TAB_NOT_FOUND',
          'The source Tab was closed while preparing the edit.',
        );
      const now = new Date().toISOString();
      const revisedId = ChatMessageIdSchema.parse(randomUUID());
      const key = user.versionKey ?? user.id;
      const sourcePath = { ...latest.branch?.path };
      if (!Object.hasOwn(sourcePath, key)) sourcePath[key] = latest.id;
      const child = ChatThreadSchema.parse({
        ...latest,
        id: childId,
        parentThreadId: null,
        branchOperationId: input.operationId,
        branchRequestKey: requestKey,
        branch: {
          rootThreadId: root,
          path: { ...sourcePath, [key]: childId },
          active: true,
          selectedAt: now,
        },
        branchSubmission: {
          sourceThreadId: current.id,
          messageId: revisedId,
          messageKey: key,
          content: editedContent,
          document,
        },
        contextAttachmentReferences: [
          ...(latest.contextAttachmentReferences ?? []),
          {
            threadId: current.id,
            imageIds: originals.flatMap(
              (message) => message.document?.images.map((image) => image.id) ?? [],
            ),
            fileIds: originals.flatMap(
              (message) => message.document?.files?.map((file) => file.id) ?? [],
            ),
          },
        ],
        historyExcludedMessageKeys: undefined,
        editDraft: undefined,
        draft: '',
        draftDocument: undefined,
        draftRevision: 0,
        failedComposerMessageIds: undefined,
        composerSubmissions: undefined,
        messageQueue: undefined,
        pendingPlanRequest: undefined,
        implementedPlans: undefined,
        dismissedPlanMessageIds: undefined,
        usage: undefined,
        turnConfiguration: undefined,
        composerBlock: undefined,
        status: 'idle',
        activeTurnId: null,
        agentTurn: null,
        latestTurn: null,
        createdAt: now,
        updatedAt: now,
        messageCount: messages.length,
        nextOrdinal:
          Math.max(
            -1,
            ...messages.map(({ value }) => value.ordinal),
            ...activities.map(({ value }) => value.ordinal),
          ) + 1,
      });
      const updated = this.storage
        .listChatThreads(current.workspaceId)
        .filter((thread) => thread.id === current.id || thread.branch?.rootThreadId === root)
        .map((thread) => ({
          ...thread,
          editDraft:
            thread.id === current.id ? { messageId: user.id, ...input.edit! } : thread.editDraft,
          branch: {
            rootThreadId: root,
            path: thread.id === current.id ? sourcePath : thread.branch!.path,
            active: false,
            selectedAt: thread.branch?.selectedAt ?? now,
          },
        }));
      const nextWorkspace = this.rebindVersion(workspaceSession, current.id, childId);
      this.storage.commitChatBranch({
        thread: child,
        session: childSession,
        messages,
        activities,
        updatedThreads: updated,
        workspaceSession: nextWorkspace,
      });
      committed = true;
      this.sessions.adoptFork(childSession);
      sessions.adoptPersistedWorkspace(nextWorkspace);
      for (const thread of updated) this.publish(thread);
      this.publish(child);
      this.acceptTurn({
        commandId: ChatCommandIdSchema.parse(input.operationId),
        threadId: childId,
        messageId: revisedId,
        content: editedContent,
        document,
        versionKey: key,
        createdAt: now,
        allowQueue: false,
      });
      const accepted = this.storage.getChatMessage(revisedId)!;
      this.storage.saveChatMessageProjection(
        this.storage.getChatThread(childId)!,
        { ...accepted, editBoundary: { ...boundary, groupId: undefined } },
        randomUUID(),
        'message.edit-boundary',
      );
      // The durable command owns startup from here; the request need not wait for the Provider.
      void this.providerOperations
        .get(childId)
        ?.then(() => {
          if (process.env.HEARTH_DEBUG_CHAT_TIMING === '1')
            console.debug('[chat-edit-startup]', {
              provider: boundary.provider,
              totalMs: Math.round(performance.now() - startedAt),
            });
          const saved = this.storage.getChatThread(childId);
          if (!saved?.branchSubmission) return;
          const message = this.storage.getChatMessage(revisedId);
          if (message?.turnId) {
            this.publish(this.storage.saveChatThread({ ...saved, branchSubmission: undefined }));
            const owner = this.storage.getChatThread(current.id);
            if (
              owner?.editDraft?.messageId === user.id &&
              owner.editDraft.content === input.edit!.content
            )
              this.publish(this.storage.saveChatThread({ ...owner, editDraft: undefined }));
          } else if (message?.status === 'failed') {
            this.restoreUnstartedEdit(childId, sessions);
          }
        })
        .catch(() => console.error('[chat-edit-recovery]', { threadId: childId }));
      phase('commit');
      if (process.env.HEARTH_DEBUG_CHAT_TIMING === '1')
        console.debug('[chat-edit]', {
          provider: boundary.provider,
          phases,
          totalMs: Math.round(performance.now() - startedAt),
          nativeHistoryReads: 0,
        });
      return { workspaceSession: nextWorkspace, snapshot: this.get(childId) };
    } catch (error) {
      if (committed) this.restoreUnstartedEdit(childId, sessions);
      else if (childSession && ownsChild)
        await this.sessions.releaseRemoved(childSession).catch(() => undefined);
      throw error;
    } finally {
      this.branching.delete(root);
    }
  }

  /** Forks native context first, then commits a recoverable conversation and its view atomically. */
  branch(input: ChatBranchInput, sessions: SessionSnapshotStore): Promise<ChatTabCreateResult> {
    const queuedAt = performance.now();
    const source = this.requireActiveThread(input.threadId);
    const root = source.branch?.rootThreadId ?? source.id;
    return this.enqueue(root, async () => {
      const replay = this.storage
        .listChatThreads(source.workspaceId)
        .find((thread) => thread.branchOperationId === input.operationId);
      const requestKey = createHash('sha256').update(JSON.stringify(input)).digest('hex');
      if (replay) {
        if (replay.branchRequestKey !== requestKey)
          throw new HearthRuntimeError(
            'CHAT_BRANCH_ID_CONFLICT',
            'The operation identifier belongs to a different request.',
          );
        const replayedSnapshot = this.get(replay.id);
        const lastUser = replayedSnapshot.messages.findLast(
          (message) => message.role === 'user' && message.source !== 'agent-notification',
        );
        if (input.edit && lastUser?.status === 'failed' && !lastUser.turnId)
          throw new HearthRuntimeError(
            'CHAT_EDIT_START_FAILED',
            'The revised message could not start. Your original conversation and edit are retained.',
          );
        return {
          workspaceSession: sessions.getWorkspace(source.workspaceId),
          snapshot: replayedSnapshot,
        };
      }
      if (this.closed)
        throw new HearthRuntimeError('RUNTIME_CLOSED', 'The application is shutting down.');
      const current = this.requireActiveThread(input.threadId);
      this.assertBranchIdle(current);
      const full = this.storage.readChatPrefix(current.id);
      const userMessages = full.messages.filter(
        (message) =>
          message.role === 'user' &&
          message.source !== 'agent-notification' &&
          (message.status !== 'failed' || Boolean(message.turnId)),
      );
      const visibleLastUser = full.messages.findLast(
        (message) =>
          message.role === 'user' &&
          message.source !== 'agent-notification' &&
          !current.failedComposerMessageIds?.includes(message.id),
      );
      const target = full.messages.find((message) => message.id === input.messageId);
      const user = input.edit
        ? target
        : userMessages.findLast((message) => message.ordinal < (target?.ordinal ?? -1));
      if (
        !target ||
        !user ||
        (input.edit &&
          (userMessages.at(-1)?.id !== target.id || visibleLastUser?.id !== target.id)) ||
        (!input.edit &&
          (target.role !== 'assistant' ||
            target.stream === 'reasoning' ||
            target.status !== 'done'))
      )
        throw new HearthRuntimeError(
          'CHAT_BRANCH_BOUNDARY',
          'The selected message is no longer a valid conversation boundary.',
        );
      const nextUser = userMessages.find((message) => message.ordinal > user.ordinal);
      if (
        !input.edit &&
        full.messages.some(
          (message) =>
            message.ordinal > target.ordinal &&
            (!nextUser || message.ordinal < nextUser.ordinal) &&
            message.role === 'assistant' &&
            message.stream !== 'reasoning',
        )
      )
        throw new HearthRuntimeError(
          'CHAT_BRANCH_BOUNDARY',
          'Choose the final response of the completed turn.',
        );
      if (
        input.edit &&
        !input.edit.content.trim() &&
        !input.edit.document?.images.length &&
        !input.edit.document?.files?.length &&
        !input.edit.document?.contexts.length
      )
        throw new HearthRuntimeError(
          'CHAT_MESSAGE_EMPTY',
          'Add text or an attachment before running.',
        );
      if (input.edit) {
        const envelope = parseUserAttachmentEnvelope(user.content);
        const owned = new Set(
          [
            ...(user.document?.images ?? []),
            ...(user.document?.files ?? []),
            ...(input.edit.document?.images ?? []),
            ...(input.edit.document?.files ?? []),
          ].map((file) => file.name),
        );
        if (envelope.mentionedFiles.some((file) => !owned.has(file.name)))
          throw new HearthRuntimeError(
            'CHAT_EDIT_ATTACHMENTS_UNAVAILABLE',
            'Attach the original files again before editing this imported message.',
          );
      }
      const workspace = this.storage.getWorkspace(current.workspaceId);
      if (
        !workspace ||
        workspace.availability !== 'available' ||
        !current.providerInstanceId ||
        !current.modelId
      )
        throw new HearthRuntimeError(
          'WORKSPACE_NOT_AVAILABLE',
          'The conversation workspace or Provider is unavailable.',
        );
      const currentWorkspace = sessions.getWorkspace(current.workspaceId);
      if (!currentWorkspace.tabGroups.some((group) => group.id === input.targetGroupId))
        throw new HearthRuntimeError(
          'WORKSPACE_TAB_GROUP_NOT_FOUND',
          'The selected Tab Group is unavailable.',
        );
      if (!input.edit && currentWorkspace.tabs.some((tab) => tab.id === input.tabId))
        throw new HearthRuntimeError(
          'WORKSPACE_TAB_ALREADY_EXISTS',
          'The selected Tab identifier is already used.',
        );
      if (
        input.edit &&
        !currentWorkspace.tabs.some(
          (tab) => tab.kind === 'chat' && tab.threadId === current.id && tab.id === input.tabId,
        )
      )
        throw new HearthRuntimeError('CHAT_TAB_NOT_FOUND', 'The source Tab is no longer open.');
      const isEditing = Boolean(input.edit);
      if (isEditing) {
        const edit = () =>
          this.editFromBoundary(input, sessions, current, user, requestKey, queuedAt);
        const originId = user.editBoundary?.sourceThreadId;
        // Reclamation owns the source Thread queue. Wait for any ongoing stop and keep
        // the source alive through fork preparation; the root queue is already held.
        return originId && originId !== root ? this.enqueue(originId, edit) : edit();
      }
      const selection = this.resolveModelSelection(
        current.providerInstanceId,
        current.modelId,
        current.modelOptions,
        false,
      );
      this.branching.add(root);
      let childSession: ProviderSession | undefined;
      let committed = false;
      let adapter: ProviderAdapter | undefined;
      try {
        const sourceSession = await this.ensureProviderSession(current, workspace.path, selection);
        const sourceCursor = JSON.stringify(this.storage.getSession(current.id)?.resumeCursor);
        adapter = this.providers.get(
          current.providerInstanceId,
          sourceSession.providerAccountId ?? null,
        );
        if (!adapter.forkContext || !adapter.readHistory || !sourceSession.resumeCursor)
          throw new HearthRuntimeError(
            'CHAT_BRANCH_UNSUPPORTED',
            'This Provider does not support conversation branching.',
          );
        const read = async (session: ProviderSession) => {
          const cursor = session.resumeCursor!;
          const transcript = await adapter!.readHistory!(
            {
              nativeSessionId: cursor.provider === 'codex' ? cursor.threadId : cursor.sessionId,
              createdAt: session.createdAt,
              updatedAt: session.updatedAt,
              title: current.title,
              ...(cursor.provider === 'pi' ? { locator: cursor.sessionFile } : {}),
            },
            workspace.path,
          );
          const nativeSessionId = cursor.provider === 'codex' ? cursor.threadId : cursor.sessionId;
          transcript.messages = transcript.messages.map((message) => ({
            ...message,
            providerRefs: { ...message.providerRefs, sessionId: nativeSessionId },
          }));
          if (cursor.provider === 'claude' && cursor.resumeSessionAt) {
            const boundaries = [...transcript.messages, ...transcript.activities].filter(
              (row) => row.providerRefs?.messageId === cursor.resumeSessionAt,
            );
            if (!boundaries.length)
              throw new HearthRuntimeError(
                'CHAT_BRANCH_BOUNDARY',
                'The saved native context boundary is unavailable.',
              );
            const ordinal = Math.max(...boundaries.map((row) => row.sourceOrdinal));
            return {
              ...transcript,
              messages: transcript.messages.filter((row) => row.sourceOrdinal <= ordinal),
              activities: transcript.activities.filter((row) => row.sourceOrdinal <= ordinal),
            };
          }
          return transcript;
        };
        const native = await read(sourceSession);
        const nativeGroups = nativeUserGroups(native.messages, adapter.kind);
        const nativeCursor = native.resumeCursor;
        const nativeSessionId =
          nativeCursor.provider === 'codex' ? nativeCursor.threadId : nativeCursor.sessionId;
        const nativeOwners = new Map<string, ThreadId>();
        for (const member of this.storage.listChatThreads(current.workspaceId)) {
          if (
            member.providerInstanceId !== current.providerInstanceId ||
            (member.branch?.rootThreadId ?? member.id) !== root
          )
            continue;
          const session = this.storage.getSession(member.id);
          const cursor = session?.resumeCursor;
          if (
            session?.provider !== adapter.kind ||
            !cursor ||
            (session.providerAccountId ?? null) !== (sourceSession.providerAccountId ?? null)
          )
            continue;
          nativeOwners.set(
            cursor.provider === 'codex' ? cursor.threadId : cursor.sessionId,
            member.id,
          );
        }
        let matchingUsers = userMessages;
        const inherited = new Map<ThreadId, ChatMessage[]>();
        for (const message of userMessages) {
          const refs = message.nativeRefs;
          if (!refs || refs.sessionId === nativeSessionId) continue;
          // An edit boundary can predate the session that received the revised prompt.
          const ownerId =
            refs.provider === adapter.kind ? nativeOwners.get(refs.sessionId) : undefined;
          if (!ownerId)
            throw new HearthRuntimeError(
              'CHAT_BRANCH_BOUNDARY',
              'The inherited native context is unavailable.',
            );
          const rows = inherited.get(ownerId) ?? [];
          rows.push(message);
          inherited.set(ownerId, rows);
        }
        // Ordinary forks can hydrate history; edit submission keeps its fast path unchanged.
        for (const [ownerId, rows] of inherited) {
          const resolve = async () => {
            const owner = this.storage.getChatThread(ownerId);
            const session = this.storage.getSession(ownerId);
            const cursor = session?.resumeCursor;
            const sessionId = cursor?.provider === 'codex' ? cursor.threadId : cursor?.sessionId;
            if (
              !owner ||
              !session ||
              !cursor ||
              owner.providerInstanceId !== current.providerInstanceId ||
              owner.workspaceId !== current.workspaceId ||
              (owner.branch?.rootThreadId ?? owner.id) !== root ||
              session.provider !== adapter!.kind ||
              (session.providerAccountId ?? null) !== (sourceSession.providerAccountId ?? null)
            )
              throw new HearthRuntimeError(
                'CHAT_BRANCH_BOUNDARY',
                'The inherited native context is unavailable.',
              );
            if (rows.some((message) => message.nativeRefs?.sessionId !== sessionId))
              throw new HearthRuntimeError(
                'CHAT_BRANCH_BOUNDARY',
                'The inherited native session changed while preparing the fork.',
              );
            const remapped = new Map(
              remapInheritedUserRefs(rows, await read(session), native).map((message) => [
                message.id,
                message,
              ]),
            );
            matchingUsers = matchingUsers.map((message) => remapped.get(message.id) ?? message);
          };
          if (ownerId === root) await resolve();
          else await this.enqueue(ownerId, resolve);
        }
        const nativeTexts = new Set(
          nativeGroups.flatMap((group) => [
            group
              .map((message) => message.content)
              .join('\n')
              .trim(),
            ...group.map((message) => message.content.trim()),
          ]),
        );
        const imageDigests = new Map<string, string[]>();
        if (this.attachments)
          for (const message of userMessages) {
            if (
              message.nativeRefs ||
              !message.document?.images.length ||
              !nativeTexts.has(message.content.trim())
            )
              continue;
            try {
              const digests: string[] = [];
              for (const image of message.document.images)
                digests.push(
                  branchImageDigest((await this.attachments.read(current.id, image.id)).data),
                );
              imageDigests.set(message.id, digests);
            } catch {
              // Missing bytes leave the legacy boundary unverifiable; no text-only fallback.
            }
          }
        const originalUsersById = new Map(userMessages.map((message) => [message.id, message]));
        const localGroups = chatUserGroups(matchingUsers, nativeGroups, imageDigests).map((group) =>
          group.map((message) => originalUsersById.get(message.id)!),
        );
        const index = localGroups.findIndex((group) =>
          group.some((message) => message.id === user.id),
        );
        const nativeUser = nativeGroups[index]?.[0];
        if (!nativeUser)
          throw new HearthRuntimeError(
            'CHAT_BRANCH_BOUNDARY',
            'The native message boundary could not be verified. The original conversation is unchanged.',
          );
        const nativeNext = nativeGroups[index + 1]?.[0];
        const firstUser = localGroups[index]![0]!;
        const emptyContext = Boolean(input.edit && firstUser.id === userMessages[0]?.id);
        const matchedUsers = new Set(localGroups.flat().map((message) => message.id));
        const detachedHistory = userMessages.some((message) => !matchedUsers.has(message.id));
        const retainedBlocks = input.edit
          ? localGroups[index]!.filter((message) => message.ordinal < user.ordinal)
          : [];
        const retainedText = retainedBlocks
          .map((message) => parseUserAttachmentEnvelope(message.content).content)
          .filter(Boolean)
          .join('\n');
        const editedContent =
          input.edit && retainedText
            ? `${retainedText}\n${input.edit.content}`
            : input.edit?.content;
        const retainedDocuments = retainedBlocks.flatMap((message) =>
          message.document ? [message.document] : [],
        );
        const editDocuments = [
          ...retainedDocuments,
          ...(input.edit?.document ? [input.edit!.document] : []),
        ];
        const availableFiles = new Set(
          editDocuments
            .flatMap((doc) => [...doc.images, ...(doc.files ?? [])])
            .map((file) => file.name),
        );
        if (
          retainedBlocks.some((message) =>
            parseUserAttachmentEnvelope(message.content).mentionedFiles.some(
              (file) => !availableFiles.has(file.name),
            ),
          )
        )
          throw new HearthRuntimeError(
            'CHAT_EDIT_ATTACHMENTS_UNAVAILABLE',
            'Attach the original files again before editing this imported message.',
          );
        // Prepending retained text invalidates the edited block's semantic offsets.
        const editedDocument =
          retainedDocuments.length || (retainedText && input.edit?.document)
            ? {
                ...input.edit?.document,
                version: 1 as const,
                contexts: [
                  ...new Map(
                    editDocuments
                      .flatMap((doc) => doc.contexts)
                      .map((context) => [context.id, context]),
                  ).values(),
                ],
                images: [
                  ...new Map(
                    editDocuments.flatMap((doc) => doc.images).map((image) => [image.id, image]),
                  ).values(),
                ],
                files: [
                  ...new Map(
                    editDocuments.flatMap((doc) => doc.files ?? []).map((file) => [file.id, file]),
                  ).values(),
                ],
                inlineReferences: undefined,
                inlineSkills: undefined,
                nativeCommand: undefined,
              }
            : input.edit?.document;
        const nativeRows = [...native.messages, ...native.activities].sort(
          (a, b) => a.sourceOrdinal - b.sourceOrdinal,
        );
        const prefix = nativeRows.filter((row) =>
          input.edit
            ? row.sourceOrdinal < nativeUser.sourceOrdinal
            : !nativeNext || row.sourceOrdinal < nativeNext.sourceOrdinal,
        );
        const last = prefix.at(-1);
        const lastNativeMessage = prefix.findLast((row) => 'role' in row);
        if (
          !emptyContext &&
          ((adapter.kind === 'codex' &&
            !(input.edit ? nativeUser.nativeTurnId : lastNativeMessage?.nativeTurnId)) ||
            (adapter.kind === 'opencode' && input.edit && !nativeUser.providerRefs?.messageId) ||
            (adapter.kind === 'pi' && !(input.edit ? nativeUser : last)?.providerRefs?.entryId))
        )
          throw new HearthRuntimeError(
            'CHAT_BRANCH_BOUNDARY',
            'The native message boundary is unavailable.',
          );
        if (!emptyContext && adapter.kind === 'claude' && !last?.providerRefs?.messageId)
          throw new HearthRuntimeError(
            'CHAT_BRANCH_BOUNDARY',
            'The native boundary preceding this message is unavailable.',
          );
        const childId = ThreadIdSchema.parse(randomUUID());
        const start = {
          threadId: childId,
          providerInstanceId: current.providerInstanceId,
          cwd: workspace.path,
          runtimeMode: current.runtimeMode,
          autoAcceptPermissions: current.autoAcceptPermissions,
          modelSelection: selection,
        };
        childSession = emptyContext
          ? await adapter.startSession(start)
          : await adapter.forkContext({
              threadId: current.id,
              targetThreadId: childId,
              ...(input.edit
                ? { beforeTurnId: nativeUser.nativeTurnId }
                : {
                    lastTurnId:
                      lastNativeMessage && 'nativeTurnId' in lastNativeMessage
                        ? lastNativeMessage.nativeTurnId
                        : undefined,
                  }),
              inclusiveMessageId: last?.providerRefs?.messageId,
              exclusiveMessageId: (input.edit ? nativeUser : nativeNext)?.providerRefs?.messageId,
              entryId: input.edit ? nativeUser.providerRefs?.entryId : last?.providerRefs?.entryId,
              position: input.edit ? 'before' : 'at',
            });
        childSession = { ...childSession, providerAccountId: sourceSession.providerAccountId };
        const childNative = emptyContext
          ? { ...native, messages: [], activities: [], resumeCursor: childSession.resumeCursor! }
          : await read(childSession);
        const childGroups = nativeUserGroups(childNative.messages, adapter.kind);
        assertNativePrefix(
          emptyContext ? [] : native.messages.filter((message) => prefix.includes(message)),
          childNative.messages,
        );
        if (childGroups.length !== index + (input.edit ? 0 : 1))
          throw new HearthRuntimeError(
            'CHAT_BRANCH_BOUNDARY',
            'The Provider returned an unexpected conversation prefix.',
          );
        const projected = await this.projectProviderHistory(
          current.providerInstanceId,
          childSession.providerAccountId,
          childSession.resumeCursor!.provider === 'codex'
            ? childSession.resumeCursor!.threadId
            : childSession.resumeCursor!.sessionId,
          childId,
          childNative,
        );
        const localPrefix = full.messages.filter((message) =>
          input.edit
            ? message.ordinal < firstUser.ordinal
            : !nextUser || message.ordinal < nextUser.ordinal,
        );
        const originalUsers = new Map<string, ChatMessage>();
        for (const [groupIndex, group] of childGroups.entries()) {
          const originals = localGroups[groupIndex]!;
          for (const [blockIndex, block] of group.entries()) {
            const original =
              originals.length === group.length
                ? originals[blockIndex]
                : blockIndex === group.length - 1
                  ? originals.at(-1)
                  : undefined;
            if (original) originalUsers.set(block.key, original);
          }
        }
        const sourceTurns = new Map<TurnId, TurnId>();
        const copiedMessages = new Set<string>();
        const displayOrdinals = new Map<string, number>();
        const excludedMessageKeys: string[] = [];
        for (const item of projected.messages) {
          const projectedTurn = item.value.logicalTurnId ?? item.value.turnId;
          const sourceTurn = projectedTurn ? sourceTurns.get(projectedTurn) : undefined;
          const original =
            item.value.role === 'user' && item.value.source !== 'agent-notification'
              ? originalUsers.get(item.nativeKey)
              : localPrefix.find(
                  (message) =>
                    !copiedMessages.has(message.id) &&
                    (!detachedHistory || Boolean(sourceTurn)) &&
                    (!sourceTurn || (message.logicalTurnId ?? message.turnId) === sourceTurn) &&
                    message.role === item.value.role &&
                    message.content === item.value.content,
                );
          if (original) {
            displayOrdinals.set(item.value.id, original.ordinal);
            copiedMessages.add(original.id);
            const originalTurn = original.logicalTurnId ?? original.turnId;
            if (projectedTurn && originalTurn && original.role === 'user')
              sourceTurns.set(projectedTurn, originalTurn);
            const originalUser = originalTurn
              ? localPrefix.find(
                  (message) =>
                    message.role === 'user' &&
                    message.source !== 'agent-notification' &&
                    (message.logicalTurnId ?? message.turnId) === originalTurn,
                )
              : undefined;
            item.value = {
              ...item.value,
              createdAt: original.createdAt,
              updatedAt: original.updatedAt,
              lastContentAt: original.lastContentAt,
              turnTiming:
                current.latestTurn?.completedAt &&
                current.latestTurn.turnId === (original.logicalTurnId ?? original.turnId)
                  ? {
                      startedAt: current.latestTurn.startedAt ?? current.latestTurn.requestedAt,
                      completedAt: current.latestTurn.completedAt,
                    }
                  : (original.turnTiming ??
                    (original.role === 'assistant' && originalUser
                      ? { startedAt: originalUser.createdAt, completedAt: original.updatedAt }
                      : undefined)),
              versionKey: original.versionKey ?? original.id,
              document: await this.cloneBranchDocument(current.id, childId, original.document),
              interactionMode: original.interactionMode,
              interrupted: original.interrupted,
            };
          } else if (detachedHistory) {
            excludedMessageKeys.push(item.nativeKey);
          }
        }
        const copiedActivities = new Set<string>();
        const retainedActivityTurns = new Map<string, TurnId>();
        for (const item of projected.activities) {
          const projectedTurn = item.value.logicalTurnId ?? item.value.turnId;
          const sourceTurn = projectedTurn ? sourceTurns.get(projectedTurn) : undefined;
          const candidates = full.activities.filter(
            (activity) =>
              !copiedActivities.has(activity.id) &&
              activity.kind === item.value.kind &&
              (!sourceTurn || (activity.logicalTurnId ?? activity.turnId) === sourceTurn),
          );
          // Native item identities take precedence; tool call identities are only unique within a Turn.
          const original =
            (item.value.itemId
              ? candidates.find((activity) => activity.itemId === item.value.itemId)
              : undefined) ??
            (sourceTurn && item.value.toolCallId
              ? candidates.find((activity) => activity.toolCallId === item.value.toolCallId)
              : undefined);
          if (original) {
            displayOrdinals.set(item.value.id, original.ordinal);
            copiedActivities.add(original.id);
            item.value = {
              ...item.value,
              createdAt: original.createdAt,
              updatedAt: original.updatedAt,
              detail: original.detail ?? item.value.detail,
              payload: { ...original.payload, historical: true },
              interaction: original.interaction,
              answerDetails: original.answerDetails,
              steps: original.steps,
              status: ['running', 'pending'].includes(original.status)
                ? 'resolved'
                : original.status,
            };
          }
        }
        for (const original of full.activities) {
          if (
            copiedActivities.has(original.id) ||
            (input.edit
              ? original.ordinal >= firstUser.ordinal
              : nextUser && original.ordinal >= nextUser.ordinal)
          )
            continue;
          // Locally answered interactions and execution summaries have no native transcript row.
          if (
            !detachedHistory &&
            !['approval', 'user-input'].includes(original.kind) &&
            !original.eventType.startsWith('chat.agent.')
          )
            continue;
          const preceding = localPrefix.findLast((message) => message.ordinal <= original.ordinal);
          const mapped = preceding
            ? projected.messages.find(
                (item) => item.value.versionKey === (preceding.versionKey ?? preceding.id),
              )?.value
            : undefined;
          projected.activities.push({
            nativeKeys: [],
            value: {
              ...original,
              id: randomUUID(),
              threadId: childId,
              turnId: mapped?.turnId,
              logicalTurnId: mapped?.logicalTurnId,
              ordinal: mapped?.ordinal ?? 0,
              status: 'resolved',
              payload: { ...original.payload, historical: true },
            },
          });
          displayOrdinals.set(projected.activities.at(-1)!.value.id, original.ordinal);
          const originalTurn = original.logicalTurnId ?? original.turnId;
          if (originalTurn)
            retainedActivityTurns.set(projected.activities.at(-1)!.value.id, originalTurn);
        }
        // Compaction changes model context, not the history the user already saw.
        const branchMessages: Array<{ nativeKey?: string; value: ChatMessage }> =
          projected.messages.filter((item) => !excludedMessageKeys.includes(item.nativeKey));
        if (detachedHistory) {
          const mappedTurns = new Map([...sourceTurns].map(([child, source]) => [source, child]));
          for (const original of localPrefix) {
            if (copiedMessages.has(original.id)) continue;
            const originalTurn = original.logicalTurnId ?? original.turnId;
            let turnId = originalTurn ? mappedTurns.get(originalTurn) : undefined;
            if (!turnId && originalTurn) {
              turnId = TurnIdSchema.parse(randomUUID());
              mappedTurns.set(originalTurn, turnId);
            }
            const value: ChatMessage = {
              ...original,
              id: ChatMessageIdSchema.parse(randomUUID()),
              threadId: childId,
              turnId,
              logicalTurnId: turnId,
              itemId: undefined,
              blockId: undefined,
              nativeRefs: undefined,
              versionKey: original.versionKey ?? original.id,
              document: await this.cloneBranchDocument(current.id, childId, original.document),
            };
            branchMessages.push({ value });
            displayOrdinals.set(value.id, original.ordinal);
          }
          for (const item of projected.activities) {
            const originalTurn = retainedActivityTurns.get(item.value.id);
            if (originalTurn) {
              const turnId = mappedTurns.get(originalTurn);
              item.value = { ...item.value, turnId, logicalTurnId: turnId };
            }
          }
          const rows = [
            ...branchMessages.map((item) => item.value),
            ...projected.activities.map((item) => item.value),
          ];
          rows.sort(
            (a, b) =>
              (displayOrdinals.get(a.id) ?? a.ordinal) - (displayOrdinals.get(b.id) ?? b.ordinal),
          );
          rows.forEach((row, ordinal) => {
            row.ordinal = ordinal;
          });
          branchMessages.sort((a, b) => a.value.ordinal - b.value.ordinal);
        }
        const editDocument = input.edit
          ? await this.cloneBranchDocument(current.id, childId, editedDocument)
          : undefined;
        if (editDocument) {
          delete editDocument.sourcePlan;
          delete editDocument.interactions;
        }
        if (this.closed)
          throw new HearthRuntimeError('RUNTIME_CLOSED', 'The application is shutting down.');
        const latest = this.requireActiveThread(current.id);
        this.assertBranchIdle(latest);
        if (JSON.stringify(this.storage.getSession(current.id)?.resumeCursor) !== sourceCursor)
          throw new HearthRuntimeError(
            'CHAT_EDIT_STALE',
            'The native session changed while branching.',
          );
        if (
          this.storage
            .readChatPrefix(current.id)
            .messages.findLast(
              (message) =>
                message.role === 'user' &&
                message.source !== 'agent-notification' &&
                (message.status !== 'failed' || Boolean(message.turnId)),
            )?.id !== userMessages.at(-1)?.id
        )
          throw new HearthRuntimeError(
            'CHAT_EDIT_STALE',
            'The conversation changed while branching.',
          );
        const now = new Date().toISOString();
        const revisedMessageId = ChatMessageIdSchema.parse(randomUUID());
        const key = user.versionKey ?? user.id;
        const sourcePath = { ...latest.branch?.path };
        if (input.edit && !Object.hasOwn(sourcePath, key)) sourcePath[key] = latest.id;
        const assetOwners = new Map<
          string,
          { threadId: ThreadId; imageIds: Set<string>; fileIds: Set<string> }
        >();
        const preserveAssets = (reference: {
          threadId: ThreadId;
          imageIds: string[];
          fileIds: string[];
        }) => {
          const owned = assetOwners.get(reference.threadId) ?? {
            threadId: reference.threadId,
            imageIds: new Set<string>(),
            fileIds: new Set<string>(),
          };
          for (const id of reference.imageIds) owned.imageIds.add(id);
          for (const id of reference.fileIds) owned.fileIds.add(id);
          assetOwners.set(reference.threadId, owned);
        };
        for (const reference of latest.contextAttachmentReferences ?? []) preserveAssets(reference);
        preserveAssets({
          threadId: current.id,
          imageIds: localPrefix.flatMap(
            (message) => message.document?.images.map((image) => image.id) ?? [],
          ),
          fileIds: localPrefix.flatMap(
            (message) => message.document?.files?.map((file) => file.id) ?? [],
          ),
        });
        const contextAttachmentReferences = [...assetOwners.values()]
          .filter((owner) => owner.imageIds.size || owner.fileIds.size)
          .map((owner) => ({
            threadId: owner.threadId,
            imageIds: [...owner.imageIds],
            fileIds: [...owner.fileIds],
          }));
        const child = ChatThreadSchema.parse({
          ...latest,
          id: childId,
          contextAttachmentReferences,
          parentThreadId: null,
          // Reserve suffix space without splitting a UTF-16 surrogate pair.
          title: input.edit
            ? latest.title
            : `${latest.title.slice(0, 153).replace(/[\uD800-\uDBFF]$/u, '')} (fork)`,
          branchOperationId: input.operationId,
          historyExcludedMessageKeys: excludedMessageKeys.length ? excludedMessageKeys : undefined,
          branchRequestKey: requestKey,
          branchSubmission: input.edit
            ? {
                sourceThreadId: current.id,
                messageId: revisedMessageId,
                messageKey: key,
                content: editedContent!,
                document: editDocument,
              }
            : undefined,
          branch: input.edit
            ? {
                rootThreadId: root,
                path: { ...sourcePath, [key]: childId },
                active: true,
                selectedAt: now,
              }
            : undefined,
          editDraft: undefined,
          draft: '',
          draftDocument: undefined,
          draftRevision: 0,
          failedComposerMessageIds: undefined,
          composerSubmissions: undefined,
          messageQueue: undefined,
          pendingPlanRequest: undefined,
          implementedPlans: undefined,
          dismissedPlanMessageIds: projected.messages
            .filter((item) => item.value.proposedPlan || extractProposedPlan(item.value.content))
            .map((item) => item.value.id),
          status: 'idle',
          activeTurnId: null,
          agentTurn: null,
          latestTurn: null,
          usage: undefined,
          turnConfiguration: undefined,
          composerBlock: undefined,
          configurationLocked: true,
          createdAt: now,
          updatedAt: now,
          messageCount: branchMessages.length,
          nextOrdinal:
            Math.max(
              -1,
              ...branchMessages.map((item) => item.value.ordinal),
              ...projected.activities.map((item) => item.value.ordinal),
            ) + 1,
        });
        const liveWorkspace = sessions.getWorkspace(current.workspaceId);
        if (
          input.edit &&
          !liveWorkspace.tabs.some(
            (tab) => tab.kind === 'chat' && tab.id === input.tabId && tab.threadId === current.id,
          )
        )
          throw new HearthRuntimeError(
            'CHAT_TAB_NOT_FOUND',
            'The source Tab was closed while preparing the edit.',
          );
        if (!liveWorkspace.tabGroups.some((group) => group.id === input.targetGroupId))
          throw new HearthRuntimeError(
            'WORKSPACE_TAB_GROUP_NOT_FOUND',
            'The target Tab Group was closed while branching.',
          );
        const nextWorkspace = input.edit
          ? this.rebindVersion(liveWorkspace, current.id, childId)
          : insertWorkspaceTab(
              liveWorkspace,
              ChatTabSchema.parse({
                id: input.tabId,
                kind: 'chat',
                title: child.title,
                status: 'ready',
                workspaceId: child.workspaceId,
                threadId: childId,
                createdAt: now,
              }),
              input.targetGroupId,
            );
        const updated = input.edit
          ? this.storage
              .listChatThreads(current.workspaceId)
              .filter((thread) => thread.id === current.id || thread.branch?.rootThreadId === root)
              .map((thread) => ({
                ...thread,
                editDraft:
                  thread.id === current.id
                    ? { messageId: user.id, ...input.edit! }
                    : thread.editDraft,
                branch: {
                  rootThreadId: root,
                  path: thread.id === current.id ? sourcePath : thread.branch!.path,
                  active: false,
                  selectedAt: thread.branch?.selectedAt ?? now,
                },
              }))
          : [];
        this.storage.commitChatBranch({
          thread: child,
          session: childSession,
          messages: branchMessages,
          activities: projected.activities,
          updatedThreads: updated,
          workspaceSession: nextWorkspace,
        });
        committed = true;
        this.sessions.adoptFork(childSession);
        sessions.adoptPersistedWorkspace(nextWorkspace);
        for (const thread of updated) this.publish(thread);
        this.publish(child);
        if (input.edit) {
          const submission = {
            commandId: ChatCommandIdSchema.parse(input.operationId),
            threadId: childId,
            messageId: revisedMessageId,
            content: editedContent!,
            document: editDocument,
            versionKey: key,
            createdAt: now,
            allowQueue: false,
          };
          this.acceptTurn(submission);
          await this.providerOperations.get(childId);
          const failed = this.storage.getChatMessage(submission.messageId);
          if (
            (failed?.status === 'failed' && !failed.turnId) ||
            (this.closed && !this.storage.getChatThread(childId)?.branchSubmission?.dispatched)
          ) {
            this.restoreUnstartedEdit(childId, sessions);
            throw new HearthRuntimeError(
              'CHAT_EDIT_START_FAILED',
              'The revised message could not start. Your original conversation and edit are retained.',
            );
          }
          const savedChild = this.storage.getChatThread(childId);
          if (savedChild && failed?.turnId)
            this.publish(
              this.storage.saveChatThread({ ...savedChild, branchSubmission: undefined }),
            );
          const owner = this.storage.getChatThread(current.id);
          if (owner && failed?.turnId)
            this.publish(this.storage.saveChatThread({ ...owner, editDraft: undefined }));
        }
        return {
          workspaceSession: sessions.getWorkspace(current.workspaceId),
          snapshot: this.get(childId),
        };
      } catch (error) {
        if (committed && input.edit && childSession)
          this.restoreUnstartedEdit(childSession.threadId, sessions);
        if (childSession && !committed)
          await this.sessions.releaseRemoved(childSession).catch(() => undefined);
        throw error;
      } finally {
        this.branching.delete(root);
      }
    });
  }

  /** Atomically creates one durable Thread and its initial Tab. */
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
        agents: [],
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
        Boolean(thread.messageQueue?.items.length) ||
        this.storage.getSession(thread.id)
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
    const original = this.requireActiveThread(input.threadId);
    if (original.branch && !original.branch.active) {
      const active = this.storage
        .listChatThreads(original.workspaceId)
        .find(
          (thread) =>
            thread.branch?.rootThreadId === original.branch!.rootThreadId && thread.branch.active,
        );
      if (active) input = { ...input, threadId: active.id };
    }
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

  /** Creates one independently resumable child conversation and starts its first task. */
  createAgent(input: ChatAgentCreateInput): ChatAgentDescriptor {
    const storedParent = this.requireActiveThread(input.parentThreadId);
    const parent =
      storedParent.status === 'running'
        ? { ...storedParent, ...storedParent.turnConfiguration }
        : storedParent;
    if ((input.providerInstanceId === undefined) !== (input.modelId === undefined))
      throw new HearthRuntimeError(
        'CHAT_THREAD_CONFIGURATION_REQUIRED',
        'Provider and model must be selected together.',
      );
    const childInstanceId = input.providerInstanceId ?? parent.providerInstanceId ?? undefined;
    const child = ChatThreadSchema.parse({
      ...this.buildThread({
        workspaceId: input.workspaceId ?? parent.workspaceId,
        providerInstanceId: childInstanceId,
        modelId: input.modelId ?? parent.modelId ?? undefined,
        modelOptions: input.modelOptions ?? parent.modelOptions,
        runtimeMode: parent.runtimeMode,
        interactionMode: 'default',
        autoAcceptPermissions: parent.autoAcceptPermissions,
      }),
      title: input.title,
      manualTitle: true,
      parentThreadId: parent.id,
      createdBy: 'agent',
      ...this.inheritedProviderAccount(parent, childInstanceId),
    });
    this.storage.createChatThread(child);
    this.enqueueAgentCommand(parent.id, child.id, input.prompt, 'task');
    this.publish(storedParent, 'immediate', { invalidate: true });
    void this.drainAgentQueue(child.id);
    return this.agentDescriptor(parent.id, child);
  }

  /** Resolves a session's adapter for cleanup, or undefined once its Provider or account is gone. */
  private sessionAdapter(
    instanceId: ProviderInstanceId,
    accountId: ProviderAccountId | null | undefined,
  ): ProviderAdapter | undefined {
    if (typeof this.providers.findAdapter === 'function')
      return this.providers.findAdapter(instanceId, accountId);
    return this.providers.get(instanceId, accountId ?? null);
  }

  /** Keeps a child on its parent's account when both use the same Provider instance. */
  private inheritedProviderAccount(
    parent: ChatThread,
    childInstanceId: ProviderInstanceId | undefined,
  ): { providerAccountId?: ProviderAccountId | null } {
    if (!childInstanceId) return {};
    const parentSession = this.storage.getSession?.(parent.id);
    if (parentSession?.providerInstanceId === childInstanceId)
      return { providerAccountId: parentSession.providerAccountId ?? null };
    if (parent.providerInstanceId === childInstanceId && parent.providerAccountId !== undefined)
      return { providerAccountId: parent.providerAccountId };
    return {};
  }

  /** Queues another task for a managed child without racing its active turn. */
  promptAgent(input: ChatAgentPromptInput): { commandId: string; status: 'queued' } {
    const child = this.requireManagedDescendant(input.parentThreadId, input.threadId);
    const command = this.enqueueAgentCommand(input.parentThreadId, child.id, input.prompt, 'task');
    void this.drainAgentQueue(child.id);
    return { commandId: command.id, status: 'queued' };
  }

  listAgents(parentThreadId: ThreadId): ChatAgentDescriptor[] {
    this.requireActiveThread(parentThreadId);
    return this.listAgentDescriptors(parentThreadId);
  }

  /** Reads one child execution without granting it a writable Chat identity. */
  readAgent(
    parentThreadId: ThreadId,
    agentId: string,
    options: ChatAgentPageOptions = {},
  ): ChatAgentDetailSnapshot {
    const parentThread = this.storage.getChatThread(parentThreadId);
    if (!parentThread)
      throw new HearthRuntimeError('CHAT_NOT_FOUND', 'The conversation is unavailable.');
    if (parentThread.archivedAt || parentThread.archiveOperation)
      throw new HearthRuntimeError(
        'CHAT_ARCHIVED',
        'Restore this conversation before opening its Agents.',
      );
    const agents = [
      ...this.listAgentDescriptors(parentThreadId),
      ...(this.storage.listChatProviderAgents?.(parentThreadId) ?? []),
    ];
    const agent =
      agents.find((candidate) => candidate.id === agentId) ??
      this.storage.getHistoricalChatAgent?.(parentThreadId, agentId);
    if (!agent)
      throw new HearthRuntimeError('CHAT_AGENT_NOT_FOUND', 'The selected Agent is unavailable.');
    const context = {
      workspacePath: this.storage.getWorkspace?.(agent.workspaceId)?.path,
      children: [
        ...agents.filter((child) => child.parentAgentId === agent.id),
        ...(agent.threadId
          ? (this.storage.listChatProviderAgents?.(agent.threadId) ?? []).filter(
              (child) => !child.parentAgentId,
            )
          : []),
      ],
      parentAgent:
        agents.find((candidate) => candidate.id === agent.parentAgentId) ??
        (parentThread.parentThreadId
          ? this.agentDescriptor(parentThread.parentThreadId, parentThread)
          : undefined),
    };
    if (agent.kind === 'managed' && agent.threadId) {
      const child = this.storage.getChatAgentPage
        ? {
            ...this.storage.getChatAgentPage(agent.threadId, undefined, options),
            snapshotSequence: this.storage.getChatThreadSequence(agent.threadId),
          }
        : this.get(agent.threadId);
      return {
        ...context,
        ...(child.page && 'startCursor' in child.page ? { page: child.page } : {}),
        agent,
        snapshotSequence: child.snapshotSequence,
        messages: child.messages,
        activities: child.activities,
      };
    }
    const providerSnapshot = this.storage.getChatProviderAgentSnapshot?.(
      parentThreadId,
      agentId,
      options,
    );
    if (providerSnapshot) {
      const summary = providerSnapshot.agent.progress?.trim();
      const hasAssistantMessage = providerSnapshot.messages.some(
        (message) => message.role === 'assistant' && message.content.trim().length > 0,
      );
      if (
        summary &&
        !providerSnapshot.page?.hasNewer &&
        !hasAssistantMessage &&
        !(this.storage.hasChatProviderAgentAssistantMessage?.(parentThreadId, agentId) ?? false) &&
        ['completed', 'failed', 'canceled', 'interrupted'].includes(providerSnapshot.agent.status)
      )
        providerSnapshot.messages.push(
          ChatMessageSchema.parse({
            id: `${agent.id}:summary`,
            threadId: parentThreadId,
            ordinal: this.storage.getChatProviderAgentNextOrdinal(parentThreadId, agentId),
            role: 'assistant',
            source: 'agent-notification',
            stream: 'assistant',
            content: summary,
            status: providerSnapshot.agent.status === 'failed' ? 'failed' : 'done',
            createdAt: providerSnapshot.agent.updatedAt,
            updatedAt: providerSnapshot.agent.updatedAt,
          }),
        );
      return { ...providerSnapshot, ...context };
    }
    const summary = agent.progress?.trim() || agent.description?.trim();
    return {
      agent,
      ...context,
      snapshotSequence: this.storage.getChatThreadSequence(parentThreadId),
      messages: summary
        ? [
            ChatMessageSchema.parse({
              id: `${agent.id}:summary`,
              threadId: parentThreadId,
              ordinal: 0,
              role: 'assistant',
              source: 'agent-notification',
              stream: 'assistant',
              content: summary,
              status: agent.status === 'failed' ? 'failed' : 'done',
              createdAt: agent.createdAt,
              updatedAt: agent.updatedAt,
            }),
          ]
        : [],
      activities: [],
    };
  }

  private listAgentDescriptors(parentThreadId: ThreadId): ChatAgentDescriptor[] {
    const descendants: ChatAgentDescriptor[] = [];
    const queue: ThreadId[] = [parentThreadId];
    let providerKinds: Map<string, ChatAgentDescriptor['providerKind']> | undefined;
    while (queue.length > 0) {
      const directParent = queue.shift()!;
      for (const child of this.storage.listChatChildThreads?.(directParent) ?? []) {
        providerKinds ??= this.providerKinds();
        descendants.push(this.agentDescriptor(parentThreadId, child, providerKinds));
        queue.push(child.id);
      }
    }
    return descendants;
  }

  private providerKinds(): Map<string, ChatAgentDescriptor['providerKind']> {
    return new Map(this.providers.list().map((entry) => [entry.instanceId, entry.kind]));
  }

  private hasBlockingInteraction(threadId: ThreadId): boolean {
    return this.storage
      .listPendingChatActivities(threadId)
      .some((activity) => activity.kind === 'approval' || activity.kind === 'user-input');
  }

  private detachAgent(child: ChatThread): ChatThread {
    const detached = this.storage.detachChatAgent({
      ...child,
      parentThreadId: null,
      updatedAt: new Date().toISOString(),
    });
    this.publish(detached);
    return detached;
  }

  private managedAgentStatus(child: ChatThread): ChatAgentDescriptor['status'] {
    if (this.hasBlockingInteraction(child.id)) return 'waiting';
    if (child.status === 'running' || this.storage.activeChatAgentCommand?.(child.id))
      return 'running';
    if (this.storage.nextChatAgentCommand?.(child.id)) return 'pending';
    if (child.status === 'failed' || child.status === 'recovery-failed') return 'failed';
    if (child.status === 'interrupted') return 'interrupted';
    return child.messageCount > 0 ? 'completed' : 'pending';
  }

  async manageAgent(
    input: ChatAgentActionInput,
    snapshots: SessionSnapshotStore,
  ): Promise<ChatAgentDescriptor> {
    let child = this.requireManagedDescendant(input.parentThreadId, input.threadId);
    if (input.action === 'cancel') {
      this.storage.cancelChatAgentCommands(child.id);
      if (child.status === 'running') {
        await this.interrupt(child.id);
        child = this.storage.getChatThread(child.id) ?? child;
      } else {
        child = this.storage.saveChatThread({
          ...child,
          status: 'interrupted',
          updatedAt: new Date().toISOString(),
        });
        this.publish(child);
      }
    } else if (input.action === 'detach') {
      child = this.detachAgent(child);
    } else {
      if (
        child.status === 'running' ||
        child.activeTurnId ||
        this.hasBlockingInteraction(child.id)
      ) {
        await this.interrupt(child.id);
        child = this.storage.getChatThread(child.id) ?? child;
      }
      this.storage.cancelChatAgentCommands(child.id);
      child = (await this.manage({ action: 'archive', threadId: child.id }, snapshots)).thread;
    }
    const parent = this.storage.getChatThread(input.parentThreadId);
    if (parent) {
      this.publish(parent, 'immediate', { invalidate: true });
      this.reconcileAgentTurn(parent.id, new Date().toISOString());
    }
    return this.agentDescriptor(input.parentThreadId, child);
  }

  private requireManagedDescendant(parentThreadId: ThreadId, threadId: ThreadId): ChatThread {
    this.requireActiveThread(parentThreadId);
    const target = this.storage.getChatThread(threadId);
    let cursor = target;
    const visited = new Set<ThreadId>();
    while (cursor?.parentThreadId && !visited.has(cursor.id)) {
      if (cursor.parentThreadId === parentThreadId) return target!;
      visited.add(cursor.id);
      cursor = this.storage.getChatThread(cursor.parentThreadId);
    }
    throw new HearthRuntimeError('CHAT_AGENT_NOT_FOUND', 'The managed Agent is unavailable.');
  }

  private agentDescriptor(
    rootThreadId: ThreadId,
    child: ChatThread,
    providerKinds = this.providerKinds(),
  ): ChatAgentDescriptor {
    return ChatAgentDescriptorSchema.parse({
      id: child.id,
      kind: 'managed',
      workspaceId: child.workspaceId,
      parentThreadId: rootThreadId,
      parentAgentId: child.parentThreadId === rootThreadId ? null : child.parentThreadId,
      originTurnId:
        this.storage.activeChatAgentCommand?.(child.id, 'task')?.ownerTurnId ??
        child.agentTurn?.logicalTurnId ??
        null,
      threadId: child.id,
      providerInstanceId: child.providerInstanceId,
      providerKind:
        (child.providerInstanceId && providerKinds.get(child.providerInstanceId)) ?? null,
      modelId: child.modelId,
      title: child.title,
      detailMode: 'chat-thread',
      status: this.managedAgentStatus(child),
      progress: this.storage.getLatestChatActivityTitle?.(child.id) ?? null,
      createdAt: child.createdAt,
      updatedAt: child.updatedAt,
    });
  }

  private enqueueAgentCommand(
    parentThreadId: ThreadId,
    threadId: ThreadId,
    prompt: string,
    kind: 'task' | 'notification',
    ownership?: { rootThreadId: ThreadId; rootTurnId: TurnId; ownerTurnId: TurnId },
  ) {
    const timestamp = new Date().toISOString();
    const parent = this.storage.getChatThread(parentThreadId);
    const activeParentCommand = this.storage.activeChatAgentCommand?.(parentThreadId, 'task');
    const ownerTurnId = ownership?.ownerTurnId ?? parent?.agentTurn?.logicalTurnId ?? undefined;
    const rootThreadId =
      ownership?.rootThreadId ?? activeParentCommand?.rootThreadId ?? parentThreadId;
    const rootTurnId = ownership?.rootTurnId ?? activeParentCommand?.rootTurnId ?? ownerTurnId;
    const command = {
      id: randomUUID(),
      parentThreadId,
      threadId,
      ...(rootThreadId ? { rootThreadId } : {}),
      ...(rootTurnId ? { rootTurnId } : {}),
      ...(ownerTurnId ? { ownerTurnId } : {}),
      kind,
      prompt,
      status: 'pending' as const,
      createdAt: timestamp,
      updatedAt: timestamp,
    };
    this.storage.enqueueChatAgentCommand(command);
    return command;
  }

  private async drainAgentQueue(threadId: ThreadId): Promise<void> {
    const thread = this.storage.getChatThread(threadId);
    if (!thread || thread.archivedAt || thread.activeTurnId) return;
    const command = this.storage.nextChatAgentCommand?.(threadId);
    if (!command) return;
    if (
      thread.status === 'running' &&
      !(thread.agentTurn?.phase === 'waiting-agents' && command.kind === 'notification')
    )
      return;
    this.storage.updateChatAgentCommand?.(command.id, 'running');
    const source = command.kind === 'notification' ? 'agent-notification' : 'user';
    try {
      await this.send({
        commandId: ChatCommandIdSchema.parse(command.id),
        threadId,
        messageId: ChatMessageIdSchema.parse(randomUUID()),
        content: command.prompt,
        source,
        createdAt: command.createdAt,
      });
    } catch (error) {
      this.storage.updateChatAgentCommand?.(command.id, 'failed');
      if (source === 'user') {
        const failed = this.storage.saveChatThread({
          ...thread,
          status: 'failed',
          updatedAt: new Date().toISOString(),
        });
        this.publish(failed);
        this.notifyAgentParent(
          failed,
          'failed to start',
          `command:${command.id}:failed:${error instanceof Error ? error.message : String(error)}`,
        );
      } else this.reconcileAgentTurn(threadId, new Date().toISOString());
      void this.drainAgentQueue(threadId);
    }
  }

  get(
    threadId: ThreadId,
    page?: Pick<ChatThreadReadInput, 'turnLimit' | 'beforeCursor' | 'beforeActivityCursor'>,
  ): ChatThreadSnapshot {
    this.storage.backfillChatAgentTimeline?.(threadId);
    const snapshot = this.storage.getChatSnapshot(threadId, {
      turnLimit: page?.turnLimit ?? DEFAULT_CHAT_TURN_LIMIT,
      ...(page?.beforeCursor ? { beforeCursor: page.beforeCursor } : {}),
      ...(page?.beforeActivityCursor ? { beforeActivityCursor: page.beforeActivityCursor } : {}),
    });
    if (!snapshot)
      throw new HearthRuntimeError('CHAT_THREAD_NOT_FOUND', `Thread ${threadId} does not exist.`);
    if (this.attachments && snapshot.thread.providerInstanceId) {
      const provider = this.providers
        .list()
        .find((item) => item.instanceId === snapshot.thread.providerInstanceId);
      snapshot.capabilities = {
        images: Boolean(provider && this.attachments),
        plan: provider?.supportsPlan === true,
        skills: provider?.kind === 'codex' || provider?.kind === 'pi',
        commands: Boolean(provider && provider.kind !== 'codex'),
        compact: Boolean(provider?.capabilities?.features?.includes('session.compact')),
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
    snapshot.versions = snapshot.thread.branch
      ? chatVersions(
          snapshot.thread,
          snapshot.messages,
          this.storage.listChatThreads(snapshot.thread.workspaceId),
        )
      : [];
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
    snapshot.agents = [
      ...this.listAgentDescriptors(threadId),
      ...this.listProviderAgentDescriptors(snapshot),
    ];
    return snapshot;
  }

  private listProviderAgentDescriptors(snapshot: ChatThreadSnapshot): ChatAgentDescriptor[] {
    const session = this.storage.getSession?.(snapshot.thread.id);
    const nativeRootId =
      session?.resumeCursor?.provider === 'codex' ? session.resumeCursor.threadId : undefined;
    const stored = (this.storage.listChatProviderAgents?.(snapshot.thread.id) ?? []).filter(
      (agent) => agent.id !== nativeRootId,
    );
    return stored;
  }

  private readonly finalizedDiffTurns = new Map<string, Promise<void>>();

  private finalizeTurnChanges(
    thread: ChatThread,
    turnId: TurnId,
    stopped?: Promise<unknown>,
  ): void {
    const key = `${thread.id}:${turnId}`;
    if (this.finalizedDiffTurns.has(key)) return;
    const operation = (async () => {
      const evidenceReady = (async () => {
        await stopped;
        await this.diffWrites.get(key)?.catch(() => undefined);
      })();
      await this.turnCapture?.finish(thread.id, turnId, evidenceReady);
      await evidenceReady;
      await this.diffWrites.get(`${thread.id}:${turnId}`)?.catch(() => undefined);
      this.turnSummaryCache.delete(`${thread.id}:${turnId}`);
      const [summary] = await this.turnChanges({
        workspaceId: thread.workspaceId,
        threadId: thread.id,
        turnIds: [turnId],
      });
      const current = this.storage.getChatThread(thread.id);
      if (current && !this.closed)
        this.publish(current, 'none', {
          turnChanges: { turnId, revision: summary?.revision ?? 0 },
        });
    })().catch(() => undefined);
    this.finalizedDiffTurns.set(key, operation);
    if (this.finalizedDiffTurns.size > 128)
      this.finalizedDiffTurns.delete(this.finalizedDiffTurns.keys().next().value!);
    this.diffFinalizations.add(operation);
    void operation.finally(() => this.diffFinalizations.delete(operation));
  }

  private readonly diffFinalizations = new Set<Promise<unknown>>();
  private readonly diffWrites = new Map<string, Promise<void>>();
  private readonly diffEvidenceIds = new Set<string>();
  private readonly turnSummaryCache = new Map<
    string,
    {
      sequence: number;
      expiresAt: number;
      summary: TurnChangesResult[number];
    }
  >();
  private readonly nativeDiffs = new Map<
    string,
    {
      revision: string;
      result: Promise<StoredTurnDiff[] | undefined>;
    }
  >();

  /** Coalesces concurrent readers and retains summaries only, never full patch strings. */
  private materializeNativeDiff(
    thread: ChatThread,
    turnId: TurnId,
    activity: ChatActivity,
    patch: string,
  ): Promise<StoredTurnDiff[] | undefined> {
    const key = `${thread.id}:${turnId}`;
    const revision = createHash('sha256').update(patch).digest('hex');
    const previous = this.nativeDiffs.get(key);
    if (previous?.revision === revision) return previous.result;
    const workspace = this.storage.getWorkspace(thread.workspaceId);
    const result = (async () => {
      // A newer net patch must commit after an older in-flight version.
      await previous?.result.catch(() => undefined);
      const parsed = splitTurnPatch(patch);
      if (!parsed) return undefined;
      const files = parsed.filter(
        (file) => normalizeProviderChangedFilePath(workspace?.path, file.path) === file.path,
      );
      await this.storage.turnDiffs.recordMany(
        thread.workspaceId,
        thread.id,
        turnId,
        files,
        Date.parse(activity.createdAt),
      );
      return files.map(({ path, state, additions, deletions }) => ({
        path,
        state,
        additions,
        deletions,
      }));
    })();
    this.nativeDiffs.set(key, { revision, result });
    if (this.nativeDiffs.size > 128) this.nativeDiffs.delete(this.nativeDiffs.keys().next().value!);
    void result.catch(() => {
      if (this.nativeDiffs.get(key)?.result === result) this.nativeDiffs.delete(key);
    });
    return result;
  }

  /** Serializes evidence per logical turn without delaying Provider event delivery. */
  private captureDiffEvidence(thread: ChatThread, activity: ChatActivity): void {
    const turnId = activity.logicalTurnId ?? activity.turnId;
    if (!turnId || activity.status !== 'done' || !this.storage.turnDiffs || !this.readDiffFile)
      return;
    const tool = ProviderToolActivityPayloadSchema.safeParse(activity.payload);
    if (!tool.success) return;
    const workspace = this.storage.getWorkspace(thread.workspaceId);
    if (!workspace) return;
    const data = providerRecord(tool.data.data);
    const item = providerRecord(data?.item);
    const part = providerRecord(data?.part);
    const nativeEvent = providerRecord(data?.event);
    const input =
      providerRecord(tool.data.input) ??
      providerRecord(item?.input) ??
      providerRecord(providerRecord(part?.state)?.input) ??
      providerRecord(nativeEvent?.args) ??
      providerRecord(data?.input) ??
      providerRecord(data?.arguments) ??
      providerRecord(data?.params);
    const patches = providerFilePatches(tool.data, workspace.path);
    const inputPath = [input?.file_path, input?.filePath, input?.path].find(
      (value): value is string => typeof value === 'string' && value.length > 0,
    );
    const paths = [
      ...new Set([
        ...patches.map((file) => file.path),
        ...(tool.data.changedFiles ?? []).flatMap((path) => {
          const relative = normalizeProviderChangedFilePath(workspace.path, path);
          return relative ? [relative] : [];
        }),
        ...((tool.data.action === 'edit' || tool.data.itemType === 'file-change') && inputPath
          ? [normalizeProviderChangedFilePath(workspace.path, inputPath)].filter(
              (path): path is string => !!path,
            )
          : []),
      ]),
    ];
    if (!paths.length || Date.now() - Date.parse(activity.createdAt) > 100 * 86400000) return;
    const identity = `${thread.id}:${turnId}:${activity.id}:${createHash('sha256').update(JSON.stringify(activity.payload)).digest('hex')}`;
    if (this.diffEvidenceIds.has(identity)) return;
    this.diffEvidenceIds.add(identity);
    if (this.diffEvidenceIds.size > 4096)
      this.diffEvidenceIds.delete(this.diffEvidenceIds.values().next().value!);
    const key = `${thread.id}:${turnId}`;
    const task = (this.diffWrites.get(key) ?? Promise.resolve())
      .catch(() => undefined)
      .then(async () => {
        this.nativeDiffs.delete(key);
        this.turnSummaryCache.delete(key);
        const captured: StoredTurnDiff[] = [];
        for (const path of paths) {
          let next: StoredTurnDiff = { path, state: 'missing' };
          try {
            const current = await this.readDiffFile!(thread.workspaceId, path);
            if (current.kind === 'text' && current.content.length <= 1_000_000) {
              const patch = patches.find((file) => file.path === path)?.diff;
              const original =
                reverseToolEdits(current.content, input) ??
                (patch ? reverseFilePatch(current.content, patch) : undefined);
              if (original !== undefined)
                next = { path, state: 'text', original, modified: current.content };
            }
          } catch {
            /* Missing or unreadable files need explicit unavailable evidence. */
          }
          const previous = await this.storage.turnDiffs.read(thread.id, turnId, path);
          captured.push(mergeTurnEvidence(previous, next));
        }
        await this.storage.turnDiffs.recordMany(
          thread.workspaceId,
          thread.id,
          turnId,
          captured,
          Date.parse(activity.createdAt),
        );
      });
    this.diffWrites.set(key, task);
    void task
      .catch(() => {
        this.diffEvidenceIds.delete(identity);
      })
      .finally(() => {
        if (this.diffWrites.get(key) === task) this.diffWrites.delete(key);
      });
  }

  /** Resolves historical summaries from complete durable turns, not a paged timeline. */
  async turnChanges(input: TurnChangesInput): Promise<TurnChangesResult> {
    const thread = this.storage.getChatThread(input.threadId);
    if (!thread || thread.workspaceId !== input.workspaceId)
      throw new HearthRuntimeError('CHAT_TURN_DIFF_UNAVAILABLE', 'Turn changes are unavailable.');
    const workspace = this.storage.getWorkspace(input.workspaceId);
    const results: TurnChangesResult = [];
    for (const turnId of input.turnIds) {
      const key = `${thread.id}:${turnId}`;
      await this.diffWrites.get(key)?.catch(() => undefined);
      let capture = await this.storage.turnDiffs.metadata?.(thread.id, turnId);
      if (capture) {
        let files = await this.storage.turnDiffs.list(thread.id, turnId);
        if (capture.phase === 'settled' && files.some((file) => file.state === 'missing')) {
          const activities = this.storage.listLogicalTurnActivities(thread.id, turnId);
          const physicalTurns = new Set(activities.flatMap((a) => (a.turnId ? [a.turnId] : [])));
          const net =
            physicalTurns.size <= 1
              ? activities.findLast((a) => a.eventType === 'codex.diff.updated')
              : undefined;
          const patch = providerRecord(net?.payload.params)?.diff;
          const missing = new Set(
            files.filter((file) => file.state === 'missing').map((file) => file.path),
          );
          const fallback =
            typeof patch === 'string'
              ? splitTurnPatch(patch)?.filter(
                  (file) => missing.has(file.path) && file.state === 'patch',
                )
              : undefined;
          if (fallback?.length) {
            await this.storage.turnDiffs.fillMissing(
              thread.workspaceId,
              thread.id,
              turnId,
              fallback,
            );
            files = await this.storage.turnDiffs.list(thread.id, turnId);
            capture = (await this.storage.turnDiffs.metadata(thread.id, turnId)) ?? capture;
          }
        }
        results.push({
          turnId,
          ...capture,
          state:
            capture.phase !== 'settled' ||
            capture.reasons.length ||
            files.some((file) => file.state === 'missing' || file.additions === undefined)
              ? 'partial'
              : 'ready',
          files,
        });
        continue;
      }
      const sequence = this.storage.getChatThreadSequence(thread.id);
      const cached = this.turnSummaryCache.get(key);
      if (cached?.sequence === sequence && Date.now() < cached.expiresAt) {
        results.push(cached.summary);
        continue;
      }
      const activities = this.storage.listLogicalTurnActivities(thread.id, turnId);
      if (activities.length && Date.now() - Date.parse(activities[0]!.createdAt) > 100 * 86400000) {
        results.push({ turnId, state: 'unavailable', files: [] });
        continue;
      }
      const physicalTurns = new Set(
        activities.flatMap((activity) => (activity.turnId ? [activity.turnId] : [])),
      );
      const net =
        physicalTurns.size <= 1
          ? activities.findLast((activity) => activity.eventType === 'codex.diff.updated')
          : undefined;
      const params = providerRecord(net?.payload.params);
      const nativeFiles =
        typeof params?.diff === 'string'
          ? await this.materializeNativeDiff(thread, turnId, net!, params.diff)
          : undefined;
      // The final native patch defines the net file set, including an empty result after reverts.
      const files = nativeFiles ?? (await this.storage.turnDiffs.list(thread.id, turnId));
      if (!nativeFiles) {
        const known = new Set(files.map((file) => file.path));
        for (const activity of activities) {
          const tool = ProviderToolActivityPayloadSchema.safeParse(activity.payload);
          if (!tool.success) continue;
          for (const rawPath of tool.data.changedFiles ?? []) {
            const path = normalizeProviderChangedFilePath(workspace?.path, rawPath);
            if (path && !known.has(path)) {
              known.add(path);
              files.push({ path, state: 'missing' });
            }
          }
        }
      }
      results.push({
        turnId,
        phase:
          thread.agentTurn?.logicalTurnId === turnId || thread.activeTurnId === turnId
            ? 'collecting'
            : 'settled',
        source: 'evidence',
        reasons: ['historical-incomplete'],
        revision: sequence,
        state: files.length ? 'partial' : 'unavailable',
        files: files
          .sort((a, b) => a.path.localeCompare(b.path))
          .map(({ path, state, additions, deletions }) => ({
            path,
            state,
            additions,
            deletions,
          })),
      });
      this.turnSummaryCache.set(key, {
        sequence,
        expiresAt: activities.length
          ? Date.parse(activities[0]!.createdAt) + 100 * 86400000
          : Date.now() + 60_000,
        summary: results[results.length - 1]!,
      });
      if (this.turnSummaryCache.size > 128)
        this.turnSummaryCache.delete(this.turnSummaryCache.keys().next().value!);
    }
    return results;
  }

  /** Exports the same settled workspace boundary shown by the historical Diff view. */
  async exportTurnPatch(input: GitExportPatchInput): Promise<GitExportPatchResult> {
    const source = input.source;
    if (source.kind !== 'chat-activity' || !source.turnId || input.collection !== 'turn')
      return { state: 'unavailable', reason: 'historical' };
    await this.turnChanges({
      workspaceId: input.workspaceId,
      threadId: source.threadId,
      turnIds: [source.turnId],
    });
    const capture = await this.storage.turnDiffs.metadata?.(source.threadId, source.turnId);
    if (capture) {
      if (capture.phase !== 'settled' || capture.reasons.length)
        return { state: 'unavailable', reason: 'historical' };
      const files = await this.storage.turnDiffs.list(source.threadId, source.turnId);
      if (!files.length) return { state: 'unavailable', reason: 'empty' };
      let patch = '';
      for (const item of files) {
        const file = await this.storage.turnDiffs.read(source.threadId, source.turnId, item.path);
        if (!file || file.state !== 'text') return { state: 'unavailable', reason: 'historical' };
        const name = (prefix: string) => quoteGitPatchPath(prefix + file.path);
        patch += `diff --git ${name('a/')} ${name('b/')}\n`;
        const mode = (value: number | undefined) =>
          (value ?? 0o644) & 0o111 ? '100755' : '100644';
        if (
          file.originalExists !== false &&
          file.modifiedExists !== false &&
          file.originalMode !== file.modifiedMode &&
          mode(file.originalMode) === mode(file.modifiedMode)
        )
          return { state: 'unavailable', reason: 'historical' };
        if (file.originalExists === false) patch += `new file mode ${mode(file.modifiedMode)}\n`;
        else if (file.modifiedExists === false)
          patch += `deleted file mode ${mode(file.originalMode)}\n`;
        else if (file.originalMode !== file.modifiedMode)
          patch += `old mode ${mode(file.originalMode)}\nnew mode ${mode(file.modifiedMode)}\n`;
        if (file.original !== file.modified)
          patch += createTwoFilesPatch(
            file.originalExists === false ? '/dev/null' : name('a/'),
            file.modifiedExists === false ? '/dev/null' : name('b/'),
            file.original ?? '',
            file.modified ?? '',
          ).replace(/^=+\n/m, '');
        if (Buffer.byteLength(patch) > 6_000_000)
          return { state: 'unavailable', reason: 'tooLarge' };
      }
      return { state: 'ready', patch };
    }
    return { state: 'unavailable', reason: 'historical' };
  }

  async turnDiff(
    workspaceId: WorkspaceId,
    source: Extract<GitDiffSource, { kind: 'chat-activity' }>,
  ): Promise<GitDiffResult> {
    if (!source.turnId) return this.activityDiff(workspaceId, source);
    const [summary] = await this.turnChanges({
      workspaceId,
      threadId: source.threadId,
      turnIds: [source.turnId],
    });
    if (!summary?.files.some((file) => file.path === source.path))
      return { path: source.path, state: 'missing' };
    const file = await this.storage.turnDiffs.read(source.threadId, source.turnId, source.path);
    return GitDiffResultSchema.parse(file ?? { path: source.path, state: 'missing' });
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
    const activities = [activity];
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
        const planReady = Boolean(thread.pendingPlanRequest);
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
    const planReady = Boolean(thread.pendingPlanRequest);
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
      executionLive: this.sessions.hasResidentSession(thread.id),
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
    const session = this.storage.getSession?.(input.threadId);
    const accountMissing = Boolean(
      session?.providerAccountId &&
      !this.providers.accountExists(session.providerInstanceId, session.providerAccountId),
    );
    const providerAccountId = this.configuredProviderAccount(current, selection.instanceId, input);
    const thread = this.storage.updateChatThreadConfiguration(
      input.threadId,
      {
        providerInstanceId: selection.instanceId,
        providerAccountId,
        modelId: selection.model,
        modelOptions: selection.options ?? {},
        runtimeMode,
        interactionMode,
        autoAcceptPermissions,
      },
      { allowProviderChange: accountMissing },
    );
    this.publish(thread);
    return this.get(thread.id);
  }

  /** Validates a requested account; changing Provider instance clears any previous choice. */
  private configuredProviderAccount(
    current: ChatThread,
    instanceId: ProviderInstanceId,
    input: ChatThreadConfigurationInput,
  ): ProviderAccountId | null | undefined {
    const requested =
      input.providerAccountId !== undefined
        ? input.providerAccountId
        : current.providerInstanceId === instanceId
          ? current.providerAccountId
          : undefined;
    if (!requested) return requested;
    if (!this.providers.accountExists(instanceId, requested)) {
      if (requested === current.providerAccountId && current.providerInstanceId === instanceId)
        return requested;
      throw new HearthRuntimeError(
        'PROVIDER_ACCOUNT_REMOVED',
        'The selected Provider account is no longer available.',
      );
    }
    return requested;
  }

  updateDraft(input: ChatDraftUpdateInput): ChatThreadSnapshot {
    const thread = this.storage.updateChatDraft(
      input.threadId,
      input.expectedDraftRevision,
      input.draft,
      input.document,
      input.failedComposerMessageIds,
    );
    this.publish(thread);
    return this.get(thread.id);
  }

  /** Register before slow history/session work; retries observe the same durable command. */
  send(input: ChatSendInput): Promise<ChatTurnStartResult> {
    this.providers.plugins?.assertAvailable(input.content);
    this.providers.plugins?.bindInvocation(input.commandId);
    if (!input.composerDraft) return this.sendCommand(input);
    let registered: ReturnType<RuntimeStorage['registerComposerSubmission']>;
    try {
      registered = this.storage.registerComposerSubmission(input);
    } catch (error) {
      return Promise.resolve({
        commandId: input.commandId,
        sequence: Math.max(1, this.storage.getChatThreadSequence(input.threadId)),
        disposition: 'rejected',
        error: error instanceof Error ? error.message : String(error),
      });
    }
    this.publish(this.storage.getChatThread(input.threadId)!);
    if (!registered.replayed) {
      void this.sendCommand(input).catch((error) => {
        const current = this.storage.getComposerSubmission(input.commandId);
        if (!current || current.status === 'cancelled' || current.status === 'started') return;
        this.storage.updateComposerSubmission(input.commandId, {
          status: 'failed',
          recovery: 'pending',
          error: error instanceof Error ? error.message : String(error),
        });
        const thread = this.storage.getChatThread(input.threadId);
        if (thread) this.publish(thread);
      });
    }
    return Promise.resolve({
      commandId: input.commandId,
      sequence: this.storage.getChatThreadSequence(input.threadId),
      disposition: 'preparing',
    });
  }

  getSubmission(input: ChatSubmissionKey) {
    const submission = this.storage.getComposerSubmission(input.commandId);
    if (submission && submission.threadId !== input.threadId)
      throw new HearthRuntimeError(
        'CHAT_COMMAND_ID_CONFLICT',
        'The command belongs to another Chat.',
      );
    return { submission: submission ?? null, snapshot: this.get(input.threadId) };
  }

  /** Cancellation shares the synchronous storage boundary with acceptance, not its slow setup queue. */
  cancelSubmission(input: ChatSendInput): ChatThreadSnapshot {
    const { submission } = this.storage.registerComposerSubmission(input);
    if (
      submission.status === 'preparing' ||
      (submission.status === 'starting' && !submission.dispatched)
    ) {
      this.storage.updateComposerSubmission(input.commandId, {
        status: 'cancelled',
        recovery: 'pending',
      });
    } else if (submission.status === 'queued') {
      this.pauseMessageQueue(input.threadId, 'stopped');
    }
    const thread = this.storage.getChatThread(input.threadId)!;
    this.publish(thread);
    return this.get(input.threadId);
  }

  restoreSubmission(input: ChatSubmissionRestoreInput): ChatThreadSnapshot {
    this.publish(this.storage.restoreComposerSubmission(input));
    return this.get(input.threadId);
  }

  private sendCommand(input: ChatSendInput): Promise<ChatTurnStartResult> {
    const previous = this.storage.getChatCommandReceipt?.(input.commandId);
    if (previous) {
      if (previous.threadId !== input.threadId)
        return Promise.reject(
          new HearthRuntimeError(
            'CHAT_COMMAND_ID_CONFLICT',
            'The command identifier is already owned by another Thread.',
          ),
        );
      return Promise.resolve({
        commandId: previous.commandId,
        sequence: previous.sequence,
        disposition: previous.disposition,
      });
    }
    const planId = input.document?.sourcePlan?.messageId;
    if (planId && this.planExecutions.has(planId))
      return Promise.reject(
        new HearthRuntimeError('CHAT_PLAN_BUSY', 'This plan is already being submitted.'),
      );
    if (planId) this.planExecutions.add(planId);
    return this.enqueue(input.threadId, async () => {
      const cancelled = () =>
        input.composerDraft &&
        this.storage.getComposerSubmission(input.commandId)?.status === 'cancelled';
      if (this.closed || cancelled())
        throw new HearthRuntimeError('CHAT_SUBMISSION_CANCELLED', 'Submission cancelled.');
      const binding = this.storage.getProviderHistoryBinding?.(input.threadId);
      if (binding && binding.activatedAt === null)
        await this.synchronizeImportedProviderHistory(input.threadId, true);
      return this.enqueueCommand(() => {
        if (this.closed || cancelled())
          throw new HearthRuntimeError('CHAT_SUBMISSION_CANCELLED', 'Submission cancelled.');
        if (
          input.allowQueue &&
          input.source !== 'agent-notification' &&
          !input.document?.sourcePlan
        ) {
          const thread = this.requireActiveThread(input.threadId);
          if (
            thread.status === 'running' ||
            thread.activeTurnId ||
            thread.agentTurn ||
            this.compactions.has(thread.id) ||
            thread.messageQueue?.items.length
          ) {
            if (thread.composerBlock)
              throw new HearthRuntimeError(
                'CHAT_WRITER_CONFLICT',
                'This conversation already has an active writer.',
                true,
              );
            if (!hasChatDraftContent(input.content, input.document))
              throw new HearthRuntimeError(
                'CHAT_MESSAGE_EMPTY',
                'Add text, context, or an attachment before sending.',
              );
            const previous = this.storage.getChatCommandReceipt(input.commandId);
            if (previous) {
              if (previous.threadId !== input.threadId)
                throw new HearthRuntimeError(
                  'CHAT_COMMAND_ID_CONFLICT',
                  'The command identifier is already owned by another Thread.',
                );
              return {
                commandId: previous.commandId,
                sequence: previous.sequence,
                disposition: previous.disposition,
              };
            }
            const next = this.storage.enqueueChatMessage(
              thread.id,
              input,
              input.expectedDraftRevision,
            );
            this.publish(next, 'none');
            const receipt = this.storage.getChatCommandReceipt(input.commandId)!;
            return {
              commandId: receipt.commandId,
              sequence: receipt.sequence,
              disposition: 'queued' as const,
            };
          }
        }
        return this.acceptTurn(input);
      });
    }).catch((error) => {
      if (planId) this.planExecutions.delete(planId);
      throw error;
    });
  }

  /** Queue mutations share the same command boundary as accepting the next Turn. */
  manageMessageQueue(input: ChatQueueActionInput): Promise<ChatThreadSnapshot> {
    return this.enqueue(input.threadId, async () =>
      this.enqueueCommand(() => {
        const thread = this.requireActiveThread(input.threadId);
        if (input.action === 'edit' && thread.composerBlock)
          throw new HearthRuntimeError(
            'CHAT_DRAFT_BUSY',
            'The Composer is temporarily unavailable.',
          );
        this.publish(this.storage.manageChatMessageQueue(input), 'none');
        return this.get(input.threadId);
      }),
    );
  }

  private pauseMessageQueue(
    threadId: ThreadId,
    reason: NonNullable<ChatThread['messageQueue']>['reason'],
    error?: string,
  ): ChatThread {
    return this.storage.updateChatMessageQueue(threadId, (thread) => ({
      ...thread,
      messageQueue: { ...(thread.messageQueue ?? { items: [] }), paused: true, reason, error },
    }));
  }

  /** Coalesces lifecycle notifications; readiness is rechecked under the durable command lock. */
  private scheduleMessageQueue(thread: ChatThread): void {
    if (
      this.closed ||
      !thread.messageQueue?.items.length ||
      thread.messageQueue.paused ||
      thread.status === 'running' ||
      thread.activeTurnId ||
      thread.agentTurn ||
      this.compactions.has(thread.id)
    )
      return;
    if (this.pendingMessageDrains.has(thread.id)) {
      this.messageQueueWakeups.add(thread.id);
      return;
    }
    this.pendingMessageDrains.add(thread.id);
    let accepted = false;
    queueMicrotask(() => {
      void this.enqueue(thread.id, async () => {
        return this.enqueueCommand(() => {
          const current = this.storage.getChatThread(thread.id);
          if (this.closed || !current?.messageQueue?.items.length || current.messageQueue.paused)
            return;
          if (current.archivedAt || current.archiveOperation) {
            this.publish(this.pauseMessageQueue(current.id, 'archived'), 'none');
            return;
          }
          if (
            current.status === 'running' ||
            current.activeTurnId ||
            current.agentTurn ||
            this.compactions.has(current.id)
          )
            return;
          if (
            this.storage.nextChatAgentCommand?.(current.id) ||
            this.storage.activeChatAgentCommand?.(current.id)
          )
            return;
          if (
            this.storage
              .listPendingChatActivities(current.id)
              .some((activity) => activity.kind === 'approval' || activity.kind === 'user-input')
          )
            return;
          if (this.storage.getChatPlan?.(current.id)) {
            this.publish(this.pauseMessageQueue(current.id, 'plan'), 'none');
            return;
          }
          const item = current.messageQueue.items[0]!;
          const commandId = ChatCommandIdSchema.parse(randomUUID());
          const accept = () => {
            this.providers.plugins?.bindInvocation(commandId);
            return this.acceptTurn(
              {
                ...item,
                commandId,
                threadId: current.id,
                // Time waiting in the queue is not part of the new Turn's execution.
                createdAt: new Date().toISOString(),
              },
              item.messageId,
            );
          };
          try {
            if (this.providers.plugins)
              this.providers.plugins.runForInvocation(item.commandId, accept);
            else accept();
            this.providers.plugins?.releaseInvocation(item.commandId);
            accepted = true;
          } catch (error) {
            this.providers.plugins?.releaseInvocation(commandId);
            this.publish(
              this.pauseMessageQueue(
                current.id,
                'blocked',
                error instanceof Error ? error.message : String(error),
              ),
              'none',
            );
          }
        });
      })
        .catch((error) => {
          if (this.closed) return;
          const current = this.storage.getChatThread(thread.id);
          if (current?.messageQueue?.items.length)
            this.publish(
              this.pauseMessageQueue(
                thread.id,
                'blocked',
                error instanceof Error ? error.message : String(error),
              ),
              'none',
            );
        })
        .finally(() => {
          this.pendingMessageDrains.delete(thread.id);
          // A Provider may finish synchronously while acceptance still owns this drain.
          const notified = this.messageQueueWakeups.delete(thread.id);
          if ((accepted || notified) && !this.closed) {
            const current = this.storage.getChatThread(thread.id);
            if (current) this.scheduleMessageQueue(current);
          }
        });
    });
  }

  /** Resolves trusted Composer resources and conversation-owned images through Runtime. */
  async action(threadId: ThreadId, input: ChatAction): Promise<ChatActionResult> {
    const thread = this.requireActiveThread(threadId);
    if (input.action === 'session.compact')
      return this.enqueue(threadId, async () => {
        const current = this.requireActiveThread(threadId);
        if (
          current.status === 'running' ||
          current.activeTurnId ||
          current.agentTurn ||
          this.compactions.has(threadId)
        )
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
        const providerSession = this.storage.getSession?.(threadId);
        const adapter = this.providers.get(
          current.providerInstanceId,
          providerSession?.providerAccountId ?? null,
        );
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
        this.requireActiveThread(threadId);
        const next = this.storage.dismissChatPlanRequest(
          threadId,
          ChatMessageIdSchema.parse(input.messageId),
          input.requestId,
        );
        this.publish(next);
        return { action: 'plan.dismiss', sequence: this.storage.getChatThreadSequence(threadId) };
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
      const providerSession = this.storage.getSession?.(threadId);
      const adapter = this.providers.get(
        thread.providerInstanceId,
        providerSession?.providerAccountId ?? null,
      );
      if (!adapter.hasSession(threadId)) return { action: 'mcp.status', servers: [] };
      return {
        action: 'mcp.status',
        servers: normalizeMcpStatus(await adapter.mcpStatus?.(threadId)),
      };
    }
    if (!workspace || !thread.providerInstanceId || !thread.modelId)
      return { action: 'resources', resources: [] };
    const providerSession = this.storage.getSession?.(threadId);
    const adapter = this.providers.get(
      thread.providerInstanceId,
      providerSession?.providerAccountId ?? null,
    );
    try {
      let value: unknown;
      if (adapter.kind === 'opencode')
        value = await this.providers
          .getOpenCode(thread.providerInstanceId)
          .discoverResources(workspace.path, new AbortController().signal, threadId);
      else if (adapter.discoverResources)
        value = await adapter.discoverResources(workspace.path, new AbortController().signal);
      else if (!adapter.hasSession(threadId))
        return {
          action: 'resources',
          resources: this.providers.listComposerSkills
            ? await this.providers.listComposerSkills(adapter, workspace.path)
            : [],
        };
      else if (adapter.kind === 'codex')
        value = await this.providers
          .getCodex(thread.providerInstanceId, providerSession?.providerAccountId ?? null)
          .listSkills({ threadId });
      else if (adapter.kind === 'claude')
        value = await this.providers
          .getClaude(thread.providerInstanceId, providerSession?.providerAccountId ?? null)
          .commands(threadId);
      else value = await this.providers.getPi(thread.providerInstanceId).listCommands(threadId);
      const resources: ChatResource[] = [];
      const nativeSkills: ChatResource[] = [];
      const collect = (candidate: unknown, kind: ChatResource['kind']): void => {
        if (Array.isArray(candidate)) {
          for (const item of candidate) collect(item, kind);
          return;
        }
        if (!candidate || typeof candidate !== 'object') return;
        const record = candidate as Record<string, unknown>;
        if (typeof record.name === 'string') {
          if (record.kind === 'skill') {
            const parsed = ChatResourceSchema.safeParse(record);
            if (parsed.success) nativeSkills.push(parsed.data);
          }
          if (record.kind !== 'skill' && kind !== 'skill')
            resources.push({
              kind: record.kind === 'command' || record.kind === 'agent' ? record.kind : kind,
              name: record.name,
              description: typeof record.description === 'string' ? record.description : '',
              ...(typeof record.argumentHint === 'string'
                ? { argumentHint: record.argumentHint }
                : {}),
              ...(record.kind === 'command' &&
              (record.source === 'command' || record.source === 'mcp')
                ? { source: record.source }
                : {}),
              ...(Array.isArray(record.aliases)
                ? {
                    aliases: record.aliases.filter(
                      (alias): alias is string =>
                        typeof alias === 'string' && Boolean(alias.trim()),
                    ),
                  }
                : {}),
            });
        } else
          for (const [key, item] of Object.entries(record))
            collect(item, key === 'skills' ? 'skill' : kind);
      };
      collect(value, 'command');
      const skills = this.providers.listComposerSkills
        ? await this.providers.listComposerSkills(
            adapter,
            workspace.path,
            adapter.kind === 'opencode' ? [...nativeSkills, ...resources] : nativeSkills,
          )
        : nativeSkills;
      return {
        action: 'resources',
        resources: [
          ...skills,
          ...resources.filter(
            (resource) =>
              resource.kind !== 'command' ||
              !this.providers.plugins?.calls(`/${resource.name}`).length,
          ),
        ],
      };
    } catch {
      // Preserve local plugins without guessing native ownership after partial discovery.
      return {
        action: 'resources',
        resources: this.providers.plugins?.resources() ?? [],
        providerResourcesUnavailable: true,
      };
    }
  }

  async receiveAttachmentChunk(input: ChatAttachmentUploadInput) {
    this.requireActiveThread(input.threadId);
    if (!this.attachments)
      throw new HearthRuntimeError(
        'CHAT_ATTACHMENTS_UNAVAILABLE',
        'Attachment storage is unavailable.',
      );
    return this.attachments.receiveChunk(input);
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

  /** Accepts a turn durably before starting any external work. */
  private acceptTurn(
    input: ChatSendInput & { versionKey?: string },
    queuedMessageId?: ChatMessageId,
  ): ChatTurnStartResult {
    const previous = this.storage.getChatCommandReceipt?.(input.commandId);
    if (previous) {
      if (previous.threadId !== input.threadId)
        throw new HearthRuntimeError(
          'CHAT_COMMAND_ID_CONFLICT',
          'The command identifier is already owned by another Thread.',
        );
      return {
        commandId: previous.commandId,
        sequence: previous.sequence,
        disposition: previous.disposition,
      };
    }
    const before = this.requireActiveThread(input.threadId);
    if (
      this.branching.has(before.branch?.rootThreadId ?? before.id) &&
      input.commandId !== before.branchOperationId
    )
      throw new HearthRuntimeError(
        'CHAT_BRANCH_BUSY',
        'Wait for the conversation operation to finish.',
      );
    if (before.branch && !before.branch.active)
      throw new HearthRuntimeError(
        'CHAT_VERSION_CHANGED',
        'Select this version before sending a message.',
      );
    if (before.composerBlock)
      throw new HearthRuntimeError(
        'CHAT_WRITER_CONFLICT',
        'This conversation already has an active writer.',
        true,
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
    const internalContinuation =
      input.source === 'agent-notification' &&
      before.agentTurn?.phase === 'waiting-agents' &&
      before.activeTurnId === null;
    if (
      this.compactions.has(before.id) ||
      (!internalContinuation &&
        (before.status === 'running' || before.activeTurnId || before.agentTurn))
    )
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
        owner.pendingPlanRequest?.messageId !== source.id ||
        (input.document.sourcePlan.requestId &&
          owner.pendingPlanRequest.id !== input.document.sourcePlan.requestId) ||
        this.storage.getChatPlan?.(owner.id)?.id !== source.id ||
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
    const execution =
      internalContinuation && before.turnConfiguration ? before.turnConfiguration : before;
    if (execution.providerInstanceId && execution.modelId)
      this.resolveModelSelection(
        execution.providerInstanceId,
        execution.modelId,
        execution.modelOptions,
        false,
        true,
      );
    const message = ChatMessageSchema.parse({
      id: input.messageId,
      versionKey: input.versionKey,
      threadId: before.id,
      role: 'user',
      source: input.source ?? 'user',
      ...(internalContinuation && before.agentTurn
        ? { logicalTurnId: before.agentTurn.logicalTurnId }
        : {}),
      content: input.content,
      document: input.document,
      interactionMode: execution.interactionMode,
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
      allowRunning: internalContinuation,
      queuedMessageId,
      expectedDraftRevision: input.expectedDraftRevision,
    });
    if (accepted.replayed)
      return {
        commandId: accepted.receipt.commandId,
        sequence: accepted.receipt.sequence,
        disposition: 'started',
      };
    const thread = accepted.thread;
    this.publish(thread, 'immediate', { messages: [message] });
    if (input.document?.sourcePlan && input.document.sourcePlan.threadId !== thread.id) {
      const owner = this.storage.getChatThread(
        ThreadIdSchema.parse(input.document.sourcePlan.threadId),
      );
      if (owner) this.publish(owner);
    }
    // Edits also accept turns directly, without passing through send's policy binding.
    this.providers.plugins?.bindInvocation(input.commandId);
    this.enqueueProviderOperation(thread.id, () =>
      this.runAcceptedTurn(input, message, content, thread),
    );
    return {
      commandId: accepted.receipt.commandId,
      sequence: accepted.receipt.sequence,
      disposition: 'started',
    };
  }

  /** Dispatches an accepted turn while slow setup continues outside the command queue. */
  private async runAcceptedTurn(
    input: ChatSendInput,
    message: ChatMessage,
    content: string,
    acceptedThread: ChatThread,
  ): Promise<void> {
    const run = () => this.dispatchAcceptedTurn(input, message, content, acceptedThread);
    return this.providers.plugins
      ? this.providers.plugins
          .runForInvocation(input.commandId, run)
          .finally(() => this.providers.plugins.releaseInvocation(input.commandId))
      : run();
  }

  private async dispatchAcceptedTurn(
    input: ChatSendInput,
    message: ChatMessage,
    content: string,
    acceptedThread: ChatThread,
  ): Promise<void> {
    let thread = { ...acceptedThread, ...acceptedThread.turnConfiguration };
    const submission = () => this.storage.getComposerSubmissionForMessage?.(message.id);
    const cancelled = () => submission()?.status === 'cancelled' || this.closed;
    try {
      if (cancelled()) return;
      const workspace = this.storage.getWorkspace(thread.workspaceId);
      if (!workspace || workspace.availability !== 'available')
        throw new HearthRuntimeError(
          'WORKSPACE_NOT_AVAILABLE',
          'The selected Workspace is unavailable.',
        );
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
      const savedProviderSession = this.storage.getSession?.(thread.id);
      const skillAdapter = this.providers.get(
        thread.providerInstanceId,
        savedProviderSession?.providerAccountId ?? null,
      );
      this.providers.plugins?.assertAvailable(input.content);
      let nativeCommand = activeNativeCommand(input.content, input.document?.nativeCommand);
      const pluginCalls = this.providers.plugins?.calls(input.content) ?? [];
      const isPlugin = (name: string) => Boolean(this.providers.plugins?.calls(`/${name}`).length);
      if (nativeCommand && isPlugin(nativeCommand)) nativeCommand = undefined;
      let expandedContent = content;
      const leading = parseLeadingSlashCommand(input.content);
      const skillNames = invokedSkillNames(input.content);
      if (skillAdapter.kind === 'opencode') {
        // Re-resolve against the active session; editor markers cannot override catalog ownership.
        nativeCommand = undefined;
        if ((leading && !isPlugin(leading.name)) || skillNames.some((name) => !isPlugin(name))) {
          const selection = this.resolveModelSelection(
            thread.providerInstanceId,
            thread.modelId,
            thread.modelOptions,
            false,
            true,
          );
          await this.ensureProviderSession(thread, workspace.path, selection);
          if (cancelled() || !this.storage.getChatThread(thread.id)) return;
          const adapter = this.providers.getOpenCode(thread.providerInstanceId);
          const catalog = await adapter.readCommandCatalog(workspace.path, thread.id);
          const skills = this.providers.listComposerSkills
            ? await this.providers.listComposerSkills(
                skillAdapter,
                workspace.path,
                catalog.resources,
              )
            : catalog.resources;
          const leadingResource = catalog.resources.find(
            (resource) => resource.name === leading?.name && !isPlugin(resource.name),
          );
          if (leadingResource?.kind === 'command') {
            nativeCommand = leadingResource.name;
          } else {
            const enabledNative = new Set(
              skills
                .filter(
                  (resource) =>
                    resource.kind === 'skill' &&
                    resource.execution === 'native' &&
                    !resource.pluginOwner,
                )
                .map((resource) => resource.name),
            );
            const selected = skillNames.filter(
              (name) => enabledNative.has(name) && !isPlugin(name),
            );
            const fileFallbacks = new Set(
              skills
                .filter(
                  (resource) =>
                    resource.kind === 'skill' &&
                    resource.execution === 'file' &&
                    !resource.pluginOwner,
                )
                .map((resource) => resource.name),
            );
            // Honor enabled file fallbacks when a disabled duplicate prevents native execution.
            // Commands and names with no enabled fallback still suppress file expansion.
            expandedContent = this.providers.expandSkillPrompt
              ? await this.providers.expandSkillPrompt(
                  skillAdapter,
                  workspace.path,
                  content,
                  catalog.resources
                    .filter(
                      (resource) => resource.kind !== 'skill' || !fileFallbacks.has(resource.name),
                    )
                    .map((resource) => resource.name),
                  input.content,
                )
              : content;
            if (
              selected.length === 1 &&
              selected[0] === leading?.name &&
              !pluginCalls.length &&
              expandedContent === content
            ) {
              nativeCommand = selected[0];
            } else if (selected.length) {
              expandedContent = `${openCodeSkillInstructions(catalog, selected)}\n\n---\n\n${expandedContent}`;
            }
          }
        } else if (this.providers.expandSkillPrompt) {
          expandedContent = await this.providers.expandSkillPrompt(
            skillAdapter,
            workspace.path,
            content,
            [],
            input.content,
          );
        }
      } else if (skillAdapter.kind === 'claude' && skillNames.some((name) => !isPlugin(name))) {
        // Resolve current ownership even for typed invocations and stale editor markers.
        nativeCommand = undefined;
        const selection = this.resolveModelSelection(
          thread.providerInstanceId,
          thread.modelId,
          thread.modelOptions,
          false,
          true,
        );
        await this.ensureProviderSession(thread, workspace.path, selection);
        if (cancelled() || !this.storage.getChatThread(thread.id)) return;
        const nativeResources = await this.providers
          .getClaude(thread.providerInstanceId, savedProviderSession?.providerAccountId ?? null)
          .commands(thread.id);
        const skills = this.providers.listComposerSkills
          ? await this.providers.listComposerSkills(skillAdapter, workspace.path, nativeResources)
          : nativeResources;
        const providerSkills = skills
          .filter((resource) => resource.kind === 'skill')
          .filter((resource) => !resource.pluginOwner);
        const selected = providerSkills.filter(
          (resource) => resource.execution === 'native' && skillNames.includes(resource.name),
        );
        const fileFallbacks = new Set(
          providerSkills
            .filter((resource) => resource.execution === 'file')
            .map((resource) => resource.name),
        );
        const nativeNames = nativeResources
          .filter((resource) => !fileFallbacks.has(resource.name))
          .map((resource) => resource.name);
        if (
          skillNames.some(
            (name) =>
              !isPlugin(name) &&
              nativeNames.includes(name) &&
              !providerSkills.some((resource) => resource.name === name),
          )
        )
          throw new HearthRuntimeError('SKILL_DISABLED', 'Enable this Skill in Settings → Skills.');
        expandedContent = this.providers.expandSkillPrompt
          ? await this.providers.expandSkillPrompt(
              skillAdapter,
              workspace.path,
              content,
              nativeNames,
              input.content,
            )
          : content;
        if (
          selected.length === 1 &&
          selected[0]!.name === leading?.name &&
          !pluginCalls.length &&
          expandedContent === content
        ) {
          // Preserve CLI argument substitution, dynamic context, and forked execution.
          nativeCommand = selected[0]!.name;
        } else if (selected.length) {
          expandedContent = [
            'The user explicitly invoked Claude Skills. Invoke each with the Skill tool, using the arguments from the original request below. Do not substitute local Skill file contents for these calls. If a Skill cannot be invoked with the tool, explain that it needs a separate slash-command message.',
            ...selected.map((resource) => JSON.stringify({ skill: resource.invocation })),
            '',
            '---',
            '',
            expandedContent,
          ].join('\n');
        }
      } else if (!nativeCommand && this.providers.expandSkillPrompt) {
        expandedContent = await this.providers.expandSkillPrompt(
          skillAdapter,
          workspace.path,
          content,
          [],
          input.content,
        );
      }
      if (nativeCommand && pluginCalls.length > 0)
        throw new HearthRuntimeError(
          'PLUGIN_NATIVE_COMMAND_CONFLICT',
          'Invoke the Hearth skill in a separate message from native commands.',
        );
      const providerContent = [expandedContent, ...formatAgentFiles(files ?? [])]
        .filter(Boolean)
        .join('\n\n');
      const modelSelection = this.resolveModelSelection(
        thread.providerInstanceId,
        thread.modelId,
        thread.modelOptions,
        false,
        true,
      );
      if (!this.storage.getChatThread(thread.id)) return;
      await this.ensureProviderSession(thread, workspace.path, modelSelection);
      if (!this.storage.getChatThread(thread.id)) return;
      if (cancelled()) return;
      const boundMessage = this.storage.getChatMessage(message.id);
      const nativeSession = this.storage.getSession(thread.id);
      const nativeCursor = nativeSession?.resumeCursor;
      if (boundMessage && !boundMessage.editBoundary && nativeCursor) {
        const earlierUser = this.storage
          .readChatPrefix(thread.id)
          .messages.some(
            (row) =>
              row.role === 'user' &&
              row.source !== 'agent-notification' &&
              row.ordinal < boundMessage.ordinal,
          );
        const sessionId =
          nativeCursor.provider === 'codex' ? nativeCursor.threadId : nativeCursor.sessionId;
        const boundary: ChatMessage['editBoundary'] = !earlierUser
          ? { provider: nativeCursor.provider, sourceThreadId: thread.id, sessionId, kind: 'empty' }
          : nativeCursor.provider === 'claude' && nativeCursor.resumeSessionAt
            ? {
                provider: 'claude',
                sourceThreadId: thread.id,
                sessionId,
                kind: 'through-message',
                nativeId: nativeCursor.resumeSessionAt,
              }
            : undefined;
        if (boundary)
          this.storage.saveChatMessageProjection(
            this.storage.getChatThread(thread.id)!,
            { ...boundMessage, editBoundary: boundary },
            randomUUID(),
            'message.edit-boundary',
          );
      }
      this.providers.plugins?.assertAvailable(input.content);
      await this.turnCapture?.begin(
        thread.workspaceId,
        thread.id,
        input.commandId,
        workspace.path,
        input.source === 'agent-notification' && Boolean(thread.agentTurn?.logicalTurnId),
      );
      if (cancelled()) {
        await this.turnCapture?.finish(thread.id, TurnIdSchema.parse(input.commandId));
        return;
      }
      // Policy can change while the workspace baseline is being captured.
      this.providers.plugins?.assertAvailable(input.content);
      this.storage.updateComposerMessage?.(message.id, { dispatched: true });
      const pendingBranch = this.storage.getChatThread(thread.id);
      if (pendingBranch?.branchSubmission?.messageId === message.id)
        this.storage.saveChatThread({
          ...pendingBranch,
          branchSubmission: { ...pendingBranch.branchSubmission, dispatched: true },
        });
      const result = await this.sessions.sendTurn({
        threadId: thread.id,
        input: providerContent,
        ...(skillAdapter.chatPlugins
          ? { pluginCalls: this.providers.plugins.calls(input.content) }
          : {}),
        ...(nativeCommand ? { command: nativeCommand } : {}),
        ...(images.length ? { images } : {}),
        modelSelection,
        runtimeMode: thread.runtimeMode,
        interactionMode: thread.interactionMode,
        autoAcceptPermissions: thread.autoAcceptPermissions,
      });
      await this.turnCapture
        ?.bind(
          thread.id,
          thread.agentTurn?.logicalTurnId ??
            this.storage.getChatThread(thread.id)?.agentTurn?.logicalTurnId ??
            result.turnId,
        )
        .catch(() => undefined);
      const current = this.storage.getChatThread(thread.id);
      if (!current) return;
      if (current.status === 'running' && current.activeTurnId === null) {
        const startedAt = new Date().toISOString();
        const continuation =
          input.source === 'agent-notification' && Boolean(current.agentTurn?.logicalTurnId);
        const logicalTurnId = current.agentTurn?.logicalTurnId ?? result.turnId;
        thread = ChatThreadSchema.parse({
          ...current,
          activeTurnId: result.turnId,
          agentTurn: {
            logicalTurnId,
            phase: continuation ? 'continuation-running' : 'provider-running',
          },
          latestTurn:
            continuation && current.latestTurn
              ? { ...current.latestTurn, state: 'running', completedAt: null }
              : {
                  turnId: logicalTurnId,
                  state: 'running',
                  requestedAt: message.createdAt,
                  startedAt,
                  completedAt: null,
                  assistantMessageId: null,
                },
          updatedAt: startedAt,
        });
        this.storage.saveChatThread(thread);
        const assignedMessage = ChatMessageSchema.parse({
          ...(this.storage.getChatMessage(message.id) ?? message),
          turnId: result.turnId,
          logicalTurnId,
        });
        this.storage.saveChatMessageProjection(
          thread,
          assignedMessage,
          `${result.turnId}:user-message`,
          'message.turn-assigned',
        );
        this.publish(thread, 'immediate', { messages: [assignedMessage] });
      }
      if (
        !this.storage.getChatMessage?.(message.id)?.turnId &&
        this.storage.getComposerSubmissionForMessage?.(message.id)
      ) {
        const assigned = ChatMessageSchema.parse({
          ...(this.storage.getChatMessage(message.id) ?? message),
          turnId: result.turnId,
          logicalTurnId: result.turnId,
        });
        this.storage.saveChatMessageProjection(
          this.storage.getChatThread(thread.id)!,
          assigned,
          `${result.turnId}:composer-started`,
          'message.turn-assigned',
        );
        this.publish(this.storage.getChatThread(thread.id)!, 'immediate', { messages: [assigned] });
      }
      const settled = this.storage.getChatThread(thread.id);
      if (settled) {
        this.publish(settled);
        const accepted = this.storage.getChatMessage(message.id);
        void this.scheduleChatTitle(
          thread.id,
          accepted?.logicalTurnId ?? accepted?.turnId ?? result.turnId,
          'accepted',
        ).catch(() => undefined);
      }
    } catch (error) {
      if (cancelled()) return;
      const pendingSubmission = submission();
      const failureText = error instanceof Error ? error.message : String(error);
      if (
        (pendingSubmission?.dispatched ||
          this.storage.getChatThread(thread.id)?.branchSubmission?.dispatched) &&
        /timed out|timeout|connection.*(?:closed|lost)|disconnected|app-server exited|EPIPE/i.test(
          failureText,
        )
      ) {
        // A Provider transport failure is not proof that the native turn was rejected.
        if (pendingSubmission)
          this.storage.updateComposerSubmission(pendingSubmission.commandId, {
            error: failureText,
          });
        const uncertain = this.storage.getChatThread(thread.id);
        if (uncertain) this.publish(uncertain);
        return;
      }
      const current = this.storage.getChatThread(thread.id);
      if (!current) return;
      const completedAt = new Date().toISOString();
      const failed = ChatThreadSchema.parse({
        ...current,
        ...(isChatWriterConflict(error) ? { composerBlock: 'active-writer' } : {}),
        status: current.status === 'recovery-failed' ? 'recovery-failed' : 'failed',
        messageQueue: current.messageQueue
          ? { ...current.messageQueue, paused: true, reason: 'failed' }
          : undefined,
        activeTurnId: null,
        agentTurn: null,
        latestTurn: current.latestTurn
          ? { ...current.latestTurn, state: 'failed', completedAt }
          : null,
        updatedAt: completedAt,
      });
      this.storage.saveChatThread(failed);
      const failedMessage = ChatMessageSchema.parse({
        ...(this.storage.getChatMessage?.(message.id) ?? message),
        status: 'failed',
        updatedAt: failed.updatedAt,
      });
      this.storage.saveChatMessageProjection(failed, failedMessage, randomUUID(), 'message.failed');
      this.storage.updateComposerMessage?.(
        message.id,
        failedMessage.turnId
          ? { status: 'started' }
          : {
              status: 'failed',
              recovery: 'pending',
              error: error instanceof Error ? error.message : String(error),
            },
      );
      const logicalTurnId = current.agentTurn?.logicalTurnId;
      const ownerThreadId = thread.id;
      const stopped = logicalTurnId
        ? Promise.resolve()
            .then(() => this.cancelOwnedAgentWork(ownerThreadId, logicalTurnId))
            .catch(() => undefined)
        : undefined;
      this.finalizeTurnChanges(
        failed,
        logicalTurnId ?? current.activeTurnId ?? TurnIdSchema.parse(input.commandId),
        stopped,
      );
      this.publish(failed, 'immediate', { messages: [failedMessage] });
      const activeCommand = this.storage.activeChatAgentCommand?.(thread.id);
      const taskCommand = this.storage.activeChatAgentCommand?.(thread.id, 'task');
      if (activeCommand) this.storage.updateChatAgentCommand?.(activeCommand.id, 'failed');
      if (taskCommand?.kind === 'task')
        this.storage.updateChatAgentCommand?.(taskCommand.id, 'failed');
      const ownerCommand = taskCommand?.kind === 'task' ? taskCommand : activeCommand;
      if (thread.parentThreadId && ownerCommand)
        this.notifyAgentParent(
          failed,
          'failed',
          `command:${ownerCommand.id}:failed:${error instanceof Error ? error.message : String(error)}`,
          ownerCommand,
        );
    } finally {
      const planId = input.document?.sourcePlan?.messageId;
      if (planId) this.planExecutions.delete(planId);
    }
  }

  /** Internal cleanup must not attribute an interruption to the user. */
  async interrupt(
    threadId: ThreadId,
    source: 'user' | 'internal' = 'internal',
  ): Promise<ChatThreadSnapshot> {
    let current = this.storage.getChatThread(threadId);
    if (!current) throw new HearthRuntimeError('CHAT_THREAD_NOT_FOUND', 'Chat not found.');
    // Capture the user's stop time before asynchronous Provider/child teardown.
    const stoppedAt = new Date().toISOString();
    const pendingUserMessage =
      source === 'user' &&
      current.status === 'running' &&
      !current.activeTurnId &&
      !current.agentTurn &&
      !this.compactions.has(threadId)
        ? this.storage
            .getChatSnapshot(threadId)
            ?.messages.findLast((message) => message.role === 'user' && !message.turnId)
        : undefined;
    const stoppedTurnId =
      source === 'user' && current.status === 'running' && !this.compactions.has(threadId)
        ? (current.agentTurn?.logicalTurnId ?? current.activeTurnId)
        : undefined;
    const requestedAt =
      pendingUserMessage?.createdAt ??
      (current.latestTurn && current.latestTurn.turnId === stoppedTurnId
        ? current.latestTurn.requestedAt
        : undefined);
    for (const submission of this.storage.listComposerSubmissions?.(threadId) ?? []) {
      if (
        submission.status === 'preparing' ||
        (submission.status === 'starting' && !submission.dispatched)
      )
        this.storage.updateComposerSubmission(submission.commandId, {
          status: 'cancelled',
          recovery: 'pending',
        });
    }
    current = await this.enqueueCommand(() => this.pauseMessageQueue(threadId, 'stopped'));
    this.publish(current, 'none');
    const compaction = this.compactions.get(threadId);
    if (compaction) {
      compaction.cancelled = true;
      const adapter = current.providerInstanceId
        ? this.sessionAdapter(
            current.providerInstanceId,
            this.storage.getSession(threadId)?.providerAccountId,
          )
        : undefined;
      await adapter?.cancelCompaction?.(threadId);
      this.settleCompaction(threadId, compaction.activityId, 'resolved');
      return this.get(threadId);
    }
    const logicalTurnId = current.agentTurn?.logicalTurnId;
    if (logicalTurnId) {
      current = this.storage.saveChatThread({
        ...current,
        agentTurn: { logicalTurnId, phase: 'stopping' },
      });
      this.publish(current, 'immediate');
      await this.cancelOwnedAgentWork(current.id, logicalTurnId);
    }
    const activeProviderAgents = logicalTurnId
      ? (this.storage.listChatProviderAgents?.(threadId) ?? []).filter(
          (agent) =>
            agent.originTurnId === logicalTurnId &&
            (agent.status === 'pending' ||
              agent.status === 'running' ||
              agent.status === 'waiting'),
        )
      : [];
    if (activeProviderAgents.length > 0) {
      const session = this.storage.getSession(threadId);
      const adapter = current.providerInstanceId
        ? this.sessionAdapter(current.providerInstanceId, session?.providerAccountId)
        : undefined;
      if (session && adapter?.hasSession(threadId)) await this.sessions.stop(threadId);
      for (const agent of activeProviderAgents) {
        const canceled = ChatAgentDescriptorSchema.parse({
          ...agent,
          status: 'canceled',
          updatedAt: new Date().toISOString(),
        });
        this.storage.saveChatProviderAgentProjection(
          canceled,
          `interrupt:${logicalTurnId}:${agent.id}`,
          'agent.canceled',
        );
        this.settleProviderAgentItems(
          canceled,
          `interrupt:${logicalTurnId}`,
          'agent.canceled',
          canceled.updatedAt,
        );
      }
    } else if (
      current.status === 'running' &&
      (current.activeTurnId ||
        this.storage
          .listComposerSubmissions?.(threadId)
          .some((s) => s.status === 'starting' && s.dispatched))
    ) {
      await this.sessions.interrupt(threadId, current.activeTurnId ?? undefined);
      for (const submission of this.storage.listComposerSubmissions?.(threadId) ?? []) {
        if (submission.status === 'starting' && submission.dispatched)
          this.storage.updateComposerSubmission(submission.commandId, {
            status: 'cancelled',
            recovery: 'retained',
          });
      }
    }
    this.settleInterruptedThread(
      threadId,
      current.activeTurnId ?? logicalTurnId ?? undefined,
      new Date().toISOString(),
      randomUUID(),
    );
    if ((stoppedTurnId || pendingUserMessage) && requestedAt) {
      const id = `user-stop:${threadId}:${stoppedTurnId ?? pendingUserMessage!.id}`;
      if (!this.storage.getChatActivity(id)) {
        const settled = this.storage.getChatThread(threadId)!;
        const assignedMessage = pendingUserMessage
          ? this.storage.getChatMessage(pendingUserMessage.id)
          : undefined;
        const ownerTurnId =
          stoppedTurnId ?? assignedMessage?.logicalTurnId ?? assignedMessage?.turnId;
        const activity = ChatActivitySchema.parse({
          id,
          threadId,
          turnId: ownerTurnId,
          logicalTurnId: ownerTurnId,
          ordinal: settled.nextOrdinal,
          kind: 'status',
          eventType: 'chat.turn.stopped',
          status: 'done',
          title: 'Stopped by user',
          payload: { durationMs: Math.max(0, Date.parse(stoppedAt) - Date.parse(requestedAt)) },
          createdAt: stoppedAt,
          updatedAt: stoppedAt,
        });
        const next = { ...settled, nextOrdinal: settled.nextOrdinal + 1 };
        this.storage.saveChatActivityProjection(next, activity, id);
        this.publish(next, 'immediate', { activities: [activity] });
      }
    }
    return this.get(threadId);
  }

  private async cancelOwnedAgentWork(threadId: ThreadId, logicalTurnId: TurnId): Promise<void> {
    const commands = this.storage.listActiveChatAgentCommands?.(threadId, logicalTurnId) ?? [];
    for (const command of commands) {
      if (command.kind === 'task' && command.threadId !== threadId) {
        let child = this.storage.getChatThread(command.threadId);
        if (child?.agentTurn?.logicalTurnId) {
          // Suppress descendant exit notifications before any asynchronous teardown.
          child = this.storage.saveChatThread({
            ...child,
            agentTurn: { ...child.agentTurn, phase: 'stopping' },
          });
          await this.cancelOwnedAgentWork(child.id, child.agentTurn!.logicalTurnId);
          child = this.storage.getChatThread(command.threadId) ?? child;
        }
        this.storage.cancelChatAgentCommands(child?.id ?? command.threadId);
        if (child?.status === 'running') {
          const providerAgents = (this.storage.listChatProviderAgents?.(child.id) ?? []).filter(
            (agent) =>
              agent.originTurnId === child.agentTurn?.logicalTurnId &&
              (agent.status === 'pending' ||
                agent.status === 'running' ||
                agent.status === 'waiting'),
          );
          const session = this.storage.getSession(child.id);
          const adapter = child.providerInstanceId
            ? this.sessionAdapter(child.providerInstanceId, session?.providerAccountId)
            : undefined;
          if (providerAgents?.length && session && adapter?.hasSession(child.id))
            await this.sessions.stop(child.id);
          else if (child.activeTurnId) await this.sessions.interrupt(child.id, child.activeTurnId);
          this.settleInterruptedThread(
            child.id,
            child.activeTurnId ?? child.agentTurn?.logicalTurnId,
            new Date().toISOString(),
            `interrupt:${command.id}`,
          );
        }
      }
      this.storage.updateChatAgentCommand?.(command.id, 'canceled');
    }
    const owner = this.storage.getChatThread(threadId);
    if (commands.length && owner && owner.status !== 'running')
      this.publish(owner, 'none', { invalidate: true });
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
      // Pause before publishing: publication can immediately wake the message queue.
      ...(status !== 'done'
        ? {
            messageQueue: {
              ...(current.messageQueue ?? { items: [] }),
              paused: true,
              reason: stale ? 'restarted' : status === 'failed' ? 'failed' : 'stopped',
              ...(detail ? { error: detail } : {}),
            },
          }
        : {}),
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
      await this.providers
        .getCodex(session.providerInstanceId, session.providerAccountId ?? null)
        .respondApproval(input);
    else if (session.provider === 'claude')
      await this.providers
        .getClaude(session.providerInstanceId, session.providerAccountId ?? null)
        .respondPermission(input);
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
      await this.providers
        .getCodex(session.providerInstanceId, session.providerAccountId ?? null)
        .respondUserInput(providerInput);
    else if (session.provider === 'claude')
      await this.providers
        .getClaude(session.providerInstanceId, session.providerAccountId ?? null)
        .respondUserInput(providerInput);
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

  private openChatThreadIds(): Set<ThreadId> {
    return this.workspaceSnapshots?.listOpenChatThreadIds() ?? new Set();
  }

  /** Reclaims closed, resumable sessions after a grace period, retaining the general idle policy. */
  cleanupIdleSessions(now = Date.now()): Promise<number> {
    if (this.idleCleanup) return this.idleCleanup;
    if (this.closed) return Promise.resolve(0);
    const resident = this.sessions.residentSessions();
    if (!resident.length) {
      this.closedSessionCandidates.clear();
      return Promise.resolve(0);
    }
    const openThreads = this.openChatThreadIds();
    const canStop = (threadId: ThreadId, openIds = openThreads): boolean => {
      if (this.sessions.isRemoved(threadId))
        return (this.sessions.cleanupRetryAt(threadId) ?? 0) <= now;
      const session = this.storage.getSession(threadId);
      const thread = this.storage.getChatThread(threadId);
      const retryAt = this.sessions.cleanupRetryAt(threadId);
      if (
        this.closed ||
        !session?.resumeCursor ||
        session.activeTurnId ||
        !thread ||
        (retryAt === undefined && !['ready', 'interrupted'].includes(session.status)) ||
        thread.status === 'running' ||
        thread.activeTurnId ||
        thread.archiveOperation ||
        thread.messageQueue?.items.length ||
        this.providerOperations.has(threadId) ||
        this.compactions.has(threadId) ||
        this.pendingMessageDrains.has(threadId) ||
        this.messageQueueWakeups.has(threadId) ||
        this.storage.nextChatAgentCommand?.(threadId)
      ) {
        this.closedSessionCandidates.delete(threadId);
        return false;
      }
      if (this.storage.listPendingChatActivities(threadId).length) {
        this.closedSessionCandidates.delete(threadId);
        return false;
      }
      if (
        (this.storage.listChatChildThreads?.(threadId) ?? []).some(
          (child) =>
            child.status === 'running' ||
            child.activeTurnId ||
            this.providerOperations.has(child.id) ||
            this.compactions.has(child.id) ||
            this.operations.has(child.id) ||
            child.messageQueue?.items.length ||
            this.storage.listPendingChatActivities(child.id).length ||
            this.storage.nextChatAgentCommand?.(child.id),
        )
      ) {
        this.closedSessionCandidates.delete(threadId);
        return false;
      }
      if (
        (this.storage.listChatProviderAgents?.(threadId) ?? []).some((agent) =>
          ['pending', 'running', 'waiting'].includes(agent.status),
        )
      ) {
        this.closedSessionCandidates.delete(threadId);
        return false;
      }
      if (retryAt !== undefined) {
        this.closedSessionCandidates.delete(threadId);
        return now >= retryAt;
      }
      if (this.workspaceSnapshots && !openIds.has(threadId)) {
        const activityAt = `${session.updatedAt}:${thread.updatedAt}`;
        let candidate = this.closedSessionCandidates.get(threadId);
        if (!candidate || candidate.activityAt !== activityAt) {
          candidate = { eligibleSince: now, activityAt, retryAfter: 0 };
          this.closedSessionCandidates.set(threadId, candidate);
        }
        return (
          now - candidate.eligibleSince >= CLOSED_SESSION_GRACE_MS && now >= candidate.retryAfter
        );
      }
      this.closedSessionCandidates.delete(threadId);
      return (
        now - Math.max(Date.parse(session.updatedAt), Date.parse(thread.updatedAt)) >=
        IDLE_SESSION_TIMEOUT_MS
      );
    };
    const cleanup = (async () => {
      let stopped = 0;
      const residentIds = new Set(resident.map((session) => session.threadId));
      for (const threadId of this.closedSessionCandidates.keys())
        if (!residentIds.has(threadId)) this.closedSessionCandidates.delete(threadId);
      for (const session of resident) {
        if (this.operations.has(session.threadId)) {
          this.closedSessionCandidates.delete(session.threadId);
          continue;
        }
        if (!canStop(session.threadId)) continue;
        const candidate = this.closedSessionCandidates.get(session.threadId);
        // The same queue order as send prevents reclamation from racing a newly accepted turn.
        await this.enqueue(session.threadId, async () => {
          const stillEligible = () =>
            (!candidate || this.closedSessionCandidates.get(session.threadId) === candidate) &&
            canStop(session.threadId, this.openChatThreadIds());
          const shouldStop = await this.enqueueCommand(stillEligible);
          if (!shouldStop || !stillEligible()) return;
          // Provider shutdown can wait on processes or network cleanup. The Thread queue keeps
          // this conversation serialized without blocking durable commands for other Threads.
          await this.sessions.stop(session.threadId, now);
          this.closedSessionCandidates.delete(session.threadId);
          stopped++;
        }).catch(() => {
          const candidate = this.closedSessionCandidates.get(session.threadId);
          if (candidate) candidate.retryAfter = now + SESSION_CLEANUP_RETRY_MS;
        });
      }
      return stopped;
    })();
    this.idleCleanup = cleanup;
    void cleanup
      .finally(() => {
        if (this.idleCleanup === cleanup) this.idleCleanup = undefined;
      })
      .catch(() => undefined);
    return cleanup;
  }

  /** Abort reclamation when live writes invalidate its reference snapshot. */
  async collectAttachments(signal: AbortSignal): Promise<void> {
    if (!this.attachments || signal.aborted) return;
    const revision = this.storage.attachmentRevision();
    const references = await this.storage.collectChatAttachmentReferences(signal);
    await this.attachments.collect(references, {
      signal,
      unchanged: () => this.storage.attachmentRevision() === revision,
    });
  }

  async close(): Promise<void> {
    this.closed = true;
    for (const task of this.titleGenerations.values()) task.controller.abort();
    await Promise.allSettled(this.titleTasks);
    clearInterval(this.idleCleanupTimer);
    this.unsubscribeWorkspaces?.();
    this.workspaceSnapshots = undefined;
    this.closedSessionCandidates.clear();
    this.flushContent();
    // Settle active turns before Provider disposal so durable projections cannot stay running.
    await Promise.allSettled(
      this.sessions.residentSessions().map(async (session) => {
        const current = this.storage.getChatThread(session.threadId);
        if (current?.status === 'running' || current?.activeTurnId)
          await this.interrupt(session.threadId);
      }),
    );
    this.flushContent();
    this.committedMessages.clear();
    this.committedMessageBytes = 0;
    for (const timer of this.agentParentInvalidations.values()) clearTimeout(timer);
    this.agentParentInvalidations.clear();
    this.unsubscribe();
    this.unsubscribeAgentProjection?.();
    this.agentWatches.clear();
    await this.idleCleanup;
    await Promise.allSettled(this.diffFinalizations);
    await Promise.allSettled(this.diffWrites.values());
    await this.storage.turnDiffs?.close();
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
      if (thread)
        if (event.agentId) this.applyProviderAgentContent(thread, event);
        else this.applyContentDelta(thread, event);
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
      if (thread)
        if (event.agentId) this.applyProviderAgentContent(thread, event);
        else this.applyContentDelta(thread, event);
    }
  }

  private applyProviderEvent(event: ProviderRuntimeEvent): void {
    if (!event.threadId || this.storage.hasChatEvent?.(event.eventId)) return;
    if (event.agentId || event.type.startsWith('agent.')) {
      this.applyProviderAgentEvent(event);
      return;
    }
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
    // Late events from a previous turn must not replace the active turn or its requests.
    if (
      event.turnId &&
      current.activeTurnId &&
      event.turnId !== current.activeTurnId &&
      event.type !== 'turn.started' &&
      event.type !== 'thread.metadata.updated'
    ) {
      // Only reconcile an already-known tool. Late content, requests, and Turn
      // lifecycle events must not change the active response or open new rows.
      if (event.type === 'item.updated' || event.type === 'item.completed') {
        const tool = ProviderToolActivityPayloadSchema.safeParse(event.payload);
        const itemId = tool.success ? (tool.data.toolCallId ?? event.itemId) : undefined;
        const existing = itemId
          ? this.storage.getChatActivity(`${current.id}:${event.turnId}:${itemId}`)
          : undefined;
        if (existing?.kind === 'tool' && existing.turnId === event.turnId)
          this.applyActivity(current, event);
      }
      return;
    }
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
      if (
        event.providerInstanceId &&
        current.providerInstanceId &&
        event.providerInstanceId !== current.providerInstanceId
      )
        return;
      const title =
        !current.manualTitle && typeof event.payload.title === 'string'
          ? nativeSessionTitle(event.payload.title)
          : undefined;
      const modelId =
        !(event.turnId && current.activeTurnId && event.turnId !== current.activeTurnId) &&
        typeof event.payload.modelId === 'string' &&
        event.payload.modelId.trim()
          ? event.payload.modelId
          : undefined;
      if (
        (!title || (title === current.title && current.nativeTitle)) &&
        (!modelId || modelId === current.modelId)
      )
        return;
      const next = this.storage.saveChatThread({
        ...current,
        ...(title ? { title, nativeTitle: true } : {}),
        ...(modelId ? { modelId } : {}),
      });
      this.publish(next);
      return;
    }
    if (event.type === 'turn.started' && event.turnId) {
      this.applyTurnStarted(
        current,
        event as ProviderRuntimeEvent & { turnId: NonNullable<ProviderRuntimeEvent['turnId']> },
      );
      this.invalidateAgentParent(current);
      return;
    }
    if (
      event.type === 'message.user.bound' &&
      event.turnId &&
      event.provider &&
      event.providerRefs
    ) {
      const refs = event.providerRefs;
      const sessionId = refs.sessionId ?? refs.threadId;
      if (!sessionId) return;
      const message = this.storage
        .readChatPrefix(current.id)
        .messages.findLast((value) => value.role === 'user' && value.turnId === event.turnId);
      if (!message) return;
      // A second user item in the same native Turn is not the original submitted prompt.
      if (
        message.nativeRefs?.messageId ||
        message.nativeRefs?.entryId ||
        message.nativeRefs?.itemId
      )
        return;
      const nativeId =
        event.provider === 'codex'
          ? refs.turnId
          : event.provider === 'pi'
            ? refs.entryId
            : refs.messageId;
      const editBoundary =
        message.editBoundary ??
        (nativeId && event.provider !== 'claude'
          ? {
              provider: event.provider,
              sourceThreadId: current.id,
              sessionId,
              kind:
                event.provider === 'codex'
                  ? 'before-turn'
                  : event.provider === 'pi'
                    ? 'before-entry'
                    : 'before-message',
              nativeId,
            }
          : undefined);
      const assigned = ChatMessageSchema.parse({
        ...message,
        editBoundary,
        nativeRefs: {
          ...refs,
          provider: event.provider,
          sessionId,
        },
      });
      this.storage.saveChatMessageProjection(
        current,
        assigned,
        event.eventId,
        'message.native-bound',
      );
      this.publish(current, 'immediate', { messages: [assigned] });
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
      this.invalidateAgentParent(current);
      return;
    }
    if (event.type === 'session.exited') {
      const command = this.storage.activeChatAgentCommand?.(current.id, 'task');
      const turnId = current.activeTurnId ?? event.turnId;
      if (current.status === 'running' || turnId) {
        const ownerTurn = current.agentTurn?.logicalTurnId;
        const ownerThreadId = current.id;
        const stopped = ownerTurn
          ? Promise.resolve()
              .then(() => this.cancelOwnedAgentWork(ownerThreadId, ownerTurn))
              .catch(() => undefined)
          : undefined;
        this.settleInterruptedThread(current.id, turnId, event.createdAt, event.eventId, stopped);
        if (command) this.storage.updateChatAgentCommand?.(command.id, 'failed');
        this.notifyAgentParent(current, 'was interrupted', event.eventId, command);
      }
      return;
    }
    if (CONTENT_FLUSH_ACTIVITY_TYPES.has(event.type)) {
      this.flushContent(current.id, event.turnId);
      current = this.storage.getChatThread(current.id)!;
    }
    if (ACTIVITY_TYPES.has(event.type)) {
      this.applyActivity(current, event);
      this.invalidateAgentParent(current);
      if (event.type === 'approval.requested' || event.type === 'userInput.requested')
        this.notifyAgentParent(current, 'needs input', event.requestId ?? event.eventId);
    }
  }

  /** Projects Provider-owned child events into an isolated, read-only Chat timeline. */
  private applyProviderAgentEvent(event: ProviderRuntimeEvent): void {
    if (!event.threadId || !event.agentId) return;
    const thread = this.storage.getChatThread(event.threadId);
    if (!thread) return;
    const existing = this.storage.getChatProviderAgent(event.threadId, event.agentId);
    if (
      ['interrupted', 'failed', 'recovery-failed'].includes(thread.status) &&
      existing &&
      ['interrupted', 'canceled'].includes(existing.status)
    )
      return;
    const newRun =
      event.type === 'agent.started' &&
      Boolean(event.agentRunId) &&
      event.agentRunId !== existing?.agentRunId;
    // Only an explicit start may replace the current execution. Late completion or
    // content from an older execution must not settle or overwrite its successor.
    if (
      existing?.agentRunId &&
      event.agentRunId &&
      event.agentRunId !== existing.agentRunId &&
      !newRun
    )
      return;
    if (thread.agentTurn?.phase === 'stopping' && event.type === 'agent.started') return;
    const parentAgent = event.parentAgentId
      ? this.storage.getChatProviderAgent(event.threadId, event.parentAgentId)
      : undefined;
    const lifecycle = event.type.startsWith('agent.');
    // Child tool payloads describe the tool, never the owning agent's lifecycle or identity.
    const agentPayload = lifecycle ? event.payload : {};
    const nativeStatus = typeof agentPayload.status === 'string' ? agentPayload.status : undefined;
    let status: ChatAgentDescriptor['status'] =
      event.type === 'agent.completed' || nativeStatus === 'completed'
        ? 'completed'
        : event.type === 'agent.failed' || nativeStatus === 'failed'
          ? 'failed'
          : event.type === 'agent.canceled' ||
              nativeStatus === 'canceled' ||
              nativeStatus === 'stopped'
            ? 'canceled'
            : nativeStatus === 'waiting'
              ? 'waiting'
              : nativeStatus === 'idle' &&
                  (!existing || ['pending', 'running', 'waiting'].includes(existing.status))
                ? 'idle'
                : newRun ||
                    (existing &&
                      ['pending', 'waiting'].includes(existing.status) &&
                      (nativeStatus === 'running' || nativeStatus === 'inProgress'))
                  ? 'running'
                  : (existing?.status ?? 'running');
    if (!newRun && existing) {
      if (
        ['failed', 'canceled', 'interrupted'].includes(existing.status) ||
        (['completed', 'idle'].includes(existing.status) &&
          ['pending', 'running', 'waiting'].includes(status))
      )
        status = existing.status;
    }
    const title = limitAgentText(
      typeof agentPayload.title === 'string'
        ? agentPayload.title
        : typeof agentPayload.subagentType === 'string'
          ? agentPayload.subagentType
          : existing?.title,
      AGENT_TITLE_MAX_LENGTH,
    );
    const description = limitAgentText(
      typeof agentPayload.description === 'string'
        ? agentPayload.description
        : typeof agentPayload.prompt === 'string'
          ? agentPayload.prompt
          : existing?.description,
      AGENT_SUMMARY_MAX_LENGTH,
    );
    const progress = limitAgentText(
      typeof agentPayload.progress === 'string'
        ? agentPayload.progress
        : typeof agentPayload.summary === 'string'
          ? agentPayload.summary
          : existing?.progress,
      AGENT_SUMMARY_MAX_LENGTH,
    );
    const agent = ChatAgentDescriptorSchema.parse({
      id: event.agentId,
      kind: 'provider',
      workspaceId: thread.workspaceId,
      parentThreadId: event.threadId,
      parentAgentId: event.parentAgentId ?? existing?.parentAgentId ?? null,
      originTurnId:
        (!newRun ? existing?.originTurnId : undefined) ??
        parentAgent?.originTurnId ??
        (event.turnId === thread.activeTurnId ? thread.agentTurn?.logicalTurnId : event.turnId) ??
        thread.agentTurn?.logicalTurnId ??
        null,
      agentRunId: event.agentRunId ?? existing?.agentRunId,
      threadId: null,
      providerInstanceId: event.providerInstanceId ?? thread.providerInstanceId,
      providerKind: event.provider ?? existing?.providerKind ?? null,
      modelId:
        typeof agentPayload.modelId === 'string'
          ? agentPayload.modelId
          : (existing?.modelId ?? thread.turnConfiguration?.modelId ?? thread.modelId),
      title: title ?? 'Agent',
      description,
      subtitle:
        typeof agentPayload.subtitle === 'string'
          ? limitAgentText(agentPayload.subtitle, 512)
          : (existing?.subtitle ?? null),
      detailMode: 'provider-timeline',
      status,
      progress,
      createdAt: existing?.createdAt ?? event.createdAt,
      updatedAt: event.createdAt,
    });

    if (lifecycle) {
      const prompt =
        event.type === 'agent.started' && typeof event.payload.prompt === 'string'
          ? event.payload.prompt.trim()
          : '';
      const message = prompt
        ? ChatMessageSchema.parse({
            id: `${event.agentId}:${event.agentRunId ?? 'legacy'}:prompt`,
            threadId: thread.id,
            turnId: event.turnId,
            itemId: event.agentId,
            ordinal: this.storage.getChatProviderAgentNextOrdinal(thread.id, event.agentId),
            role: 'user',
            stream: 'assistant',
            content: prompt,
            status: 'done',
            createdAt: event.createdAt,
            updatedAt: event.createdAt,
          })
        : undefined;
      this.storage.saveChatProviderAgentProjection(agent, event.eventId, event.type, message);
      if (['completed', 'failed', 'canceled', 'idle'].includes(status))
        this.settleProviderAgentItems(agent, event.eventId, event.type, event.createdAt);
      this.publish(thread, 'none', { agents: [agent] });
      if (['completed', 'failed', 'canceled', 'idle'].includes(status))
        this.reconcileAgentTurn(thread.id, event.createdAt);
      return;
    }

    if (
      ['content.delta', 'content.completed', 'plan.delta', 'plan.completed'].includes(event.type) &&
      event.turnId &&
      typeof event.payload.delta === 'string'
    ) {
      // Sidechain content can arrive without a task-start edge. Persist its owner
      // before flushing content, which resolves the descriptor from storage.
      if (!existing)
        this.storage.saveChatProviderAgentProjection(
          agent,
          `${event.eventId}:owner`,
          'agent.started',
        );
      const result = this.contentBuffer.accept(event as BufferedContentEvent);
      this.applyBufferedContent(result.events);
      if (result.pending) this.scheduleContentFlush(thread.id);
      return;
    }

    if (CONTENT_FLUSH_ACTIVITY_TYPES.has(event.type)) this.flushContent(thread.id, event.turnId);
    if (ACTIVITY_TYPES.has(event.type)) this.applyProviderAgentActivity(thread, agent, event);
  }

  /** Finalizes buffered child text and interactions on both normal and abnormal exits. */
  private settleProviderAgentItems(
    agent: ChatAgentDescriptor,
    eventId: string,
    eventType: ProviderRuntimeEvent['type'],
    createdAt: string,
  ): void {
    this.flushContent(agent.parentThreadId);
    const snapshot =
      this.storage.getChatProviderAgentPendingItems?.(agent.parentThreadId, agent.id) ??
      this.storage.getChatProviderAgentSnapshot?.(agent.parentThreadId, agent.id);
    for (const item of snapshot?.messages ?? []) {
      if (item.status !== 'streaming') continue;
      this.storage.saveChatProviderAgentProjection(
        agent,
        `${eventId}:message:${item.id}`,
        eventType,
        ChatMessageSchema.parse({
          ...item,
          status: agent.status === 'failed' ? 'failed' : 'done',
          interrupted: agent.status === 'canceled' || agent.status === 'interrupted',
          updatedAt: createdAt,
        }),
      );
    }
    for (const item of snapshot?.activities ?? []) {
      if (item.status !== 'pending' && item.status !== 'running') continue;
      this.storage.saveChatProviderAgentProjection(
        agent,
        `${eventId}:activity:${item.id}`,
        eventType,
        ChatActivitySchema.parse({
          ...item,
          status: agent.status === 'failed' ? 'failed' : 'resolved',
          updatedAt: createdAt,
        }),
      );
    }
  }

  private applyProviderAgentContent(
    thread: ChatThread,
    event: BufferedContentEvent & { agentId?: string },
  ): void {
    const agentId = event.agentId;
    if (!agentId) return;
    const agent = this.storage.getChatProviderAgent(thread.id, agentId);
    if (!agent) return;
    if (event.agentRunId && agent.agentRunId && event.agentRunId !== agent.agentRunId) return;
    const stream = event.payload.stream === 'reasoning' ? 'reasoning' : 'assistant';
    const blockId = event.payload.blockId ?? event.itemId ?? stream;
    const id = ChatMessageIdSchema.parse(
      `${event.agentRunId ?? event.turnId}:${agentId}:${stream}:${blockId}`,
    );
    const existing = this.storage.getChatProviderAgentMessage(thread.id, agentId, id);
    const complete = event.type.endsWith('.completed');
    const delta = event.payload.delta;
    const message = ChatMessageSchema.parse(
      existing
        ? {
            ...existing,
            content: complete ? delta || existing.content : `${existing.content}${delta}`,
            status: complete ? 'done' : 'streaming',
            updatedAt: event.createdAt,
            ...(delta ? { lastContentAt: event.createdAt } : {}),
          }
        : {
            id,
            threadId: thread.id,
            turnId: event.turnId,
            itemId: event.itemId,
            blockId,
            ordinal: this.storage.getChatProviderAgentNextOrdinal(thread.id, agentId),
            role: 'assistant',
            stream,
            content: delta,
            proposedPlan: event.type.startsWith('plan.'),
            phase: event.payload.phase,
            status: complete ? 'done' : 'streaming',
            createdAt: event.createdAt,
            updatedAt: event.createdAt,
            ...(delta ? { lastContentAt: event.createdAt } : {}),
          },
    );
    const nextAgent = ChatAgentDescriptorSchema.parse({
      ...agent,
      status: agent.status === 'pending' ? 'running' : agent.status,
      updatedAt: event.createdAt,
    });
    this.storage.saveChatProviderAgentProjection(nextAgent, event.eventId, event.type, message);
    this.publish(thread, stream === 'assistant' && delta ? 'response' : 'none', {
      agents: [nextAgent],
    });
  }

  private applyProviderAgentActivity(
    thread: ChatThread,
    agent: ChatAgentDescriptor,
    event: ProviderRuntimeEvent,
  ): void {
    const currentTool = ProviderToolActivityPayloadSchema.safeParse(event.payload);
    const rawIdentity =
      event.requestId ?? currentTool.data?.toolCallId ?? event.itemId ?? event.eventId;
    const id = `${thread.id}:${agent.id}:${event.agentRunId ?? event.turnId ?? 'session'}:${rawIdentity}`;
    const existing = this.storage.getChatProviderAgentActivity(thread.id, agent.id, id);
    const payload = { ...(existing?.payload ?? {}), ...event.payload };
    const existingTool = existing
      ? ProviderToolActivityPayloadSchema.safeParse(existing.payload)
      : undefined;
    if (existingTool?.success && currentTool.success) {
      if (existingTool.data.data && currentTool.data.data)
        payload.data = { ...existingTool.data.data, ...currentTool.data.data };
      const ranks = { inProgress: 0, stopped: 1, declined: 1, completed: 2, failed: 3 } as const;
      if (ranks[existingTool.data.status] > ranks[currentTool.data.status])
        payload.status = existingTool.data.status;
    }
    const normalized = ProviderToolActivityPayloadSchema.safeParse(payload);
    const status = normalized.success
      ? normalizedActivityStatus(normalized.data.status)
      : event.type.endsWith('.completed')
        ? 'done'
        : event.type.includes('failed')
          ? 'failed'
          : 'running';
    const detail = currentTool.success
      ? currentTool.data.outputDelta !== undefined
        ? `${existing?.detail ?? ''}${currentTool.data.outputDelta}`
        : (currentTool.data.detail ?? existing?.detail)
      : chatNotificationDetail(payload);
    const activity = ChatActivitySchema.parse({
      id,
      threadId: thread.id,
      turnId: event.turnId,
      itemId: event.itemId,
      requestId: event.requestId,
      toolCallId: normalized.success ? normalized.data.toolCallId : undefined,
      ordinal:
        existing?.ordinal ?? this.storage.getChatProviderAgentNextOrdinal(thread.id, agent.id),
      kind: normalized.success ? 'tool' : activityKind(event.type),
      eventType: event.type,
      status,
      title: normalized.success
        ? (normalized.data.title ?? activityTitleForItem(normalized.data.itemType))
        : activityTitle(event.type, payload),
      ...(detail ? { detail: detail.slice(-CHAT_ACTIVITY_DETAIL_MAX_LENGTH) } : {}),
      payload,
      createdAt: existing?.createdAt ?? event.createdAt,
      updatedAt: event.createdAt,
    });
    const nextAgent = ChatAgentDescriptorSchema.parse({ ...agent, updatedAt: event.createdAt });
    this.storage.saveChatProviderAgentProjection(nextAgent, event.eventId, event.type, activity);
    this.publish(thread, 'none', { agents: [nextAgent] });
  }

  /** Binds the latest pending user message to the Provider Turn before streamed output arrives. */
  private applyTurnStarted(
    thread: ChatThread,
    event: ProviderRuntimeEvent & { turnId: NonNullable<ProviderRuntimeEvent['turnId']> },
  ): void {
    this.completions.delete(thread.id);
    if (thread.activeTurnId === event.turnId) return;
    const snapshot = this.storage.getChatSnapshot(thread.id)!;
    const userMessage = snapshot.messages.findLast(
      (message) => message.role === 'user' && !message.turnId,
    );
    const continuation = userMessage?.source === 'agent-notification' && Boolean(thread.agentTurn);
    const logicalTurnId = continuation ? thread.agentTurn!.logicalTurnId : event.turnId;
    const next = ChatThreadSchema.parse({
      ...thread,
      status: 'running',
      activeTurnId: event.turnId,
      agentTurn: {
        logicalTurnId,
        phase: continuation ? 'continuation-running' : 'provider-running',
      },
      latestTurn:
        continuation && thread.latestTurn
          ? { ...thread.latestTurn, state: 'running', completedAt: null }
          : {
              turnId: logicalTurnId,
              state: 'running',
              requestedAt: userMessage?.createdAt ?? event.createdAt,
              startedAt: event.createdAt,
              completedAt: null,
              assistantMessageId: null,
            },
      updatedAt: event.createdAt,
    });
    const assignedMessage = userMessage
      ? ChatMessageSchema.parse({
          ...userMessage,
          turnId: event.turnId,
          logicalTurnId,
          ...(!userMessage.editBoundary &&
          event.provider === 'codex' &&
          event.providerRefs?.turnId &&
          event.providerRefs.threadId
            ? {
                editBoundary: {
                  provider: 'codex',
                  sourceThreadId: thread.id,
                  sessionId: event.providerRefs.threadId,
                  kind: 'before-turn',
                  nativeId: event.providerRefs.turnId,
                },
              }
            : {}),
          ...(event.provider &&
          event.providerRefs?.turnId &&
          (event.providerRefs.sessionId ?? event.providerRefs.threadId)
            ? {
                nativeRefs: {
                  ...event.providerRefs,
                  provider: event.provider,
                  sessionId: event.providerRefs.sessionId ?? event.providerRefs.threadId,
                },
              }
            : {}),
        })
      : undefined;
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
    const baseSequence = this.storage.getChatThreadSequence(thread.id);
    const cached = this.committedMessages.get(id);
    const existing =
      cached?.sequence === baseSequence ? cached.message : this.storage.getChatMessage(id);
    const complete = event.type.endsWith('.completed');
    const plan = event.type.startsWith('plan.');
    const delta = typeof event.payload.delta === 'string' ? event.payload.delta : '';
    const lastContentAt = delta.length > 0 ? event.createdAt : existing?.lastContentAt;
    const logicalTurnId = thread.agentTurn?.logicalTurnId ?? event.turnId;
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
            logicalTurnId,
            role: 'assistant',
            stream,
            ...(event.itemId ? { itemId: event.itemId } : {}),
            blockId,
            ordinal: thread.nextOrdinal,
            content: delta,
            proposedPlan: plan,
            phase: event.payload.phase,
            status: complete ? 'done' : 'streaming',
            interactionMode: thread.turnConfiguration?.interactionMode ?? thread.interactionMode,
            createdAt: event.createdAt,
            updatedAt: event.createdAt,
            ...(lastContentAt ? { lastContentAt } : {}),
          },
    );
    const settled =
      thread.latestTurn?.turnId === logicalTurnId && thread.latestTurn.state !== 'running';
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
        thread.latestTurn?.turnId === logicalTurnId
          ? thread.latestTurn
          : {
              turnId: logicalTurnId,
              state: 'running',
              requestedAt: event.createdAt,
              startedAt: event.createdAt,
              completedAt: null,
              assistantMessageId: null,
            },
      updatedAt: event.createdAt,
    });
    this.storage.saveChatMessageProjection(next, message, event.eventId, event.type);
    if (cached) {
      this.committedMessages.delete(id);
      this.committedMessageBytes -= cached.bytes;
    }
    if (message.status === 'streaming') {
      const bytes = message.content.length * 2 + 1024;
      if (bytes <= 16 * 1024 * 1024) {
        this.committedMessages.set(id, {
          message,
          sequence: this.storage.getChatThreadSequence(thread.id),
          bytes,
        });
        this.committedMessageBytes += bytes;
      }
      while (this.committedMessages.size > 32 || this.committedMessageBytes > 16 * 1024 * 1024) {
        const key = this.committedMessages.keys().next().value!;
        this.committedMessageBytes -= this.committedMessages.get(key)!.bytes;
        this.committedMessages.delete(key);
      }
    }
    const append =
      existing?.status === 'streaming' &&
      message.status === 'streaming' &&
      !complete &&
      existing.phase === message.phase &&
      existing.proposedPlan === message.proposedPlan;
    this.publish(
      this.storage.getChatThread(thread.id)!,
      stream === 'reasoning' || !delta ? 'none' : 'response',
      append
        ? {
            baseSequence,
            messageAppends: [
              {
                messageId: id,
                contentLength: existing.content.length,
                text: delta,
                updatedAt: message.updatedAt,
                lastContentAt: message.lastContentAt,
              },
            ],
          }
        : { messages: [message] },
    );
  }

  private forgetCommittedMessages(threadId: ThreadId): void {
    for (const [key, entry] of this.committedMessages)
      if (entry.message.threadId === threadId) {
        this.committedMessages.delete(key);
        this.committedMessageBytes -= entry.bytes;
      }
  }

  private applyTurnState(thread: ChatThread, event: ProviderRuntimeEvent): void {
    if (thread.agentTurn?.phase === 'stopping' && event.type === 'turn.completed') return;
    if (
      event.type === 'turn.completed' &&
      !thread.activeTurnId &&
      ['interrupted', 'failed', 'recovery-failed'].includes(thread.status)
    )
      return;
    this.flushContent(thread.id, event.turnId ?? thread.activeTurnId ?? undefined);
    this.contentBuffer.forget(thread.id, event.turnId ?? thread.activeTurnId ?? undefined);
    this.forgetCommittedMessages(thread.id);
    thread = this.storage.getChatThread(thread.id)!;
    const terminalStatus =
      event.type === 'turn.completed'
        ? 'idle'
        : event.type === 'turn.interrupted'
          ? 'interrupted'
          : event.type === 'thread.recovery.failed'
            ? 'recovery-failed'
            : 'failed';
    const eventTurnId = event.turnId ?? thread.activeTurnId;
    const logicalTurnId = thread.agentTurn?.logicalTurnId ?? eventTurnId;
    const command = this.storage.activeChatAgentCommand?.(thread.id);
    const taskCommand = this.storage.activeChatAgentCommand?.(thread.id, 'task');
    const waitingForAgents =
      terminalStatus === 'idle' &&
      Boolean(logicalTurnId) &&
      this.hasBlockingAgentWork(thread.id, logicalTurnId!, command?.id);
    if (event.type === 'turn.completed' && logicalTurnId && !waitingForAgents)
      this.completions.set(thread.id, `${logicalTurnId}:${event.createdAt}`);
    else this.completions.delete(thread.id);
    const assistantMessageId = eventTurnId
      ? (this.storage
          .getChatSnapshot(thread.id)
          ?.messages.findLast(
            (message) =>
              (message.logicalTurnId ?? message.turnId) === logicalTurnId &&
              message.role === 'assistant' &&
              message.stream === 'assistant',
          )?.id ?? null)
      : null;
    let next = ChatThreadSchema.parse({
      ...thread,
      ...(isChatWriterConflict(chatNotificationDetail(event.payload))
        ? { composerBlock: 'active-writer' }
        : {}),
      status: waitingForAgents ? 'running' : terminalStatus,
      messageQueue:
        thread.messageQueue && terminalStatus !== 'idle'
          ? {
              ...thread.messageQueue,
              paused: true,
              reason: terminalStatus === 'interrupted' ? 'stopped' : 'failed',
            }
          : thread.messageQueue,
      activeTurnId: null,
      agentTurn: waitingForAgents
        ? { logicalTurnId: logicalTurnId!, phase: 'waiting-agents' }
        : null,
      latestTurn: logicalTurnId
        ? {
            turnId: logicalTurnId,
            state: waitingForAgents
              ? 'running'
              : terminalStatus === 'idle'
                ? 'done'
                : terminalStatus === 'interrupted'
                  ? 'interrupted'
                  : 'failed',
            requestedAt:
              thread.latestTurn?.turnId === logicalTurnId
                ? thread.latestTurn.requestedAt
                : event.createdAt,
            startedAt:
              thread.latestTurn?.turnId === logicalTurnId ? thread.latestTurn.startedAt : null,
            completedAt: waitingForAgents ? null : event.createdAt,
            assistantMessageId: waitingForAgents
              ? (thread.latestTurn?.assistantMessageId ?? assistantMessageId)
              : assistantMessageId,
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
        const failed = terminalStatus === 'failed' || terminalStatus === 'recovery-failed';
        const completed = ChatMessageSchema.parse({
          ...message,
          status: failed ? 'failed' : 'done',
          interrupted: terminalStatus === 'interrupted',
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
    if (
      terminalStatus === 'idle' &&
      logicalTurnId &&
      !waitingForAgents &&
      (thread.activeTurnId || thread.agentTurn) &&
      thread.turnConfiguration?.interactionMode === 'plan'
    )
      next = this.storage.createChatPlanRequest(thread.id, logicalTurnId, next);
    else this.storage.saveChatThread(next);
    if (terminalStatus === 'failed' || terminalStatus === 'recovery-failed') {
      updatedActivities.push(this.applyActivity(next, event, false));
      next = this.storage.getChatThread(thread.id)!;
    }
    if (terminalStatus === 'idle' && logicalTurnId && !waitingForAgents)
      void this.scheduleChatTitle(thread.id, logicalTurnId, 'completed').catch(() => undefined);
    if (logicalTurnId && !waitingForAgents)
      this.finalizeTurnChanges(
        next,
        logicalTurnId,
        terminalStatus !== 'idle'
          ? this.cancelOwnedAgentWork(thread.id, logicalTurnId).catch(() => undefined)
          : undefined,
      );
    this.publish(next, 'immediate', {
      messages: updatedMessages,
      activities: updatedActivities,
    });
    if (terminalStatus !== 'idle' && logicalTurnId) {
      const canceledAgents: ChatAgentDescriptor[] = [];
      for (const agent of this.storage.listChatProviderAgents?.(thread.id) ?? []) {
        if (
          agent.originTurnId !== logicalTurnId ||
          (agent.status !== 'pending' && agent.status !== 'running' && agent.status !== 'waiting')
        )
          continue;
        const canceled = ChatAgentDescriptorSchema.parse({
          ...agent,
          status: 'canceled',
          updatedAt: event.createdAt,
        });
        this.storage.saveChatProviderAgentProjection(
          canceled,
          `${event.eventId}:agent:${agent.id}`,
          'agent.canceled',
        );
        canceledAgents.push(canceled);
        this.settleProviderAgentItems(canceled, event.eventId, 'agent.canceled', event.createdAt);
      }
      if (canceledAgents.length > 0) this.publish(next, 'none', { agents: canceledAgents });
    }
    if (waitingForAgents) {
      if (command?.kind === 'notification')
        this.storage.updateChatAgentCommand?.(command.id, 'done');
      void this.drainAgentQueue(thread.id);
      return;
    }
    if (command)
      this.storage.updateChatAgentCommand?.(
        command.id,
        terminalStatus === 'idle' || terminalStatus === 'interrupted' ? 'done' : 'failed',
      );
    if (taskCommand?.kind === 'task' && taskCommand.id !== command?.id)
      this.storage.updateChatAgentCommand?.(
        taskCommand.id,
        terminalStatus === 'idle' ? 'done' : 'failed',
      );
    if (thread.parentThreadId && eventTurnId)
      this.notifyAgentParent(
        next,
        terminalStatus === 'idle'
          ? 'finished'
          : terminalStatus === 'interrupted'
            ? 'was canceled'
            : 'failed',
        `${eventTurnId}:${terminalStatus}`,
        taskCommand?.kind === 'task' ? taskCommand : command,
      );
    void this.drainAgentQueue(thread.id);
  }

  /** Coalesces child activity bursts into one parent refresh so streaming children stay cheap. */
  private invalidateAgentParent(thread: ChatThread): void {
    this.storage.refreshChatAgentExecution?.(thread.id);
    const parentId = thread.parentThreadId;
    if (!parentId || this.agentParentInvalidations.has(parentId)) return;
    this.agentParentInvalidations.set(
      parentId,
      setTimeout(() => {
        this.agentParentInvalidations.delete(parentId);
        const parent = this.storage.getChatThread(parentId);
        if (parent && !parent.archivedAt) this.publish(parent, 'none', { invalidate: true });
      }, AGENT_PARENT_INVALIDATE_MS),
    );
  }

  private hasBlockingAgentWork(
    threadId: ThreadId,
    logicalTurnId: TurnId,
    excludeCommandId?: string,
  ): boolean {
    if (
      (this.storage.listActiveChatAgentCommands?.(threadId, logicalTurnId) ?? []).some(
        (command) => command.id !== excludeCommandId,
      )
    )
      return true;
    return (this.storage.listChatProviderAgents?.(threadId) ?? []).some(
      (agent) =>
        agent.originTurnId === logicalTurnId &&
        (agent.status === 'pending' || agent.status === 'running' || agent.status === 'waiting'),
    );
  }

  /** Completes a logical Turn after its final Provider-owned child settles while the parent is idle. */
  private reconcileAgentTurn(threadId: ThreadId, completedAt: string): void {
    const thread = this.storage.getChatThread(threadId);
    const logicalTurnId = thread?.agentTurn?.logicalTurnId;
    if (
      !thread ||
      !logicalTurnId ||
      thread.agentTurn?.phase !== 'waiting-agents' ||
      thread.activeTurnId ||
      this.hasBlockingAgentWork(thread.id, logicalTurnId)
    )
      return;
    const snapshot = this.storage.getChatSnapshot(thread.id)!;
    const assistantMessageId =
      snapshot.messages.findLast(
        (message) =>
          (message.logicalTurnId ?? message.turnId) === logicalTurnId &&
          message.role === 'assistant' &&
          message.stream === 'assistant',
      )?.id ?? null;
    let next = ChatThreadSchema.parse({
      ...thread,
      status: 'idle',
      activeTurnId: null,
      agentTurn: null,
      latestTurn: thread.latestTurn
        ? {
            ...thread.latestTurn,
            state: 'done',
            completedAt,
            assistantMessageId,
          }
        : null,
      updatedAt: completedAt,
    });
    next =
      thread.turnConfiguration?.interactionMode === 'plan'
        ? this.storage.createChatPlanRequest(thread.id, logicalTurnId, next)
        : this.storage.saveChatThread(next);
    void this.scheduleChatTitle(thread.id, logicalTurnId, 'completed').catch(() => undefined);
    this.finalizeTurnChanges(next, logicalTurnId);
    this.completions.set(thread.id, `${logicalTurnId}:${completedAt}`);
    const command = this.storage.activeChatAgentCommand?.(thread.id);
    const taskCommand = this.storage.activeChatAgentCommand?.(thread.id, 'task');
    if (command) this.storage.updateChatAgentCommand(command.id, 'done');
    if (taskCommand?.kind === 'task' && taskCommand.id !== command?.id)
      this.storage.updateChatAgentCommand(taskCommand.id, 'done');
    this.publish(next, 'immediate');
    if (thread.parentThreadId)
      this.notifyAgentParent(
        next,
        'finished',
        `${logicalTurnId}:idle`,
        taskCommand?.kind === 'task' ? taskCommand : command,
      );
    void this.drainAgentQueue(thread.id);
  }

  private notifyAgentParent(
    child: ChatThread,
    outcome: string,
    eventKey: string,
    activeCommand = this.storage.activeChatAgentCommand?.(child.id),
  ): void {
    if (!child.parentThreadId) return;
    const parent = this.storage.getChatThread(child.parentThreadId);
    if (!parent || parent.archivedAt) return;
    if (parent.agentTurn?.phase === 'stopping') return;
    const ownerTurnId = activeCommand?.ownerTurnId ?? parent.agentTurn?.logicalTurnId;
    if (!ownerTurnId || parent.agentTurn?.logicalTurnId !== ownerTurnId) return;
    if (!this.storage.claimChatAgentNotification(`${child.id}:${eventKey}`, parent.id, child.id))
      return;
    const summary = this.storage.getLatestChatAssistantContent?.(child.id)?.trim().slice(0, 2_000);
    const rootThreadId = activeCommand?.rootThreadId ?? parent.id;
    const rootTurnId = activeCommand?.rootTurnId ?? ownerTurnId;
    this.enqueueAgentCommand(
      parent.id,
      parent.id,
      formatChatSystemMessage({
        kind: 'agent-notification',
        agent: child.title,
        outcome,
        ...(summary ? { report: summary } : {}),
      }),
      'notification',
      ownerTurnId && rootTurnId ? { rootThreadId, rootTurnId, ownerTurnId } : undefined,
    );
    void this.drainAgentQueue(parent.id);
  }

  private applyActivity(
    thread: ChatThread,
    event: ProviderRuntimeEvent,
    publishUpdate = true,
  ): ChatActivity {
    const currentTool = ProviderToolActivityPayloadSchema.safeParse(event.payload);
    const taskListEvent = isChatTaskListEvent(event.type);
    const taskTurnId =
      event.turnId && event.turnId !== thread.activeTurnId
        ? event.turnId
        : (thread.agentTurn?.logicalTurnId ?? event.turnId);
    const activityTurnId = taskListEvent ? taskTurnId : event.turnId;
    const rawIdentity = event.type.startsWith('context.compaction.')
      ? `${event.turnId ?? thread.id}:compaction`
      : taskListEvent
        ? `${taskTurnId ?? thread.id}:plan`
        : (event.requestId ?? currentTool.data?.toolCallId ?? event.itemId ?? event.eventId);
    const identity = `${thread.id}:${event.requestId ? 'request' : (activityTurnId ?? 'session')}:${rawIdentity}`;
    const legacy = this.storage.getChatActivity(rawIdentity);
    const existing =
      this.storage.getChatActivity(identity) ??
      (legacy?.threadId === thread.id ? legacy : undefined) ??
      (event.requestId
        ? this.storage
            .listPendingChatActivities(thread.id)
            .find((activity) => activity.requestId === event.requestId)
        : undefined);
    // SDK replay may repeat a full tool call/result pair after newer updates.
    const sourceToolCallId = event.payload.sourceToolCallId;
    const sourceToolCallIds = Array.isArray(existing?.payload.sourceToolCallIds)
      ? existing.payload.sourceToolCallIds
      : [];
    const alreadyProjected =
      typeof sourceToolCallId === 'string' && sourceToolCallIds.includes(sourceToolCallId);
    const previousTaskList =
      event.type === 'claude.todo.updated' && !alreadyProjected
        ? existing?.steps !== undefined
          ? existing
          : this.storage.getLatestChatTaskList?.(thread.id, event.type)
        : undefined;
    const claudeTasks =
      event.type === 'claude.todo.updated' && !alreadyProjected
        ? projectClaudeTurnTasks(
            event.payload.update,
            previousTaskList?.payload.taskListState ?? previousTaskList?.steps,
            existing?.steps,
          )
        : undefined;
    const projectedSteps = alreadyProjected
      ? existing?.steps
      : event.type === 'claude.todo.updated'
        ? claudeTasks?.steps
        : projectChatPlan(event, existing?.steps);
    const payload = { ...(existing?.payload ?? {}), ...event.payload };
    if (claudeTasks) payload.taskListState = claudeTasks.state;
    if (taskListEvent && projectedSteps !== undefined && typeof sourceToolCallId === 'string') {
      payload.sourceToolCallIds = [...new Set([...sourceToolCallIds, sourceToolCallId])];
    }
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
    if (
      existingTool?.success &&
      currentTool.success &&
      existingTool.data.data &&
      currentTool.data.data
    )
      payload.data = { ...existingTool.data.data, ...currentTool.data.data };
    if (existingTool?.success && currentTool.success) {
      const providerStatusRank = {
        inProgress: 0,
        stopped: 1,
        declined: 1,
        completed: 2,
        failed: 3,
      } as const;
      if (
        providerStatusRank[existingTool.data.status] > providerStatusRank[currentTool.data.status]
      )
        payload.status = existingTool.data.status;
    }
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
    const logicalTurnId =
      event.type === 'opencode.diff.updated' && event.payload.diffScope
        ? undefined
        : (existing?.logicalTurnId ??
          (event.turnId && event.turnId !== thread.activeTurnId
            ? event.turnId
            : thread.agentTurn?.logicalTurnId));
    const activity = ChatActivitySchema.parse({
      id: existing?.id ?? identity,
      threadId: thread.id,
      ...((event.turnId ?? existing?.turnId) ? { turnId: event.turnId ?? existing?.turnId } : {}),
      ...(logicalTurnId ? { logicalTurnId } : {}),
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
      steps: projectedSteps ?? existing?.steps,
      createdAt: existing?.createdAt ?? event.createdAt,
      updatedAt: event.createdAt,
    });
    const next = ChatThreadSchema.parse({
      ...thread,
      nextOrdinal: existing ? thread.nextOrdinal : thread.nextOrdinal + 1,
      updatedAt: event.createdAt,
    });
    this.storage.saveChatActivityProjection(next, activity, event.eventId);
    this.captureDiffEvidence(next, activity);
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
    stopped?: Promise<unknown>,
  ): void {
    this.flushContent(threadId, turnId);
    this.contentBuffer.forget(threadId, turnId);
    const current = this.storage.getChatThread(threadId);
    if (!current) return;
    const logicalTurnId = current.agentTurn?.logicalTurnId ?? turnId;
    for (const kind of ['task', 'notification'] as const) {
      const command = this.storage.activeChatAgentCommand?.(threadId, kind);
      if (command) this.storage.updateChatAgentCommand?.(command.id, 'canceled');
    }
    const interruptedAgents: ChatAgentDescriptor[] = [];
    if (logicalTurnId) {
      for (const agent of this.storage.listChatProviderAgents?.(threadId) ?? []) {
        if (
          agent.originTurnId !== logicalTurnId ||
          !['pending', 'running', 'waiting'].includes(agent.status)
        )
          continue;
        const interrupted = ChatAgentDescriptorSchema.parse({
          ...agent,
          status: 'interrupted',
          updatedAt: createdAt,
        });
        this.storage.saveChatProviderAgentProjection(
          interrupted,
          `${eventId}:agent:${agent.id}`,
          'agent.canceled',
        );
        this.settleProviderAgentItems(interrupted, eventId, 'agent.canceled', createdAt);
        interruptedAgents.push(interrupted);
      }
    }
    // An exited/interrupted session cannot leave its Composer submission permanently starting.
    // Retain dispatched messages because process exit alone does not prove non-execution.
    for (const submission of this.storage.listComposerSubmissions?.(threadId) ?? []) {
      if (submission.status === 'starting' && submission.dispatched)
        this.storage.updateComposerSubmission(submission.commandId, {
          status: 'cancelled',
          recovery: 'retained',
        });
    }
    let next = ChatThreadSchema.parse({
      ...current,
      status: current.status === 'running' ? 'interrupted' : current.status,
      messageQueue: current.messageQueue
        ? { ...current.messageQueue, paused: true, reason: 'stopped' }
        : undefined,
      activeTurnId: null,
      agentTurn: null,
      latestTurn: logicalTurnId
        ? {
            turnId: logicalTurnId,
            state: 'interrupted',
            requestedAt:
              current.latestTurn?.turnId === logicalTurnId
                ? current.latestTurn.requestedAt
                : createdAt,
            startedAt:
              current.latestTurn?.turnId === logicalTurnId ? current.latestTurn.startedAt : null,
            completedAt: createdAt,
            assistantMessageId:
              current.latestTurn?.turnId === logicalTurnId
                ? current.latestTurn.assistantMessageId
                : null,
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
    if (logicalTurnId) this.finalizeTurnChanges(next, logicalTurnId, stopped);
    this.publish(next, 'immediate', {
      messages: updatedMessages,
      activities: updatedActivities,
      agents: interruptedAgents,
    });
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
      baseSequence?: number;
      messageAppends?: Array<{
        messageId: ChatMessageId;
        contentLength: number;
        text: string;
        updatedAt: string;
        lastContentAt?: string;
      }>;
      activities?: ChatActivity[];
      agents?: ChatAgentDescriptor[];
      turnChanges?: { turnId: TurnId; revision: number };
      invalidate?: boolean;
    },
  ): void {
    if (
      (thread.manualTitle || thread.nativeTitle) &&
      thread.titleRead &&
      !thread.titleRead.consumed
    )
      thread = this.storage.saveChatThread({
        ...thread,
        titleRead: {
          ...thread.titleRead,
          consumed: true,
          status: 'completed',
        },
      });
    const titleTask = this.titleGenerations.get(thread.id);
    if (titleTask) {
      const bound = this.storage.getSession(thread.id);
      if (
        thread.manualTitle ||
        thread.nativeTitle ||
        thread.archivedAt ||
        !bound ||
        this.titleSessionIdentity(bound) !== titleTask.identity
      )
        titleTask.controller.abort();
    }
    const summary = this.storage.settleChatAgentTimeline?.(thread.id);
    thread = this.storage.getChatThread?.(thread.id) ?? thread;
    const turnId = thread.agentTurn?.logicalTurnId ?? thread.latestTurn?.turnId;
    if (turnId && (patch?.agents?.length || patch?.invalidate || summary)) {
      const executions = this.storage.listChatAgentExecutionActivities?.(thread.id, turnId) ?? [];
      const activities = new Map(
        (patch?.activities ?? []).map((activity) => [activity.id, activity]),
      );
      for (const activity of executions) activities.set(activity.id, activity);
      if (summary) activities.set(summary.id, summary);
      if (activities.size) patch = { ...patch, activities: [...activities.values()] };
    }
    this.scheduleMessageQueue(thread);
    if (
      patch?.invalidate ||
      patch?.messages?.some((message) => {
        const cached = this.committedMessages.get(message.id);
        return cached && cached.message !== message;
      })
    )
      this.forgetCommittedMessages(thread.id);
    this.events.publish({
      eventId: randomUUID(),
      type: 'chat.updated',
      createdAt: new Date().toISOString(),
      workspaceId: thread.workspaceId,
      threadId: thread.id,
      sequence: this.storage.getChatThreadSequence(thread.id),
      thread: { ...thread, composerSubmissions: this.storage.listComposerSubmissions?.(thread.id) },
      activePlan: thread.pendingPlanRequest
        ? (this.storage.getChatPlan?.(thread.id) ?? null)
        : null,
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

function optionalImportedThread(threadId: ThreadId | undefined): { importedThreadId?: ThreadId } {
  return threadId ? { importedThreadId: threadId } : {};
}
