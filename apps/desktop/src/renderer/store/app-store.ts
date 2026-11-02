import { useGitHubState } from '../features/github/github-state';
import {
  beginChatSelection,
  rememberChatSelection,
  restoreChatSelection,
  newChatSelection,
} from '../features/chat/chat-selection-preferences';
import type { ScriptCreateManyInput, ScriptCreateManyResult } from '@hearth/contracts';
import {
  moveTabSurface,
  tabSurfaces,
  tabWindows,
  tabTargetKey,
} from '../features/detached-tabs/tab-hosts';
import { browserWebsiteUrl } from '../features/browser/browser-link';
import { userErrorMessage } from '../user-error-message';
import type {
  ChatBranchInput,
  ChatVersionSelectInput,
  ChatEditDraftInput,
  ChatAttachmentImportResult,
} from '@hearth/contracts';
import {
  adoptExternalFileAccess,
  releasePendingExternalFileAccess,
} from '../features/files/external-file-resource';
import { getColorTheme, type ColorField } from '@hearth/ui/lib/color-themes';
import {
  applyAppearance,
  readAppearance,
  saveAppearance,
  updateAppearanceColor,
  normalizeThemeColor,
  type AppearancePreferences,
} from '../theme/color-theme-state';
import { submittedComposerDocument } from '../features/chat/chat-composer-document';
import {
  availableProviderUpdates,
  providerUpdateMethod,
} from '../features/providers/provider-updates';
import { hasChatDraftContent } from '@hearth/core/chat-draft';
import type { ChatDraftDocument, ChatSessionAccessResult } from '@hearth/contracts';
import {
  TerminalPaneIdSchema,
  TerminalTabIdSchema,
  type ApprovalDecision,
  type AvailableExternalApplication,
  type ApplicationSession,
  type BrowserPendingReference,
  type BrowserRecentEntry,
  type BrowserTab,
  type ChatCommandId,
  type ChatQueueActionInput,
  type ChatAgentDescriptor,
  type ChatAgentActionInput,
  type ChatMessage,
  type ChatSendInput,
  type ChatMessageId,
  type ChatTab,
  type ChatThreadSnapshot,
  type ChatThreadStatus,
  type ChatUpdatedEvent,
  type ModelSelection,
  type PlaceholderTabKind,
  type FileTab,
  type FileDiskBaseline,
  type GitDiffSource,
  type GitDiffTab,
  type FileRenameOutcome,
  type RemoteProjectAddInput,
  type ProjectAddInput,
  type ProjectAddResult,
  type ProjectCloneInput,
  type ProjectCreateInput,
  type ProjectId,
  type ProjectWithWorkspaces,
  type ProviderChangedEvent,
  type ProviderAccountId,
  type ProviderAccountLoginResult,
  type ProviderAccountState,
  type ProviderAccountUsageRefreshInput,
  type ProviderAccountUsageSnapshot,
  type ProviderAccountUsageUpdatedEvent,
  type CodexResetCreditConsumeInput,
  type CodexResetCreditConsumeResult,
  type ProviderInstanceId,
  type SubagentTab,
  type ProviderApplicationSettings,
  type ProviderApplicationSettingsPatch,
  type ProviderMaintenancePrepareInput,
  type ProviderSettingsEntry,
  type ProviderSettingsPatch,
  type RuntimeMode,
  type ScriptCreateInput,
  type ScriptDefinition,
  type ScriptId,
  type ScriptRun,
  type ScriptRunsChangedEvent,
  type ScriptStopResult,
  type ScriptUpdateInput,
  type TerminalRuntimeEvent,
  type TerminalSession,
  type TerminalTabId,
  type ThreadId,
  type UserInputResponse,
  type Workspace,
  type WorkspaceAgentSummary,
  type WorkspaceDirtyDraftRef,
  type WorkspaceId,
  type WorkspaceSession,
  type WorkspaceSidebarTool,
  type WorkspaceTabGroupId,
  type ExternalApplicationId,
} from '@hearth/contracts';
import { TerminalTabSchema, ThreadIdSchema, WorkspaceSessionSchema } from '@hearth/contracts';
import {
  activateWorkspaceTab,
  openWorkspaceSidebarTool,
  closeWorkspaceSidebarTool,
  createTerminalTab,
  insertWorkspacePreviewTab,
  insertWorkspaceTab,
  moveWorkspaceTab,
  pinWorkspaceTab,
  reorderWorkspaceGroupTabs,
  reorderWorkspaceSidebarTabs,
  setWorkspaceSplitRatio,
  type WorkspaceTabMoveTarget,
} from '@hearth/core';
import { create } from 'zustand';
import { toast } from '@hearth/ui/components/toast';
import {
  agentNavigation,
  useAgentNavigation,
  workspaceAgentNavigationSummaries,
} from './agent-navigation';

import { desktopI18n, resolveSupportedLocale, type SupportedLocale } from '../i18n';
import {
  MIN_SUBAGENT_SIDEBAR_WIDTH,
  SIDEBAR_OPEN_STORAGE_KEY,
  SIDEBAR_WIDTH_STORAGE_KEY,
  clampSidebarWidth,
  readSidebarOpen,
  readSidebarWidth,
  writeShellPreference,
} from '../features/shell/shell-state';
import {
  cacheSavedText,
  invalidateFileResource,
  prefetchFileRead,
} from '../features/files/file-resource-cache';
import {
  readStoredDefaultDiffLayout,
  writeStoredDefaultDiffLayout,
  type DiffLayoutPreference,
} from '../features/files/git-diff-preferences';
import {
  prepareWorkspaceForWindowOpen,
  removeWorkspaceTab,
  workspaceSessionsEqual,
  type TerminalCloseConfirmation,
} from '../features/workspace/workspace-state';
import { DEFAULT_TAB_TITLES } from '../features/workspace/tab-titles';
import {
  readDefaultExternalApplication,
  writeDefaultExternalApplication,
} from '../features/external-applications/external-application-preference';
import {
  applyTheme,
  readStoredTheme,
  writeStoredTheme,
  type ResolvedTheme,
  type Theme,
} from '../theme/theme-state';
import {
  CODE_FONT_SIZE_STORAGE_KEY,
  CODE_FONT_FAMILIES_STORAGE_KEY,
  UI_FONT_FAMILIES_STORAGE_KEY,
  applyFontFamilies,
  normalizeFontFamilies,
  readStoredFontFamilies,
  writeStoredFontFamilies,
  MAX_CODE_FONT_SIZE,
  MAX_UI_FONT_SIZE,
  MIN_CODE_FONT_SIZE,
  MIN_UI_FONT_SIZE,
  UI_FONT_SIZE_STORAGE_KEY,
  applyTypography,
  clampFontSize,
  readStoredCodeFontSize,
  readStoredUiFontSize,
  writeStoredFontSize,
} from '../theme/typography-state';
import {
  applyPointerCursor,
  readStoredPointerCursor,
  writeStoredPointerCursor,
} from '../theme/pointer-cursor-state';
import {
  AUTO_SAVE_DELAY_STORAGE_KEY,
  AUTO_SAVE_MODE_STORAGE_KEY,
  clampAutoSaveDelay,
  readStoredAutoSaveDelay,
  readStoredAutoSaveMode,
  writeAutoSavePreference,
  type AutoSaveMode,
} from '../features/files/auto-save-preferences';
import {
  readNotificationPreferences,
  writeNotificationPreference,
  type NotificationPreferences,
} from '../features/settings/notification-preferences';
import { clearFileViewerSessionState } from '../features/files/file-viewer-session-state';
import { deleteDiffDisplayState } from '../features/files/diff-toolbar-state';
import { clearProviderSettingsSessionState } from '../features/settings/settings-session-state';
import { useSshWorkspaceState } from './ssh-workspace-state';
import { shareChatText } from '../features/chat/chat-text-sharing';

/** Repairs persisted navigation without treating an offline Workspace as deleted. */
function reconcileApplicationProjects(
  application: ApplicationSession,
  projects: readonly ProjectWithWorkspaces[],
): ApplicationSession {
  const missingProject =
    application.currentProjectId &&
    !projects.some(({ project }) => project.id === application.currentProjectId);
  const missingWorkspace =
    application.currentWorkspaceId &&
    !projects.some(({ workspaces }) =>
      workspaces.some(({ id }) => id === application.currentWorkspaceId),
    );
  if (!missingProject && !missingWorkspace) return application;
  return {
    ...application,
    currentProjectId: null,
    currentWorkspaceId: null,
    currentView: 'standalone-chat',
    updatedAt: new Date().toISOString(),
  };
}

export type TopLevelView = 'workbench' | 'settings';
export type SettingsSection =
  | 'shortcuts'
  | 'general'
  | 'notifications'
  | 'appearance'
  | 'git-source-control'
  | 'ssh'
  | 'providers'
  | 'plugins'
  | 'skills'
  | 'mcp'
  | 'archived-chats';
export type LanguagePreference = 'system' | SupportedLocale;
export interface FileNavigationTarget {
  line: number;
  column?: number;
  nonce: number;
}

export type ChatConfigurationField =
  | 'provider'
  | 'model'
  | 'effort'
  | 'fastMode'
  | 'reasoningAuto'
  | 'variant'
  | 'interactionMode'
  | 'providerAccount'
  | 'runtimeMode'
  | 'autoAcceptPermissions';

export type ChatConfigurationUpdate =
  | {
      field: 'provider' | 'model' | 'effort' | 'fastMode' | 'reasoningAuto' | 'variant';
      selection: ModelSelection;
      runtimeMode?: RuntimeMode;
      interactionMode?: 'default' | 'plan';
      autoAcceptPermissions?: boolean;
    }
  | { field: 'interactionMode'; value: 'default' | 'plan' }
  | { field: 'providerAccount'; value: ProviderAccountId | null }
  | { field: 'runtimeMode'; value: RuntimeMode }
  | { field: 'autoAcceptPermissions'; value: boolean };

/** Returns whether Provider history can stay interactive while it is revalidated. */
const LANGUAGE_STORAGE_KEY = 'hearth-language';

interface WorkspaceSlice {
  projects: ProjectWithWorkspaces[];
  application?: ApplicationSession;
  /** Canonical sessions, including Workspaces displayed only in independent windows. */
  workspaceSessions: Record<string, WorkspaceSession>;
  selectedWorkspaceSessionId?: string;
  /** Derived compatibility selector; never owns a separate session snapshot. */
  readonly workspaceSession?: WorkspaceSession;
  /** Tabs hidden from the workbench while their owned resources finish closing. */
  pendingTabClosures: Record<string, true>;
  /** Prevents closed Terminal views in inactive Workspaces from reattaching after recovery. */
  closedTerminalViewKeys: Record<string, true>;
  workspaceLoading: boolean;
  /** The user's selection while its host authenticates and its session loads. */
  selectingWorkspaceId?: WorkspaceId;
  projectsRefreshing: boolean;
  workspaceError?: string;
  terminalCloseConfirmation?: TerminalCloseConfirmation;
  chatCloseConfirmation?: { tabId: string; reason: 'active' | 'status-unavailable' };
  fileCloseConfirmation?: { tabId: string };
  applicationCloseConfirmation: boolean;
  applicationCloseRequest?: { requestId: number; isQuitting: boolean };
  fileWorkingCopies: Record<string, FileWorkingCopy>;
  fileNavigationTargets: Record<string, FileNavigationTarget>;
  terminalSessions: Record<string, TerminalSession>;
  agentCompletionReadIds: Record<string, string>;
  workspaceAgentSummaries: WorkspaceAgentSummary[];
  workspaceAgentSummariesLoading: boolean;
  workspaceAgentSummariesError?: string;
  scriptsByProject: Record<string, ScriptDefinition[]>;
  scriptRuns: ScriptRun[];
  applyTerminalEvent(event: TerminalRuntimeEvent): void;
  loadTerminalSessions(): Promise<void>;
  resetTerminalSessions(): void;
  applyScriptRunsChanged(event: ScriptRunsChangedEvent): void;
  resetScriptRuns(): void;
  loadScripts(projectId: ProjectId): Promise<void>;
  createScript(input: ScriptCreateInput): Promise<ScriptDefinition>;
  createScripts(input: ScriptCreateManyInput): Promise<ScriptCreateManyResult>;
  updateScript(input: ScriptUpdateInput): Promise<ScriptDefinition>;
  deleteScript(scriptId: ScriptId, projectId: ProjectId): Promise<void>;
  /** Explicit Workspace ownership keeps detached Chat actions independent of Main selection. */
  runScript(
    scriptId: ScriptId,
    groupId?: WorkspaceTabGroupId,
    workspaceId?: WorkspaceId,
  ): Promise<void>;
  stopScript(scriptId: ScriptId, workspaceId: WorkspaceId): Promise<ScriptStopResult>;
  clearVisibleAgentUnread(): void;
  loadWorkspaceAgentSummaries(): Promise<void>;
  restartWorkspaceAgentSummaries(): Promise<void>;
  initializeWorkspace(): Promise<void>;
  refreshProjects(): Promise<void>;
  applyProjectMutation(project: ProjectWithWorkspaces): void;
  applyProjectListMutation(projects: ProjectWithWorkspaces[], projectId: ProjectId): void;
  addLocalProject(input: ProjectAddInput): Promise<ProjectAddResult>;
  addRemoteProject(input: RemoteProjectAddInput): Promise<ProjectAddResult>;
  cloneProject(input: ProjectCloneInput): Promise<ProjectWithWorkspaces>;
  createProject(input: ProjectCreateInput): Promise<ProjectWithWorkspaces>;
  syncProject(projectId: ProjectId): Promise<void>;
  loadWorkspaceProviders(workspace: Workspace): Promise<void>;
  selectWorkspace(workspace: Workspace): Promise<void>;
  showStandaloneChat(): Promise<void>;
  createTab(kind: PlaceholderTabKind, groupId?: WorkspaceTabGroupId): Promise<void>;
  /** Opens a website in a new Browser tab in the focused Workspace group. */
  openBrowserUrl(url: string): Promise<void>;
  createProviderTerminal(
    providerInstanceId: ProviderInstanceId,
    groupId?: WorkspaceTabGroupId,
  ): Promise<void>;
  updateBrowserTab(
    tabId: string,
    patch: Partial<
      Pick<
        BrowserTab,
        'title' | 'url' | 'profileId' | 'viewport' | 'zoom' | 'colorScheme' | 'faviconUrl'
      >
    >,
  ): Promise<void>;
  removeBrowserRecentEntry(url: string): Promise<void>;
  addBrowserReference(reference: BrowserPendingReference): Promise<void>;
  removeBrowserReference(referenceId: string): Promise<void>;
  openFile(
    relativePath: string,
    title: string,
    target?: Omit<FileNavigationTarget, 'nonce'>,
  ): Promise<void>;
  openExternalFile(
    absolutePath: string,
    target?: Omit<FileNavigationTarget, 'nonce'>,
    workspaceId?: WorkspaceId,
  ): Promise<void>;
  openGitDiff(source: GitDiffSource, title: string, expandAll?: boolean): Promise<void>;
  setSourceControlPreferences(
    preferences: WorkspaceSession['sidebar']['sourceControl'],
  ): Promise<void>;
  updateFileTab(
    tabId: string,
    patch: Partial<Pick<FileTab, 'viewMode' | 'dirtyDraftContent' | 'diskBaseline'>>,
  ): Promise<void>;
  /** Creates the live editor buffer without replacing an existing buffer for the same file tab. */
  initializeFileWorkingCopy(
    tab: FileTab,
    diskContent: string,
    diskBaseline: FileDiskBaseline,
  ): void;
  /** Applies an editor mutation synchronously and returns the resulting live content. */
  updateFileWorkingCopy(tabId: string, update: FileContentUpdate): string | undefined;
  /** Replaces both live and saved content after an explicit disk reload. */
  replaceFileWorkingCopy(tabId: string, content: string, diskBaseline: FileDiskBaseline): void;
  /** Serializes file writes and preserves edits made after each write snapshot was captured. */
  saveFileTab(tabId: string, content?: string, workspaceId?: WorkspaceId): Promise<boolean>;
  saveDirtyWorkingCopies(options?: { revealOnFailure?: boolean }): Promise<boolean>;
  resolveWorkingCopyConflict(
    tabId: string,
    action: 'reload' | 'keep',
    diskContent: string,
    baseline: FileDiskBaseline,
  ): Promise<void>;
  /** Renames an entry and rebases every open descendant file tab and Working Copy. */
  renameFileEntry(relativePath: string, name: string): Promise<FileRenameOutcome>;
  /** Moves an entry to the platform Trash and removes every affected open file tab. */
  trashFileEntry(relativePath: string): Promise<void>;
  activateTab(tabId: string): Promise<void>;
  pinTab(tabId: string): Promise<void>;
  selectTerminalPane(workspaceId: WorkspaceId, tabId: string, paneId: string): Promise<void>;
  activateTerminalPane(workspaceId: WorkspaceId, tabId: string, paneId: string): Promise<void>;
  closeTab(
    tabId: string,
    confirmedRunningProcess?: boolean,
    workspaceId?: WorkspaceId,
  ): Promise<void>;
  confirmTerminalClose(): Promise<void>;
  cancelTerminalClose(): void;
  confirmChatClose(): Promise<void>;
  cancelChatClose(): void;
  confirmFileClose(save: boolean): Promise<void>;
  cancelFileClose(): void;
  requestApplicationClose(request: { requestId: number; isQuitting: boolean }): Promise<void>;
  confirmApplicationClose(save: boolean): Promise<void>;
  cancelApplicationClose(): void;
  reorderTabs(
    groupId: WorkspaceTabGroupId,
    orderedIds: string[],
    movedTabId?: string,
  ): Promise<void>;
  reorderSidebarTabs(orderedIds: string[]): Promise<void>;
  moveTab(tabId: string, target: WorkspaceTabMoveTarget): Promise<void>;
  setWorkspaceSplitRatio(path: readonly ('first' | 'second')[], ratio: number): Promise<void>;
  resolveDefaultTerminalTitle(
    workspaceId: WorkspaceId,
    tabId: string,
    title: string,
  ): Promise<void>;
  setTerminalTitle(workspaceId: WorkspaceId, tabId: string, title: string): Promise<void>;
  setWorkspaceSidebarTool(activeTool: WorkspaceSidebarTool): Promise<void>;
  closeWorkspaceSidebarTool(tool: WorkspaceSidebarTool): Promise<void>;
  setWorkspaceSidebarVisible(visible: boolean): Promise<void>;
  openSimulatorTab(threadId?: ThreadId): Promise<void>;
  setWorkspaceSidebarWidth(width: number): Promise<void>;
}

const chatEditDraftWrites = new Map<ThreadId, Promise<void>>();
const chatEditAttachmentImports = new Map<ThreadId, Promise<void>>();
const chatEditDraftFlushers = new Map<ThreadId, () => Promise<void>>();

export interface ChatThreadState {
  editAttachmentsPending?: boolean;
  expandedItems?: string[];
  wrappedCodeBlocks?: string[];
  codeBlockScrollLeft?: Map<string, number>;
  dismissedPlanMessageId?: ChatMessageId;
  /** Hides the source decision until Runtime confirms Provider startup or reports failure. */
  planSubmission?: {
    messageId: ChatMessageId;
    targetThreadId?: ThreadId;
    targetMessageId?: ChatMessageId;
  };
  planSubmissionError?: { messageId: ChatMessageId; message?: string };
  snapshot?: ChatThreadSnapshot;
  sessionAccess?: ChatSessionAccessResult;
  sessionAccessInspecting?: boolean;
  draft: string;
  draftDocument?: ChatDraftDocument;
  draftDirty: boolean;
  draftSaving: boolean;
  loading: boolean;
  mutation?:
    | 'retry'
    | 'configuration'
    | 'send'
    | 'move'
    | 'interrupt'
    | 'approval'
    | 'user-input'
    | 'compaction'
    | 'queue'
    | 'branch';
  configurationPendingFields?: ChatConfigurationField[];
  status?: ChatThreadStatus;
  observedSequence: number;
  /** Highest event sequence that still requires an authoritative snapshot. */
  requiredSnapshotSequence?: number;
  error?: string;
  optimisticMessage?: ChatMessage;
  /** Retains queue intent across the preparing receipt until Runtime decides how to dispatch. */
  queuedComposerMessageId?: ChatMessageId;
  /** Retains the submitted draft independently of the cleared Composer until command acceptance. */
  pendingComposerSend?: {
    messageId: ChatMessageId;
    draft: string;
    document?: ChatDraftDocument;
    input?: ChatSendInput;
    persisted?: boolean;
    cancelling?: boolean;
    previousScroll?: ChatScrollState;
  };
  composerRecovery?: ChatCommandId;
  /** Keeps the original Composer draft until Provider startup confirms delivery. */
  composerSubmission?: { messageId: ChatMessageId; draft: string; document?: ChatDraftDocument };
  /** Hides failed submissions restored to the Composer from subsequent Runtime refreshes. */
  failedComposerMessageIds?: ChatMessageId[];
  sendStartedAt?: string;
  sendAnchorMessageId?: ChatMessageId;
}

/** Queued submissions unlock on persistence; direct submissions unlock on Provider startup. */
export function isChatComposerSubmitting(current?: ChatThreadState): boolean {
  return Boolean(
    current?.composerRecovery ||
    (current?.pendingComposerSend &&
      (!current.pendingComposerSend.persisted || current.pendingComposerSend.cancelling)) ||
    current?.snapshot?.thread.composerSubmissions?.some(
      (submission) =>
        !submission.wasQueued && ['preparing', 'starting'].includes(submission.status),
    ),
  );
}

/** Retains pending local restoration markers while accepting their durable Runtime copy. */
function mergeFailedComposerMessageIds(
  local?: ChatMessageId[],
  persisted?: ChatMessageId[],
): ChatMessageId[] | undefined {
  if (!persisted?.length) return local;
  if (!local?.length) return persisted;
  const missing = persisted.filter((id) => !local.includes(id));
  return missing.length ? [...local, ...missing] : local;
}

/** Recognizes actual queue dispatch, never queue edits/removals or historical message refreshes. */
function dispatchedQueueMessage(
  previous: ChatThreadSnapshot | undefined,
  messages: readonly ChatMessage[],
): ChatMessage | undefined {
  const queued = new Set(previous?.thread.messageQueue?.items.map((item) => item.messageId));
  if (!queued.size) return undefined;
  const existing = new Set(previous?.messages.map((message) => message.id));
  return messages
    .filter(
      (message) =>
        queued.has(message.id) &&
        !existing.has(message.id) &&
        message.role === 'user' &&
        message.source === 'user',
    )
    .reduce<ChatMessage | undefined>(
      (latest, message) => (!latest || message.ordinal > latest.ordinal ? message : latest),
      undefined,
    );
}

export interface ChatScrollState {
  followOutput: boolean;
  anchorId?: string;
  anchorOffset?: number;
}

interface ChatSlice {
  chatThreads: Record<string, ChatThreadState>;
  chatScrollByThread: Record<string, ChatScrollState>;
  applyChatUpdated(event: ChatUpdatedEvent): void;
  restartChatSnapshots(): void;
  invalidateWorkspaceChatSnapshots(workspaceId: WorkspaceId): void;
  acquireChatSnapshot(threadId: ThreadId): () => void;
  collectChatSnapshots(now?: number): void;
  loadChatThread(threadId: ThreadId): Promise<void>;
  inspectChatSessionAccess(threadId: ThreadId): Promise<void>;
  retryChatSession(threadId: ThreadId): Promise<void>;
  loadEarlierChatTurns(threadId: ThreadId): Promise<void>;
  configureChatThread(threadId: ThreadId, update: ChatConfigurationUpdate): Promise<void>;
  setChatDraft(threadId: ThreadId, draft: string, document?: ChatDraftDocument): void;
  flushChatDraft(threadId: ThreadId): Promise<void>;
  flushAllChatDrafts(): Promise<void>;
  /** Flushes mounted message editors before the Main-owned shutdown boundary. */
  registerChatEditDraftFlush(threadId: ThreadId, flush: () => Promise<void>): () => void;
  updateChatEditDraft(input: ChatEditDraftInput): Promise<void>;
  importChatEditAttachments(
    threadId: ThreadId,
    draft: NonNullable<ChatEditDraftInput['draft']>,
    importer: () => Promise<ChatAttachmentImportResult>,
  ): Promise<void>;
  branchChatMessage(input: ChatBranchInput): Promise<void>;
  selectChatVersion(input: ChatVersionSelectInput): Promise<void>;
  sendChatMessage(threadId: ThreadId): Promise<void>;
  manageChatMessageQueue(input: ChatQueueActionInput): Promise<void>;
  implementChatPlan(
    threadId: ThreadId,
    messageId: ChatMessageId,
    markdown: string,
    newChat: boolean,
  ): Promise<void>;
  dismissChatPlan(threadId: ThreadId, messageId: ChatMessageId): Promise<void>;
  compactChatThread(threadId: ThreadId): Promise<void>;
  createContextChat(workspaceId: WorkspaceId): Promise<ThreadId>;
  manageAgent(
    summary: WorkspaceAgentSummary,
    action: 'rename' | 'archive' | 'remove' | 'close',
    title?: string,
  ): Promise<void>;
  manageChatAgent(input: ChatAgentActionInput): Promise<void>;
  restoreArchivedChat(threadId: ThreadId): Promise<void>;
  openChatThread(workspace: Workspace, threadId: ThreadId): Promise<void>;
  openSubagent(
    workspace: Workspace,
    parentThreadId: ThreadId,
    agent: ChatAgentDescriptor,
  ): Promise<void>;
  moveEmptyChatThread(threadId: ThreadId, targetWorkspaceId: WorkspaceId): Promise<void>;
  importProviderHistory(
    workspaceId: WorkspaceId,
    providerInstanceId: ProviderInstanceId,
    sessionKey: string,
    targetGroupId: WorkspaceTabGroupId,
  ): Promise<void>;
  interruptChatThread(threadId: ThreadId): Promise<void>;
  respondChatApproval(
    threadId: ThreadId,
    requestId: string,
    decision: ApprovalDecision,
  ): Promise<void>;
  respondChatUserInput(input: UserInputResponse): Promise<void>;
  setChatScroll(threadId: ThreadId, scroll: ChatScrollState): void;
}

interface UiSlice {
  activeView: TopLevelView;
  previousViewBeforeSettings: TopLevelView;
  settingsSection: SettingsSection;
  shellSidebarOpen: boolean;
  shellSidebarWidth: number;
  addProjectOpen: boolean;
  openSettings(section?: SettingsSection): void;
  closeSettings(): void;
  setSettingsSection(section: SettingsSection): void;
  setShellSidebarOpen(open: boolean): void;
  setShellSidebarWidth(width: number): void;
  setAddProjectOpen(open: boolean): void;
}

interface PreferencesSlice {
  appearance: AppearancePreferences;
  setColorTheme(series: string): void;
  setThemeColor(field: ColorField, value?: string): void;
  resetThemeColors(): void;
  theme: Theme;
  resolvedTheme: ResolvedTheme;
  uiFontFamilies: string[];
  codeFontFamilies: string[];
  uiFontSize: number;
  codeFontSize: number;
  pointerCursorEnabled: boolean;
  autoSaveMode: AutoSaveMode;
  autoSaveDelayMs: number;
  defaultDiffLayout: DiffLayoutPreference;
  languagePreference: LanguagePreference;
  locale: SupportedLocale;
  preferredSystemLanguages: readonly string[];
  availableExternalApplications: AvailableExternalApplication[];
  externalApplicationsLoading: boolean;
  externalApplicationsError?: string;
  defaultExternalApplicationId: ExternalApplicationId | null;
  notificationPreferences: NotificationPreferences;
  setNotificationPreference<K extends keyof NotificationPreferences>(
    key: K,
    value: NotificationPreferences[K],
  ): void;
  initializeTheme(): void;
  syncSystemTheme(): void;
  setTheme(theme: Theme): void;
  initializeTypography(): void;
  setUiFontFamilies(families: readonly string[]): void;
  setCodeFontFamilies(families: readonly string[]): void;
  setUiFontSize(size: number): void;
  setCodeFontSize(size: number): void;
  initializePointerCursor(): void;
  setPointerCursorEnabled(enabled: boolean): void;
  setAutoSaveMode(mode: AutoSaveMode): void;
  setAutoSaveDelayMs(delayMs: number): void;
  setDefaultDiffLayout(layout: DiffLayoutPreference): void;
  initializeLanguage(preferredLanguages: readonly string[], locale: SupportedLocale): void;
  setLanguagePreference(preference: LanguagePreference): Promise<void>;
  loadExternalApplications(): Promise<void>;
  setDefaultExternalApplication(applicationId: ExternalApplicationId): void;
}

interface ProvidersSlice {
  providerEntries: ProviderSettingsEntry[];
  workspaceProviderEntries: Record<string, ProviderSettingsEntry[]>;
  workspaceProviderAccounts: Record<string, ProviderAccountState[]>;
  providerAccountStates: ProviderAccountState[];
  providerAccountUsage: ProviderAccountUsageSnapshot[];
  providerAccountActionIds: string[];
  providerApplicationSettings?: ProviderApplicationSettings;
  providerApplicationSettingsSaving: boolean;
  providersLoading: boolean;
  providersRefreshingAll: boolean;
  providerRefreshingIds: ProviderInstanceId[];
  providerSavingIds: ProviderInstanceId[];
  providerMaintainingIds: ProviderInstanceId[];
  providersUpdatingAll: boolean;
  providersError?: string;
  applyProviderChanged(event: ProviderChangedEvent): void;
  applyProviderAccountUsageUpdated(event: ProviderAccountUsageUpdatedEvent): void;
  refreshProviderAccountUsage(input?: ProviderAccountUsageRefreshInput): Promise<void>;
  consumeCodexResetCredit(
    input: CodexResetCreditConsumeInput,
  ): Promise<CodexResetCreditConsumeResult>;
  loadProviders(): Promise<void>;
  updateProvider(patch: ProviderSettingsPatch): Promise<ProviderSettingsEntry>;
  deleteProvider(instanceId: ProviderInstanceId): Promise<void>;
  refreshProviders(instanceId?: ProviderInstanceId): Promise<void>;
  updateProviderApplicationSettings(
    patch: ProviderApplicationSettingsPatch,
  ): Promise<ProviderApplicationSettings>;
  addProviderAccount(instanceId: ProviderInstanceId): Promise<ProviderAccountLoginResult['status']>;
  cancelProviderAccountLogin(instanceId: ProviderInstanceId): Promise<void>;
  reauthenticateProviderAccount(
    instanceId: ProviderInstanceId,
    accountId: ProviderAccountId,
  ): Promise<ProviderAccountLoginResult['status']>;
  selectProviderAccount(
    instanceId: ProviderInstanceId,
    accountId: ProviderAccountId | null,
  ): Promise<void>;
  removeProviderAccount(
    instanceId: ProviderInstanceId,
    accountId: ProviderAccountId,
  ): Promise<void>;
  maintainProvider(input: ProviderMaintenancePrepareInput): Promise<void>;
  updateAllProviders(): Promise<void>;
}

export type AppStore = WorkspaceSlice & UiSlice & PreferencesSlice & ProvidersSlice & ChatSlice;

const EMPTY_BROWSER_REFERENCES: readonly BrowserPendingReference[] = [];

interface RendererVisibilitySnapshot {
  documentVisible: boolean;
  windowFocused: boolean;
  floatingTargets?: { workspaceId: string; tabId: string; paneId?: string }[];
}

/** Determines whether one Terminal pane is actually visible in the focused Workspace surface. */
export function isAgentPaneVisible(
  state: Pick<AppStore, 'activeView' | 'application' | 'workspaceSession'>,
  session: Pick<TerminalSession, 'workspaceId' | 'tabId' | 'paneId'>,
  visibility: RendererVisibilitySnapshot,
): boolean {
  if (
    visibility.floatingTargets?.some(
      (target) =>
        target.workspaceId === session.workspaceId &&
        target.tabId === session.tabId &&
        target.paneId === session.paneId,
    )
  )
    return true;
  if (!visibility.documentVisible || !visibility.windowFocused || state.activeView !== 'workbench')
    return false;
  if (
    state.application?.currentView !== 'workspace' ||
    state.application.currentWorkspaceId !== session.workspaceId
  )
    return false;
  const workspace = state.workspaceSession;
  if (!workspace || workspace.workspaceId !== session.workspaceId) return false;
  const tabVisible =
    workspace.tabGroups.some((group) => group.activeTabId === session.tabId) ||
    (workspace.sidebar.visible && workspace.sidebar.activeTabId === session.tabId);
  if (!tabVisible) return false;
  const tab = workspace.tabs.find((candidate) => candidate.id === session.tabId);
  const terminal = tab ? TerminalTabSchema.safeParse(tab) : undefined;
  if (!terminal?.success) return false;
  const activePane =
    terminal.data.panes.find((pane) => pane.id === terminal.data.activePaneId) ??
    terminal.data.panes[0];
  return activePane?.id === session.paneId;
}

/** Determines whether a shared Agent summary currently owns visible foreground content. */
export function isAgentSummaryVisible(
  state: Pick<AppStore, 'activeView' | 'application' | 'workspaceSession'>,
  summary: WorkspaceAgentSummary,
  visibility: RendererVisibilitySnapshot,
): boolean {
  if (
    visibility.floatingTargets?.some(
      (target) =>
        target.workspaceId === summary.workspaceId &&
        target.tabId === summary.tabId &&
        (summary.kind === 'chat' || target.paneId === summary.paneId),
    )
  )
    return true;
  if (!visibility.documentVisible || !visibility.windowFocused || state.activeView !== 'workbench')
    return false;
  if (
    state.application?.currentView !== 'workspace' ||
    state.application.currentWorkspaceId !== summary.workspaceId
  )
    return false;
  const workspace = state.workspaceSession;
  if (!workspace || workspace.workspaceId !== summary.workspaceId || !summary.tabId) return false;
  const tabVisible =
    workspace.tabGroups.some((group) => group.activeTabId === summary.tabId) ||
    (workspace.sidebar.visible && workspace.sidebar.activeTabId === summary.tabId);
  if (!tabVisible || summary.kind === 'chat') return tabVisible;
  const tab = workspace.tabs.find((candidate) => candidate.id === summary.tabId);
  const terminal = tab ? TerminalTabSchema.safeParse(tab) : undefined;
  if (!terminal?.success) return false;
  const activePane =
    terminal.data.panes.find((pane) => pane.id === terminal.data.activePaneId) ??
    terminal.data.panes[0];
  return activePane?.id === summary.paneId;
}

/** Reads the current Renderer visibility without coupling the pure visibility rule to browser globals. */
function readRendererVisibility(): RendererVisibilitySnapshot {
  const floatingTargets = [...tabSurfaces].flatMap(([key, surface]) => {
    const doc = surface.container.ownerDocument;
    if (doc === globalThis.document || doc.hidden || !doc.hasFocus()) return [];
    const [workspaceId, tabId] = key.split('\0');
    return [
      {
        workspaceId: workspaceId!,
        tabId: tabId!,
        paneId:
          doc.activeElement?.closest<HTMLElement>('[data-terminal-pane-id]')?.dataset
            .terminalPaneId,
      },
    ];
  });
  return {
    floatingTargets,
    documentVisible: typeof document !== 'undefined' && document.visibilityState === 'visible',
    windowFocused: typeof document !== 'undefined' && document.hasFocus(),
  };
}

/** Merges a list snapshot while retaining Session objects changed by newer realtime events. */
function mergeLoadedTerminalSessions(
  listed: readonly TerminalSession[],
  baseline: Readonly<Record<string, TerminalSession>>,
  current: Readonly<Record<string, TerminalSession>>,
): Record<string, TerminalSession> {
  const next = Object.fromEntries(listed.map((session) => [session.id, session]));
  for (const [sessionId, session] of Object.entries(current)) {
    if (baseline[sessionId] !== session) next[sessionId] = session;
  }
  return next;
}

/** Returns a referentially stable Browser reference snapshot for one Workspace Chat. */
export function selectWorkspaceBrowserReferences(
  state: Pick<AppStore, 'workspaceSession'>,
  workspaceId: WorkspaceId,
): readonly BrowserPendingReference[] {
  return state.workspaceSession?.workspaceId === workspaceId
    ? state.workspaceSession.browser.pendingReferences
    : EMPTY_BROWSER_REFERENCES;
}

export interface FileWorkingCopy {
  owner: 'file';
  workspaceId: WorkspaceId;
  relativePath: string;
  content: string;
  savedContent: string;
  revision: number;
  savedRevision: number;
  diskBaseline?: FileDiskBaseline;
  conflict?: FileDiskBaseline;
}

export type FileContentUpdate = string | ((currentContent: string) => string);

let workspaceLoadPromise: Promise<void> | undefined;
let projectRefreshPromise: Promise<void> | undefined;
let workspaceRetryTimer: number | undefined;
let workspaceMutationGeneration = 0;
const projectMutationVersions = new Map<ProjectId, number>();
let terminalSessionLoadGeneration = 0;
const workspaceWriteGenerations = new Map<WorkspaceId, number>();
const chatContextMutations = new Set<Promise<unknown>>();
const workspaceMutationQueues = new Map<WorkspaceId, Promise<void>>();
const workspaceTabPinPromises = new Map<string, Promise<void>>();
const closingTabs = new Set<string>();
const tabCloseTasks = new Set<Promise<void>>();

async function waitForTabCloseTasks(): Promise<void> {
  while (tabCloseTasks.size > 0) {
    await Promise.allSettled([...tabCloseTasks]);
  }
}
const fileSaveQueues = new Map<string, Promise<boolean>>();
const fileSaveGenerations = new Map<string, number>();
const fileMutationLocks = new Set<string>();
const autoSaveTimers = new Map<string, ReturnType<typeof setTimeout>>();
const workingCopyDraftTimers = new Map<WorkspaceId, ReturnType<typeof setTimeout>>();
const chatDraftTimers = new Map<ThreadId, ReturnType<typeof setTimeout>>();

/** Advances the Renderer version for one Project mutation. */
function markProjectMutation(projectId: ProjectId): void {
  projectMutationVersions.set(projectId, (projectMutationVersions.get(projectId) ?? 0) + 1);
}

/** Applies refreshed entries while retaining Projects changed after the refresh began. */
function mergeRefreshedProjects(
  current: ProjectWithWorkspaces[],
  refreshed: ProjectWithWorkspaces[],
  baselineVersions: ReadonlyMap<ProjectId, number>,
): ProjectWithWorkspaces[] {
  const currentById = new Map(current.map((entry) => [entry.project.id, entry]));
  const refreshedIds = new Set(refreshed.map((entry) => entry.project.id));
  const merged = refreshed.flatMap((entry) => {
    const projectId = entry.project.id;
    const changed =
      (projectMutationVersions.get(projectId) ?? 0) !== (baselineVersions.get(projectId) ?? 0);
    if (!changed) return [entry];
    const currentEntry = currentById.get(projectId);
    return currentEntry ? [currentEntry] : [];
  });
  for (const entry of current) {
    const projectId = entry.project.id;
    if (refreshedIds.has(projectId)) continue;
    if ((projectMutationVersions.get(projectId) ?? 0) !== (baselineVersions.get(projectId) ?? 0))
      merged.push(entry);
  }
  return merged;
}
const chatDraftFlushes = new Map<ThreadId, Promise<void>>();
const chatRefreshes = new Map<ThreadId, Promise<void>>();
let chatSnapshotGeneration = 0;
const CHAT_THREAD_IDLE_TTL_MS = 5 * 60_000;
const chatSnapshotConsumers = new Map<ThreadId, number>();
const chatSnapshotIdleSince = new Map<ThreadId, number>();
let chatSnapshotSweep: ReturnType<typeof setTimeout> | undefined;
const chatSnapshotSizes = new WeakMap<object, number>();
/** Estimates retained values without allocating a second transcript-sized JSON string. */
function retainedChatValueBytes(value: unknown, seen = new WeakSet<object>()): number {
  if (typeof value === 'string') return value.length * 2;
  if (value === null || value === undefined) return 0;
  if (typeof value !== 'object') return 8;
  const cached = chatSnapshotSizes.get(value);
  if (cached !== undefined) return cached;
  if (seen.has(value)) return 0;
  seen.add(value);
  let bytes = 32;
  for (const [key, child] of Object.entries(value))
    bytes += key.length * 2 + retainedChatValueBytes(child, seen);
  chatSnapshotSizes.set(value, bytes);
  return bytes;
}
function chatSnapshotBytes(snapshot: ChatThreadSnapshot): number {
  return [snapshot.messages, snapshot.activities, snapshot.agents].reduce(
    (total, items) => total + retainedChatValueBytes(items),
    0,
  );
}
const chatSessionAccessInspections = new Map<ThreadId, Promise<void>>();
const chatConfigurationQueues = new Map<ThreadId, Promise<void>>();
const chatConfigurationPendingCounts = new Map<ThreadId, Map<ChatConfigurationField, number>>();
const chatDesiredConfigurations = new Map<
  ThreadId,
  {
    providerInstanceId: ProviderInstanceId;
    providerAccountId?: ProviderAccountId | null;
    modelId: string;
    modelOptions: NonNullable<ModelSelection['options']>;
    runtimeMode: RuntimeMode;
    interactionMode: 'default' | 'plan';
    autoAcceptPermissions: boolean;
  }
>();
let providerLoadPromise: Promise<void> | undefined;
const workspaceProviderLoads = new Map<string, Promise<void>>();
const workspaceProviderRevisions = new Map<string, number>();
const providerSaveQueues = new Map<ProviderInstanceId, Promise<unknown>>();

/** Tracks one account action's busy state and error, then merges the state it returns. */
async function runProviderAccountAction<T>(
  set: (update: (state: AppStore) => Partial<AppStore>) => void,
  actionId: string,
  call: () => Promise<T>,
  nextState: (result: T) => ProviderAccountState | undefined,
): Promise<T> {
  set((state) => ({
    providerAccountActionIds: [...new Set([...state.providerAccountActionIds, actionId])],
    providersError: undefined,
  }));
  try {
    const result = await call();
    const next = nextState(result);
    if (next)
      set((state) => ({
        providerAccountStates: replaceProviderAccountState(state.providerAccountStates, next),
      }));
    return result;
  } catch (reason) {
    set(() => ({ providersError: errorMessage(reason) }));
    throw reason;
  } finally {
    set((state) => ({
      providerAccountActionIds: state.providerAccountActionIds.filter((id) => id !== actionId),
    }));
  }
}

function replaceProviderAccountState(
  states: ProviderAccountState[],
  next: ProviderAccountState,
): ProviderAccountState[] {
  const index = states.findIndex(
    ({ providerInstanceId }) => providerInstanceId === next.providerInstanceId,
  );
  if (index < 0) return [...states, next];
  return states.map((state, current) => (current === index ? next : state));
}

function replaceProviderAccountUsage(
  snapshots: ProviderAccountUsageSnapshot[],
  next: ProviderAccountUsageSnapshot,
): ProviderAccountUsageSnapshot[] {
  const index = snapshots.findIndex(
    (snapshot) =>
      snapshot.providerInstanceId === next.providerInstanceId &&
      snapshot.accountId === next.accountId,
  );
  if (index < 0) return [...snapshots, next];
  return snapshots.map((snapshot, current) => (current === index ? next : snapshot));
}
let providerApplicationSettingsSaveTail: Promise<unknown> = Promise.resolve();
let externalApplicationLoadPromise: Promise<void> | undefined;
let workspaceAgentSummaryGeneration = 0;
const AGENT_COMPLETION_READ_STORAGE_KEY = 'hearth-sidebar-agent-completion-read-ids';

/** Discards legacy durable receipts; completion acknowledgements belong to this Renderer only. */
function readAgentCompletionReadIds(): Record<string, string> {
  try {
    window.localStorage.removeItem(AGENT_COMPLETION_READ_STORAGE_KEY);
  } catch {
    /* Storage may be unavailable. */
  }
  return {};
}

/** Builds a stable key across summary refreshes for one Agent surface. */
export function workspaceAgentSummaryKey(summary: WorkspaceAgentSummary): string {
  return summary.kind === 'chat'
    ? `chat:${summary.threadId}`
    : `terminal:${summary.workspaceId}:${summary.paneId}`;
}

/** Returns whether the live Working Copy or its persisted fallback contains unsaved content. */
function isFileTabDirty(state: Pick<AppStore, 'fileWorkingCopies'>, tab: FileTab): boolean {
  if (tab.externalPath) return false;
  const workingCopy = state.fileWorkingCopies[tab.id];
  return workingCopy
    ? workingCopy.content !== workingCopy.savedContent
    : tab.dirtyDraftContent !== undefined;
}

/** Returns whether a file path identifies an entry or one of its descendants. */
export function isFilePathWithin(relativePath: string, entryRelativePath: string): boolean {
  return relativePath === entryRelativePath || relativePath.startsWith(`${entryRelativePath}/`);
}

/** Replaces one leading entry path while preserving an optional descendant suffix. */
export function replaceFilePathPrefix(
  relativePath: string,
  previousPrefix: string,
  nextPrefix: string,
): string {
  return relativePath === previousPrefix
    ? nextPrefix
    : `${nextPrefix}${relativePath.slice(previousPrefix.length)}`;
}

/** Cancels queued saves and waits for an already-started write before destructive close. */
async function quiesceFileSave(tabId: string): Promise<void> {
  fileSaveGenerations.set(tabId, (fileSaveGenerations.get(tabId) ?? 0) + 1);
  await fileSaveQueues.get(tabId)?.catch(() => false);
}

/** Converts any transport or runtime failure into displayable text. */
function errorMessage(reason: unknown): string {
  return reason instanceof Error ? reason.message : String(reason);
}

/** Restores one optimistically hidden Tab without replacing concurrent Workspace changes. */
function restoreRemovedWorkspaceTab(
  current: WorkspaceSession,
  original: WorkspaceSession,
  optimisticRemoval: WorkspaceSession,
  tabId: string,
): WorkspaceSession {
  if (current.workspaceId !== original.workspaceId || current.tabs.some((tab) => tab.id === tabId))
    return current;
  const tab = original.tabs.find((candidate) => candidate.id === tabId);
  if (!tab) return current;
  if (workspaceSessionsEqual(current, optimisticRemoval)) return original;

  const originalTabIndex = original.tabs.findIndex((candidate) => candidate.id === tabId);
  const tabs = [...current.tabs];
  tabs.splice(Math.min(originalTabIndex, tabs.length), 0, tab);
  const originalGroup = original.tabGroups.find((group) => group.tabIds.includes(tabId));
  const targetGroupId =
    originalGroup && current.tabGroups.some((group) => group.id === originalGroup.id)
      ? originalGroup.id
      : current.focusedGroupId;
  const originalGroupIndex = originalGroup?.tabIds.indexOf(tabId) ?? Number.MAX_SAFE_INTEGER;
  const restoreToSidebar = original.sidebar.tabIds.includes(tabId);
  return WorkspaceSessionSchema.parse({
    ...current,
    tabs,
    activeTabId: current.activeTabId ?? tabId,
    tabGroups: restoreToSidebar
      ? current.tabGroups
      : current.tabGroups.map((group) => {
          if (group.id !== targetGroupId) return group;
          const tabIds = [...group.tabIds];
          tabIds.splice(Math.min(originalGroupIndex, tabIds.length), 0, tabId);
          return { ...group, tabIds, activeTabId: group.activeTabId ?? tabId };
        }),
    sidebar: restoreToSidebar
      ? {
          ...current.sidebar,
          tabIds: (() => {
            const tabIds = [...current.sidebar.tabIds];
            tabIds.splice(
              Math.min(original.sidebar.tabIds.indexOf(tabId), tabIds.length),
              0,
              tabId,
            );
            return tabIds;
          })(),
          activeTabId: current.sidebar.activeTabId ?? tabId,
        }
      : current.sidebar,
    updatedAt: new Date().toISOString(),
  });
}

/** Derives whether the persisted preference currently has a ready model or ready fallback. */
export function hasOperationalCommitMessageModel(
  state: Pick<AppStore, 'providerApplicationSettings' | 'providerEntries'>,
): boolean {
  if (!state.providerApplicationSettings?.commitMessageModel) return false;
  return state.providerEntries.some(
    (entry) =>
      entry.config.enabled &&
      entry.snapshot?.status === 'ready' &&
      entry.snapshot.models.some(({ availability }) => availability !== 'unavailable'),
  );
}

/** Serializes read-modify-write operations for one Workspace without blocking other Workspaces. */
async function enqueueWorkspaceMutation<T>(
  workspaceId: WorkspaceId,
  mutation: () => Promise<T>,
): Promise<T> {
  const previous = workspaceMutationQueues.get(workspaceId) ?? Promise.resolve();
  const result = previous.catch(() => undefined).then(mutation);
  const tail = result.then(
    () => undefined,
    () => undefined,
  );
  workspaceMutationQueues.set(workspaceId, tail);
  try {
    return await result;
  } finally {
    if (workspaceMutationQueues.get(workspaceId) === tail) {
      workspaceMutationQueues.delete(workspaceId);
      workspaceWriteGenerations.delete(workspaceId);
    }
  }
}

/** Locks multiple Workspace mutation queues in stable order for one cross-Workspace operation. */
async function enqueueWorkspaceMutations<T>(
  workspaceIds: readonly WorkspaceId[],
  mutation: () => Promise<T>,
): Promise<T> {
  const ordered = [...new Set(workspaceIds)].sort();
  const run = (index: number): Promise<T> =>
    index >= ordered.length
      ? mutation()
      : enqueueWorkspaceMutation(ordered[index]!, () => run(index + 1));
  return run(0);
}

/** Reads the explicit language preference without making storage mandatory. */
export function readLanguagePreference(storage?: Pick<Storage, 'getItem'>): LanguagePreference {
  try {
    const value =
      storage?.getItem(LANGUAGE_STORAGE_KEY) ??
      (typeof window === 'undefined' ? null : window.localStorage.getItem(LANGUAGE_STORAGE_KEY));
    if (
      value === 'system' ||
      value === 'en' ||
      value === 'ja' ||
      value === 'zh-CN' ||
      value === 'zh-TW' ||
      value === 'zh-HK'
    )
      return value;
  } catch {
    // System language remains a safe default when storage is unavailable.
  }
  return 'system';
}

/** Resolves an explicit language or the closest supported system language. */
export function resolveLanguagePreference(
  preference: LanguagePreference,
  preferredLanguages: readonly string[],
): SupportedLocale {
  return preference === 'system' ? resolveSupportedLocale(preferredLanguages) : preference;
}

/** Uses one reconstructable Browser tab shape for blank tabs and links opened from Chat. */
function createBrowserWorkspaceTab(
  workspaceId: WorkspaceId,
  id: string,
  url = 'about:blank',
): BrowserTab {
  return {
    id,
    kind: 'browser',
    title: DEFAULT_TAB_TITLES.browser,
    status: 'ready',
    workspaceId,
    url,
    profileId: 'default',
    viewport: { mode: 'fill' },
    zoom: 1,
    colorScheme: 'system',
    createdAt: new Date().toISOString(),
  };
}

/** Moves one visited page to the front while preserving metadata learned by later Webview events. */
export function upsertBrowserRecentEntry(
  entries: readonly BrowserRecentEntry[],
  tab: BrowserTab,
  patch: Partial<Pick<BrowserTab, 'url' | 'title' | 'faviconUrl'>>,
): BrowserRecentEntry[] {
  if (
    !/^https?:\/\//i.test(tab.url) ||
    !('url' in patch || 'title' in patch || 'faviconUrl' in patch)
  )
    return [...entries];
  const existing = entries.find((entry) => entry.url === tab.url);
  const title =
    typeof patch.title === 'string' ? patch.title.trim().slice(0, 512) : existing?.title;
  const faviconUrl = typeof patch.faviconUrl === 'string' ? patch.faviconUrl : existing?.faviconUrl;
  return [
    {
      url: tab.url,
      ...(title ? { title } : {}),
      ...(faviconUrl ? { faviconUrl } : {}),
    },
    ...entries.filter((entry) => entry.url !== tab.url),
  ].slice(0, 20);
}

/** Persists the explicit language preference without blocking live updates. */
function writeLanguagePreference(preference: LanguagePreference): void {
  try {
    window.localStorage.setItem(LANGUAGE_STORAGE_KEY, preference);
  } catch {
    // The current Renderer session still reflects the selected language.
  }
}

/** Owns all Renderer state that is shared across product surfaces. */
export const useAppStore = create<AppStore>()((rawSet, get, api) => {
  // Normalize all writes into the canonical map. The current-session property is a derived getter,
  // so legacy consumers cannot diverge from the session used by independent Tab surfaces.
  const deriveSession = (state: AppStore): AppStore =>
    Object.defineProperty(state, 'workspaceSession', {
      enumerable: true,
      configurable: true,
      get() {
        return this.selectedWorkspaceSessionId
          ? this.workspaceSessions[this.selectedWorkspaceSessionId]
          : undefined;
      },
    });
  const set: typeof rawSet = ((update: Parameters<typeof rawSet>[0], replace?: boolean) => {
    const current = get();
    const patch = typeof update === 'function' ? update(current) : update;
    if (patch === current) return;
    const next = { ...(replace ? {} : current), ...patch } as AppStore;
    if (Object.hasOwn(patch, 'workspaceSession')) {
      const session = patch.workspaceSession;
      next.workspaceSessions = session
        ? { ...next.workspaceSessions, [session.workspaceId]: session }
        : (next.workspaceSessions ?? {});
      next.selectedWorkspaceSessionId = session?.workspaceId;
    }
    rawSet(deriveSession(next), true);
  }) as typeof rawSet;
  api.setState = set;
  const cacheWorkspaceSession = (session: WorkspaceSession) =>
    set((state) => ({
      workspaceSessions: { ...state.workspaceSessions, [session.workspaceId]: session },
    }));
  /** Releases the submission lock and restores the source decision on failure. */
  const settlePlanSubmission = (
    threadId: ThreadId,
    messageId: ChatMessageId,
    failure?: { message?: string },
  ) => {
    const submission = get().chatThreads[threadId]?.planSubmission;
    if (submission?.messageId !== messageId) return;
    set((state) => {
      const chatThreads = { ...state.chatThreads };
      const targetId = submission.targetThreadId;
      if (targetId && chatThreads[targetId]?.mutation === 'send')
        chatThreads[targetId] = {
          ...chatThreads[targetId]!,
          mutation: undefined,
          ...(failure ? { sendStartedAt: undefined, sendAnchorMessageId: undefined } : {}),
        };
      chatThreads[threadId] = {
        ...chatThreads[threadId]!,
        planSubmission: undefined,
        planSubmissionError: failure ? { messageId, message: failure.message } : undefined,
      };
      return { chatThreads };
    });
    if (failure && submission.targetThreadId && submission.targetThreadId !== threadId) {
      const tab = get().workspaceSession?.tabs.find(
        (tab) => tab.kind === 'chat' && tab.threadId === threadId,
      );
      if (tab)
        void get()
          .activateTab(tab.id)
          .catch(() => undefined);
    }
  };

  /** The send acknowledgment precedes Provider startup, so settle from authoritative projections. */
  const reconcilePlanSubmissions = () => {
    for (const [id, source] of Object.entries(get().chatThreads)) {
      const submission = source.planSubmission;
      if (!submission) continue;
      const threadId = id as ThreadId;
      const thread = source.snapshot?.thread;
      if (
        thread?.implementedPlans?.some((plan) => plan.messageId === submission.messageId) ||
        thread?.dismissedPlanMessageIds?.includes(submission.messageId) ||
        (source.snapshot?.activePlan && source.snapshot.activePlan.id !== submission.messageId)
      ) {
        settlePlanSubmission(threadId, submission.messageId);
        continue;
      }
      const target = submission.targetThreadId
        ? get().chatThreads[submission.targetThreadId]
        : undefined;
      const submittedMessage = target?.snapshot?.messages.find(
        (message) => message.id === submission.targetMessageId,
      );
      // Stopping during Provider setup leaves the accepted user message done, not failed.
      if (
        submittedMessage &&
        (submittedMessage.status === 'failed' || target?.snapshot?.thread.status === 'interrupted')
      )
        settlePlanSubmission(threadId, submission.messageId, {});
    }
  };

  /** Merges a Runtime snapshot without replacing a newer local draft. */
  const applyChatSnapshot = (snapshot: ChatThreadSnapshot): boolean => {
    snapshot = shareChatText(snapshot);
    const threadId = snapshot.thread.id;
    let accepted = false;
    set((state) => {
      const current = state.chatThreads[threadId];
      const requiredSequence = Math.max(
        current?.observedSequence ?? 0,
        current?.requiredSnapshotSequence ?? 0,
      );
      if (snapshot.snapshotSequence < requiredSequence) return state;
      accepted = true;
      const dispatched = dispatchedQueueMessage(current?.snapshot, snapshot.messages);
      const currentMessages = current?.snapshot?.messages ?? [];
      const currentActivities = current?.snapshot?.activities ?? [];
      const nextMessageIds = new Set(snapshot.messages.map(({ id }) => id));
      const nextActivityIds = new Set(snapshot.activities.map(({ id }) => id));
      const mergedSnapshot = current?.snapshot?.page
        ? {
            ...snapshot,
            versions: [
              ...new Map(
                [...(current.snapshot.versions ?? []), ...(snapshot.versions ?? [])].map(
                  (version) => [version.messageKey, version],
                ),
              ).values(),
            ],
            messages: [
              ...currentMessages.filter(({ id }) => !nextMessageIds.has(id)),
              ...snapshot.messages,
            ],
            activities: [
              ...currentActivities.filter(({ id }) => !nextActivityIds.has(id)),
              ...snapshot.activities,
            ],
            page: current.snapshot.page,
          }
        : snapshot;
      return {
        ...(dispatched
          ? {
              chatScrollByThread: {
                ...state.chatScrollByThread,
                [threadId]: {
                  followOutput: true,
                  anchorId: `message:${dispatched.id}`,
                  anchorOffset: -24,
                },
              },
            }
          : {}),
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            expandedItems: current?.expandedItems,
            editAttachmentsPending: current?.editAttachmentsPending,
            wrappedCodeBlocks: current?.wrappedCodeBlocks,
            codeBlockScrollLeft: current?.codeBlockScrollLeft ?? new Map(),
            dismissedPlanMessageId:
              current?.dismissedPlanMessageId &&
              snapshot.thread.pendingPlanRequest?.messageId === current.dismissedPlanMessageId &&
              snapshot.thread.pendingPlanRequest.id ===
                current.snapshot?.thread.pendingPlanRequest?.id &&
              !snapshot.thread.dismissedPlanMessageIds?.includes(current.dismissedPlanMessageId)
                ? current.dismissedPlanMessageId
                : undefined,
            planSubmission: current?.planSubmission,
            planSubmissionError: current?.planSubmissionError,
            snapshot: mergedSnapshot,
            draft:
              current?.draftDirty ||
              current?.mutation === 'send' ||
              isChatComposerSubmitting(current)
                ? current.draft
                : snapshot.thread.draft,
            draftDocument:
              current?.draftDirty ||
              current?.mutation === 'send' ||
              isChatComposerSubmitting(current)
                ? current.draftDocument
                : snapshot.thread.draftDocument,
            draftDirty: current?.draftDirty ?? false,
            draftSaving: current?.draftSaving ?? false,
            loading: current?.loading ?? false,
            mutation: current?.mutation,
            configurationPendingFields: current?.configurationPendingFields,
            sessionAccess:
              current?.snapshot?.thread.providerInstanceId !== snapshot.thread.providerInstanceId ||
              current?.snapshot?.thread.providerAccountId !== snapshot.thread.providerAccountId
                ? undefined
                : current?.sessionAccess,
            sessionAccessInspecting: current?.sessionAccessInspecting,
            status: snapshot.thread.status,
            observedSequence: Math.max(current?.observedSequence ?? 0, snapshot.snapshotSequence),
            requiredSnapshotSequence: undefined,
            error: current?.error,
            pendingComposerSend: current?.pendingComposerSend,
            queuedComposerMessageId: current?.queuedComposerMessageId,
            composerRecovery: current?.composerRecovery,
            composerSubmission: current?.composerSubmission,
            failedComposerMessageIds: mergeFailedComposerMessageIds(
              current?.failedComposerMessageIds,
              snapshot.thread.failedComposerMessageIds,
            ),
            optimisticMessage:
              current?.optimisticMessage &&
              !snapshot.messages.some(({ id }) => id === current.optimisticMessage?.id)
                ? current.optimisticMessage
                : undefined,
            sendStartedAt:
              snapshot.thread.status === 'running'
                ? (dispatched?.createdAt ?? current?.sendStartedAt)
                : undefined,
            sendAnchorMessageId: dispatched?.id ?? current?.sendAnchorMessageId,
          },
        },
      };
    });
    if (accepted && !chatSnapshotConsumers.has(snapshot.thread.id))
      retainChatThread(snapshot.thread.id);
    if (accepted) {
      reconcileComposerSubmissions(snapshot.thread.id);
      reconcilePlanSubmissions();
    }
    return accepted;
  };

  /** Uses the normal trailing autosave for recovered drafts as well as user edits. */
  const scheduleChatDraftSave = (threadId: ThreadId): void => {
    const existing = chatDraftTimers.get(threadId);
    if (existing !== undefined) globalThis.clearTimeout(existing);
    chatDraftTimers.set(
      threadId,
      globalThis.setTimeout(() => {
        chatDraftTimers.delete(threadId);
        void flushChatDraft(threadId).catch(() => undefined);
      }, 350),
    );
  };

  const composerRecoveries = new Map<ThreadId, Promise<void>>();
  const composerReconciliationTimers = new Map<ThreadId, ReturnType<typeof setTimeout>>();

  const cancelPendingComposer = async (threadId: ThreadId, input: ChatSendInput): Promise<void> => {
    await chatDraftFlushes.get(threadId);
    const snapshot = await window.hearth.chat.cancelSubmission({
      ...input,
      expectedDraftRevision: get().chatThreads[threadId]?.snapshot?.thread.draftRevision,
    });
    set((state) => {
      const current = state.chatThreads[threadId];
      if (current?.pendingComposerSend?.messageId !== input.messageId) return state;
      return {
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...current,
            pendingComposerSend: undefined,
          },
        },
      };
    });
    applyChatSnapshot(snapshot);
  };

  /** Retries transport uncertainty with the original identity, never as a second user command. */
  const scheduleComposerReconciliation = (threadId: ThreadId): void => {
    if (composerReconciliationTimers.has(threadId)) return;
    const timer = setTimeout(() => {
      composerReconciliationTimers.delete(threadId);
      const pending = get().chatThreads[threadId]?.pendingComposerSend;
      if (!pending?.input || (pending.persisted && !pending.cancelling)) return;
      const reconciliation = pending.cancelling
        ? cancelPendingComposer(threadId, pending.input).then(() =>
            get().interruptChatThread(threadId),
          )
        : reconcileComposerTransport(threadId, pending.input);
      void reconciliation.catch(() => scheduleComposerReconciliation(threadId));
    }, 1_000);
    composerReconciliationTimers.set(threadId, timer);
  };

  const reconcileComposerTransport = async (
    threadId: ThreadId,
    input: ChatSendInput,
  ): Promise<void> => {
    if (get().chatThreads[threadId]?.pendingComposerSend?.cancelling) return;
    const result = await window.hearth.chat.getSubmission({ threadId, commandId: input.commandId });
    const pending = get().chatThreads[threadId]?.pendingComposerSend;
    if (pending?.messageId !== input.messageId || pending.cancelling) return;
    if (!result.submission) {
      // An absent receipt does not prove a timed-out request was rejected. Register idempotently.
      const accepted = await window.hearth.chat.send(input);
      if (accepted.disposition === 'rejected') {
        restoreUnregisteredComposer(
          threadId,
          input,
          accepted.error ?? 'The message could not be sent.',
        );
        return;
      }
      return reconcileComposerTransport(threadId, input);
    }
    set((state) => {
      const current = state.chatThreads[threadId];
      if (current?.pendingComposerSend?.messageId !== input.messageId) return state;
      const queued =
        result.submission?.status === 'queued' && current.optimisticMessage?.id === input.messageId;
      return {
        ...(queued
          ? {
              chatScrollByThread: {
                ...state.chatScrollByThread,
                [threadId]: current.pendingComposerSend.previousScroll ?? { followOutput: false },
              },
            }
          : {}),
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...current,
            ...(queued
              ? {
                  optimisticMessage: undefined,
                  sendStartedAt: undefined,
                  sendAnchorMessageId: undefined,
                }
              : {}),
            pendingComposerSend: undefined,
            error: result.submission?.error,
            mutation: current.mutation === 'send' ? undefined : current.mutation,
          },
        },
      };
    });
    applyChatSnapshot(result.snapshot);
  };

  const restoreUnregisteredComposer = (
    threadId: ThreadId,
    input: ChatSendInput,
    error: string,
  ): void => {
    set((state) => {
      const current = state.chatThreads[threadId];
      if (current?.pendingComposerSend?.messageId !== input.messageId) return state;
      return {
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...current,
            pendingComposerSend: undefined,
            composerSubmission: undefined,
            optimisticMessage: undefined,
            mutation: undefined,
            draft: input.composerDraft!.text,
            draftDocument: input.composerDraft!.document,
            draftDirty: true,
            error,
            sendStartedAt: undefined,
            sendAnchorMessageId: undefined,
          },
        },
      };
    });
    scheduleChatDraftSave(threadId);
  };

  /** Restore only while the local editor is reserved; Runtime checks the durable draft revision too. */
  const reconcileDurableComposer = (threadId: ThreadId): void => {
    const current = get().chatThreads[threadId];
    const submissions = current?.snapshot?.thread.composerSubmissions;
    if (!current || !submissions) return;
    // Registration precedes Runtime's queue decision. Do not turn an enqueue into history
    // during that interval, including when the active Turn finishes before acknowledgment.
    const preparing = submissions.find(
      (s) =>
        !s.wasQueued &&
        s.status === 'preparing' &&
        current.status !== 'running' &&
        !current.snapshot?.thread.messageQueue?.items.length &&
        current.queuedComposerMessageId !== s.messageId,
    );
    if (
      preparing &&
      !current.optimisticMessage &&
      !current.snapshot?.messages.some((m) => m.id === preparing.messageId)
    ) {
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...state.chatThreads[threadId]!,
            optimisticMessage: {
              id: preparing.messageId,
              threadId,
              ordinal: current.snapshot!.thread.nextOrdinal,
              role: 'user',
              source: 'user',
              stream: 'assistant',
              content: preparing.content,
              document: preparing.document,
              status: 'pending',
              createdAt: preparing.createdAt,
              updatedAt: preparing.createdAt,
            },
          },
        },
      }));
    }
    const queuedOptimistic = submissions.some(
      (s) => s.status === 'queued' && s.messageId === current.optimisticMessage?.id,
    );
    if (queuedOptimistic)
      set((state) => ({
        chatScrollByThread: {
          ...state.chatScrollByThread,
          [threadId]: current.pendingComposerSend?.previousScroll ?? { followOutput: false },
        },
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...state.chatThreads[threadId]!,
            optimisticMessage: undefined,
            sendStartedAt: undefined,
            sendAnchorMessageId: undefined,
          },
        },
      }));
    const pending = current.pendingComposerSend;
    if (pending && submissions.some((s) => s.messageId === pending.messageId)) {
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...state.chatThreads[threadId]!,
            pendingComposerSend: { ...pending, persisted: true },
            composerSubmission: undefined,
          },
        },
      }));
    }
    set((state) => {
      const latest = state.chatThreads[threadId]!;
      const busy = isChatComposerSubmitting(latest);
      return {
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...latest,
            queuedComposerMessageId:
              submissions.some(
                (s) => s.messageId === latest.queuedComposerMessageId && s.status === 'preparing',
              ) ||
              (latest.pendingComposerSend?.messageId === latest.queuedComposerMessageId &&
                !submissions.some((s) => s.messageId === latest.queuedComposerMessageId))
                ? latest.queuedComposerMessageId
                : undefined,
            mutation: busy ? 'send' : latest.mutation === 'send' ? undefined : latest.mutation,
            error: submissions.find((s) => s.error)?.error ?? latest.error,
          },
        },
      };
    });
    if (composerRecoveries.has(threadId)) return;
    const failure = submissions.find((s) => s.recovery === 'pending');
    if (!failure) return;
    const latest = get().chatThreads[threadId]!;
    const retain =
      hasChatDraftContent(latest.draft, latest.draftDocument) ||
      Boolean(
        latest.pendingComposerSend && latest.pendingComposerSend.messageId !== failure.messageId,
      ) ||
      submissions.some(
        (s) =>
          s.commandId !== failure.commandId &&
          !s.wasQueued &&
          ['preparing', 'starting'].includes(s.status),
      );
    if (!retain)
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...state.chatThreads[threadId]!,
            composerRecovery: failure.commandId,
            mutation: 'send',
          },
        },
      }));
    // Defer the operation so its ownership is installed before snapshot/event callbacks run.
    const recover = async (): Promise<void> => {
      let settled = false;
      try {
        // A locally empty editor can still have a dirty clear or an older save in flight.
        // Finish that edit before Runtime decides whether the Composer is available.
        if (!retain) {
          await flushChatDraft(threadId);
          const current = get().chatThreads[threadId];
          if (!current) {
            settled = true;
            return;
          }
          if (current.draftDirty)
            throw new Error('The current draft could not be saved before message recovery.');
        }
        let restoreToComposer = !retain;
        let snapshot: ChatThreadSnapshot;
        try {
          snapshot = await window.hearth.chat.restoreSubmission({
            threadId,
            commandId: failure.commandId,
            expectedDraftRevision: get().chatThreads[threadId]!.snapshot!.thread.draftRevision,
            retain,
          });
        } catch (reason) {
          // A lost response must not release the editor before its durable outcome is known.
          const result = await window.hearth.chat.getSubmission({
            threadId,
            commandId: failure.commandId,
          });
          if (result.submission?.recovery === 'pending') {
            const retainFailure =
              retain ||
              hasChatDraftContent(
                result.snapshot.thread.draft,
                result.snapshot.thread.draftDocument,
              );
            restoreToComposer = !retainFailure;
            snapshot = await window.hearth.chat.restoreSubmission({
              threadId,
              commandId: failure.commandId,
              expectedDraftRevision: result.snapshot.thread.draftRevision,
              retain: retainFailure,
            });
          } else if (['restored', 'retained'].includes(result.submission?.recovery ?? '')) {
            restoreToComposer = !retain && result.submission?.recovery === 'restored';
            snapshot = result.snapshot;
          } else throw reason;
        }
        settled = true;
        const stillCurrent = get().chatThreads[threadId];
        if (!stillCurrent) return;
        if (restoreToComposer && stillCurrent.composerRecovery === failure.commandId) {
          set((state) => ({
            chatThreads: {
              ...state.chatThreads,
              [threadId]: {
                ...state.chatThreads[threadId]!,
                draft: snapshot.thread.draft,
                draftDocument: snapshot.thread.draftDocument,
                draftDirty: false,
                optimisticMessage:
                  state.chatThreads[threadId]?.optimisticMessage?.id === failure.messageId
                    ? undefined
                    : state.chatThreads[threadId]?.optimisticMessage,
                error: failure.error,
                sendStartedAt: undefined,
                sendAnchorMessageId: undefined,
              },
            },
          }));
        }
        applyChatSnapshot(snapshot);
      } catch (reason) {
        set((state) =>
          state.chatThreads[threadId]
            ? {
                chatThreads: {
                  ...state.chatThreads,
                  [threadId]: {
                    ...state.chatThreads[threadId]!,
                    error: errorMessage(reason),
                  },
                },
              }
            : state,
        );
      } finally {
        composerRecoveries.delete(threadId);
        set((state) => {
          const stateThread = state.chatThreads[threadId];
          if (!settled || !stateThread || stateThread.composerRecovery !== failure.commandId)
            return state;
          const next = { ...stateThread, composerRecovery: undefined };
          return {
            chatThreads: {
              ...state.chatThreads,
              [threadId]: {
                ...next,
                mutation: isChatComposerSubmitting(next) ? 'send' : undefined,
              },
            },
          };
        });
        if (!settled) {
          setTimeout(() => {
            const current = get().chatThreads[threadId];
            if (!current || composerRecoveries.has(threadId)) return;
            if (!retain && current.composerRecovery !== failure.commandId) return;
            const retry = Promise.resolve().then(recover);
            composerRecoveries.set(threadId, retry);
          }, 1_000);
        }
      }
    };
    const operation = Promise.resolve().then(recover);
    composerRecoveries.set(threadId, operation);
  };

  /** Rolls back startup failures without restoring drafts after an accepted Provider turn fails. */
  const reconcileComposerSubmissions = (threadId: ThreadId): void => {
    const durable = get().chatThreads[threadId]?.snapshot?.thread.composerSubmissions !== undefined;
    if (durable) reconcileDurableComposer(threadId);
    let restored = false;
    set((state) => {
      const current = state.chatThreads[threadId];
      if (!current) return state;
      const submission = durable ? undefined : current.composerSubmission;
      const message = submission
        ? current.snapshot?.messages.find(({ id }) => id === submission.messageId)
        : undefined;
      let next = current;
      if (message?.status === 'failed' && !message.turnId && submission) {
        restored =
          (!current.pendingComposerSend ||
            current.pendingComposerSend.messageId === submission.messageId) &&
          !hasChatDraftContent(current.draft, current.draftDocument);
        next = {
          ...current,
          composerSubmission: undefined,
          optimisticMessage: undefined,
          sendStartedAt: undefined,
          sendAnchorMessageId: undefined,
          // Another pending send owns the empty Composer until its acceptance or rollback.
          // Keep this failure visible whenever newer input prevents recovery.
          ...(restored
            ? {
                failedComposerMessageIds: [...(current.failedComposerMessageIds ?? []), message.id],
                draft: submission.draft,
                draftDocument: submission.document,
                draftDirty: true,
              }
            : {}),
          error: 'The message could not be sent. Please try again.',
        };
      } else if (message?.turnId) {
        next = { ...current, composerSubmission: undefined };
      }
      if (next.snapshot && next.failedComposerMessageIds?.length) {
        const hidden = new Set(next.failedComposerMessageIds);
        const messages = next.snapshot.messages.filter(({ id }) => !hidden.has(id));
        if (messages.length !== next.snapshot.messages.length)
          next = { ...next, snapshot: { ...next.snapshot, messages } };
      }
      return next !== current ? { chatThreads: { ...state.chatThreads, [threadId]: next } } : state;
    });
    if (restored) scheduleChatDraftSave(threadId);
  };

  /** Evicts only reloadable history; drafts, disclosure state, anchors, and watermarks survive. */
  const collectChatSnapshots = (now = Date.now()): void => {
    const candidates = [...chatSnapshotIdleSince].sort((a, b) => a[1] - b[1]);
    const available = candidates.flatMap(([threadId, idleSince]) => {
      const current = get().chatThreads[threadId];
      if (!current?.snapshot) {
        chatSnapshotIdleSince.delete(threadId);
        return [];
      }
      if (
        chatSnapshotConsumers.has(threadId) ||
        current.status === 'running' ||
        current.snapshot.thread.status === 'running' ||
        current.draftDirty ||
        current.draftSaving ||
        current.mutation ||
        current.planSubmission ||
        current.loading
      )
        return [];
      return [{ threadId, idleSince, bytes: chatSnapshotBytes(current.snapshot) }];
    });
    let count = available.length;
    let bytes = available.reduce((sum, entry) => sum + entry.bytes, 0);
    const evicted = available.filter((entry) => {
      if (
        now - entry.idleSince < CHAT_THREAD_IDLE_TTL_MS &&
        count <= 8 &&
        bytes <= 64 * 1024 * 1024
      )
        return false;
      count--;
      bytes -= entry.bytes;
      return true;
    });
    if (evicted.length)
      set((state) => {
        const chatThreads = { ...state.chatThreads };
        for (const { threadId } of evicted) {
          chatSnapshotIdleSince.delete(threadId);
          chatThreads[threadId] = { ...chatThreads[threadId]!, snapshot: undefined };
        }
        return { chatThreads };
      });
    if (chatSnapshotSweep !== undefined) globalThis.clearTimeout(chatSnapshotSweep);
    chatSnapshotSweep = undefined;
    if (chatSnapshotIdleSince.size) {
      // Protected entries remain candidates and are retried once their operation settles.
      chatSnapshotSweep = globalThis.setTimeout(collectChatSnapshots, 60_000);
      (chatSnapshotSweep as unknown as { unref?: () => void }).unref?.();
    }
  };

  const retainChatThread = (threadId: ThreadId): void => {
    if (chatSnapshotConsumers.has(threadId)) return;
    if (!chatSnapshotIdleSince.has(threadId)) chatSnapshotIdleSince.set(threadId, Date.now());
    collectChatSnapshots();
  };

  const resumeChatThread = (threadId: ThreadId): void => {
    chatSnapshotIdleSince.delete(threadId);
  };

  /** Reads one authoritative snapshot for initial load or explicit recovery. */
  const refreshChatThread = (threadId: ThreadId, clearError = false): Promise<void> => {
    const existing = chatRefreshes.get(threadId);
    if (existing) return existing;
    const generation = chatSnapshotGeneration;
    set((state) => ({
      chatThreads: {
        ...state.chatThreads,
        [threadId]: {
          ...state.chatThreads[threadId],
          draft: state.chatThreads[threadId]?.draft ?? '',
          draftDirty: state.chatThreads[threadId]?.draftDirty ?? false,
          draftSaving: state.chatThreads[threadId]?.draftSaving ?? false,
          loading: true,
          observedSequence: state.chatThreads[threadId]?.observedSequence ?? 0,
        },
      },
    }));
    const operation = (async () => {
      try {
        for (;;) {
          const snapshot = await window.hearth.chat.getThread(threadId);
          if (generation !== chatSnapshotGeneration) return;
          if (applyChatSnapshot(snapshot)) break;
        }
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: {
              ...state.chatThreads[threadId]!,
              loading: false,
              error: clearError ? undefined : state.chatThreads[threadId]!.error,
            },
          },
        }));
      } catch (reason) {
        if (generation !== chatSnapshotGeneration) return;
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: {
              ...state.chatThreads[threadId]!,
              loading: false,
              error: errorMessage(reason),
            },
          },
        }));
        throw reason;
      } finally {
        if (generation === chatSnapshotGeneration) chatRefreshes.delete(threadId);
      }
    })();
    chatRefreshes.set(threadId, operation);
    return operation;
  };

  /** Persists every draft revision for one Thread without depending on a mounted View. */
  const flushChatDraft = (threadId: ThreadId): Promise<void> => {
    const timer = chatDraftTimers.get(threadId);
    if (timer !== undefined) globalThis.clearTimeout(timer);
    chatDraftTimers.delete(threadId);
    const existing = chatDraftFlushes.get(threadId);
    if (existing) return existing;
    const operation = (async () => {
      set((state) => {
        const current = state.chatThreads[threadId];
        return current
          ? { chatThreads: { ...state.chatThreads, [threadId]: { ...current, draftSaving: true } } }
          : state;
      });
      try {
        while (get().chatThreads[threadId]?.draftDirty) {
          const submission = get().chatThreads[threadId]!.pendingComposerSend;
          // Durable acceptance transfers ownership away from the local submission backup.
          const pending = submission?.persisted ? undefined : submission;
          const value = pending ? pending.draft : get().chatThreads[threadId]!.draft;
          const document = pending ? pending.document : get().chatThreads[threadId]!.draftDocument;
          const failedComposerMessageIds = get().chatThreads[threadId]!.failedComposerMessageIds;
          const expectedDraftRevision = get().chatThreads[threadId]!.snapshot?.thread.draftRevision;
          if (expectedDraftRevision === undefined) return;
          const snapshot = await window.hearth.chat.updateDraft({
            threadId,
            draft: value,
            document,
            expectedDraftRevision,
            failedComposerMessageIds,
          });
          applyChatSnapshot(snapshot);
          set((state) => {
            const current = state.chatThreads[threadId];
            if (
              !current ||
              !(
                (current.draft === value && current.draftDocument === document) ||
                (pending &&
                  current.pendingComposerSend?.messageId === pending.messageId &&
                  current.draft === '' &&
                  current.draftDocument === undefined)
              ) ||
              current.failedComposerMessageIds?.some(
                (id) => !failedComposerMessageIds?.includes(id),
              )
            )
              return state;
            return {
              chatThreads: {
                ...state.chatThreads,
                [threadId]: { ...current, draftDirty: false, error: undefined },
              },
            };
          });
        }
      } catch (reason) {
        if (get().chatThreads[threadId]?.mutation === 'send') {
          await refreshChatThread(threadId).catch(() => undefined);
          return;
        }
        set((state) => {
          const current = state.chatThreads[threadId];
          return current
            ? {
                chatThreads: {
                  ...state.chatThreads,
                  [threadId]: { ...current, error: errorMessage(reason) },
                },
              }
            : state;
        });
        throw reason;
      } finally {
        set((state) => {
          const current = state.chatThreads[threadId];
          return current
            ? {
                chatThreads: {
                  ...state.chatThreads,
                  [threadId]: { ...current, draftSaving: false },
                },
              }
            : state;
        });
        if (!get().chatThreads[threadId]?.draftDirty) {
          const trailingTimer = chatDraftTimers.get(threadId);
          if (trailingTimer !== undefined) globalThis.clearTimeout(trailingTimer);
          chatDraftTimers.delete(threadId);
        }
      }
    })();
    chatDraftFlushes.set(threadId, operation);
    // Register cleanup after caching: an empty/missing-revision draft may finish synchronously.
    void operation
      .finally(() => {
        if (chatDraftFlushes.get(threadId) === operation) chatDraftFlushes.delete(threadId);
      })
      .catch(() => undefined);
    return operation;
  };

  /** Hydrates lightweight Agent work state for every Chat Tab without loading its Timeline. */
  const hydrateChatThreadStates = async (session: WorkspaceSession): Promise<void> => {
    if (typeof window.hearth.chat?.getStates !== 'function') return;
    const threadIds = session.tabs.flatMap((tab) =>
      tab.kind === 'chat' && tab.status === 'ready' ? [tab.threadId] : [],
    );
    if (threadIds.length === 0) return;
    try {
      const threads = await window.hearth.chat.getStates({ threadIds });
      set((state) => {
        const chatThreads = { ...state.chatThreads };
        for (const thread of threads) {
          const current = chatThreads[thread.id];
          chatThreads[thread.id] = {
            ...current,
            draft:
              current?.draftDirty ||
              current?.mutation === 'send' ||
              isChatComposerSubmitting(current)
                ? current.draft
                : thread.draft,
            draftDocument:
              current?.draftDirty ||
              current?.mutation === 'send' ||
              isChatComposerSubmitting(current)
                ? current.draftDocument
                : thread.draftDocument,
            draftDirty: current?.draftDirty ?? false,
            draftSaving: current?.draftSaving ?? false,
            loading: current?.loading ?? false,
            status: thread.status,
            observedSequence: current?.observedSequence ?? 0,
          };
        }
        return { chatThreads };
      });
    } catch (reason) {
      set({ workspaceError: errorMessage(reason) });
    }
  };

  /** Synchronizes Agent navigation for initial loading, explicit retry, or Runtime replacement. */
  const refreshWorkspaceAgentSummaries = async (restart = false): Promise<void> => {
    const generation = ++workspaceAgentSummaryGeneration;
    set({ workspaceAgentSummariesLoading: get().workspaceAgentSummaries.length === 0 });
    try {
      await (restart ? agentNavigation.restart() : agentNavigation.refresh());
      const summaries = workspaceAgentNavigationSummaries(useAgentNavigation.getState().workspaces);
      if (generation !== workspaceAgentSummaryGeneration) return;
      set((state) => {
        const readIds = { ...state.agentCompletionReadIds };
        const visibility = readRendererVisibility();
        let readIdsChanged = false;
        for (const summary of summaries) {
          const key = workspaceAgentSummaryKey(summary);
          if (
            summary.completionId &&
            readIds[key] !== summary.completionId &&
            isAgentSummaryVisible(state, summary, visibility)
          ) {
            readIds[key] = summary.completionId ?? '';
            readIdsChanged = true;
          }
        }
        return {
          workspaceAgentSummaries: summaries,
          workspaceAgentSummariesLoading: false,
          workspaceAgentSummariesError: undefined,
          agentCompletionReadIds: readIdsChanged ? readIds : state.agentCompletionReadIds,
        };
      });
    } catch (reason) {
      if (generation !== workspaceAgentSummaryGeneration) return;
      set({
        workspaceAgentSummariesLoading: false,
        workspaceAgentSummariesError: errorMessage(reason),
      });
    }
  };

  /** Persists the optimistic application snapshot and accepts Runtime normalization. */
  const persistApplication = async (next: ApplicationSession): Promise<void> => {
    set({ application: next });
    try {
      const normalized = await window.hearth.updateApplicationSession(next);
      set({ application: normalized, workspaceError: undefined });
    } catch (reason) {
      set({ workspaceError: errorMessage(reason) });
    }
  };

  interface PendingWorkspaceWrite {
    generation: number;
    rendererGeneration: number;
    base?: WorkspaceSession;
    session: WorkspaceSession;
  }

  /** Applies the optimistic session immediately and identifies writes superseded in the same Workspace. */
  const beginWorkspaceWrite = (next: WorkspaceSession): PendingWorkspaceWrite => {
    const generation = (workspaceWriteGenerations.get(next.workspaceId) ?? 0) + 1;
    workspaceWriteGenerations.set(next.workspaceId, generation);
    const rendererGeneration = workspaceMutationGeneration;
    const base = get().workspaceSessions[next.workspaceId];
    cacheWorkspaceSession(next);
    return { generation, rendererGeneration, base, session: next };
  };

  /** Commits an already-queued optimistic write while ignoring superseded requests and responses. */
  const commitWorkspaceWrite = async (
    pending: PendingWorkspaceWrite,
    propagateErrors = false,
  ): Promise<void> => {
    const { generation, rendererGeneration, base } = pending;
    let session = pending.session;
    if (workspaceWriteGenerations.get(session.workspaceId) !== generation) return;
    const live = get().workspaceSessions[session.workspaceId];
    if (base && live && live !== session) {
      // Layout snapshots may wait behind version switches or resource mutations in this queue.
      // Preserve their committed identities while retaining the user's requested placement.
      for (const tab of session.tabs) {
        if (
          base.tabs.some((previous) => previous.id === tab.id) &&
          !live.tabs.some((current) => current.id === tab.id)
        )
          session = removeWorkspaceTab(session, tab.id) ?? session;
      }
      session = {
        ...session,
        tabs: session.tabs.map((tab) => {
          const current = live.tabs.find((current) => current.id === tab.id);
          return current && (current.kind === 'chat' || current.kind === 'terminal')
            ? current
            : tab;
        }),
      };
      for (const tab of live.tabs) {
        if (
          base.tabs.some((previous) => previous.id === tab.id) ||
          session.tabs.some((current) => current.id === tab.id)
        )
          continue;
        const placement = live.tabGroups.find((group) => group.tabIds.includes(tab.id));
        const group =
          session.tabGroups.find((group) => group.id === placement?.id) ??
          session.tabGroups.find((group) => group.id === session.focusedGroupId);
        if (live.sidebar.tabIds.includes(tab.id)) {
          session = {
            ...session,
            tabs: [...session.tabs, tab],
            sidebar: { ...session.sidebar, tabIds: [...session.sidebar.tabIds, tab.id] },
          };
        } else if (group) {
          session = {
            ...session,
            tabs: [...session.tabs, tab],
            tabGroups: session.tabGroups.map((current) =>
              current.id === group.id
                ? {
                    ...current,
                    tabIds: [...current.tabIds, tab.id],
                    ...(placement?.previewTabId === tab.id && !current.previewTabId
                      ? { previewTabId: tab.id }
                      : {}),
                  }
                : current,
            ),
          };
        }
      }
      cacheWorkspaceSession(session);
    }
    try {
      const normalized = await window.hearth.updateWorkspaceSession(session);
      if (workspaceWriteGenerations.get(session.workspaceId) !== generation) return;
      const current = get().workspaceSessions[session.workspaceId];
      if (!current || !workspaceSessionsEqual(current, normalized))
        cacheWorkspaceSession(normalized);
      set({ workspaceError: undefined });
    } catch (reason) {
      if (workspaceMutationGeneration === rendererGeneration)
        set({ workspaceError: errorMessage(reason) });
      if (propagateErrors) throw reason;
    }
  };

  /** Persists one optimistic Workspace mutation through its per-Workspace serialization queue. */
  const persistWorkspace = async (next: WorkspaceSession): Promise<void> => {
    const pending = beginWorkspaceWrite(next);
    await enqueueWorkspaceMutation(next.workspaceId, () => commitWorkspaceWrite(pending));
  };

  /** Rebases a background mutation on the latest authoritative Workspace inside its write queue. */
  const mutateWorkspace = async (
    workspaceId: WorkspaceId,
    mutation: (session: WorkspaceSession) => WorkspaceSession | undefined,
    options?: { propagateErrors?: boolean },
  ): Promise<void> => {
    await enqueueWorkspaceMutation(workspaceId, async () => {
      const fetched =
        get().workspaceSessions[workspaceId] ??
        (await window.hearth.getWorkspaceSession(workspaceId));
      const base = get().workspaceSessions[workspaceId] ?? fetched;
      const next = mutation(base);
      if (next) await commitWorkspaceWrite(beginWorkspaceWrite(next), options?.propagateErrors);
    });
  };

  /** Releases Renderer-only state owned by a preview Tab that has been replaced. */
  const releaseReplacedPreviewState = (tab: WorkspaceSession['tabs'][number] | undefined): void => {
    if (!tab) return;
    const tabId = tab.id;
    if (get().workspaceSession?.tabs.some((candidate) => candidate.id === tabId)) return;
    const chatThreadId =
      tab.kind === 'chat' && 'threadId' in tab && typeof tab.threadId === 'string'
        ? ThreadIdSchema.parse(tab.threadId)
        : undefined;
    const autoSaveTimer = autoSaveTimers.get(tabId);
    if (autoSaveTimer !== undefined) globalThis.clearTimeout(autoSaveTimer);
    autoSaveTimers.delete(tabId);
    releasePendingExternalFileAccess(tabId);
    deleteDiffDisplayState(tabId);
    set((state) => {
      const fileWorkingCopies = { ...state.fileWorkingCopies };
      delete fileWorkingCopies[tabId];
      const fileNavigationTargets = { ...state.fileNavigationTargets };
      delete fileNavigationTargets[tabId];
      if (!chatThreadId) return { fileWorkingCopies, fileNavigationTargets };
      const chatScrollByThread = { ...state.chatScrollByThread };
      delete chatScrollByThread[chatThreadId];
      return { fileWorkingCopies, fileNavigationTargets, chatScrollByThread };
    });
    if (chatThreadId) retainChatThread(chatThreadId);
  };

  /** Returns the replaceable Tab currently owned by one main Group. */
  const previewTabForGroup = (
    session: WorkspaceSession,
    groupId: WorkspaceTabGroupId,
  ): WorkspaceSession['tabs'][number] | undefined => {
    const tabId = session.tabGroups.find((group) => group.id === groupId)?.previewTabId;
    return tabId ? session.tabs.find((tab) => tab.id === tabId) : undefined;
  };

  /** Activates the requested Workspace, defaulting to the main Workspace for local mutations. */
  const activateAddedProject = async (
    result: ProjectWithWorkspaces,
    workspaceId?: WorkspaceId,
  ): Promise<ProjectWithWorkspaces> => {
    markProjectMutation(result.project.id);
    set({ projects: await window.hearth.listProjects() });
    const workspace = workspaceId
      ? result.workspaces.find((item) => item.id === workspaceId)
      : (result.workspaces.find((item) => item.isMainWorktree) ?? result.workspaces[0]);
    if (workspace) await get().selectWorkspace(workspace);
    set({ workspaceError: undefined });
    return result;
  };

  /** Applies a patch to the durable Workspace sidebar snapshot. */
  const updateWorkspaceSidebar = async (
    patch: Partial<WorkspaceSession['sidebar']>,
  ): Promise<void> => {
    const session = get().workspaceSession;
    if (!session) return;
    const changed = (Object.keys(patch) as Array<keyof WorkspaceSession['sidebar']>).some(
      (key) => !Object.is(session.sidebar[key], patch[key]),
    );
    if (!changed) return;
    await persistWorkspace({
      ...session,
      sidebar: { ...session.sidebar, ...patch },
      updatedAt: new Date().toISOString(),
    });
  };

  /** Persists recoverable drafts for one Workspace without requiring it to remain active. */
  const persistWorkingCopyDrafts = async (
    workspaceId: WorkspaceId,
    options?: { propagateErrors?: boolean },
  ): Promise<void> => {
    await mutateWorkspace(
      workspaceId,
      (session) => {
        const copies = get().fileWorkingCopies;
        let changed = false;
        const tabs = session.tabs.map((tab) => {
          const copy = copies[tab.id];
          if (!copy || copy.workspaceId !== workspaceId) return tab;
          const dirtyDraftContent = copy.content !== copy.savedContent ? copy.content : undefined;
          if (tab.kind === 'file' && tab.status === 'ready') {
            if (
              tab.dirtyDraftContent === dirtyDraftContent &&
              JSON.stringify(tab.diskBaseline) === JSON.stringify(copy.diskBaseline)
            )
              return tab;
            changed = true;
            return {
              ...tab,
              dirtyDraftContent,
              diskBaseline: copy.diskBaseline,
            };
          }
          return tab;
        });
        return changed ? { ...session, tabs, updatedAt: new Date().toISOString() } : undefined;
      },
      options,
    );
  };

  /** Removes recoverable draft payloads after an explicit application-wide discard. */
  const discardWorkingCopyDrafts = async (workspaceId: WorkspaceId): Promise<void> => {
    await mutateWorkspace(
      workspaceId,
      (session) => {
        let changed = false;
        const tabs = session.tabs.map((tab) => {
          if (
            tab.kind === 'file' &&
            tab.status === 'ready' &&
            tab.dirtyDraftContent !== undefined
          ) {
            changed = true;
            return { ...tab, dirtyDraftContent: undefined };
          }
          return tab;
        });
        return changed ? { ...session, tabs, updatedAt: new Date().toISOString() } : undefined;
      },
      { propagateErrors: true },
    );
  };

  /** Merges durable draft references with newer live buffers without transferring inactive content. */
  const collectDirtyWorkingCopies = async (): Promise<WorkspaceDirtyDraftRef[]> => {
    const refs = new Map<string, WorkspaceDirtyDraftRef>();
    const persisted = await window.hearth.listDirtyWorkspaceDrafts();
    for (const ref of persisted) refs.set(`${ref.workspaceId}\0${ref.tabId}`, ref);
    for (const [tabId, copy] of Object.entries(get().fileWorkingCopies)) {
      const key = `${copy.workspaceId}\0${tabId}`;
      if (copy.content === copy.savedContent) {
        refs.delete(key);
        continue;
      }
      refs.set(key, {
        workspaceId: copy.workspaceId,
        tabId,
        owner: copy.owner,
        relativePath: copy.relativePath,
        diskBaseline: copy.diskBaseline,
      });
    }
    return [...refs.values()];
  };

  /** Activates the first failed draft so its existing conflict surface can resolve the close blocker. */
  const revealDirtyWorkingCopy = async (ref: WorkspaceDirtyDraftRef): Promise<void> => {
    const session = await window.hearth.getWorkspaceSession(ref.workspaceId);
    const nextSession =
      session.activeTabId === ref.tabId
        ? session
        : await window.hearth.updateWorkspaceSession(activateWorkspaceTab(session, ref.tabId));
    set((state) => ({
      workspaceSessions: { ...state.workspaceSessions, [nextSession.workspaceId]: nextSession },
      selectedWorkspaceSessionId: nextSession.workspaceId,
    }));
    const application = get().application;
    if (!application || application.currentWorkspaceId === ref.workspaceId) return;
    const projectId =
      get().projects.find((entry) =>
        entry.workspaces.some((workspace) => workspace.id === ref.workspaceId),
      )?.project.id ?? application.currentProjectId;
    await persistApplication({
      ...application,
      currentProjectId: projectId,
      currentWorkspaceId: ref.workspaceId,
      currentView: 'workspace',
      updatedAt: new Date().toISOString(),
    });
  };

  /** Completes only the currently active application-close request. */
  const finishApplicationCloseRequest = (requestId: number, proceed: boolean): void => {
    if (get().applicationCloseRequest?.requestId !== requestId) return;
    set({
      applicationCloseConfirmation: false,
      applicationCloseRequest: undefined,
    });
    window.hearth.lifecycle.respondToClose(requestId, proceed);
  };

  /** Schedules the current revision according to the selected Auto Save policy. */
  const scheduleAutoSave = (tabId: string): void => {
    const existing = autoSaveTimers.get(tabId);
    if (existing !== undefined) globalThis.clearTimeout(existing);
    autoSaveTimers.delete(tabId);
    if (get().autoSaveMode !== 'after-delay') return;
    const timer = globalThis.setTimeout(() => {
      autoSaveTimers.delete(tabId);
      void get().saveFileTab(tabId);
    }, get().autoSaveDelayMs);
    autoSaveTimers.set(tabId, timer);
  };

  /** Coalesces crash-recovery draft persistence per Workspace. */
  const scheduleWorkingCopyDraftPersistence = (workspaceId: WorkspaceId): void => {
    if (
      typeof window === 'undefined' ||
      typeof window.hearth?.updateWorkspaceSession !== 'function'
    )
      return;
    const existing = workingCopyDraftTimers.get(workspaceId);
    if (existing !== undefined) globalThis.clearTimeout(existing);
    const timer = globalThis.setTimeout(() => {
      workingCopyDraftTimers.delete(workspaceId);
      if (
        typeof window !== 'undefined' &&
        typeof window.hearth?.updateWorkspaceSession === 'function'
      ) {
        void persistWorkingCopyDrafts(workspaceId);
      }
    }, 400);
    workingCopyDraftTimers.set(workspaceId, timer);
  };

  /** Returns a closing resource before React disposes its editor and native DOM bindings. */
  const dockClosingTab = async (workspaceId: WorkspaceId, tabId: string) => {
    const api = window.hearth.detachedTabs;
    if (!api?.list) return;
    if (!(await api.list()).some((tab) => tab.workspaceId === workspaceId && tab.tabId === tabId))
      return;
    const tab = get().workspaceSessions[workspaceId]?.tabs.find((tab) => tab.id === tabId);
    if (tab?.kind === 'chat' && tab.status === 'ready') {
      await chatEditDraftFlushers.get(tab.threadId)?.();
      await chatEditDraftWrites.get(tab.threadId);
      await flushChatDraft(tab.threadId);
    }
    await api.restore({ workspaceId, tabId }, false);
  };

  return deriveSession({
    projects: [],
    application: undefined,
    workspaceSessions: {},
    selectedWorkspaceSessionId: undefined,
    pendingTabClosures: {},
    closedTerminalViewKeys: {},
    workspaceLoading: true,
    projectsRefreshing: false,
    workspaceError: undefined,
    terminalCloseConfirmation: undefined,
    chatCloseConfirmation: undefined,
    fileCloseConfirmation: undefined,
    applicationCloseConfirmation: false,
    applicationCloseRequest: undefined,
    fileWorkingCopies: {},
    fileNavigationTargets: {},
    terminalSessions: {},
    agentCompletionReadIds: readAgentCompletionReadIds(),
    workspaceAgentSummaries: [],
    workspaceAgentSummariesLoading: false,
    workspaceAgentSummariesError: undefined,
    scriptsByProject: {},
    scriptRuns: [],
    chatThreads: {},
    chatScrollByThread: {},

    applyTerminalEvent(event) {
      if (event.type === 'terminal.runtimeLost') {
        get().resetTerminalSessions();
        return;
      }
      if (event.type !== 'terminal.sessionChanged') return;
      set((state) => ({
        terminalSessions: { ...state.terminalSessions, [event.session.id]: event.session },
      }));
    },

    applyScriptRunsChanged(event) {
      set((state) => ({
        scriptRuns: [
          ...state.scriptRuns.filter((run) => {
            const project = state.projects.find((entry) => entry.project.id === run.projectId);
            const workspace = project?.workspaces.find((entry) => entry.id === run.workspaceId);
            const host = project?.hostBindings?.find(
              (entry) => entry.id === workspace?.bindingId,
            )?.host;
            return event.host?.kind === 'ssh'
              ? host?.kind !== 'ssh' || host.connectionProfileId !== event.host.connectionProfileId
              : host?.kind === 'ssh';
          }),
          ...event.runs,
        ],
      }));
    },

    resetScriptRuns() {
      set({ scriptRuns: [] });
    },

    async loadScripts(projectId) {
      const scripts = await window.hearth.scripts.list(projectId);
      set((state) => ({
        scriptsByProject: { ...state.scriptsByProject, [projectId]: scripts },
      }));
    },

    async createScript(input) {
      const script = await window.hearth.scripts.create(input);
      set((state) => ({
        scriptsByProject: {
          ...state.scriptsByProject,
          [script.projectId]: [...(state.scriptsByProject[script.projectId] ?? []), script],
        },
      }));
      return script;
    },

    async createScripts(input) {
      const result = await window.hearth.scripts.createMany(input);
      set((state) => {
        const existing = state.scriptsByProject[input.projectId] ?? [];
        return {
          scriptsByProject: {
            ...state.scriptsByProject,
            [input.projectId]: [
              ...existing,
              ...result.created.filter(
                (script) => !existing.some((saved) => saved.id === script.id),
              ),
            ],
          },
        };
      });
      return result;
    },

    async updateScript(input) {
      const script = await window.hearth.scripts.update(input);
      set((state) => ({
        scriptsByProject: {
          ...state.scriptsByProject,
          [script.projectId]: (state.scriptsByProject[script.projectId] ?? []).map((candidate) =>
            candidate.id === script.id ? script : candidate,
          ),
        },
      }));
      return script;
    },

    async deleteScript(scriptId, projectId) {
      const result = await window.hearth.scripts.delete(scriptId);
      if (!result.removed) return;
      set((state) => ({
        scriptsByProject: {
          ...state.scriptsByProject,
          [projectId]: (state.scriptsByProject[projectId] ?? []).filter(
            (script) => script.id !== scriptId,
          ),
        },
      }));
    },

    async runScript(scriptId, requestedGroupId, requestedWorkspaceId) {
      const session = requestedWorkspaceId
        ? get().workspaceSessions[requestedWorkspaceId]
        : get().workspaceSession;
      if (!session) return;
      const groupId = session.tabGroups.some((group) => group.id === requestedGroupId)
        ? requestedGroupId!
        : session.focusedGroupId;
      let existingTabId: TerminalTabId | undefined;
      await enqueueWorkspaceMutation(session.workspaceId, async () => {
        const result = await window.hearth.scripts.run({
          scriptId,
          workspaceId: session.workspaceId,
          targetGroupId: groupId,
        });
        set((state) => ({
          workspaceSessions: {
            ...state.workspaceSessions,
            [result.workspaceSession.workspaceId]: result.workspaceSession,
          },
          scriptRuns: [...state.scriptRuns.filter((run) => run.id !== result.run.id), result.run],
          ...(state.selectedWorkspaceSessionId === session.workspaceId
            ? { workspaceError: undefined }
            : {}),
        }));
        if (result.disposition === 'existing') existingTabId = result.run.tabId;
      });
      if (existingTabId && get().workspaceSession?.workspaceId === session.workspaceId)
        await get().activateTab(existingTabId);
    },

    stopScript(scriptId, workspaceId) {
      return window.hearth.scripts.stop(scriptId, workspaceId);
    },

    async loadTerminalSessions() {
      const generation = ++terminalSessionLoadGeneration;
      const baseline = get().terminalSessions;
      const result = await window.hearth.terminal.list({});
      if (generation !== terminalSessionLoadGeneration) return;
      set((state) => {
        if (generation !== terminalSessionLoadGeneration) return state;
        const terminalSessions = mergeLoadedTerminalSessions(
          result.sessions,
          baseline,
          state.terminalSessions,
        );
        return { terminalSessions };
      });
    },

    resetTerminalSessions() {
      terminalSessionLoadGeneration += 1;
      set({ terminalSessions: {} });
    },

    clearVisibleAgentUnread() {
      const visibility = readRendererVisibility();
      set((state) => {
        let readIds: Record<string, string> | undefined;
        for (const summary of state.workspaceAgentSummaries) {
          if (!summary.completionId || !isAgentSummaryVisible(state, summary, visibility)) continue;
          const key = workspaceAgentSummaryKey(summary);
          if (state.agentCompletionReadIds[key] === summary.completionId) continue;
          readIds ??= { ...state.agentCompletionReadIds };
          readIds[key] = summary.completionId;
        }
        if (!readIds) return state;
        return { agentCompletionReadIds: readIds };
      });
    },

    loadWorkspaceAgentSummaries: refreshWorkspaceAgentSummaries,
    restartWorkspaceAgentSummaries: () => refreshWorkspaceAgentSummaries(true),

    applyChatUpdated(event) {
      event = shareChatText(event);
      let appendMismatch = false;
      set((state) => {
        const current = state.chatThreads[event.threadId];
        if (event.sequence <= (current?.observedSequence ?? 0)) return state;
        const snapshot = current?.snapshot;
        const upsert = <T extends { id: string }>(
          items: readonly T[],
          changes: readonly T[] | undefined,
          removed?: readonly string[],
        ): T[] => {
          if (!changes?.length && !removed?.length) return items as T[];
          const byId = new Map(changes?.map((item) => [item.id, item]));
          const removedIds = new Set(removed);
          const merged: T[] = [];
          for (const item of items) {
            if (removedIds.has(item.id)) continue;
            merged.push(byId.get(item.id) ?? item);
            byId.delete(item.id);
          }
          merged.push(...byId.values());
          return merged;
        };
        let messages = snapshot
          ? upsert(snapshot.messages, event.messages, event.removedMessageIds)
          : [];
        if (event.messageAppends?.length) {
          const appends = new Map(event.messageAppends.map((append) => [append.messageId, append]));
          appendMismatch =
            !snapshot ||
            snapshot.snapshotSequence !== event.baseSequence ||
            current?.requiredSnapshotSequence !== undefined ||
            appends.size !== event.messageAppends.length ||
            event.messageAppends.some(
              (append) =>
                !messages.some(
                  (message) =>
                    message.id === append.messageId &&
                    message.status === 'streaming' &&
                    message.content.length === append.contentLength,
                ),
            );
          if (!appendMismatch)
            messages = messages.map((message) => {
              const append = appends.get(message.id);
              return append
                ? {
                    ...message,
                    content: message.content + append.text,
                    updatedAt: append.updatedAt,
                    lastContentAt: append.lastContentAt ?? message.lastContentAt,
                  }
                : message;
            });
        }
        const dispatched = dispatchedQueueMessage(snapshot, messages);
        const activities = snapshot
          ? upsert(snapshot.activities, event.activities, event.removedActivityIds)
          : [];
        const requiresSnapshot =
          event.invalidate ||
          appendMismatch ||
          !snapshot ||
          current?.requiredSnapshotSequence !== undefined;
        const nextSnapshot = snapshot
          ? {
              ...snapshot,
              snapshotSequence: requiresSnapshot ? snapshot.snapshotSequence : event.sequence,
              thread: event.thread,
              messages,
              activities,
              agents: upsert(snapshot.agents ?? [], event.agents),
              activePlan: event.thread.pendingPlanRequest
                ? event.activePlan === undefined
                  ? snapshot.thread.pendingPlanRequest?.id === event.thread.pendingPlanRequest.id
                    ? snapshot.activePlan
                    : undefined
                  : (event.activePlan ?? undefined)
                : undefined,
              pendingInteractions:
                activities === snapshot.activities
                  ? snapshot.pendingInteractions
                  : activities.filter(
                      (activity) =>
                        (activity.kind === 'approval' || activity.kind === 'user-input') &&
                        (activity.status === 'pending' || activity.status === 'running'),
                    ),
            }
          : undefined;
        return {
          ...(dispatched
            ? {
                chatScrollByThread: {
                  ...state.chatScrollByThread,
                  [event.threadId]: {
                    followOutput: true,
                    anchorId: `message:${dispatched.id}`,
                    anchorOffset: -24,
                  },
                },
              }
            : {}),
          chatThreads: {
            ...state.chatThreads,
            [event.threadId]: {
              ...current,
              dismissedPlanMessageId:
                current?.dismissedPlanMessageId &&
                event.thread.pendingPlanRequest?.messageId === current.dismissedPlanMessageId &&
                event.thread.pendingPlanRequest.id ===
                  current.snapshot?.thread.pendingPlanRequest?.id &&
                !event.thread.dismissedPlanMessageIds?.includes(current.dismissedPlanMessageId)
                  ? current.dismissedPlanMessageId
                  : undefined,
              snapshot: nextSnapshot,
              failedComposerMessageIds: mergeFailedComposerMessageIds(
                current?.failedComposerMessageIds,
                event.thread.failedComposerMessageIds,
              ),
              draft:
                current?.draftDirty ||
                current?.mutation === 'send' ||
                isChatComposerSubmitting(current)
                  ? current.draft
                  : event.thread.draft,
              draftDocument:
                current?.draftDirty ||
                current?.mutation === 'send' ||
                isChatComposerSubmitting(current)
                  ? current.draftDocument
                  : event.thread.draftDocument,
              draftDirty: current?.draftDirty ?? false,
              draftSaving: current?.draftSaving ?? false,
              loading: current?.loading ?? false,
              status: event.thread.status,
              sendStartedAt:
                event.thread.status === 'running'
                  ? (dispatched?.createdAt ?? current?.sendStartedAt)
                  : undefined,
              sendAnchorMessageId: dispatched?.id ?? current?.sendAnchorMessageId,
              observedSequence: event.sequence,
              requiredSnapshotSequence: requiresSnapshot
                ? Math.max(current?.requiredSnapshotSequence ?? 0, event.sequence)
                : undefined,
              optimisticMessage:
                current?.optimisticMessage &&
                !event.messages?.some(({ id }) => id === current.optimisticMessage?.id)
                  ? current.optimisticMessage
                  : undefined,
            },
          },
        };
      });
      reconcileComposerSubmissions(event.threadId);
      reconcilePlanSubmissions();
      if ((event.invalidate || appendMismatch) && get().chatThreads[event.threadId]?.snapshot)
        void refreshChatThread(event.threadId).catch(() => undefined);
    },

    invalidateWorkspaceChatSnapshots(workspaceId) {
      const threadIds = Object.entries(get().chatThreads)
        .filter(([, current]) => current.snapshot?.thread.workspaceId === workspaceId)
        .map(([id]) => id as ThreadId);
      if (!threadIds.length) return;
      set((state) => {
        const chatThreads = { ...state.chatThreads };
        for (const threadId of threadIds) {
          const current = chatThreads[threadId]!;
          chatThreads[threadId] = {
            ...current,
            requiredSnapshotSequence: current.observedSequence,
          };
        }
        return { chatThreads };
      });
      for (const threadId of threadIds) {
        // An older in-flight read cannot satisfy recovery after a lost event stream.
        void Promise.resolve(chatRefreshes.get(threadId))
          .catch(() => undefined)
          .then(() => {
            if (get().chatThreads[threadId]?.snapshot?.thread.workspaceId === workspaceId)
              return refreshChatThread(threadId);
          })
          .catch(() => undefined);
      }
    },

    restartChatSnapshots() {
      chatSnapshotGeneration++;
      chatRefreshes.clear();
      set((state) => ({
        chatThreads: Object.fromEntries(
          Object.entries(state.chatThreads).map(([id, current]) => [
            id,
            { ...current, requiredSnapshotSequence: current.observedSequence, loading: false },
          ]),
        ),
      }));
      for (const threadId of chatSnapshotConsumers.keys())
        void refreshChatThread(threadId).catch(() => undefined);
    },

    /** Reopens the existing native conversation without sending another user message. */
    async retryChatSession(threadId) {
      const current = get().chatThreads[threadId];
      if (!current || current.mutation) return;
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: { ...state.chatThreads[threadId]!, mutation: 'retry', error: undefined },
        },
      }));
      try {
        const result = await window.hearth.chat.action(threadId, { action: 'session.retry' });
        applyChatSnapshot(await window.hearth.chat.getThread(threadId));
        if (result.action === 'session.retry' && result.status === 'blocked') return;
      } catch (reason) {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: { ...state.chatThreads[threadId]!, error: errorMessage(reason) },
          },
        }));
      } finally {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: { ...state.chatThreads[threadId]!, mutation: undefined },
          },
        }));
      }
    },

    collectChatSnapshots,
    acquireChatSnapshot(threadId) {
      resumeChatThread(threadId);
      chatSnapshotConsumers.set(threadId, (chatSnapshotConsumers.get(threadId) ?? 0) + 1);
      let released = false;
      return () => {
        if (released) return;
        released = true;
        const remaining = (chatSnapshotConsumers.get(threadId) ?? 1) - 1;
        if (remaining > 0) chatSnapshotConsumers.set(threadId, remaining);
        else {
          chatSnapshotConsumers.delete(threadId);
          retainChatThread(threadId);
        }
      };
    },

    async loadChatThread(threadId) {
      resumeChatThread(threadId);
      const current = get().chatThreads[threadId];
      if (current?.snapshot && current.requiredSnapshotSequence === undefined && !current.error)
        return;
      await refreshChatThread(threadId, true).catch(() => undefined);
    },

    /** Checks native ownership without starting or resuming the conversation. */
    async inspectChatSessionAccess(threadId) {
      const pending = chatSessionAccessInspections.get(threadId);
      if (pending) return pending;
      set((state) =>
        state.chatThreads[threadId]
          ? {
              chatThreads: {
                ...state.chatThreads,
                [threadId]: { ...state.chatThreads[threadId]!, sessionAccessInspecting: true },
              },
            }
          : state,
      );
      let operation!: Promise<void>;
      operation = window.hearth.chat
        .inspectSessionAccess(threadId)
        .then((sessionAccess) =>
          set((state) =>
            state.chatThreads[threadId]
              ? {
                  chatThreads: {
                    ...state.chatThreads,
                    [threadId]: { ...state.chatThreads[threadId]!, sessionAccess },
                  },
                }
              : state,
          ),
        )
        .catch(() =>
          set((state) =>
            state.chatThreads[threadId]
              ? {
                  chatThreads: {
                    ...state.chatThreads,
                    [threadId]: {
                      ...state.chatThreads[threadId]!,
                      sessionAccess: state.chatThreads[threadId]!.sessionAccess ?? {
                        status: 'unknown',
                        checkedAt: new Date().toISOString(),
                      },
                    },
                  },
                }
              : state,
          ),
        )
        .finally(() => {
          set((state) =>
            state.chatThreads[threadId]
              ? {
                  chatThreads: {
                    ...state.chatThreads,
                    [threadId]: { ...state.chatThreads[threadId]!, sessionAccessInspecting: false },
                  },
                }
              : state,
          );
          if (chatSessionAccessInspections.get(threadId) === operation)
            chatSessionAccessInspections.delete(threadId);
        });
      chatSessionAccessInspections.set(threadId, operation);
      return operation;
    },

    async loadEarlierChatTurns(threadId) {
      const current = get().chatThreads[threadId];
      const activityCursor = current?.snapshot?.page?.beforeActivityCursor;
      const cursor = current?.snapshot?.page?.beforeCursor;
      if (!current?.snapshot || (!cursor && !activityCursor) || current.loading) return;
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: { ...state.chatThreads[threadId]!, loading: true },
        },
      }));
      try {
        const page = shareChatText(
          await window.hearth.chat.getThread(
            threadId,
            activityCursor
              ? (current.snapshot.page?.activityPageBeforeCursor ?? undefined)
              : (cursor ?? undefined),
            activityCursor ?? undefined,
          ),
        );
        set((state) => {
          const latest = state.chatThreads[threadId];
          if (!latest?.snapshot) return state;
          const failedComposerMessageIds = mergeFailedComposerMessageIds(
            latest.failedComposerMessageIds,
            page.thread.failedComposerMessageIds,
          );
          const hidden = new Set(failedComposerMessageIds);
          const messageIds = new Set(latest.snapshot.messages.map(({ id }) => id));
          const activityIds = new Set(latest.snapshot.activities.map(({ id }) => id));
          return {
            chatThreads: {
              ...state.chatThreads,
              [threadId]: {
                ...latest,
                loading: false,
                failedComposerMessageIds,
                snapshot: {
                  ...latest.snapshot,
                  versions: [
                    ...new Map(
                      [...(latest.snapshot.versions ?? []), ...(page.versions ?? [])].map(
                        (version) => [version.messageKey, version],
                      ),
                    ).values(),
                  ],
                  thread:
                    latest.snapshot.snapshotSequence >= page.snapshotSequence
                      ? latest.snapshot.thread
                      : page.thread,
                  messages: [
                    ...page.messages.filter(({ id }) => !messageIds.has(id) && !hidden.has(id)),
                    ...latest.snapshot.messages.filter(({ id }) => !hidden.has(id)),
                  ],
                  activities: [
                    ...page.activities.filter(({ id }) => !activityIds.has(id)),
                    ...latest.snapshot.activities,
                  ],
                  page: page.page,
                },
              },
            },
          };
        });
      } catch (reason) {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: {
              ...state.chatThreads[threadId]!,
              loading: false,
              error: errorMessage(reason),
            },
          },
        }));
      }
    },

    async configureChatThread(threadId, requestedUpdate) {
      const current = get().chatThreads[threadId];
      if (!current?.snapshot || (current.mutation && current.mutation !== 'configuration')) return;

      const thread = current.snapshot.thread;
      const existingDesired = chatDesiredConfigurations.get(threadId);
      const providerInstanceId = existingDesired?.providerInstanceId ?? thread.providerInstanceId;
      const modelId = existingDesired?.modelId ?? thread.modelId;
      let restoredUpdate = requestedUpdate;
      const selectionSequence =
        requestedUpdate.field !== 'interactionMode' && requestedUpdate.field !== 'providerAccount'
          ? beginChatSelection()
          : undefined;
      if (requestedUpdate.field === 'provider' || requestedUpdate.field === 'model') {
        const entries = get().workspaceProviderEntries[thread.workspaceId] ?? get().providerEntries;
        const entry = entries.find(
          ({ config }) => config.instanceId === requestedUpdate.selection.instanceId,
        );
        if (entry) {
          const restored = restoreChatSelection(requestedUpdate.selection, entry);
          restoredUpdate = {
            ...requestedUpdate,
            selection: restored.selection,
            ...(requestedUpdate.field === 'provider'
              ? {
                  runtimeMode: restored.runtimeMode,
                  autoAcceptPermissions: restored.autoAcceptPermissions,
                }
              : {}),
          };
        }
      }
      const update = restoredUpdate;
      const changesModelSelection =
        update.field === 'provider' ||
        update.field === 'model' ||
        update.field === 'effort' ||
        update.field === 'fastMode' ||
        update.field === 'reasoningAuto' ||
        update.field === 'variant';
      if ((!providerInstanceId || !modelId) && !changesModelSelection) return;

      /** Represents the complete desired configuration so queued updates cannot revert earlier choices. */
      const nextProviderInstanceId = changesModelSelection
        ? update.selection.instanceId
        : providerInstanceId!;
      const desired = {
        providerInstanceId: nextProviderInstanceId,
        // Accounts belong to one Provider instance, so switching instances clears the choice.
        providerAccountId:
          update.field === 'providerAccount'
            ? update.value
            : nextProviderInstanceId !== providerInstanceId
              ? undefined
              : existingDesired
                ? existingDesired.providerAccountId
                : thread.providerAccountId,
        modelId: changesModelSelection ? update.selection.model : modelId!,
        modelOptions: changesModelSelection
          ? (update.selection.options ?? {})
          : (existingDesired?.modelOptions ?? thread.modelOptions),
        runtimeMode:
          update.field === 'runtimeMode'
            ? update.value
            : changesModelSelection
              ? (update.runtimeMode ?? existingDesired?.runtimeMode ?? thread.runtimeMode)
              : (existingDesired?.runtimeMode ?? thread.runtimeMode),
        interactionMode:
          update.field === 'interactionMode'
            ? update.value
            : changesModelSelection
              ? (update.interactionMode ??
                existingDesired?.interactionMode ??
                thread.interactionMode)
              : (existingDesired?.interactionMode ?? thread.interactionMode),
        autoAcceptPermissions:
          update.field === 'autoAcceptPermissions'
            ? update.value
            : changesModelSelection
              ? (update.autoAcceptPermissions ??
                existingDesired?.autoAcceptPermissions ??
                thread.autoAcceptPermissions)
              : (existingDesired?.autoAcceptPermissions ?? thread.autoAcceptPermissions),
      };
      chatDesiredConfigurations.set(threadId, desired);

      const counts =
        chatConfigurationPendingCounts.get(threadId) ?? new Map<ChatConfigurationField, number>();
      counts.set(update.field, (counts.get(update.field) ?? 0) + 1);
      chatConfigurationPendingCounts.set(threadId, counts);
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...state.chatThreads[threadId]!,
            mutation: 'configuration',
            configurationPendingFields: [...counts.keys()],
            error: undefined,
          },
        },
      }));

      /** Serializes configuration writes so later selections include earlier desired fields. */
      const previous = chatConfigurationQueues.get(threadId) ?? Promise.resolve();
      let operation!: Promise<void>;
      operation = previous
        .catch(() => undefined)
        .then(async () => {
          const latest = get().chatThreads[threadId]?.snapshot;
          if (!latest) return;
          try {
            const snapshot = await window.hearth.chat.updateConfiguration({ threadId, ...desired });
            applyChatSnapshot(snapshot);
            if (selectionSequence !== undefined)
              rememberChatSelection(snapshot.thread, selectionSequence);
          } catch (reason) {
            set((state) => ({
              chatThreads: {
                ...state.chatThreads,
                [threadId]: { ...state.chatThreads[threadId]!, error: errorMessage(reason) },
              },
            }));
            await refreshChatThread(threadId).catch(() => undefined);
          }
        })
        .finally(() => {
          const pendingCounts = chatConfigurationPendingCounts.get(threadId);
          const nextCount = (pendingCounts?.get(update.field) ?? 1) - 1;
          if (nextCount > 0) pendingCounts?.set(update.field, nextCount);
          else pendingCounts?.delete(update.field);
          if (pendingCounts?.size === 0) chatConfigurationPendingCounts.delete(threadId);

          const pendingFields = pendingCounts ? [...pendingCounts.keys()] : [];
          set((state) => ({
            chatThreads: {
              ...state.chatThreads,
              [threadId]: {
                ...state.chatThreads[threadId]!,
                mutation: pendingFields.length > 0 ? 'configuration' : undefined,
                configurationPendingFields: pendingFields.length > 0 ? pendingFields : undefined,
              },
            },
          }));
          if (chatConfigurationQueues.get(threadId) === operation) {
            chatConfigurationQueues.delete(threadId);
            chatDesiredConfigurations.delete(threadId);
          }
        });
      chatConfigurationQueues.set(threadId, operation);
      await operation;
    },

    setChatDraft(threadId, draft, document) {
      if (
        get().chatThreads[threadId]?.mutation === 'move' ||
        get().chatThreads[threadId]?.mutation === 'send' ||
        isChatComposerSubmitting(get().chatThreads[threadId])
      )
        return;
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...state.chatThreads[threadId],
            draft,
            draftDocument: document ?? state.chatThreads[threadId]?.draftDocument,
            draftDirty: true,
            draftSaving: state.chatThreads[threadId]?.draftSaving ?? false,
            loading: state.chatThreads[threadId]?.loading ?? false,
            observedSequence: state.chatThreads[threadId]?.observedSequence ?? 0,
          },
        },
      }));
      const composer = get().chatThreads[threadId];
      if (
        composer &&
        (composer.draft.trim() ||
          composer.draftDocument?.images.length ||
          composer.draftDocument?.files?.length ||
          composer.draftDocument?.contexts.length)
      ) {
        const workspaceId = composer.snapshot?.thread.workspaceId;
        const session = workspaceId ? get().workspaceSessions[workspaceId] : undefined;
        const tabId = session?.tabs.find(
          (tab) => tab.kind === 'chat' && tab.threadId === threadId,
        )?.id;
        if (tabId && workspaceId)
          void mutateWorkspace(workspaceId, (session) => pinWorkspaceTab(session, tabId));
      }
      scheduleChatDraftSave(threadId);
    },

    flushChatDraft,

    async flushAllChatDrafts() {
      if (chatContextMutations.size) await Promise.all([...chatContextMutations]);
      await Promise.all([...chatEditAttachmentImports.values()]);
      await Promise.all([...chatEditDraftFlushers.values()].map((flush) => flush()));
      await Promise.all([...chatEditDraftWrites.values()]);
      for (const [id, current] of Object.entries(get().chatThreads)) {
        const pending = current.pendingComposerSend;
        if (pending?.input && (!pending.persisted || pending.cancelling)) {
          await chatDraftFlushes.get(id as ThreadId);
          if (pending.cancelling) {
            await cancelPendingComposer(id as ThreadId, pending.input);
            await get().interruptChatThread(id as ThreadId);
          } else {
            await reconcileComposerTransport(id as ThreadId, pending.input);
          }
        }
      }
      await Promise.all([...composerRecoveries.values()]);
      const threadIds = Object.entries(get().chatThreads)
        .filter(([, state]) => state.draftDirty || state.draftSaving)
        .map(([threadId]) => threadId as ThreadId);
      await Promise.all(threadIds.map((threadId) => flushChatDraft(threadId)));
      await Promise.all([...chatDraftFlushes.values()]);
      await Promise.all([...workspaceMutationQueues.values()]);
    },

    /** Serializes context destination creation with other mutations in the same Workspace. */
    async createContextChat(workspaceId) {
      const pendingSelections = Promise.all([...chatConfigurationQueues.values()]);
      return enqueueWorkspaceMutation(workspaceId, async () => {
        const workspace =
          get().workspaceSessions[workspaceId] ??
          (await window.hearth.getWorkspaceSession(workspaceId));
        const replacedPreviewTab = previewTabForGroup(workspace, workspace.focusedGroupId);
        await pendingSelections;
        const result = await window.hearth.chat.createTab({
          workspaceId,
          tabId: crypto.randomUUID(),
          targetGroupId: workspace.focusedGroupId,
          openMode: 'preview',
          ...newChatSelection(get().workspaceProviderEntries[workspaceId] ?? get().providerEntries),
        });
        applyChatSnapshot(result.snapshot);
        cacheWorkspaceSession(result.workspaceSession);
        releaseReplacedPreviewState(replacedPreviewTab);
        return result.snapshot.thread.id;
      });
    },

    /** Submits implementation independently of the Composer draft and tracks Provider startup. */
    async implementChatPlan(threadId, messageId, markdown, newChat) {
      const current = get().chatThreads[threadId];
      const source = current?.snapshot?.thread;
      if (
        !source?.providerInstanceId ||
        !source.modelId ||
        source.pendingPlanRequest?.messageId !== messageId ||
        source.status === 'running' ||
        current?.mutation ||
        current?.planSubmission ||
        !markdown.trim()
      )
        return;
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...state.chatThreads[threadId]!,
            planSubmission: { messageId },
            planSubmissionError: undefined,
          },
        },
      }));
      let targetId = threadId;
      try {
        const sourceTab = get().workspaceSessions[source.workspaceId]?.tabs.find(
          (tab) => tab.kind === 'chat' && tab.threadId === threadId,
        );
        // Finish pinning before creating a preview; both operations use the same Workspace queue.
        if (sourceTab)
          await mutateWorkspace(
            source.workspaceId,
            (workspace) => {
              const next = pinWorkspaceTab(workspace, sourceTab.id);
              return next === workspace ? undefined : next;
            },
            { propagateErrors: true },
          );
        if (newChat) {
          await enqueueWorkspaceMutation(source.workspaceId, async () => {
            const workspace =
              get().workspaceSessions[source.workspaceId] ??
              (await window.hearth.getWorkspaceSession(source.workspaceId));
            const result = await window.hearth.chat.createTab({
              workspaceId: source.workspaceId,
              tabId: crypto.randomUUID(),
              targetGroupId: workspace.focusedGroupId,
              openMode: 'pinned',
              providerInstanceId: source.providerInstanceId!,
              modelId: source.modelId!,
              modelOptions: source.modelOptions,
              runtimeMode: source.runtimeMode,
              interactionMode: 'default',
            });
            targetId = result.snapshot.thread.id;
            applyChatSnapshot(result.snapshot);
            cacheWorkspaceSession(result.workspaceSession);
            const owner = get()
              .projects.flatMap((project) => project.workspaces)
              .find((workspace) => workspace.id === source.workspaceId);
            if (owner) await get().selectWorkspace(owner);
            if (window.hearth.detachedTabs?.focusMain) await window.hearth.detachedTabs.focusMain();
          });
        } else {
          await get().configureChatThread(threadId, { field: 'interactionMode', value: 'default' });
        }
        const target = get().chatThreads[targetId];
        if (target?.error) throw new Error(target.error);
        if (target?.snapshot?.thread.interactionMode !== 'default')
          throw new Error('The Chat is not ready to implement the plan.');
        const targetMessageId = crypto.randomUUID() as ChatMessageId;
        const createdAt = new Date().toISOString();
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: {
              ...state.chatThreads[threadId]!,
              planSubmission: { messageId, targetThreadId: targetId, targetMessageId },
            },
          },
        }));
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [targetId]: {
              ...state.chatThreads[targetId]!,
              mutation: 'send',
              sendStartedAt: createdAt,
              sendAnchorMessageId: targetMessageId,
            },
          },
          chatScrollByThread: {
            ...state.chatScrollByThread,
            [targetId]: {
              followOutput: true,
              anchorId: `message:${targetMessageId}`,
              anchorOffset: -24,
            },
          },
        }));
        await window.hearth.chat.send({
          commandId: crypto.randomUUID() as ChatCommandId,
          threadId: targetId,
          messageId: targetMessageId,
          content: newChat
            ? `Implement the following plan:\n\n${markdown}`
            : 'Proceed with the plan above.',
          document: {
            version: 1,
            contexts: [],
            images: [],
            sourcePlan: { threadId, messageId, requestId: source.pendingPlanRequest?.id },
          },
          createdAt,
          allowQueue: false,
        });
        reconcilePlanSubmissions();
      } catch (reason) {
        if (/CHAT_PLAN_UNAVAILABLE|This plan is no longer available/.test(errorMessage(reason)))
          await refreshChatThread(threadId).catch(() => undefined);
        // Record the destination even when creation succeeds but submission fails.
        set((state) => {
          const latest = state.chatThreads[threadId];
          if (!latest?.planSubmission) return state;
          return {
            chatThreads: {
              ...state.chatThreads,
              [threadId]: {
                ...latest,
                error: undefined,
                planSubmission: { ...latest.planSubmission, targetThreadId: targetId },
              },
            },
          };
        });
        settlePlanSubmission(threadId, messageId, { message: errorMessage(reason) });
      }
    },

    /** Persists one dismissed Plan while hiding it immediately in the active Renderer. */
    async dismissChatPlan(threadId, messageId) {
      const current = get().chatThreads[threadId];
      if (!current?.snapshot || current.dismissedPlanMessageId) return;
      set((state) => {
        const latest = state.chatThreads[threadId];
        return latest
          ? {
              chatThreads: {
                ...state.chatThreads,
                [threadId]: { ...latest, dismissedPlanMessageId: messageId },
              },
            }
          : state;
      });
      try {
        await window.hearth.chat.action(threadId, {
          action: 'plan.dismiss',
          messageId,
          requestId: current.snapshot.thread.pendingPlanRequest?.id,
        });
      } catch (reason) {
        set((state) => {
          const latest = state.chatThreads[threadId];
          if (!latest || latest.dismissedPlanMessageId !== messageId) return state;
          return {
            chatThreads: {
              ...state.chatThreads,
              [threadId]: {
                ...latest,
                dismissedPlanMessageId: undefined,
                error: errorMessage(reason),
              },
            },
          };
        });
      }
    },

    async compactChatThread(threadId) {
      const current = get().chatThreads[threadId];
      if (
        !current?.snapshot ||
        current.mutation ||
        isChatComposerSubmitting(current) ||
        current.status === 'running' ||
        current.snapshot.thread.status === 'running' ||
        current.snapshot.thread.activeTurnId ||
        current.snapshot.thread.agentTurn
      )
        return;
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...state.chatThreads[threadId]!,
            mutation: 'compaction',
            error: undefined,
          },
        },
      }));
      try {
        await window.hearth.chat.action(threadId, { action: 'session.compact' });
      } catch (reason) {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: { ...state.chatThreads[threadId]!, error: errorMessage(reason) },
          },
        }));
      } finally {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: { ...state.chatThreads[threadId]!, mutation: undefined },
          },
        }));
      }
    },

    async manageChatMessageQueue(input) {
      const current = get().chatThreads[input.threadId];
      if (!current?.snapshot || current.mutation) return;
      if (input.action === 'edit' && hasChatDraftContent(current.draft, current.draftDocument))
        return;
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [input.threadId]: {
            ...state.chatThreads[input.threadId]!,
            mutation: 'queue',
            error: undefined,
          },
        },
      }));
      try {
        if (input.action === 'edit') await flushChatDraft(input.threadId);
        const snapshot = await window.hearth.chat.queueAction({
          ...input,
          expectedDraftRevision:
            input.action === 'edit'
              ? get().chatThreads[input.threadId]?.snapshot?.thread.draftRevision
              : undefined,
        });
        applyChatSnapshot(snapshot);
      } catch (reason) {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [input.threadId]: {
              ...state.chatThreads[input.threadId]!,
              error: errorMessage(reason),
            },
          },
        }));
        await refreshChatThread(input.threadId).catch(() => undefined);
      } finally {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [input.threadId]: {
              ...state.chatThreads[input.threadId]!,
              mutation: undefined,
            },
          },
        }));
      }
    },

    registerChatEditDraftFlush(threadId, flush) {
      chatEditDraftFlushers.set(threadId, flush);
      return () => {
        if (chatEditDraftFlushers.get(threadId) === flush) chatEditDraftFlushers.delete(threadId);
      };
    },

    async updateChatEditDraft(input) {
      const previous = chatEditDraftWrites.get(input.threadId) ?? Promise.resolve();
      const write = previous
        .catch(() => undefined)
        .then(async () => {
          if (input.draft) {
            const tab = get().workspaceSession?.tabs.find(
              (tab) => tab.kind === 'chat' && tab.threadId === input.threadId,
            );
            if (tab) await get().pinTab(tab.id);
          }
          const snapshot = await window.hearth.chat.updateEditDraft(input);
          if (get().chatThreads[input.threadId]) applyChatSnapshot(snapshot);
        });
      chatEditDraftWrites.set(input.threadId, write);
      try {
        await write;
      } catch (reason) {
        if (get().chatThreads[input.threadId])
          set((state) => ({
            chatThreads: {
              ...state.chatThreads,
              [input.threadId]: {
                ...state.chatThreads[input.threadId]!,
                error: errorMessage(reason),
              },
            },
          }));
        throw reason;
      } finally {
        if (chatEditDraftWrites.get(input.threadId) === write)
          chatEditDraftWrites.delete(input.threadId);
      }
    },

    async importChatEditAttachments(threadId, draft, importer) {
      const current = get().chatThreads[threadId];
      if (!current?.snapshot || current.editAttachmentsPending) return;
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: { ...state.chatThreads[threadId]!, editAttachmentsPending: true },
        },
      }));
      const operation = (async () => {
        try {
          // Save before importing so an unmounted editor never owns the only copy of its text.
          await get().updateChatEditDraft({ threadId, draft });
          const added = await importer();
          await chatEditDraftWrites.get(threadId);
          const saved = get().chatThreads[threadId]?.snapshot?.thread.editDraft;
          if (saved?.messageId !== draft.messageId) return;
          const document = saved.document;
          await get().updateChatEditDraft({
            threadId,
            draft: {
              ...saved,
              document: {
                ...document,
                version: 1,
                contexts: document?.contexts ?? [],
                images: [...(document?.images ?? []), ...added.images],
                files: [...(document?.files ?? []), ...added.files],
              },
            },
          });
        } finally {
          if (get().chatThreads[threadId])
            set((state) => ({
              chatThreads: {
                ...state.chatThreads,
                [threadId]: { ...state.chatThreads[threadId]!, editAttachmentsPending: false },
              },
            }));
        }
      })();
      chatEditAttachmentImports.set(threadId, operation);
      try {
        await operation;
      } finally {
        if (chatEditAttachmentImports.get(threadId) === operation)
          chatEditAttachmentImports.delete(threadId);
      }
    },

    async branchChatMessage(input) {
      const current = get().chatThreads[input.threadId];
      if (!current?.snapshot || current.mutation) return;
      const workspaceId = current.snapshot.thread.workspaceId;
      await flushChatDraft(input.threadId);
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [input.threadId]: {
            ...state.chatThreads[input.threadId]!,
            mutation: 'branch',
            error: undefined,
          },
        },
      }));
      try {
        await enqueueWorkspaceMutation(workspaceId, async () => {
          const result = await window.hearth.chat.branch(input);
          if (!get().chatThreads[input.threadId]) return;
          applyChatSnapshot(result.snapshot);
          if (
            get().chatThreads[result.snapshot.thread.id]?.snapshot?.thread.branch?.active !== false
          )
            cacheWorkspaceSession(result.workspaceSession);
        });
        if (!input.edit) {
          const owner = get()
            .projects.flatMap((project) => project.workspaces)
            .find((workspace) => workspace.id === workspaceId);
          if (owner) await get().selectWorkspace(owner);
          if (window.hearth.detachedTabs?.focusMain) await window.hearth.detachedTabs.focusMain();
        }
      } catch (reason) {
        if (get().chatThreads[input.threadId]) {
          const workspace = await window.hearth.getWorkspaceSession(workspaceId);
          cacheWorkspaceSession(workspace);
          set((state) => ({
            chatThreads: {
              ...state.chatThreads,
              [input.threadId]: {
                ...state.chatThreads[input.threadId]!,
                error: errorMessage(reason),
              },
            },
          }));
        }
        throw reason;
      } finally {
        if (get().chatThreads[input.threadId])
          set((state) => ({
            chatThreads: {
              ...state.chatThreads,
              [input.threadId]: { ...state.chatThreads[input.threadId]!, mutation: undefined },
            },
          }));
      }
    },

    async selectChatVersion(input) {
      const current = get().chatThreads[input.threadId];
      if (!current?.snapshot || current.mutation) return;
      const workspaceId = current.snapshot.thread.workspaceId;
      await flushChatDraft(input.threadId);
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [input.threadId]: {
            ...state.chatThreads[input.threadId]!,
            mutation: 'branch',
            error: undefined,
          },
        },
      }));
      try {
        await enqueueWorkspaceMutation(workspaceId, async () => {
          const result = await window.hearth.chat.selectVersion(input);
          if (!get().chatThreads[input.threadId]) return;
          applyChatSnapshot(result.snapshot);
          cacheWorkspaceSession(result.workspaceSession);
        });
      } catch (reason) {
        if (get().chatThreads[input.threadId])
          set((state) => ({
            chatThreads: {
              ...state.chatThreads,
              [input.threadId]: {
                ...state.chatThreads[input.threadId]!,
                error: errorMessage(reason),
              },
            },
          }));
      } finally {
        if (get().chatThreads[input.threadId])
          set((state) => ({
            chatThreads: {
              ...state.chatThreads,
              [input.threadId]: { ...state.chatThreads[input.threadId]!, mutation: undefined },
            },
          }));
      }
    },

    async sendChatMessage(threadId) {
      const current = get().chatThreads[threadId];
      const content = current?.draft.trim();
      const document = current?.draftDocument;
      const submittedDocument = submittedComposerDocument(current?.draft ?? '', document);
      if (
        !current?.snapshot ||
        (!content &&
          !document?.images.length &&
          !document?.files?.length &&
          !document?.contexts.length) ||
        current.mutation ||
        isChatComposerSubmitting(current) ||
        current.planSubmission ||
        current.snapshot.thread.editDraft ||
        (current.status === 'running' && Boolean(document?.sourcePlan))
      )
        return;
      const persistRecovery =
        current.failedComposerMessageIds?.some(
          (id) => !current.snapshot!.thread.failedComposerMessageIds?.includes(id),
        ) ?? false;
      const queueSubmission =
        current.status === 'running' ||
        current.snapshot.thread.status === 'running' ||
        Boolean(current.snapshot.thread.activeTurnId || current.snapshot.thread.agentTurn) ||
        Boolean(current.snapshot.thread.messageQueue?.items.length);
      const previousScroll = get().chatScrollByThread[threadId];
      const messageId = crypto.randomUUID() as ChatMessageId;
      const commandId = crypto.randomUUID() as ChatCommandId;
      const sendStartedAt = new Date().toISOString();
      const optimisticMessage: ChatMessage = {
        id: messageId,
        threadId,
        ordinal: current.snapshot.thread.nextOrdinal,
        role: 'user',
        source: 'user',
        stream: 'assistant',
        content: content ?? '',
        document: submittedDocument,
        status: 'pending',
        createdAt: sendStartedAt,
        updatedAt: sendStartedAt,
      };
      const submissionInput: ChatSendInput = {
        commandId,
        threadId,
        messageId,
        content: content ?? '',
        document: submittedDocument,
        createdAt: sendStartedAt,
        allowQueue: !document?.sourcePlan,
        composerDraft: { text: current.draft, document },
        expectedDraftRevision: current.snapshot.thread.draftRevision,
      };
      const tabId = get().workspaceSession?.tabs.find(
        (tab) => tab.kind === 'chat' && tab.threadId === threadId,
      )?.id;
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...state.chatThreads[threadId]!,
            mutation: 'send',
            error: undefined,
            draft: '',
            draftDocument: undefined,
            draftDirty: persistRecovery,
            pendingComposerSend: {
              messageId,
              draft: current.draft,
              document,
              input: submissionInput,
              previousScroll,
            },
            composerSubmission: queueSubmission
              ? current.composerSubmission
              : { messageId, draft: current.draft, document },
            optimisticMessage: queueSubmission ? undefined : optimisticMessage,
            queuedComposerMessageId: queueSubmission ? messageId : undefined,
            sendStartedAt: queueSubmission ? current.sendStartedAt : sendStartedAt,
            sendAnchorMessageId: queueSubmission ? current.sendAnchorMessageId : messageId,
          },
        },
        ...(queueSubmission
          ? {}
          : {
              chatScrollByThread: {
                ...state.chatScrollByThread,
                [threadId]: {
                  followOutput: true,
                  anchorId: `message:${messageId}`,
                  anchorOffset: -24,
                },
              },
            }),
      }));
      try {
        if (tabId)
          void get()
            .pinTab(tabId)
            .catch(() => undefined);
        const draftTimer = chatDraftTimers.get(threadId);
        if (draftTimer !== undefined) globalThis.clearTimeout(draftTimer);
        chatDraftTimers.delete(threadId);
        // Recovery saves read pendingComposerSend so the durable backup remains intact
        // until Runtime atomically accepts the command and clears its draft.
        if (persistRecovery) await flushChatDraft(threadId);
        else await chatDraftFlushes.get(threadId);
        const latest = get().chatThreads[threadId];
        if (
          persistRecovery &&
          current.failedComposerMessageIds?.some(
            (id) => !latest?.snapshot?.thread.failedComposerMessageIds?.includes(id),
          )
        )
          throw new Error('The recovered draft could not be saved. Please try again.');
        const expectedDraftRevision = latest?.draftDirty
          ? current.snapshot.thread.draftRevision
          : latest?.snapshot?.thread.draftRevision;
        const pending = get().chatThreads[threadId]?.pendingComposerSend;
        if (pending?.messageId !== messageId || pending.cancelling) return;
        submissionInput.expectedDraftRevision = expectedDraftRevision;
        const result = await window.hearth.chat.send(submissionInput);
        if (result.disposition === 'rejected') {
          restoreUnregisteredComposer(
            threadId,
            submissionInput,
            result.error ?? 'The message could not be sent.',
          );
          return;
        }
        if (result.disposition === 'preparing') {
          await reconcileComposerTransport(threadId, submissionInput);
          return;
        }
        if (result.disposition === 'queued') {
          set((state) => {
            // Dispatch events can arrive before the enqueue acknowledgment.
            if (
              queueSubmission ||
              state.chatThreads[threadId]?.snapshot?.messages.some(({ id }) => id === messageId)
            )
              return state;
            return {
              chatThreads: {
                ...state.chatThreads,
                [threadId]: {
                  ...state.chatThreads[threadId]!,
                  composerSubmission: undefined,
                  optimisticMessage: undefined,
                  sendStartedAt: current.sendStartedAt,
                  sendAnchorMessageId: current.sendAnchorMessageId,
                },
              },
              chatScrollByThread: {
                ...state.chatScrollByThread,
                [threadId]: previousScroll ?? { followOutput: false },
              },
            };
          });
        }
        if (result.disposition === 'queued')
          await refreshChatThread(threadId).catch(() => undefined);
      } catch (reason) {
        if (typeof window.hearth.chat.getSubmission === 'function') {
          try {
            await reconcileComposerTransport(threadId, submissionInput);
          } catch {
            set((state) =>
              state.chatThreads[threadId]
                ? {
                    chatThreads: {
                      ...state.chatThreads,
                      [threadId]: {
                        ...state.chatThreads[threadId]!,
                        error: 'Waiting for confirmation of the submitted message.',
                      },
                    },
                  }
                : state,
            );
            scheduleComposerReconciliation(threadId);
          }
          return;
        }
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: {
              ...state.chatThreads[threadId]!,
              composerSubmission:
                state.chatThreads[threadId]?.composerSubmission?.messageId === messageId
                  ? undefined
                  : state.chatThreads[threadId]?.composerSubmission,
              optimisticMessage: undefined,
              sendStartedAt: queueSubmission
                ? state.chatThreads[threadId]?.sendStartedAt
                : current.sendStartedAt,
              sendAnchorMessageId: queueSubmission
                ? state.chatThreads[threadId]?.sendAnchorMessageId
                : current.sendAnchorMessageId,
              ...(!hasChatDraftContent(
                state.chatThreads[threadId]?.draft ?? '',
                state.chatThreads[threadId]?.draftDocument,
              )
                ? { draft: current.draft, draftDocument: document, draftDirty: true }
                : {}),
              error: errorMessage(reason),
            },
          },
        }));
        if (!queueSubmission)
          set((state) => ({
            chatScrollByThread: {
              ...state.chatScrollByThread,
              [threadId]: previousScroll ?? { followOutput: false },
            },
          }));
        scheduleChatDraftSave(threadId);
        await refreshChatThread(threadId).catch(() => undefined);
      } finally {
        set((state) => {
          const latest = state.chatThreads[threadId];
          if (latest?.pendingComposerSend?.messageId !== messageId) return state;
          if (typeof window.hearth.chat.getSubmission === 'function') return state;
          return {
            chatThreads: {
              ...state.chatThreads,
              [threadId]: { ...latest, pendingComposerSend: undefined, mutation: undefined },
            },
          };
        });
      }
    },

    async interruptChatThread(threadId) {
      const current = get().chatThreads[threadId];
      const pending = current?.pendingComposerSend;
      if (pending?.input && typeof window.hearth.chat.cancelSubmission === 'function') {
        if (pending.cancelling) return;
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: {
              ...state.chatThreads[threadId]!,
              pendingComposerSend: { ...pending, cancelling: true },
            },
          },
        }));
        try {
          await cancelPendingComposer(threadId, pending.input);
        } catch (reason) {
          set((state) =>
            state.chatThreads[threadId]
              ? {
                  chatThreads: {
                    ...state.chatThreads,
                    [threadId]: {
                      ...state.chatThreads[threadId]!,
                      error: errorMessage(reason),
                      pendingComposerSend: { ...pending, cancelling: true },
                    },
                  },
                }
              : state,
          );
          scheduleComposerReconciliation(threadId);
          return;
        }
      }

      if (current?.mutation === 'interrupt') return;
      if (current)
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: {
              ...state.chatThreads[threadId]!,
              // Stop must not release the Composer while a send still owns its draft backup.
              mutation: state.chatThreads[threadId]!.pendingComposerSend ? 'send' : 'interrupt',
              error: undefined,
            },
          },
        }));
      try {
        applyChatSnapshot(await window.hearth.chat.interrupt(threadId));
      } catch (reason) {
        if (get().chatThreads[threadId])
          set((state) => ({
            chatThreads: {
              ...state.chatThreads,
              [threadId]: { ...state.chatThreads[threadId]!, error: errorMessage(reason) },
            },
          }));
      } finally {
        set((state) => {
          const latest = state.chatThreads[threadId];
          if (latest?.mutation !== 'interrupt') return state;
          if (isChatComposerSubmitting(latest))
            return {
              chatThreads: { ...state.chatThreads, [threadId]: { ...latest, mutation: 'send' } },
            };
          return {
            chatThreads: {
              ...state.chatThreads,
              [threadId]: { ...latest, mutation: undefined },
            },
          };
        });
      }
    },

    async respondChatApproval(threadId, requestId, decision) {
      const current = get().chatThreads[threadId];
      if (!current || current.mutation) return;
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: { ...state.chatThreads[threadId]!, mutation: 'approval', error: undefined },
        },
      }));
      try {
        applyChatSnapshot(
          await window.hearth.chat.respondApproval({ threadId, requestId, decision }),
        );
      } catch (reason) {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: { ...state.chatThreads[threadId]!, error: errorMessage(reason) },
          },
        }));
      } finally {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: { ...state.chatThreads[threadId]!, mutation: undefined },
          },
        }));
      }
    },

    async respondChatUserInput(input) {
      const current = get().chatThreads[input.threadId];
      if (!current || current.mutation) return;
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [input.threadId]: {
            ...state.chatThreads[input.threadId]!,
            mutation: 'user-input',
            error: undefined,
          },
        },
      }));
      try {
        applyChatSnapshot(await window.hearth.chat.respondUserInput(input));
      } catch (reason) {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [input.threadId]: {
              ...state.chatThreads[input.threadId]!,
              error: errorMessage(reason),
            },
          },
        }));
      } finally {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [input.threadId]: { ...state.chatThreads[input.threadId]!, mutation: undefined },
          },
        }));
      }
    },

    setChatScroll(threadId, scroll) {
      set((state) => ({ chatScrollByThread: { ...state.chatScrollByThread, [threadId]: scroll } }));
    },

    async initializeWorkspace() {
      if (workspaceLoadPromise) return workspaceLoadPromise;
      workspaceLoadPromise = (async () => {
        try {
          const [projects, savedApplication, scriptRuns] = await Promise.all([
            window.hearth.listProjects(),
            window.hearth.getApplicationSession(),
            window.hearth.scripts.listRuns(),
          ]);
          const application = reconcileApplicationProjects(savedApplication, projects);
          set({ projects, application, scriptRuns });
          if (application !== savedApplication) {
            set({ selectedWorkspaceSessionId: undefined });
            await window.hearth.updateApplicationSession(application);
          }
          void refreshWorkspaceAgentSummaries();
          if (application.currentWorkspaceId) {
            const workspace = projects
              .flatMap((project) => project.workspaces)
              .find((workspace) => workspace.id === application.currentWorkspaceId);
            const generation = ++workspaceMutationGeneration;
            set({ selectingWorkspaceId: undefined });
            const restore = async () => {
              if (workspaceMutationGeneration !== generation) return;
              if (workspace) await get().loadWorkspaceProviders(workspace);
              if (workspaceMutationGeneration !== generation) return;
              const persisted = await window.hearth.getWorkspaceSession(
                application.currentWorkspaceId!,
              );
              if (workspaceMutationGeneration !== generation) return;
              const prepared = prepareWorkspaceForWindowOpen(persisted);
              const session =
                prepared === persisted
                  ? persisted
                  : await window.hearth.updateWorkspaceSession(prepared);
              if (workspaceMutationGeneration === generation) {
                set((state) => ({
                  workspaceSessions: { ...state.workspaceSessions, [session.workspaceId]: session },
                  selectedWorkspaceSessionId: session.workspaceId,
                }));
                void hydrateChatThreadStates(session);
              }
            };
            const binding = projects
              .find((entry) => entry.project.id === workspace?.projectId)
              ?.hostBindings?.find((entry) => entry.id === workspace?.bindingId);
            if (workspace && binding?.host.kind === 'ssh') {
              const id = workspace.id;
              useSshWorkspaceState.getState().setChecking(id, true);
              // Let the shell paint before SSH authentication, relay setup, or Provider discovery.
              window.requestAnimationFrame(() =>
                window.setTimeout(() => {
                  void restore()
                    .catch((reason) => {
                      if (workspaceMutationGeneration === generation)
                        set({ workspaceError: errorMessage(reason) });
                    })
                    .finally(() => useSshWorkspaceState.getState().setChecking(id, false));
                }, 0),
              );
            } else await restore();
          }
          set({ workspaceError: undefined, workspaceLoading: false });
          void get().refreshProjects();
        } catch (reason) {
          set({
            workspaceError: errorMessage(reason),
            workspaceLoading: false,
          });
          if (workspaceRetryTimer !== undefined) window.clearTimeout(workspaceRetryTimer);
          workspaceRetryTimer = window.setTimeout(() => {
            workspaceLoadPromise = undefined;
            void get().initializeWorkspace();
          }, 1_500);
        } finally {
          workspaceLoadPromise = undefined;
        }
      })();
      return workspaceLoadPromise;
    },

    async refreshProjects() {
      if (projectRefreshPromise) return projectRefreshPromise;
      const baselineVersions = new Map(projectMutationVersions);
      set({ projectsRefreshing: true });
      projectRefreshPromise = window.hearth
        .refreshProjects()
        .then((projects) => {
          set((state) => ({
            projects: mergeRefreshedProjects(state.projects, projects, baselineVersions),
          }));
        })
        .catch(() => undefined)
        .finally(() => {
          projectRefreshPromise = undefined;
          set({ projectsRefreshing: false });
        });
      return projectRefreshPromise;
    },

    applyProjectMutation(project) {
      markProjectMutation(project.project.id);
      set((state) => ({
        projects: state.projects.map((entry) =>
          entry.project.id === project.project.id ? project : entry,
        ),
      }));
    },

    applyProjectListMutation(projects, projectId) {
      markProjectMutation(projectId);
      const application = get().application;
      const next = application && reconcileApplicationProjects(application, projects);
      const liveIds = new Set(projects.flatMap(({ workspaces }) => workspaces.map(({ id }) => id)));
      const selectingWorkspaceId = get().selectingWorkspaceId;
      const selectionRemoved = selectingWorkspaceId && !liveIds.has(selectingWorkspaceId);
      if (next !== application || selectionRemoved) ++workspaceMutationGeneration;
      set((state) => ({
        projects,
        application: next,
        selectingWorkspaceId: selectionRemoved ? undefined : selectingWorkspaceId,
        workspaceSessions: Object.fromEntries(
          Object.entries(state.workspaceSessions).filter(([id]) => liveIds.has(id as WorkspaceId)),
        ),
        selectedWorkspaceSessionId: liveIds.has(state.selectedWorkspaceSessionId as WorkspaceId)
          ? state.selectedWorkspaceSessionId
          : undefined,
      }));
    },

    async loadWorkspaceProviders(workspace) {
      const project = get().projects.find((project) => project.project.id === workspace.projectId);
      const binding = project?.hostBindings?.find((binding) => binding.id === workspace.bindingId);
      if (binding?.host.kind === 'ssh') {
        const host = binding.host;
        const id = host.connectionProfileId;
        const pending = workspaceProviderLoads.get(id);
        if (pending) return pending;
        const operation = (async () => {
          let revision: number;
          do {
            revision = workspaceProviderRevisions.get(id) ?? 0;
            const [entries, accounts] = await Promise.all([
              window.hearth.providers.requestForHost(host, 'provider.list', {}),
              window.hearth.providers.requestForHost(host, 'provider.accounts.list', {}),
            ]);
            // A discovery event can arrive before the initial list response. Read again instead of
            // replacing a newer event with the in-flight snapshot.
            if (revision !== (workspaceProviderRevisions.get(id) ?? 0)) continue;
            set((state) => {
              const workspaceProviderEntries = { ...state.workspaceProviderEntries };
              const workspaceProviderAccounts = { ...state.workspaceProviderAccounts };
              for (const project of state.projects)
                for (const candidate of project.workspaces) {
                  const owner = project.hostBindings?.find(
                    (entry) => entry.id === candidate.bindingId,
                  )?.host;
                  if (owner?.kind === 'ssh' && owner.connectionProfileId === id) {
                    workspaceProviderEntries[candidate.id] = entries;
                    workspaceProviderAccounts[candidate.id] = accounts;
                  }
                }
              return { workspaceProviderEntries, workspaceProviderAccounts };
            });
          } while (revision !== (workspaceProviderRevisions.get(id) ?? 0));
        })();
        workspaceProviderLoads.set(id, operation);
        try {
          await operation;
        } finally {
          workspaceProviderLoads.delete(id);
        }
      }
    },

    async selectWorkspace(workspace) {
      useGitHubState.getState().setTasksOpen(false);
      const application = get().application;
      if (!application) return;
      const previousSession = get().workspaceSession;
      if (
        previousSession?.workspaceId === workspace.id &&
        application.currentWorkspaceId === workspace.id &&
        application.currentView === 'workspace'
      ) {
        if (get().selectingWorkspaceId) {
          ++workspaceMutationGeneration;
          set({ selectingWorkspaceId: undefined });
        }
        return;
      }
      if (previousSession && previousSession.workspaceId !== workspace.id) {
        if (get().autoSaveMode === 'on-focus-change') await get().saveDirtyWorkingCopies();
        await Promise.all(
          previousSession.tabs.map((tab) => fileSaveQueues.get(tab.id)?.catch(() => false)),
        );
        const draftTimer = workingCopyDraftTimers.get(previousSession.workspaceId);
        if (draftTimer !== undefined) globalThis.clearTimeout(draftTimer);
        workingCopyDraftTimers.delete(previousSession.workspaceId);
        await persistWorkingCopyDrafts(previousSession.workspaceId);
      }
      const generation = ++workspaceMutationGeneration;
      set({ selectingWorkspaceId: workspace.id });
      try {
        await get().loadWorkspaceProviders(workspace);
        if (workspaceMutationGeneration !== generation) return;
        const beforeRead = get().workspaceSessions[workspace.id];
        const fetched = await window.hearth.getWorkspaceSession(workspace.id);
        if (workspaceMutationGeneration !== generation) return;
        const live = get().workspaceSessions[workspace.id];
        const session = live && live !== beforeRead ? live : fetched;
        set((state) => ({
          workspaceSessions: { ...state.workspaceSessions, [session.workspaceId]: session },
          selectedWorkspaceSessionId: session.workspaceId,
        }));
        void hydrateChatThreadStates(session);
        await persistApplication({
          ...application,
          currentProjectId: workspace.projectId,
          currentWorkspaceId: workspace.id,
          currentView: 'workspace',
          updatedAt: new Date().toISOString(),
        });
      } finally {
        if (workspaceMutationGeneration === generation) set({ selectingWorkspaceId: undefined });
      }
    },

    async showStandaloneChat() {
      const application = get().application;
      if (!application) return;
      ++workspaceMutationGeneration;
      set({ selectingWorkspaceId: undefined });
      await persistApplication({
        ...application,
        currentView: 'standalone-chat',
        updatedAt: new Date().toISOString(),
      });
    },

    async addLocalProject(input) {
      const result = await window.hearth.addProject(input);
      return result.status === 'added'
        ? { ...result, project: await activateAddedProject(result.project) }
        : result;
    },

    async addRemoteProject(input) {
      const existingProjectIds = new Set(get().projects.map(({ project }) => project.id));
      const result = await window.hearth.addRemoteProject(input);
      if (result.status !== 'added') return result;
      const hostBindings = new Set(
        result.project.hostBindings
          ?.filter(
            (binding) =>
              binding.host.kind === 'ssh' &&
              binding.host.connectionProfileId === input.connectionProfileId,
          )
          .map((binding) => binding.id),
      );
      const workspaces = result.project.workspaces.filter(
        (workspace) => workspace.bindingId && hostBindings.has(workspace.bindingId),
      );
      const workspace = result.workspaceId
        ? workspaces.find((workspace) => workspace.id === result.workspaceId)
        : (workspaces.find((workspace) => workspace.isMainWorktree) ?? workspaces[0]);
      if (!workspace) throw new Error('The selected remote Workspace is unavailable.');
      const project = await activateAddedProject(result.project, workspace.id);
      if (existingProjectIds.has(project.project.id))
        toast.info(desktopI18n.t('projectAdd.remoteAlreadyOpen', { name: project.project.name }));
      return { ...result, project };
    },

    async cloneProject(input) {
      return activateAddedProject(await window.hearth.cloneProject(input));
    },

    async createProject(input) {
      return activateAddedProject(await window.hearth.createProject(input));
    },

    async syncProject(projectId) {
      markProjectMutation(projectId);
      try {
        await window.hearth.syncProject(projectId);
        set({
          projects: await window.hearth.listProjects(),
          workspaceError: undefined,
        });
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
      }
    },

    /** Restores archive visibility without selecting a Workspace or opening a Tab. */
    async restoreArchivedChat(threadId) {
      const result = await window.hearth.chat.manage({ action: 'restore', threadId });
      if (result.workspaceSession) cacheWorkspaceSession(result.workspaceSession);
    },

    /** Applies Agent actions through the Workspace mutation queue to preserve concurrent Tab edits. */
    async manageAgent(summary, action, title) {
      if (
        summary.tabId &&
        tabWindows.has(tabTargetKey({ workspaceId: summary.workspaceId, tabId: summary.tabId })) &&
        ['close', 'archive', 'remove'].includes(action)
      )
        await dockClosingTab(summary.workspaceId, summary.tabId);
      await enqueueWorkspaceMutation(summary.workspaceId, async () => {
        if (summary.kind === 'chat') {
          if (action === 'close') {
            if (!summary.tabId) return;
            await flushChatDraft(summary.threadId);
            const current =
              get().workspaceSession?.workspaceId === summary.workspaceId
                ? get().workspaceSession!
                : await window.hearth.getWorkspaceSession(summary.workspaceId);
            const next = removeWorkspaceTab(current, summary.tabId);
            if (next) {
              cacheWorkspaceSession(await window.hearth.updateWorkspaceSession(next));
            }
          } else {
            if (action === 'remove') {
              clearTimeout(chatDraftTimers.get(summary.threadId));
              chatDraftTimers.delete(summary.threadId);
              await chatDraftFlushes.get(summary.threadId)?.catch(() => undefined);
            } else await flushChatDraft(summary.threadId);
            const result = await window.hearth.chat.manage(
              action === 'rename'
                ? { action, threadId: summary.threadId, title: title! }
                : { action, threadId: summary.threadId },
            );
            const cached = get().chatThreads[summary.threadId]?.snapshot;
            if (action === 'remove') {
              set((state) => {
                const chatThreads = { ...state.chatThreads };
                const submission = chatThreads[summary.threadId]?.planSubmission;
                const targetId = submission?.targetThreadId;
                const target = targetId ? chatThreads[targetId] : undefined;
                // Removing the source also removes its startup observer; release only its own send lock.
                if (
                  targetId &&
                  target?.mutation === 'send' &&
                  target.sendAnchorMessageId === submission?.targetMessageId
                ) {
                  chatThreads[targetId] = {
                    ...target,
                    mutation: undefined,
                    sendStartedAt: undefined,
                    sendAnchorMessageId: undefined,
                  };
                }
                // A deleted destination cannot emit a startup outcome for its surviving sources.
                for (const [sourceId, source] of Object.entries(chatThreads)) {
                  if (source.planSubmission?.targetThreadId !== summary.threadId) continue;
                  chatThreads[sourceId] = {
                    ...source,
                    planSubmission: undefined,
                    planSubmissionError: { messageId: source.planSubmission.messageId },
                  };
                }
                delete chatThreads[summary.threadId];
                return { chatThreads };
              });
            } else if (cached) applyChatSnapshot({ ...cached, thread: result.thread });
            if (result.workspaceSession) cacheWorkspaceSession(result.workspaceSession);
          }
        } else {
          if (!summary.sessionId || action === 'archive' || action === 'remove') return;
          const nativeId = summary.providerSessionId;
          const next = await window.hearth.terminal.manageAgent({
            sessionId: summary.sessionId,
            providerSessionId: nativeId,
            action,
            ...(title ? { title } : {}),
          });
          cacheWorkspaceSession(next);
        }
      });
    },

    async manageChatAgent(input) {
      try {
        const agent = await window.hearth.chat.manageAgent(input);
        await get().loadChatThread(input.parentThreadId);
        if (input.action === 'detach' && agent.kind === 'managed') {
          const detailTabs =
            get().workspaceSession?.tabs.filter(
              (tab) =>
                tab.kind === 'subagent' &&
                tab.parentThreadId === input.parentThreadId &&
                tab.agentId === agent.id,
            ) ?? [];
          for (const tab of detailTabs) await get().closeTab(tab.id);
          const workspace = get()
            .projects.flatMap((project) => project.workspaces)
            .find((candidate) => candidate.id === agent.workspaceId);
          if (workspace) await get().openChatThread(workspace, agent.threadId);
        }
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
      }
    },

    /** Opens the existing conversation in its Workspace without duplicating its Thread. */
    async openChatThread(workspace, threadId) {
      try {
        if (window.hearth.detachedTabs?.focusMain) await window.hearth.detachedTabs.focusMain();
        const activeSession = get().workspaceSession;
        const application = get().application;
        if (
          activeSession?.workspaceId === workspace.id &&
          application?.currentWorkspaceId === workspace.id
        ) {
          const existing = activeSession.tabs.find(
            (tab): tab is ChatTab =>
              tab.kind === 'chat' && tab.status === 'ready' && tab.threadId === threadId,
          );
          if (existing) {
            const viewUpdate =
              application.currentView === 'workspace'
                ? Promise.resolve()
                : persistApplication({
                    ...application,
                    currentView: 'workspace',
                    updatedAt: new Date().toISOString(),
                  });
            await Promise.all([viewUpdate, get().activateTab(existing.id)]);
            return;
          }
        }
        await get().selectWorkspace(workspace);
        const selectedSession = get().workspaceSession;
        const selectedExisting =
          selectedSession?.workspaceId === workspace.id
            ? selectedSession.tabs.find(
                (tab): tab is ChatTab =>
                  tab.kind === 'chat' && tab.status === 'ready' && tab.threadId === threadId,
              )
            : undefined;
        if (selectedExisting) {
          await get().activateTab(selectedExisting.id);
          return;
        }
        let openedTabId: string | undefined;
        await enqueueWorkspaceMutation(workspace.id, async () => {
          const current = get().workspaceSession;
          if (current?.workspaceId !== workspace.id) return;
          const replacedPreviewTab = previewTabForGroup(current, current.focusedGroupId);
          const result = await window.hearth.chat.openTab({
            workspaceId: workspace.id,
            threadId,
            tabId: crypto.randomUUID(),
            targetGroupId: current.focusedGroupId,
            openMode: 'preview',
          });
          applyChatSnapshot(result.snapshot);
          cacheWorkspaceSession(result.workspaceSession);
          if (
            replacedPreviewTab &&
            !result.workspaceSession.tabs.some((tab) => tab.id === replacedPreviewTab.id)
          )
            releaseReplacedPreviewState(replacedPreviewTab);
          const tab = result.workspaceSession.tabs.find(
            (candidate) => candidate.kind === 'chat' && candidate.threadId === threadId,
          );
          openedTabId = tab?.id;
        });
        if (openedTabId && get().workspaceSession?.workspaceId === workspace.id)
          await get().activateTab(openedTabId);
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
      }
    },

    /** Opens child execution details in a reusable read-only Sidebar tab. */
    async openSubagent(workspace, parentThreadId, agent) {
      try {
        if (window.hearth.detachedTabs?.focusMain) await window.hearth.detachedTabs.focusMain();
        if (get().workspaceSession?.workspaceId !== workspace.id)
          await get().selectWorkspace(workspace);
        const session = get().workspaceSession;
        if (!session || session.workspaceId !== workspace.id) return;
        const existing = session.tabs.find(
          (tab): tab is SubagentTab =>
            tab.kind === 'subagent' &&
            tab.status === 'ready' &&
            tab.parentThreadId === parentThreadId &&
            tab.agentId === agent.id,
        );
        if (existing) {
          const placedInSidebar = session.sidebar.tabIds.includes(existing.id);
          const activated = placedInSidebar
            ? activateWorkspaceTab(session, existing.id)
            : moveWorkspaceTab(session, existing.id, { kind: 'sidebar' });
          await persistWorkspace({
            ...activated,
            sidebar: {
              ...activated.sidebar,
              visible: true,
              width: Math.max(activated.sidebar.width, MIN_SUBAGENT_SIDEBAR_WIDTH),
              activeTabId: existing.id,
            },
            updatedAt: new Date().toISOString(),
          });
          return;
        }
        const tab: SubagentTab = {
          id: crypto.randomUUID(),
          kind: 'subagent',
          title: agent.title,
          status: 'ready',
          workspaceId: workspace.id,
          parentThreadId,
          agentId: agent.id,
          createdAt: new Date().toISOString(),
        };
        const inserted = insertWorkspaceTab(session, tab, session.focusedGroupId);
        const moved = moveWorkspaceTab(inserted, tab.id, { kind: 'sidebar' });
        await persistWorkspace({
          ...moved,
          sidebar: {
            ...moved.sidebar,
            width: Math.max(moved.sidebar.width, MIN_SUBAGENT_SIDEBAR_WIDTH),
          },
          updatedAt: new Date().toISOString(),
        });
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
      }
    },

    /** Moves one unsent Chat to another Workspace without replacing its Thread identity. */
    async moveEmptyChatThread(threadId, targetWorkspaceId) {
      const initial = get().chatThreads[threadId];
      const sourceWorkspaceId = initial?.snapshot?.thread.workspaceId;
      const targetWorkspace = get()
        .projects.flatMap(({ workspaces }) => workspaces)
        .find(({ id }) => id === targetWorkspaceId);
      if (
        !initial?.snapshot ||
        !sourceWorkspaceId ||
        !targetWorkspace ||
        sourceWorkspaceId === targetWorkspaceId ||
        initial.mutation
      )
        return;
      set((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: { ...state.chatThreads[threadId]!, mutation: 'move', error: undefined },
        },
      }));
      let floated = false;
      try {
        await flushChatDraft(threadId);
        await enqueueWorkspaceMutations([sourceWorkspaceId, targetWorkspaceId], async () => {
          const current = get().chatThreads[threadId];
          const sourceSession =
            get().workspaceSessions[sourceWorkspaceId] ??
            (await window.hearth.getWorkspaceSession(sourceWorkspaceId));
          const sourceTab = sourceSession.tabs.find(
            (tab): tab is ChatTab =>
              tab.kind === 'chat' && tab.status === 'ready' && tab.threadId === threadId,
          );
          if (!current?.snapshot || !sourceTab)
            throw new Error('The empty Chat is no longer available in its source Workspace.');
          const targetSession = await window.hearth.getWorkspaceSession(targetWorkspaceId);
          const replacedPreviewTab = previewTabForGroup(
            targetSession,
            targetSession.focusedGroupId,
          );
          const result = await window.hearth.chat.moveEmptyTab({
            threadId,
            tabId: sourceTab.id,
            targetWorkspaceId,
            targetGroupId: targetSession.focusedGroupId,
          });
          applyChatSnapshot(result.snapshot);
          const { relocateDetachedTab } =
            await import('../features/detached-tabs/detached-tab-state');
          floated = await relocateDetachedTab(
            { workspaceId: sourceWorkspaceId, tabId: sourceTab.id },
            { workspaceId: targetWorkspaceId, tabId: sourceTab.id },
            () =>
              set((state) => ({
                workspaceSessions: {
                  ...state.workspaceSessions,
                  [sourceWorkspaceId]: result.sourceWorkspaceSession,
                  [targetWorkspaceId]: result.targetWorkspaceSession,
                },
              })),
          );
          if (result.replacedTargetTabId && replacedPreviewTab?.id === result.replacedTargetTabId)
            releaseReplacedPreviewState(replacedPreviewTab);
        });
        if (!floated) await get().selectWorkspace(targetWorkspace);
      } catch (reason) {
        set((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: { ...state.chatThreads[threadId]!, error: errorMessage(reason) },
          },
        }));
      } finally {
        set((state) =>
          state.chatThreads[threadId]
            ? {
                chatThreads: {
                  ...state.chatThreads,
                  [threadId]: { ...state.chatThreads[threadId]!, mutation: undefined },
                },
              }
            : state,
        );
      }
    },

    /** Synchronizes a native Provider transcript and adopts its opened Chat tab. */
    async importProviderHistory(workspaceId, providerInstanceId, sessionKey, targetGroupId) {
      let openedTabId: string | undefined;
      await enqueueWorkspaceMutation(workspaceId, async () => {
        const current = get().workspaceSession;
        if (current?.workspaceId !== workspaceId) return;
        const result = await window.hearth.chat.importProviderHistory({
          workspaceId,
          providerInstanceId,
          sessionKey,
          tabId: crypto.randomUUID(),
          targetGroupId,
        });
        applyChatSnapshot(result.snapshot);
        cacheWorkspaceSession(result.workspaceSession);
        const tab = result.workspaceSession.tabs.find(
          (candidate) =>
            candidate.kind === 'chat' && candidate.threadId === result.snapshot.thread.id,
        );
        openedTabId = tab?.id;
      });
      if (openedTabId && get().workspaceSession?.workspaceId === workspaceId)
        await get().activateTab(openedTabId);
    },

    async createTab(kind, requestedGroupId) {
      const session = get().workspaceSession;
      if (!session) return;
      const groupId = session.tabGroups.some((group) => group.id === requestedGroupId)
        ? requestedGroupId!
        : session.focusedGroupId;
      const id = crypto.randomUUID();
      try {
        if (kind === 'chat') {
          const pendingSelections = Promise.all([...chatConfigurationQueues.values()]);
          await enqueueWorkspaceMutation(session.workspaceId, async () => {
            await pendingSelections;
            const result = await window.hearth.chat.createTab({
              workspaceId: session.workspaceId,
              tabId: id,
              targetGroupId: groupId,
              openMode: 'preview',
              ...newChatSelection(
                get().workspaceProviderEntries[session.workspaceId] ?? get().providerEntries,
              ),
            });
            applyChatSnapshot(result.snapshot);
            cacheWorkspaceSession(result.workspaceSession);
            if (get().workspaceSession?.workspaceId === session.workspaceId)
              set({ workspaceError: undefined });
            const previousPreview = previewTabForGroup(session, groupId);
            if (
              previousPreview &&
              !result.workspaceSession.tabs.some((tab) => tab.id === previousPreview.id)
            ) {
              releaseReplacedPreviewState(previousPreview);
            }
          });
          return;
        }
        const tab =
          kind === 'terminal'
            ? createTerminalTab({
                id,
                paneId: crypto.randomUUID(),
                title: DEFAULT_TAB_TITLES[kind],
              })
            : kind === 'browser'
              ? createBrowserWorkspaceTab(session.workspaceId, id)
              : {
                  id,
                  kind,
                  title: DEFAULT_TAB_TITLES[kind],
                  status: 'placeholder' as const,
                  createdAt: new Date().toISOString(),
                };
        await persistWorkspace(insertWorkspaceTab(session, tab, groupId));
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
      }
    },

    async openBrowserUrl(value) {
      const url = browserWebsiteUrl(value);
      const session = get().workspaceSession;
      if (!url || !session) return;
      const tab = createBrowserWorkspaceTab(session.workspaceId, crypto.randomUUID(), url);
      try {
        await persistWorkspace(insertWorkspaceTab(session, tab, session.focusedGroupId));
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
      }
    },

    async createProviderTerminal(providerInstanceId, requestedGroupId) {
      const session = get().workspaceSession;
      if (!session) return;
      const groupId = session.tabGroups.some((group) => group.id === requestedGroupId)
        ? requestedGroupId!
        : session.focusedGroupId;
      try {
        await enqueueWorkspaceMutation(session.workspaceId, async () => {
          const result = await window.hearth.terminal.createProviderTab({
            workspaceId: session.workspaceId,
            tabId: TerminalTabIdSchema.parse(crypto.randomUUID()),
            paneId: TerminalPaneIdSchema.parse(crypto.randomUUID()),
            targetGroupId: groupId,
            providerInstanceId,
          });
          cacheWorkspaceSession(result.workspaceSession);
          if (get().workspaceSession?.workspaceId === session.workspaceId)
            set({ workspaceError: undefined });
        });
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
      }
    },

    async selectTerminalPane(workspaceId, tabId, paneId) {
      await mutateWorkspace(workspaceId, (session) => ({
        ...session,
        tabs: session.tabs.map((tab) =>
          tab.id === tabId &&
          tab.kind === 'terminal' &&
          !('status' in tab) &&
          tab.panes.some((pane) => pane.id === paneId)
            ? { ...tab, activePaneId: TerminalPaneIdSchema.parse(paneId) }
            : tab,
        ),
      }));
    },

    async activateTerminalPane(workspaceId, tabId, paneId) {
      const currentWorkspace = get()
        .projects.flatMap(({ workspaces }) => workspaces)
        .find((workspace) => workspace.id === workspaceId);
      if (!currentWorkspace) return;
      if (get().activeView !== 'workbench') set({ activeView: 'workbench' });
      if (get().application?.currentWorkspaceId !== workspaceId)
        await get().selectWorkspace(currentWorkspace);
      else if (get().application?.currentView !== 'workspace') {
        const application = get().application;
        if (application)
          await persistApplication({
            ...application,
            currentView: 'workspace',
            updatedAt: new Date().toISOString(),
          });
      }
      const session = get().workspaceSession;
      if (!session || session.workspaceId !== workspaceId) return;
      const next = activateWorkspaceTab(
        {
          ...session,
          tabs: session.tabs.map((tab) => {
            if (tab.id !== tabId) return tab;
            const terminal = TerminalTabSchema.safeParse(tab);
            return terminal.success && terminal.data.panes.some((pane) => pane.id === paneId)
              ? { ...terminal.data, activePaneId: TerminalPaneIdSchema.parse(paneId) }
              : tab;
          }),
        },
        tabId,
      );
      await persistWorkspace(next);
      get().clearVisibleAgentUnread();
    },

    async openFile(relativePath, title, target) {
      const session = get().workspaceSession;
      if (!session) return;
      void prefetchFileRead(session.workspaceId, relativePath).catch(() => undefined);
      const tabId = crypto.randomUUID();
      let openedTabId: string | undefined;
      let replacedPreviewTab: WorkspaceSession['tabs'][number] | undefined;
      await mutateWorkspace(session.workspaceId, (latest) => {
        const existing = latest.tabs.find(
          (tab): tab is FileTab =>
            tab.kind === 'file' &&
            tab.status === 'ready' &&
            !tab.externalPath &&
            tab.relativePath === relativePath,
        );
        if (existing) {
          openedTabId = existing.id;
          return activateWorkspaceTab(
            {
              ...latest,
              tabs: target
                ? latest.tabs.map((tab) =>
                    tab.id === existing.id ? { ...existing, viewMode: 'source' as const } : tab,
                  )
                : latest.tabs,
            },
            existing.id,
          );
        }
        const tab: FileTab = {
          id: tabId,
          kind: 'file',
          title,
          status: 'ready',
          workspaceId: latest.workspaceId,
          relativePath,
          viewMode: target ? 'source' : 'preview',
          createdAt: new Date().toISOString(),
        };
        openedTabId = tab.id;
        replacedPreviewTab = previewTabForGroup(latest, latest.focusedGroupId);
        return insertWorkspacePreviewTab(latest, tab);
      });
      if (target && openedTabId)
        set((state) => ({
          fileNavigationTargets: {
            ...state.fileNavigationTargets,
            [openedTabId!]: { ...target, nonce: Date.now() },
          },
        }));
      releaseReplacedPreviewState(replacedPreviewTab);
    },

    async openExternalFile(absolutePath, target, workspaceId) {
      const session = get().workspaceSession;
      if (!session || (workspaceId && workspaceId !== session.workspaceId)) return;
      const access = await window.hearth.files.external.open(session.workspaceId, absolutePath);
      if (!access) return;
      let adopted = false;
      let openedTabId: string | undefined;
      let replacedPreviewTab: WorkspaceSession['tabs'][number] | undefined;
      const tabId = crypto.randomUUID();
      try {
        if (get().workspaceSession?.workspaceId !== session.workspaceId) return;
        await mutateWorkspace(session.workspaceId, (latest) => {
          if (get().workspaceSession?.workspaceId !== session.workspaceId) return;
          const existing = latest.tabs.find(
            (tab): tab is FileTab =>
              tab.kind === 'file' && tab.externalPath === access.absolutePath,
          );
          if (existing) {
            openedTabId = existing.id;
            if (!adopted) {
              adoptExternalFileAccess(existing.id, access);
              adopted = true;
            }
            return activateWorkspaceTab(
              {
                ...latest,
                tabs: target
                  ? latest.tabs.map((tab) =>
                      tab.id === existing.id ? { ...existing, viewMode: 'source' as const } : tab,
                    )
                  : latest.tabs,
              },
              existing.id,
            );
          }
          const title = access.absolutePath.replaceAll('\\', '/').split('/').at(-1)!;
          const tab: FileTab = {
            id: tabId,
            kind: 'file',
            title,
            status: 'ready',
            workspaceId: session.workspaceId,
            relativePath: title,
            externalPath: access.absolutePath,
            viewMode: target ? 'source' : 'preview',
            createdAt: new Date().toISOString(),
          };
          openedTabId = tabId;
          if (!adopted) {
            adoptExternalFileAccess(tabId, access);
            adopted = true;
          }
          replacedPreviewTab = previewTabForGroup(latest, latest.focusedGroupId);
          return insertWorkspacePreviewTab(latest, tab);
        });
        if (target && openedTabId)
          set((state) => ({
            fileNavigationTargets: {
              ...state.fileNavigationTargets,
              [openedTabId!]: { ...target, nonce: Date.now() },
            },
          }));
        releaseReplacedPreviewState(replacedPreviewTab);
      } finally {
        if (!adopted)
          await window.hearth.files.external.close(access.accessId).catch(() => undefined);
        else if (!get().workspaceSession?.tabs.some((tab) => tab.id === openedTabId))
          releasePendingExternalFileAccess(openedTabId!);
      }
    },

    async openGitDiff(source, title, expandAll = false) {
      const session = get().workspaceSession;
      if (!session) return;
      const collection =
        source.kind === 'status'
          ? 'uncommitted'
          : source.kind === 'commit'
            ? 'commit'
            : source.kind === 'chat-activity' && source.turnId
              ? 'turn'
              : undefined;
      const sourceKey = JSON.stringify(source);
      const tabId = crypto.randomUUID();
      let replacedPreviewTab: WorkspaceSession['tabs'][number] | undefined;
      await mutateWorkspace(session.workspaceId, (latest) => {
        const existing = latest.tabs.find(
          (tab): tab is GitDiffTab =>
            tab.kind === 'git-diff' &&
            tab.status === 'ready' &&
            (collection === 'uncommitted'
              ? tab.collection === collection
              : collection === 'commit'
                ? tab.collection === collection &&
                  tab.source.kind === 'commit' &&
                  source.kind === 'commit' &&
                  tab.source.commit === source.commit
                : collection === 'turn'
                  ? tab.collection === 'turn' &&
                    tab.source.kind === 'chat-activity' &&
                    source.kind === 'chat-activity' &&
                    tab.source.threadId === source.threadId &&
                    tab.source.turnId === source.turnId
                  : JSON.stringify(tab.source) === sourceKey),
        );
        if (existing)
          return activateWorkspaceTab(
            {
              ...latest,
              tabs: latest.tabs.map((tab) =>
                tab.id === existing.id
                  ? { ...existing, source, expandAll, focusRequest: crypto.randomUUID() }
                  : tab,
              ),
            },
            existing.id,
          );
        const tab: GitDiffTab = {
          id: tabId,
          kind: 'git-diff',
          collection,
          expandAll,
          focusRequest: tabId,
          title:
            collection === 'uncommitted'
              ? desktopI18n.t('diffViewer.uncommitted')
              : collection === 'commit' && source.kind === 'commit'
                ? source.commit.slice(0, 7)
                : title,
          status: 'ready',
          workspaceId: latest.workspaceId,
          source,
          createdAt: new Date().toISOString(),
        };
        replacedPreviewTab = previewTabForGroup(latest, latest.focusedGroupId);
        return insertWorkspacePreviewTab(latest, tab);
      });
      releaseReplacedPreviewState(replacedPreviewTab);
    },

    async updateBrowserTab(tabId, patch) {
      const session = get().workspaceSession;
      if (!session) return;
      const current = session.tabs.find(
        (tab): tab is BrowserTab =>
          tab.id === tabId && tab.kind === 'browser' && tab.status === 'ready',
      );
      if (
        !current ||
        Object.entries(patch).every(([key, value]) => current[key as keyof BrowserTab] === value)
      )
        return;
      const navigated = typeof patch.url === 'string' && patch.url !== current.url;
      const nextTab: BrowserTab = {
        ...current,
        ...patch,
      };
      if (navigated && patch.faviconUrl === undefined) delete nextTab.faviconUrl;
      const browser = session.browser ?? { pendingReferences: [], recentEntries: [] };
      await persistWorkspace({
        ...session,
        browser: {
          ...browser,
          recentEntries: upsertBrowserRecentEntry(browser.recentEntries, nextTab, patch),
        },
        tabs: session.tabs.map((tab) => (tab.id === tabId ? nextTab : tab)),
        updatedAt: new Date().toISOString(),
      });
    },

    async removeBrowserRecentEntry(url) {
      const workspaceId = get().workspaceSession?.workspaceId;
      if (!workspaceId) return;
      await mutateWorkspace(workspaceId, (session) => {
        const browser = session.browser ?? { pendingReferences: [], recentEntries: [] };
        if (!browser.recentEntries.some((entry) => entry.url === url)) return undefined;
        return {
          ...session,
          browser: {
            ...browser,
            recentEntries: browser.recentEntries.filter((entry) => entry.url !== url),
          },
          updatedAt: new Date().toISOString(),
        };
      });
    },

    async addBrowserReference(reference) {
      const session = get().workspaceSession;
      if (!session) return;
      const browser = session.browser ?? { pendingReferences: [], recentEntries: [] };
      await persistWorkspace({
        ...session,
        browser: {
          ...browser,
          pendingReferences: [
            ...browser.pendingReferences.filter(({ id }) => id !== reference.id),
            reference,
          ].slice(-20),
        },
        updatedAt: new Date().toISOString(),
      });
    },

    async removeBrowserReference(referenceId) {
      const session = get().workspaceSession;
      const browser = session?.browser ?? { pendingReferences: [], recentEntries: [] };
      if (!session || !browser.pendingReferences.some(({ id }) => id === referenceId)) return;
      await persistWorkspace({
        ...session,
        browser: {
          ...browser,
          pendingReferences: browser.pendingReferences.filter(({ id }) => id !== referenceId),
        },
        updatedAt: new Date().toISOString(),
      });
    },

    async setSourceControlPreferences(preferences) {
      await updateWorkspaceSidebar({ sourceControl: preferences });
    },

    async updateFileTab(tabId, patch) {
      const owner = get().workspaceSession?.tabs.find((tab) => tab.id === tabId);
      if (owner?.kind === 'file' && owner.status === 'ready' && owner.externalPath)
        patch = { viewMode: patch.viewMode ?? owner.viewMode };
      const session = get().workspaceSession;
      if (!session) return;
      const current = session.tabs.find(
        (tab): tab is FileTab => tab.id === tabId && tab.kind === 'file' && tab.status === 'ready',
      );
      if (
        !current ||
        Object.entries(patch).every(([key, value]) => current[key as keyof FileTab] === value)
      )
        return;
      const tabs = session.tabs.map((tab) =>
        tab.id === tabId && tab.kind === 'file' && tab.status === 'ready'
          ? { ...tab, ...patch }
          : tab,
      );
      await persistWorkspace({
        ...session,
        tabs,
        updatedAt: new Date().toISOString(),
      });
    },

    initializeFileWorkingCopy(tab, diskContent, diskBaseline) {
      if (tab.externalPath) return;
      set((state) => {
        const current = state.fileWorkingCopies[tab.id];
        if (current?.workspaceId === tab.workspaceId && current.relativePath === tab.relativePath)
          return state;
        const content = tab.dirtyDraftContent ?? diskContent;
        const revision = content === diskContent ? 0 : 1;
        return {
          fileWorkingCopies: {
            ...state.fileWorkingCopies,
            [tab.id]: {
              owner: 'file',
              workspaceId: tab.workspaceId,
              relativePath: tab.relativePath,
              content,
              savedContent: diskContent,
              revision,
              savedRevision: 0,
              diskBaseline:
                tab.diskBaseline ??
                (tab.dirtyDraftContent === undefined ? diskBaseline : undefined),
              ...(tab.dirtyDraftContent !== undefined && !tab.diskBaseline
                ? { conflict: diskBaseline }
                : {}),
            },
          },
        };
      });
    },

    updateFileWorkingCopy(tabId, update) {
      let nextContent: string | undefined;
      set((state) => {
        const current = state.fileWorkingCopies[tabId];
        if (!current) return state;
        nextContent = typeof update === 'function' ? update(current.content) : update;
        if (nextContent === current.content) return state;
        return {
          fileWorkingCopies: {
            ...state.fileWorkingCopies,
            [tabId]: {
              ...current,
              content: nextContent,
              revision: current.revision + 1,
            },
          },
        };
      });
      if (nextContent !== undefined) {
        void get().pinTab(tabId);
        const copy = get().fileWorkingCopies[tabId];
        if (copy) scheduleWorkingCopyDraftPersistence(copy.workspaceId);
        scheduleAutoSave(tabId);
      }
      return nextContent;
    },

    replaceFileWorkingCopy(tabId, content, diskBaseline) {
      set((state) => {
        const current = state.fileWorkingCopies[tabId];
        if (!current) return state;
        const revision = current.revision + 1;
        return {
          fileWorkingCopies: {
            ...state.fileWorkingCopies,
            [tabId]: {
              ...current,
              content,
              savedContent: content,
              revision,
              savedRevision: revision,
              diskBaseline,
              conflict: undefined,
            },
          },
        };
      });
    },

    async saveFileTab(tabId, content, workspaceId) {
      if (fileMutationLocks.has(tabId)) return false;
      if (content !== undefined) get().updateFileWorkingCopy(tabId, content);
      const queuedGeneration = fileSaveGenerations.get(tabId) ?? 0;
      const previousSave = fileSaveQueues.get(tabId) ?? Promise.resolve(true);
      const queuedSave = previousSave
        .catch(() => false)
        .then(async () => {
          if ((fileSaveGenerations.get(tabId) ?? 0) !== queuedGeneration) return false;
          const state = get();
          const workingCopy = state.fileWorkingCopies[tabId];
          const activeOwnsTab = state.workspaceSession?.tabs.some(
            (candidate) => candidate.id === tabId,
          );
          const ownerWorkspaceId = workingCopy?.workspaceId ?? workspaceId;
          const session = activeOwnsTab
            ? state.workspaceSession
            : ownerWorkspaceId
              ? await window.hearth.getWorkspaceSession(ownerWorkspaceId)
              : undefined;
          const sessionTab = session?.tabs.find((candidate) => candidate.id === tabId);
          const fileTab =
            sessionTab?.kind === 'file' && sessionTab.status === 'ready' ? sessionTab : undefined;
          if (!session || !fileTab || fileTab.externalPath) return false;
          const relativePath = fileTab.relativePath;
          const nextContent = workingCopy?.content ?? fileTab.dirtyDraftContent;
          if (nextContent === undefined) return true;
          if (workingCopy && workingCopy.content === workingCopy.savedContent) return true;
          const diskBaseline = workingCopy?.diskBaseline ?? fileTab.diskBaseline;
          if (workingCopy?.conflict) return false;
          if (!diskBaseline) {
            let savedContent = '';
            let currentBaseline: FileDiskBaseline = { kind: 'missing' };
            const disk = await window.hearth.files
              .read(session.workspaceId, relativePath)
              .catch(() => undefined);
            if (disk?.kind === 'text') {
              savedContent = disk.content;
              currentBaseline = {
                kind: 'existing',
                mtime: disk.mtime,
                size: disk.size,
                etag: disk.etag,
              };
            }
            set((latestState) => ({
              fileWorkingCopies: {
                ...latestState.fileWorkingCopies,
                [tabId]: {
                  owner: 'file',
                  workspaceId: session.workspaceId,
                  relativePath,
                  content: nextContent,
                  savedContent,
                  revision: 1,
                  savedRevision: 0,
                  conflict: currentBaseline,
                },
              },
              workspaceError: desktopI18n.t('editor.saveConflict'),
            }));
            await persistWorkingCopyDrafts(session.workspaceId);
            return false;
          }
          const savedRevision = workingCopy?.revision ?? 0;
          try {
            const outcome = await window.hearth.files.writeTextConditional(
              session.workspaceId,
              relativePath,
              nextContent,
              diskBaseline,
            );
            if (outcome.status === 'conflict') {
              let savedContent = '';
              if (outcome.baseline.kind === 'existing') {
                const disk = await window.hearth.files
                  .read(session.workspaceId, fileTab.relativePath)
                  .catch(() => undefined);
                if (disk?.kind === 'text') savedContent = disk.content;
              }
              set((latestState) => {
                const current = latestState.fileWorkingCopies[tabId];
                const nextCopy: FileWorkingCopy = current
                  ? { ...current, conflict: outcome.baseline }
                  : {
                      owner: 'file',
                      workspaceId: session.workspaceId,
                      relativePath: fileTab.relativePath,
                      content: nextContent,
                      savedContent,
                      revision: 1,
                      savedRevision: 0,
                      diskBaseline,
                      conflict: outcome.baseline,
                    };
                return {
                  fileWorkingCopies: {
                    ...latestState.fileWorkingCopies,
                    [tabId]: nextCopy,
                  },
                  workspaceError: desktopI18n.t('editor.saveConflict'),
                };
              });
              await persistWorkingCopyDrafts(session.workspaceId);
              return false;
            }
            const result = outcome.result;
            cacheSavedText(session.workspaceId, relativePath, nextContent, result);
            if ((fileSaveGenerations.get(tabId) ?? 0) !== queuedGeneration) return false;
            set((latestState) => {
              const current = latestState.fileWorkingCopies[tabId];
              if (!current) return latestState;
              return {
                fileWorkingCopies: {
                  ...latestState.fileWorkingCopies,
                  [tabId]: {
                    ...current,
                    savedContent: nextContent,
                    savedRevision,
                    diskBaseline: {
                      kind: 'existing',
                      mtime: result.mtime,
                      size: result.size,
                      etag: result.etag,
                    },
                    conflict: undefined,
                  },
                },
              };
            });
            const latest = get().workspaceSession;
            await persistWorkingCopyDrafts(session.workspaceId);
            if (!workingCopy) {
              await mutateWorkspace(session.workspaceId, (latest) => ({
                ...latest,
                tabs: latest.tabs.map((candidate) => {
                  if (candidate.id !== tabId) return candidate;
                  if (candidate.kind === 'file' && candidate.status === 'ready') {
                    return {
                      ...candidate,
                      dirtyDraftContent: undefined,
                      diskBaseline: {
                        kind: 'existing' as const,
                        mtime: result.mtime,
                        size: result.size,
                        etag: result.etag,
                      },
                    };
                  }
                  return candidate;
                }),
                updatedAt: new Date().toISOString(),
              }));
            }
            const currentCopy = get().fileWorkingCopies[tabId];
            if (currentCopy && currentCopy.revision !== savedRevision) scheduleAutoSave(tabId);
            return true;
          } catch (reason) {
            set({ workspaceError: errorMessage(reason) });
            const current = get().fileWorkingCopies[tabId];
            if (current && current.content !== current.savedContent && !current.conflict)
              scheduleAutoSave(tabId);
            return false;
          }
        });
      let trackedSave: Promise<boolean>;
      trackedSave = queuedSave.finally(() => {
        if (fileSaveQueues.get(tabId) === trackedSave) fileSaveQueues.delete(tabId);
      });
      fileSaveQueues.set(tabId, trackedSave);
      return trackedSave;
    },

    async saveDirtyWorkingCopies(options) {
      try {
        const refs = await collectDirtyWorkingCopies();
        refs.sort((left, right) =>
          `${left.workspaceId}\0${left.relativePath}`.localeCompare(
            `${right.workspaceId}\0${right.relativePath}`,
          ),
        );
        for (const ref of refs) {
          if (await get().saveFileTab(ref.tabId, undefined, ref.workspaceId)) continue;
          if (options?.revealOnFailure) await revealDirtyWorkingCopy(ref);
          return false;
        }
        return true;
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
        return false;
      }
    },

    async resolveWorkingCopyConflict(tabId, action, diskContent, baseline) {
      set((state) => {
        const current = state.fileWorkingCopies[tabId];
        if (!current) return state;
        const revision = action === 'reload' ? current.revision + 1 : current.revision;
        return {
          fileWorkingCopies: {
            ...state.fileWorkingCopies,
            [tabId]:
              action === 'reload'
                ? {
                    ...current,
                    content: diskContent,
                    savedContent: diskContent,
                    revision,
                    savedRevision: revision,
                    diskBaseline: baseline,
                    conflict: undefined,
                  }
                : {
                    ...current,
                    savedContent: diskContent,
                    diskBaseline: baseline,
                    conflict: undefined,
                  },
          },
        };
      });
      const copy = get().fileWorkingCopies[tabId];
      if (copy) await persistWorkingCopyDrafts(copy.workspaceId);
    },

    async renameFileEntry(relativePath, name) {
      const session = get().workspaceSession;
      if (!session) throw new Error('Workspace is unavailable.');
      const affectedTabIds = new Set(
        session.tabs
          .filter(
            (tab): tab is FileTab =>
              tab.kind === 'file' &&
              tab.status === 'ready' &&
              !tab.externalPath &&
              isFilePathWithin(tab.relativePath, relativePath),
          )
          .map((tab) => tab.id),
      );
      for (const [tabId, copy] of Object.entries(get().fileWorkingCopies)) {
        if (
          copy.workspaceId === session.workspaceId &&
          isFilePathWithin(copy.relativePath, relativePath)
        )
          affectedTabIds.add(tabId);
      }
      for (const tabId of affectedTabIds) fileMutationLocks.add(tabId);
      await Promise.all([...affectedTabIds].map(quiesceFileSave));
      try {
        const outcome = await window.hearth.files.renameEntry(
          session.workspaceId,
          relativePath,
          name,
        );
        if (!outcome.ok) return outcome;
        const result = outcome.result;
        invalidateFileResource(session.workspaceId, result.previousRelativePath);
        invalidateFileResource(session.workspaceId, result.relativePath);
        set((state) => {
          const fileWorkingCopies = { ...state.fileWorkingCopies };
          for (const [tabId, copy] of Object.entries(fileWorkingCopies)) {
            if (
              copy.workspaceId === session.workspaceId &&
              isFilePathWithin(copy.relativePath, result.previousRelativePath)
            ) {
              fileWorkingCopies[tabId] = {
                ...copy,
                relativePath: replaceFilePathPrefix(
                  copy.relativePath,
                  result.previousRelativePath,
                  result.relativePath,
                ),
              };
            }
          }
          return { fileWorkingCopies, workspaceError: undefined };
        });
        await mutateWorkspace(session.workspaceId, (latest) => ({
          ...latest,
          tabs: latest.tabs.map((tab) => {
            if (
              tab.kind === 'file' &&
              tab.status === 'ready' &&
              !tab.externalPath &&
              isFilePathWithin(tab.relativePath, result.previousRelativePath)
            ) {
              const nextRelativePath = replaceFilePathPrefix(
                tab.relativePath,
                result.previousRelativePath,
                result.relativePath,
              );
              return {
                ...tab,
                relativePath: nextRelativePath,
                title: nextRelativePath.split('/').at(-1) ?? tab.title,
              };
            }
            if (
              tab.kind === 'git-diff' &&
              tab.status === 'ready' &&
              isFilePathWithin(tab.source.path, result.previousRelativePath)
            ) {
              const path = replaceFilePathPrefix(
                tab.source.path,
                result.previousRelativePath,
                result.relativePath,
              );
              const previousPath =
                tab.source.previousPath &&
                isFilePathWithin(tab.source.previousPath, result.previousRelativePath)
                  ? replaceFilePathPrefix(
                      tab.source.previousPath,
                      result.previousRelativePath,
                      result.relativePath,
                    )
                  : tab.source.previousPath;
              return {
                ...tab,
                title: path.split('/').at(-1) ?? tab.title,
                source: { ...tab.source, path, previousPath },
              };
            }
            return tab;
          }),
          updatedAt: new Date().toISOString(),
        }));
        return outcome;
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
        throw reason;
      } finally {
        for (const tabId of affectedTabIds) fileMutationLocks.delete(tabId);
      }
    },

    async trashFileEntry(relativePath) {
      const session = get().workspaceSession;
      if (!session) throw new Error('Workspace is unavailable.');
      const affectedTabIds = new Set(
        session.tabs
          .filter(
            (tab): tab is FileTab =>
              tab.kind === 'file' &&
              tab.status === 'ready' &&
              !tab.externalPath &&
              isFilePathWithin(tab.relativePath, relativePath),
          )
          .map((tab) => tab.id),
      );
      for (const [tabId, copy] of Object.entries(get().fileWorkingCopies)) {
        if (
          copy.workspaceId === session.workspaceId &&
          isFilePathWithin(copy.relativePath, relativePath)
        )
          affectedTabIds.add(tabId);
      }
      for (const tabId of affectedTabIds) fileMutationLocks.add(tabId);
      await Promise.all([...affectedTabIds].map(quiesceFileSave));
      const removedTabIds = new Set(affectedTabIds);
      try {
        await window.hearth.files.trashEntry(session.workspaceId, relativePath);
        invalidateFileResource(session.workspaceId, relativePath);
        await mutateWorkspace(session.workspaceId, (latest) => {
          let next = latest;
          for (const tab of latest.tabs) {
            const matches =
              tab.kind === 'file' && tab.status === 'ready' && !tab.externalPath
                ? isFilePathWithin(tab.relativePath, relativePath)
                : tab.kind === 'git-diff' && tab.status === 'ready'
                  ? isFilePathWithin(tab.source.path, relativePath)
                  : false;
            if (!matches) continue;
            removedTabIds.add(tab.id);
            next = removeWorkspaceTab(next, tab.id) ?? next;
          }
          return next === latest ? undefined : next;
        });
        set((state) => {
          const fileWorkingCopies = { ...state.fileWorkingCopies };
          for (const [tabId, copy] of Object.entries(fileWorkingCopies)) {
            if (
              removedTabIds.has(tabId) ||
              (copy.workspaceId === session.workspaceId &&
                isFilePathWithin(copy.relativePath, relativePath))
            ) {
              delete fileWorkingCopies[tabId];
            }
          }
          return { fileWorkingCopies, workspaceError: undefined };
        });
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
        throw reason;
      } finally {
        for (const tabId of affectedTabIds) fileMutationLocks.delete(tabId);
      }
    },

    async activateTab(tabId) {
      const session = get().workspaceSession;
      if (!session) return;
      // Fixed Sidebar tools clear their active resource without changing the Workspace's
      // last active tab. That resource must still be selectable when returning from a tool.
      if (
        session.activeTabId === tabId &&
        (!session.sidebar.tabIds.includes(tabId) || session.sidebar.activeTabId === tabId)
      ) {
        get().clearVisibleAgentUnread();
        return;
      }
      const previousTabId = session.activeTabId;
      const activation = persistWorkspace(activateWorkspaceTab(session, tabId));
      if (get().autoSaveMode === 'on-focus-change' && previousTabId)
        void get().saveFileTab(previousTabId);
      await activation;
      get().clearVisibleAgentUnread();
    },

    /** Pins one main-area preview Tab while preserving its resource and exact placement. */
    async pinTab(tabId) {
      const pending = workspaceTabPinPromises.get(tabId);
      if (pending) return pending;
      const session = get().workspaceSession;
      if (!session) return;
      const next = pinWorkspaceTab(session, tabId);
      if (next === session) return;
      let operation!: Promise<void>;
      operation = persistWorkspace(next).finally(() => {
        if (workspaceTabPinPromises.get(tabId) === operation) workspaceTabPinPromises.delete(tabId);
      });
      workspaceTabPinPromises.set(tabId, operation);
      await operation;
    },

    async closeTab(tabId, confirmedRunningProcess = false, targetWorkspaceId) {
      const initial = targetWorkspaceId
        ? get().workspaceSessions[targetWorkspaceId]
        : get().workspaceSession;
      if (!initial || closingTabs.has(tabId)) return;
      const fileTab = initial.tabs.find(
        (tab): tab is FileTab => tab.id === tabId && tab.kind === 'file' && tab.status === 'ready',
      );
      const chatTab = initial.tabs.find(
        (tab): tab is ChatTab => tab.id === tabId && tab.kind === 'chat' && tab.status === 'ready',
      );
      const browserTab = initial.tabs.find(
        (tab): tab is BrowserTab =>
          tab.id === tabId && tab.kind === 'browser' && tab.status === 'ready',
      );
      const dirty = fileTab ? isFileTabDirty(get(), fileTab) : false;
      if (dirty && !confirmedRunningProcess) {
        set({ fileCloseConfirmation: { tabId } });
        return;
      }
      const workspaceId = initial.workspaceId;
      const target = { workspaceId, tabId };
      const child = tabWindows.get(tabTargetKey(target));
      let surfaceMoved = false;
      const surface = child ? tabSurfaces.get(tabTargetKey(target)) : undefined;
      const previousVisibility = surface?.container.style.visibility;
      const terminalTab = TerminalTabSchema.safeParse(initial.tabs.find((tab) => tab.id === tabId));
      const next = removeWorkspaceTab(initial, tabId);
      if (!next) return;
      closingTabs.add(tabId);
      const retainsSurface = terminalTab.success || Boolean(browserTab) || Boolean(child);
      let removedFromSession = false;
      let removal: Promise<void> | undefined;
      const operation = (async () => {
        try {
          if (terminalTab.success) {
            const result = await window.hearth.terminal.closeTab({
              workspaceId,
              tabId: terminalTab.data.id,
              confirmedRunningProcess,
            });
            if (result.status === 'confirmation-required') {
              closingTabs.delete(tabId);
              set({
                terminalCloseConfirmation: { workspaceId, tabId, processes: result.processes },
              });
              return;
            }
          }
          if (child) {
            if (chatTab) {
              await chatEditDraftFlushers.get(chatTab.threadId)?.();
              await chatEditDraftWrites.get(chatTab.threadId);
              await flushChatDraft(chatTab.threadId);
            }
            await window.hearth.detachedTabs.setClosing(target, true);
          }
          if (retainsSurface) {
            set((state) => ({
              pendingTabClosures: { ...state.pendingTabClosures, [tabId]: true },
            }));
          }
          removedFromSession = true;
          if (terminalTab.success || child || targetWorkspaceId) {
            removal = mutateWorkspace(
              workspaceId,
              (latest) => removeWorkspaceTab(latest, tabId) ?? latest,
              { propagateErrors: true },
            );
          } else {
            removal = persistWorkspace(next);
          }
          const cleanup =
            chatTab && !child
              ? flushChatDraft(chatTab.threadId)
              : browserTab
                ? window.hearth.browser.closeTab(browserTab.id).catch(() => null)
                : Promise.resolve();
          await Promise.all([removal, cleanup]);
          if (child) {
            // Reclaim DOM only after saving, invisibly, without presenting it in Main.
            if (surface) surface.container.style.visibility = 'hidden';
            await moveTabSurface(target);
            surfaceMoved = true;
            await window.hearth.detachedTabs.cancel(target);
          }
          const autoSaveTimer = autoSaveTimers.get(tabId);
          if (autoSaveTimer !== undefined) globalThis.clearTimeout(autoSaveTimer);
          autoSaveTimers.delete(tabId);
          releasePendingExternalFileAccess(tabId);
          deleteDiffDisplayState(tabId);
          clearFileViewerSessionState(`${workspaceId}:${tabId}:`);
          set((state) => {
            const fileWorkingCopies = { ...state.fileWorkingCopies };
            delete fileWorkingCopies[tabId];
            const fileNavigationTargets = { ...state.fileNavigationTargets };
            delete fileNavigationTargets[tabId];
            const chatScrollByThread = { ...state.chatScrollByThread };
            if (chatTab) {
              delete chatScrollByThread[chatTab.threadId];
            }
            const pendingTabClosures = { ...state.pendingTabClosures };
            delete pendingTabClosures[tabId];
            return {
              fileWorkingCopies,
              fileNavigationTargets,
              chatScrollByThread,
              pendingTabClosures,
            };
          });
          if (chatTab) retainChatThread(chatTab.threadId);
        } catch (reason) {
          const current = get().workspaceSessions[workspaceId];
          const restored =
            removedFromSession && (terminalTab.success || child || targetWorkspaceId) && current
              ? restoreRemovedWorkspaceTab(current, initial, next, tabId)
              : undefined;
          set((state) => {
            const pendingTabClosures = { ...state.pendingTabClosures };
            delete pendingTabClosures[tabId];
            return {
              ...(restored
                ? {
                    workspaceSessions: {
                      ...state.workspaceSessions,
                      [restored.workspaceId]: restored,
                    },
                  }
                : {}),
              pendingTabClosures,
              workspaceError: errorMessage(reason),
            };
          });
          if (child && !child.closed) {
            try {
              if (surfaceMoved) await moveTabSurface(target, child);
            } finally {
              if (surface) surface.container.style.visibility = previousVisibility ?? '';
              await window.hearth.detachedTabs.setClosing(target, false);
            }
          }
          if (child) toast.error(errorMessage(reason));
        } finally {
          closingTabs.delete(tabId);
        }
      })();
      tabCloseTasks.add(operation);
      try {
        await operation;
      } finally {
        tabCloseTasks.delete(operation);
      }
    },

    async confirmTerminalClose() {
      const confirmation = get().terminalCloseConfirmation;
      if (!confirmation) return;
      set({ terminalCloseConfirmation: undefined });
      await get().closeTab(confirmation.tabId, true, confirmation.workspaceId);
    },

    cancelTerminalClose() {
      set({ terminalCloseConfirmation: undefined });
    },

    async confirmChatClose() {
      const confirmation = get().chatCloseConfirmation;
      if (!confirmation) return;
      set({ chatCloseConfirmation: undefined });
      await get().closeTab(confirmation.tabId, true);
    },

    cancelChatClose() {
      set({ chatCloseConfirmation: undefined });
    },

    async confirmFileClose(save) {
      const confirmation = get().fileCloseConfirmation;
      if (!confirmation) return;
      if (save) {
        if (!(await get().saveFileTab(confirmation.tabId))) {
          const session = get().workspaceSession;
          if (session && session.activeTabId !== confirmation.tabId) {
            await persistWorkspace(activateWorkspaceTab(session, confirmation.tabId));
          }
          set({ fileCloseConfirmation: undefined });
          return;
        }
        const sessionTab = get().workspaceSession?.tabs.find(
          (candidate) => candidate.id === confirmation.tabId,
        );
        if (
          sessionTab?.kind === 'file' &&
          sessionTab.status === 'ready' &&
          isFileTabDirty(get(), sessionTab)
        )
          return;
      } else {
        await quiesceFileSave(confirmation.tabId);
      }
      set({ fileCloseConfirmation: undefined });
      await get().closeTab(confirmation.tabId, true);
    },

    cancelFileClose() {
      set({ fileCloseConfirmation: undefined });
    },

    async requestApplicationClose(request) {
      set({
        applicationCloseConfirmation: false,
        applicationCloseRequest: request,
      });
      try {
        await waitForTabCloseTasks();
        await get().flushAllChatDrafts();
        for (const [workspaceId, timer] of workingCopyDraftTimers) {
          globalThis.clearTimeout(timer);
          workingCopyDraftTimers.delete(workspaceId);
        }
        const workspaceIds = new Set(
          Object.values(get().fileWorkingCopies).map((copy) => copy.workspaceId),
        );
        await Promise.all(
          [...workspaceIds].map((workspaceId) =>
            persistWorkingCopyDrafts(workspaceId, { propagateErrors: true }),
          ),
        );
        if (get().applicationCloseRequest?.requestId !== request.requestId) return;
        if ((await collectDirtyWorkingCopies()).length === 0) {
          finishApplicationCloseRequest(request.requestId, true);
          return;
        }
        if (get().applicationCloseRequest?.requestId === request.requestId) {
          set({ applicationCloseConfirmation: true });
        }
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
        finishApplicationCloseRequest(request.requestId, false);
      }
    },

    async confirmApplicationClose(save) {
      const request = get().applicationCloseRequest;
      if (!request) return;
      set({ applicationCloseConfirmation: false });
      try {
        await waitForTabCloseTasks();
        await get().flushAllChatDrafts();
        const refs = await collectDirtyWorkingCopies();
        const workspaceIds = new Set([
          ...Object.values(get().fileWorkingCopies).map((copy) => copy.workspaceId),
          ...refs.map((ref) => ref.workspaceId),
        ]);
        if (save) {
          if (!(await get().saveDirtyWorkingCopies({ revealOnFailure: true }))) {
            finishApplicationCloseRequest(request.requestId, false);
            return;
          }
          await Promise.all(
            [...workspaceIds].map((workspaceId) =>
              persistWorkingCopyDrafts(workspaceId, { propagateErrors: true }),
            ),
          );
        } else {
          for (const timer of autoSaveTimers.values()) globalThis.clearTimeout(timer);
          autoSaveTimers.clear();
          await Promise.all(Object.keys(get().fileWorkingCopies).map(quiesceFileSave));
          await Promise.all([...workspaceIds].map(discardWorkingCopyDrafts));
          const discardedIds = new Set(refs.map((ref) => ref.tabId));
          set((state) => {
            const fileWorkingCopies = { ...state.fileWorkingCopies };
            for (const tabId of discardedIds) delete fileWorkingCopies[tabId];
            return { fileWorkingCopies };
          });
        }
        finishApplicationCloseRequest(request.requestId, true);
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
        finishApplicationCloseRequest(request.requestId, false);
      }
    },

    cancelApplicationClose() {
      const request = get().applicationCloseRequest;
      if (request) finishApplicationCloseRequest(request.requestId, false);
    },

    async reorderTabs(groupId, orderedIds, movedTabId) {
      const session = get().workspaceSession;
      if (!session) return;
      const next = reorderWorkspaceGroupTabs(session, groupId, orderedIds, movedTabId);
      if (next === session) return;
      await persistWorkspace(next);
    },

    /** Persists one completed native Sidebar reorder without moving individual resources. */
    async reorderSidebarTabs(orderedIds) {
      const session = get().workspaceSession;
      if (!session) return;
      const next = reorderWorkspaceSidebarTabs(session, orderedIds);
      if (next !== session) await persistWorkspace(next);
    },

    async moveTab(tabId, target) {
      const session = get().workspaceSession;
      if (!session) return;
      const next = moveWorkspaceTab(session, tabId, target);
      if (next === session) return;
      await persistWorkspace(next);
    },

    async setWorkspaceSplitRatio(path, ratio) {
      const session = get().workspaceSession;
      if (!session) return;
      const next = setWorkspaceSplitRatio(session, path, ratio);
      if (next === session) return;
      await persistWorkspace(next);
    },

    async resolveDefaultTerminalTitle(workspaceId, tabId, title) {
      try {
        await mutateWorkspace(workspaceId, (session) => {
          const tab = session.tabs.find((candidate) => candidate.id === tabId);
          if (
            !tab ||
            tab.kind !== 'terminal' ||
            tab.customTitle !== null ||
            tab.title !== DEFAULT_TAB_TITLES.terminal
          )
            return undefined;
          return {
            ...session,
            tabs: session.tabs.map((candidate) =>
              candidate.id === tabId ? { ...candidate, title } : candidate,
            ),
            updatedAt: new Date().toISOString(),
          };
        });
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
      }
    },

    async setTerminalTitle(workspaceId, tabId, title) {
      const normalizedTitle = title.trim();
      if (!normalizedTitle) return;
      try {
        await mutateWorkspace(workspaceId, (session) => {
          const tab = session.tabs.find((candidate) => candidate.id === tabId);
          if (!tab || tab.kind !== 'terminal' || tab.customTitle === normalizedTitle)
            return undefined;
          return {
            ...session,
            tabs: session.tabs.map((candidate) =>
              candidate.id === tabId ? { ...candidate, customTitle: normalizedTitle } : candidate,
            ),
            updatedAt: new Date().toISOString(),
          };
        });
      } catch (reason) {
        set({ workspaceError: errorMessage(reason) });
      }
    },

    async setWorkspaceSidebarTool(activeTool) {
      const session = get().workspaceSession;
      if (!session) return;
      if (session.sidebar.activeTabId && get().autoSaveMode === 'on-focus-change')
        void get().saveFileTab(session.sidebar.activeTabId);
      await mutateWorkspace(session.workspaceId, (current) =>
        openWorkspaceSidebarTool(current, activeTool),
      );
    },
    async closeWorkspaceSidebarTool(tool) {
      const session = get().workspaceSession;
      if (!session) return;
      await mutateWorkspace(session.workspaceId, (current) =>
        closeWorkspaceSidebarTool(current, tool),
      );
    },
    async openSimulatorTab(threadId) {
      const session = get().workspaceSession;
      if (!session) return;
      const id = `simulator:${session.workspaceId}:${threadId ?? 'unbound'}`;
      const existing = session.tabs.find((tab) => tab.id === id);
      // Reopening an existing view preserves the location chosen by dragging it.
      if (existing) {
        await get().activateTab(id);
        if (session.sidebar.tabIds.includes(id)) await get().setWorkspaceSidebarVisible(true);
        return;
      }
      const next = insertWorkspaceTab(session, {
        id,
        kind: 'simulator',
        status: 'ready',
        title: 'Devices',
        workspaceId: session.workspaceId,
        threadId: threadId ?? null,
        createdAt: new Date().toISOString(),
      });
      await persistWorkspace(moveWorkspaceTab(next, id, { kind: 'sidebar' }));
    },
    setWorkspaceSidebarVisible: (visible) => updateWorkspaceSidebar({ visible }),
    setWorkspaceSidebarWidth: (width) => updateWorkspaceSidebar({ width }),

    activeView: 'workbench',
    previousViewBeforeSettings: 'workbench',
    settingsSection: 'general',
    shellSidebarOpen: readSidebarOpen(),
    shellSidebarWidth: readSidebarWidth(),
    addProjectOpen: false,
    openSettings(section) {
      const activeView = get().activeView;
      set({
        activeView: 'settings',
        previousViewBeforeSettings:
          activeView === 'settings' ? get().previousViewBeforeSettings : activeView,
        settingsSection: section ?? get().settingsSection,
      });
    },
    closeSettings() {
      set({
        activeView: get().previousViewBeforeSettings,
      });
    },
    setSettingsSection: (settingsSection) => set({ settingsSection }),
    setShellSidebarOpen(open) {
      writeShellPreference(SIDEBAR_OPEN_STORAGE_KEY, String(open));
      set({ shellSidebarOpen: open });
    },
    setShellSidebarWidth(width) {
      const constrained = clampSidebarWidth(width);
      writeShellPreference(SIDEBAR_WIDTH_STORAGE_KEY, String(constrained));
      set({ shellSidebarWidth: constrained });
    },
    setAddProjectOpen: (addProjectOpen) => set({ addProjectOpen }),

    appearance: readAppearance(),
    theme: readStoredTheme(),
    resolvedTheme: 'light',
    uiFontFamilies: readStoredFontFamilies(UI_FONT_FAMILIES_STORAGE_KEY),
    codeFontFamilies: readStoredFontFamilies(CODE_FONT_FAMILIES_STORAGE_KEY),
    uiFontSize: readStoredUiFontSize(),
    codeFontSize: readStoredCodeFontSize(),
    pointerCursorEnabled: readStoredPointerCursor(),
    autoSaveMode: readStoredAutoSaveMode(),
    autoSaveDelayMs: readStoredAutoSaveDelay(),
    defaultDiffLayout: readStoredDefaultDiffLayout(),
    languagePreference: readLanguagePreference(),
    locale: 'en',
    preferredSystemLanguages: [],
    availableExternalApplications: [],
    externalApplicationsLoading: true,
    externalApplicationsError: undefined,
    defaultExternalApplicationId: readDefaultExternalApplication(),
    notificationPreferences: readNotificationPreferences(),
    setNotificationPreference(key, value) {
      writeNotificationPreference(key, value);
      set((state) => ({
        notificationPreferences: { ...state.notificationPreferences, [key]: value },
      }));
    },
    initializeTheme() {
      const resolvedTheme = applyTheme(get().theme);
      applyAppearance(get().appearance, resolvedTheme);
      set({ resolvedTheme });
    },
    syncSystemTheme() {
      if (get().theme === 'system') {
        const resolvedTheme = applyTheme('system');
        applyAppearance(get().appearance, resolvedTheme);
        set({ resolvedTheme });
      }
    },
    setTheme(theme) {
      writeStoredTheme(theme);
      const resolvedTheme = applyTheme(theme);
      applyAppearance(get().appearance, resolvedTheme);
      set({ theme, resolvedTheme });
    },
    setColorTheme(series) {
      const appearance = { ...get().appearance, series: getColorTheme(series).id };
      saveAppearance(appearance);
      applyAppearance(appearance, get().resolvedTheme);
      set({ appearance });
    },
    setThemeColor(field, value) {
      const color = value === undefined ? undefined : normalizeThemeColor(value);
      if (value !== undefined && !color) return;
      const appearance = updateAppearanceColor(get().appearance, get().resolvedTheme, field, color);
      saveAppearance(appearance);
      applyAppearance(appearance, get().resolvedTheme);
      set({ appearance });
    },
    resetThemeColors() {
      const appearance = updateAppearanceColor(get().appearance, get().resolvedTheme);
      saveAppearance(appearance);
      applyAppearance(appearance, get().resolvedTheme);
      set({ appearance });
    },
    initializeTypography() {
      applyFontFamilies(get().uiFontFamilies, get().codeFontFamilies);
      applyTypography(get().uiFontSize, get().codeFontSize);
    },
    setUiFontFamilies(families) {
      const uiFontFamilies = normalizeFontFamilies(families);
      writeStoredFontFamilies(UI_FONT_FAMILIES_STORAGE_KEY, uiFontFamilies);
      applyFontFamilies(uiFontFamilies, get().codeFontFamilies);
      set({ uiFontFamilies });
    },
    setCodeFontFamilies(families) {
      const codeFontFamilies = normalizeFontFamilies(families);
      writeStoredFontFamilies(CODE_FONT_FAMILIES_STORAGE_KEY, codeFontFamilies);
      applyFontFamilies(get().uiFontFamilies, codeFontFamilies);
      set({ codeFontFamilies });
    },
    setUiFontSize(size) {
      const uiFontSize = clampFontSize(size, MIN_UI_FONT_SIZE, MAX_UI_FONT_SIZE);
      writeStoredFontSize(UI_FONT_SIZE_STORAGE_KEY, uiFontSize);
      applyTypography(uiFontSize, get().codeFontSize);
      set({ uiFontSize });
    },
    setCodeFontSize(size) {
      const codeFontSize = clampFontSize(size, MIN_CODE_FONT_SIZE, MAX_CODE_FONT_SIZE);
      writeStoredFontSize(CODE_FONT_SIZE_STORAGE_KEY, codeFontSize);
      applyTypography(get().uiFontSize, codeFontSize);
      set({ codeFontSize });
    },
    initializePointerCursor() {
      applyPointerCursor(get().pointerCursorEnabled);
    },
    setPointerCursorEnabled(pointerCursorEnabled) {
      writeStoredPointerCursor(pointerCursorEnabled);
      applyPointerCursor(pointerCursorEnabled);
      set({ pointerCursorEnabled });
    },
    setAutoSaveMode(autoSaveMode) {
      writeAutoSavePreference(AUTO_SAVE_MODE_STORAGE_KEY, autoSaveMode);
      set({ autoSaveMode });
      if (autoSaveMode !== 'after-delay') {
        for (const timer of autoSaveTimers.values()) globalThis.clearTimeout(timer);
        autoSaveTimers.clear();
      } else {
        for (const [tabId, copy] of Object.entries(get().fileWorkingCopies)) {
          if (copy.content !== copy.savedContent && !copy.conflict) scheduleAutoSave(tabId);
        }
      }
    },
    setAutoSaveDelayMs(delayMs) {
      const autoSaveDelayMs = clampAutoSaveDelay(delayMs);
      writeAutoSavePreference(AUTO_SAVE_DELAY_STORAGE_KEY, String(autoSaveDelayMs));
      set({ autoSaveDelayMs });
      if (get().autoSaveMode === 'after-delay') {
        for (const [tabId, copy] of Object.entries(get().fileWorkingCopies)) {
          if (copy.content !== copy.savedContent && !copy.conflict) scheduleAutoSave(tabId);
        }
      }
    },
    setDefaultDiffLayout(defaultDiffLayout) {
      writeStoredDefaultDiffLayout(defaultDiffLayout);
      set({ defaultDiffLayout });
    },
    initializeLanguage(preferredSystemLanguages, locale) {
      set({ preferredSystemLanguages, locale });
    },
    async setLanguagePreference(languagePreference) {
      const locale = resolveLanguagePreference(languagePreference, get().preferredSystemLanguages);
      writeLanguagePreference(languagePreference);
      await desktopI18n.changeLanguage(locale);
      await window.hearth.setLocale(locale).catch(() => null);
      document.documentElement.lang = locale;
      set({ languagePreference, locale });
    },
    async loadExternalApplications() {
      if (externalApplicationLoadPromise) return externalApplicationLoadPromise;
      set({ externalApplicationsLoading: true });
      externalApplicationLoadPromise = window.hearth.externalApplications
        .list()
        .then((availableExternalApplications) => {
          set({
            availableExternalApplications,
            externalApplicationsError: undefined,
          });
        })
        .catch((reason) => {
          set({ externalApplicationsError: errorMessage(reason) });
        })
        .finally(() => {
          externalApplicationLoadPromise = undefined;
          set({ externalApplicationsLoading: false });
        });
      return externalApplicationLoadPromise;
    },
    setDefaultExternalApplication(defaultExternalApplicationId) {
      writeDefaultExternalApplication(defaultExternalApplicationId);
      set({ defaultExternalApplicationId });
    },

    providerEntries: [],
    workspaceProviderEntries: {},
    workspaceProviderAccounts: {},
    providerAccountStates: [],
    providerAccountUsage: [],
    providerAccountActionIds: [],
    providerApplicationSettings: undefined,
    providerApplicationSettingsSaving: false,
    providersLoading: false,
    providersRefreshingAll: false,
    providerRefreshingIds: [],
    providerSavingIds: [],
    providerMaintainingIds: [],
    providersUpdatingAll: false,
    providersError: undefined,
    applyProviderChanged(event) {
      if (event.host?.kind === 'ssh') {
        const id = event.host.connectionProfileId;
        workspaceProviderRevisions.set(id, (workspaceProviderRevisions.get(id) ?? 0) + 1);
        const workspaces = get().projects.flatMap((project) =>
          project.workspaces.filter((workspace) => {
            const owner = project.hostBindings?.find(
              (binding) => binding.id === workspace.bindingId,
            )?.host;
            return owner?.kind === 'ssh' && owner.connectionProfileId === id;
          }),
        );
        set((state) => {
          const workspaceProviderEntries = { ...state.workspaceProviderEntries };
          for (const workspace of workspaces)
            if (workspaceProviderEntries[workspace.id])
              workspaceProviderEntries[workspace.id] = workspaceProviderEntries[workspace.id]!.map(
                (entry) =>
                  entry.config.instanceId === event.providerInstanceId
                    ? {
                        ...entry,
                        snapshot: event.payload.snapshot,
                        terminalLaunchable: event.payload.terminalLaunchable,
                        maintenance: event.payload.maintenance,
                      }
                    : entry,
              );
          return { workspaceProviderEntries };
        });
        // Refresh account selection and configs on the same host without mutating local Providers.
        if (workspaces[0])
          void get()
            .loadWorkspaceProviders(workspaces[0])
            .catch(() => undefined);
        return;
      }
      set((state) => ({
        providerEntries: state.providerEntries.map((entry) =>
          entry.config.instanceId === event.providerInstanceId
            ? {
                ...entry,
                snapshot: event.payload.snapshot,
                terminalLaunchable: event.payload.terminalLaunchable,
                maintenance: event.payload.maintenance,
              }
            : entry,
        ),
        providerApplicationSettings: event.payload.applicationSettings,
      }));
    },
    applyProviderAccountUsageUpdated(event) {
      set((state) => ({
        providerAccountUsage: replaceProviderAccountUsage(
          state.providerAccountUsage,
          event.payload.snapshot,
        ),
      }));
    },
    async refreshProviderAccountUsage(input = {}) {
      const providerAccountUsage = await window.hearth.providers.refreshAccountUsage(input);
      set({ providerAccountUsage });
    },
    async consumeCodexResetCredit(input) {
      const result = await runProviderAccountAction(
        set,
        `reset-credit:${input.providerInstanceId}:${input.accountId ?? 'system'}`,
        () => window.hearth.providers.consumeCodexReset(input),
        () => undefined,
      );
      if (result.snapshot)
        set((state) => ({
          providerAccountUsage: replaceProviderAccountUsage(
            state.providerAccountUsage,
            result.snapshot!,
          ),
        }));
      return result;
    },
    async loadProviders() {
      if (providerLoadPromise) return providerLoadPromise;
      set({ providersLoading: true });
      // Account states may wait on Keychain checks, so they never hold back the Provider list.
      void window.hearth.providers.listAccounts().then(
        (providerAccountStates) => set({ providerAccountStates }),
        (reason) => set({ providersError: errorMessage(reason) }),
      );
      void window.hearth.providers.listAccountUsage().then(
        (providerAccountUsage) => set({ providerAccountUsage }),
        (reason) => set({ providersError: errorMessage(reason) }),
      );
      providerLoadPromise = Promise.all([
        window.hearth.providers.list(),
        window.hearth.providers.getApplicationSettings(),
      ])
        .then(([providerEntries, providerApplicationSettings]) => {
          set({
            providerEntries,
            providerApplicationSettings,
            providersError: undefined,
          });
        })
        .catch((reason) => set({ providersError: errorMessage(reason) }))
        .finally(() => {
          providerLoadPromise = undefined;
          set({ providersLoading: false });
        });
      return providerLoadPromise;
    },
    async updateProvider(patch) {
      const previous = providerSaveQueues.get(patch.instanceId) ?? Promise.resolve();
      const operation = previous
        .catch(() => undefined)
        .then(async () => {
          set((state) => ({
            providerSavingIds: [...new Set([...state.providerSavingIds, patch.instanceId])],
            providersError: undefined,
          }));
          try {
            const entry = await window.hearth.providers.update(patch);
            const providerApplicationSettings =
              await window.hearth.providers.getApplicationSettings();
            set({
              providerEntries: get().providerEntries.map((current) =>
                current.config.instanceId === entry.config.instanceId ? entry : current,
              ),
              providerApplicationSettings,
            });
            return entry;
          } catch (reason) {
            set({ providersError: errorMessage(reason) });
            throw reason;
          } finally {
            set((state) => ({
              providerSavingIds: state.providerSavingIds.filter((id) => id !== patch.instanceId),
            }));
          }
        });
      providerSaveQueues.set(patch.instanceId, operation);
      try {
        return await operation;
      } finally {
        if (providerSaveQueues.get(patch.instanceId) === operation)
          providerSaveQueues.delete(patch.instanceId);
      }
    },
    async deleteProvider(instanceId) {
      const result = await window.hearth.providers.delete(instanceId);
      clearProviderSettingsSessionState(instanceId);
      set({
        providerEntries: get().providerEntries.filter(
          (entry) => entry.config.instanceId !== instanceId,
        ),
        providerAccountStates: get().providerAccountStates.filter(
          (state) => state.providerInstanceId !== instanceId,
        ),
        providerAccountUsage: get().providerAccountUsage.filter(
          (snapshot) => snapshot.providerInstanceId !== instanceId,
        ),
        providerApplicationSettings: result.settings,
      });
    },
    async refreshProviders(instanceId) {
      const current = get();
      if (instanceId) {
        if (current.providersRefreshingAll || current.providerRefreshingIds.includes(instanceId))
          return;
        set((state) => ({
          providerRefreshingIds: [...state.providerRefreshingIds, instanceId],
          providersError: undefined,
        }));
      } else {
        if (current.providersRefreshingAll || current.providerRefreshingIds.length > 0) return;
        set({ providersRefreshingAll: true, providersError: undefined });
      }
      try {
        set({
          providerEntries: await window.hearth.providers.refresh(instanceId),
        });
        set({
          providerApplicationSettings: await window.hearth.providers.getApplicationSettings(),
        });
      } catch (reason) {
        set({ providersError: errorMessage(reason) });
      } finally {
        if (instanceId) {
          set((state) => ({
            providerRefreshingIds: state.providerRefreshingIds.filter((id) => id !== instanceId),
          }));
        } else {
          set({ providersRefreshingAll: false });
        }
      }
    },
    async updateProviderApplicationSettings(patch) {
      set({ providerApplicationSettingsSaving: true });
      const operation = providerApplicationSettingsSaveTail
        .catch(() => undefined)
        .then(async () => {
          try {
            const providerApplicationSettings =
              await window.hearth.providers.updateApplicationSettings(patch);
            set({ providerApplicationSettings, providersError: undefined });
            return providerApplicationSettings;
          } catch (reason) {
            set({ providersError: errorMessage(reason) });
            throw reason;
          }
        });
      providerApplicationSettingsSaveTail = operation;
      try {
        return await operation;
      } finally {
        if (providerApplicationSettingsSaveTail === operation) {
          providerApplicationSettingsSaveTail = Promise.resolve();
          set({ providerApplicationSettingsSaving: false });
        }
      }
    },
    async addProviderAccount(instanceId) {
      const result = await runProviderAccountAction(
        set,
        `add:${instanceId}`,
        () => window.hearth.providers.addAccount(instanceId),
        (value) => (value.status === 'completed' ? value.state : undefined),
      );
      return result.status;
    },
    async cancelProviderAccountLogin(instanceId) {
      await window.hearth.providers.cancelAccountLogin(instanceId);
    },
    async reauthenticateProviderAccount(instanceId, accountId) {
      const result = await runProviderAccountAction(
        set,
        `reauth:${accountId}`,
        () => window.hearth.providers.reauthenticateAccount(instanceId, accountId),
        (value) => (value.status === 'completed' ? value.state : undefined),
      );
      return result.status;
    },
    async selectProviderAccount(instanceId, accountId) {
      await runProviderAccountAction(
        set,
        `select:${instanceId}`,
        () => window.hearth.providers.selectAccount(instanceId, accountId),
        (value) => value,
      );
    },
    async removeProviderAccount(instanceId, accountId) {
      await runProviderAccountAction(
        set,
        `remove:${accountId}`,
        () => window.hearth.providers.removeAccount(instanceId, accountId),
        (value) => value,
      );
      // Conversations on this instance must re-check whether their account still exists.
      set((state) => ({
        chatThreads: Object.fromEntries(
          Object.entries(state.chatThreads).map(([threadId, value]) => [
            threadId,
            value.snapshot?.thread.providerInstanceId === instanceId
              ? { ...value, sessionAccess: undefined }
              : value,
          ]),
        ),
      }));
    },
    async updateAllProviders() {
      if (get().providersUpdatingAll || get().providerMaintainingIds.length) return;
      const ids = availableProviderUpdates(get().providerEntries)
        .filter((entry) => providerUpdateMethod(entry)?.direct)
        .map((entry) => entry.config.instanceId);
      if (!ids.length) return;
      set({ providersUpdatingAll: true });
      try {
        // Serial execution preserves the existing native command confirmation for each Provider.
        for (const instanceId of ids) {
          const entry = availableProviderUpdates(get().providerEntries).find(
            (item) => item.config.instanceId === instanceId,
          );
          const method = entry && providerUpdateMethod(entry);
          if (!method?.direct) continue;
          await get()
            .maintainProvider({ instanceId, action: 'update', methodId: method.id })
            .catch(() => {
              // The single-Provider action already reports the failure; other updates can proceed.
            });
        }
      } finally {
        set({ providersUpdatingAll: false });
      }
    },
    async maintainProvider(input) {
      const current = get();
      if (current.providerMaintainingIds.includes(input.instanceId)) return;
      const displayName =
        current.providerEntries.find((item) => item.config.instanceId === input.instanceId)?.config
          .displayName ?? input.instanceId;
      set((state) => ({
        providerMaintainingIds: [...state.providerMaintainingIds, input.instanceId],
      }));
      try {
        const result = await window.hearth.providers.maintain(input);
        if (!result) return;
        await get().refreshProviders(input.instanceId);
        const successKey =
          input.action === 'update'
            ? 'settings.providers.updateSucceeded'
            : 'settings.providers.installSucceeded';
        const latestVersion =
          get().providerEntries.find((item) => item.config.instanceId === input.instanceId)
            ?.maintenance.latestVersion ?? '';
        toast.success(desktopI18n.t(successKey, { name: displayName, version: latestVersion }));
      } catch (reason) {
        const failureKey =
          input.action === 'update'
            ? 'settings.providers.updateFailed'
            : 'settings.providers.installFailed';
        toast.error(
          desktopI18n.t(failureKey, {
            name: displayName,
            error: userErrorMessage(reason, 'userErrors.settings'),
          }),
        );
        throw reason;
      } finally {
        set((state) => ({
          providerMaintainingIds: state.providerMaintainingIds.filter(
            (id) => id !== input.instanceId,
          ),
        }));
      }
    },
  } as AppStore);
});

// Keep action and completion consumers on the same metadata as the Sidebar.
useAgentNavigation.subscribe(({ workspaces }) => {
  useAppStore.setState({ workspaceAgentSummaries: workspaceAgentNavigationSummaries(workspaces) });
  useAppStore.getState().clearVisibleAgentUnread();
});

/** Serializes async attachment imports with version changes, then resolves the Tab's current Thread. */
export function withChatDraftMutation<T>(
  threadId: ThreadId,
  write: (currentThreadId: ThreadId) => Promise<T>,
): Promise<T> {
  const operation = (async () => {
    const initial = useAppStore.getState();
    if (!initial.chatThreads[threadId]?.snapshot) await initial.loadChatThread(threadId);
    return withChatDraftMutationLoaded(threadId, write);
  })();
  chatContextMutations.add(operation);
  void operation.finally(() => chatContextMutations.delete(operation)).catch(() => undefined);
  return operation;
}
async function withChatDraftMutationLoaded<T>(
  threadId: ThreadId,
  write: (currentThreadId: ThreadId) => Promise<T>,
): Promise<T> {
  const initial = useAppStore.getState();
  const workspaceId = initial.chatThreads[threadId]?.snapshot?.thread.workspaceId;
  if (!workspaceId) throw new Error('The Chat is unavailable.');
  const tabId = initial.workspaceSessions[workspaceId]?.tabs.find(
    (tab) => tab.kind === 'chat' && tab.threadId === threadId,
  )?.id;
  return enqueueWorkspaceMutation(workspaceId, async () => {
    const tab = tabId
      ? useAppStore.getState().workspaceSessions[workspaceId]?.tabs.find((tab) => tab.id === tabId)
      : undefined;
    if (tabId && (!tab || tab.kind !== 'chat' || tab.status !== 'ready'))
      throw new Error('The Chat Tab is unavailable.');
    return write(tab?.kind === 'chat' && tab.status === 'ready' ? tab.threadId : threadId);
  });
}
