import type { WindowsMenuCommand, WindowsMenuState } from '../windows-menu';
import type { SidebarState, SidebarPinInput, SidebarMoveInput } from '@hearth/contracts';
import { AppUpdateSnapshotSchema, type AppUpdateSnapshot } from '@hearth/contracts';
import type { WindowsHeaderAppearance } from '../window-chrome';
import type {
  ScriptCreateManyInput,
  ScriptCreateManyResult,
  ScriptDiscoverResult,
} from '@hearth/contracts';
import type { DetachedHeaderRegions, DetachedTabState, DetachedTabTarget } from '@hearth/contracts';
import {
  SimulatorSnapshotSchema,
  SimulatorChangedEventSchema,
  SimulatorImageSchema,
  type SimulatorSnapshot,
  type SimulatorPreferences,
  type SimulatorTarget,
  type SimulatorImage,
  type SimulatorAction,
} from '@hearth/contracts';
import {
  PowerStatusSchema,
  PowerPreferencesPatchSchema,
  type PowerStatus,
  type PowerPreferencesPatch,
} from '@hearth/contracts';
import type {
  GitExportPatchInput,
  GitExportPatchResult,
  TurnChangesInput,
  TurnChangesResult,
} from '@hearth/contracts';
import { McpAuthorizeResultSchema } from '@hearth/contracts';
import type {
  ChatBranchInput,
  ChatVersionSelectInput,
  ChatEditDraftInput,
} from '@hearth/contracts';
import type { SshPortForward } from '@hearth/contracts';
import type { McpAddInput, McpInventory, McpSetEnabledInput } from '@hearth/contracts';
import type {
  McpEditReadInput,
  McpEditUpdateInput,
  McpEditSnapshot,
  McpEditResult,
} from '@hearth/contracts';
import type {
  ExecutionHost,
  RuntimeMethod,
  RuntimeRequest,
  RuntimeResult,
} from '@hearth/contracts';
import type { BrowserTab } from '@hearth/contracts';
import type { WebsiteFaviconResult, WebsiteTitleResult } from '@hearth/contracts';
import type {
  RemoteProjectAddInput,
  RemoteProjectDirectoryInput,
  ProjectDirectoryResult,
  ProjectHostBindInput,
  ProjectHostBindingId,
} from '@hearth/contracts';
import {
  SshConnectionEventSchema,
  type SshConnectionState,
  type SshPromptAnswer,
  type SshPrompt,
  type SshPasswordlessAuthorization,
  type SshPasswordlessStart,
} from '@hearth/contracts';
import {
  BrowserShortcutEventSchema,
  type BrowserShortcutPolicy,
  type BrowserShortcutEvent,
} from '@hearth/contracts';
import type { ChatAction, ChatActionResult, ChatAttachmentImportResult } from '@hearth/contracts';
import {
  type ExternalFileAccess,
  ExternalFileAccessSchema,
  type ExternalPathMetadata,
  ExternalPathMetadataSchema,
} from '@hearth/contracts';
import { contextBridge, ipcRenderer, webUtils } from 'electron';
import {
  ResourceUsageSnapshotSchema,
  ResourceTerminateResultSchema,
  ResourceRestartResultSchema,
  type ResourceTerminateResult,
  type ResourceRestartResult,
  type ResourceUsageSnapshot,
} from '@hearth/contracts';
import {
  AgentNavigationEnvelopeSchema,
  type AgentNavigationEnvelope,
  type AgentNavigationSnapshot,
  type AgentHistoryRead,
  type AgentHistoryResult,
} from '@hearth/contracts';
import type { ClipboardReadResult } from '../clipboard-text';
import {
  TerminalRuntimeEventSchema,
  ProviderChangedEventSchema,
  ProviderAccountUsageUpdatedEventSchema,
  ProjectCloneProgressEventSchema,
  ScriptRunsChangedEventSchema,
  type ApplicationSession,
  AvailableExternalApplicationSchema,
  type AvailableExternalApplication,
  type ExternalApplicationId,
  type ProjectAddInput,
  type ProjectAddResult,
  type ProjectCloneInput,
  type ProjectCloneProgressEvent,
  type ProjectCreateInput,
  type ProjectId,
  type ProjectIconImage,
  type ProjectRemoveInspection,
  type ProjectUpdateInput,
  type ProjectWithWorkspaces,
  type ScriptCreateInput,
  type ScriptDefinition,
  type ScriptId,
  type ScriptRun,
  type ScriptRunInput,
  type ScriptRunResult,
  type ScriptRunsChangedEvent,
  type ScriptStopResult,
  type ScriptUpdateInput,
  type WorkspaceCreateInput,
  type WorkspaceCreateOptions,
  type WorkspaceCreateResult,
  type WorkspaceReferenceSearchInput,
  type WorkspaceReferenceSearchResult,
  type WorkspaceRemoveInput,
  type WorkspaceRemoveInspection,
  type WorkspaceRemoveResult,
  type WorkspaceUpdateInput,
  type Workspace,
  type ProviderInstanceId,
  type ProviderChangedEvent,
  type ProviderApplicationSettings,
  type ProviderApplicationSettingsPatch,
  type ProviderAccountCancelResult,
  type ProviderAccountId,
  type ProviderAccountLoginResult,
  type ProviderAccountState,
  type ProviderAccountUsageRefreshInput,
  type ProviderAccountUsageSnapshot,
  type ProviderAccountUsageUpdatedEvent,
  type CodexResetCreditConsumeInput,
  type CodexResetCreditConsumeResult,
  SystemNotificationRequestSchema,
  NotificationDispatchResultSchema,
  NotificationPermissionStatusSchema,
  type NotificationNavigationTarget,
  type NotificationDispatchResult,
  type NotificationPermissionStatus,
  type SystemNotificationRequest,
  type ProviderBackgroundActivity,
  type ProviderMaintenancePrepareInput,
  type ProviderMaintenanceResult,
  type CancelCommitMessageGenerationResult,
  type GenerateCommitMessageInput,
  type GenerateCommitMessageResult,
  type ProviderSettingsEntry,
  type ProviderSettingsPatch,
  type ProviderSkillInventory,
  type ProviderSkillContent,
  type DiscoveredProviderSkill,
  type ProviderHistoryImportInput,
  type ProviderHistoryListInput,
  type ProviderHistoryListResult,
  type ProviderHistoryPreviewInput,
  type ProviderHistoryPreviewResult,
  type ChatSessionAccessResult,
  type SshConfigHostListResult,
  type SshConnectionProfileId,
  type SshResolvedConfig,
  type SshTarget,
  type SshTargetCreate,
  type SshTargetUpdate,
  type TerminalAckDataParams,
  type TerminalClearParams,
  type TerminalClearResult,
  type TerminalCloseParams,
  type TerminalCloseGuardParams,
  type TerminalCloseGuardResult,
  type TerminalCloseResult,
  type TerminalCloseTabParams,
  type TerminalCloseTabResult,
  type TerminalCreateParams,
  type TerminalCreateResult,
  type TerminalProviderTabCreateInput,
  type TerminalProviderTabCreateResult,
  type TerminalGetSnapshotParams,
  type TerminalListParams,
  type TerminalListResult,
  type TerminalReadyParams,
  type TerminalLinkClassification,
  type TerminalResizeParams,
  type TerminalClassifyLinkTargetParams,
  type TerminalResolveLinkTargetParams,
  type TerminalRuntimeEvent,
  type TerminalSetVisibilityParams,
  type TerminalSignalParams,
  type TerminalSnapshot,
  type TerminalSessionId,
  type TerminalWriteParams,
  type TerminalWriteResult,
  type TerminalAnnotationDraftParams,
  type TerminalAnnotationDraftResult,
  type TerminalClipboardImageResult,
  type WorkspaceId,
  type WorkspaceDirtyDraftRef,
  type WorkspaceAgentSummary,
  type WorkspaceSession,
  type DirectoryEntry,
  type DesktopLocale,
  type FileChangedEvent,
  type FileReadResult,
  type FilePreviewResource,
  type FilePreviewReadInput,
  FilePreviewResourceSchema,
  type FileReferenceResolution,
  type FileSearchInput,
  type FileSearchResult,
  type FileWriteResult,
  type FileConditionalWriteResult,
  type FileDiskBaseline,
  type FileMutationResult,
  type FileCreateOutcome,
  FileCreateOutcomeSchema,
  type FileRenameOutcome,
  FileRenameOutcomeSchema,
  type GitBranch,
  type GitBranchActionInput,
  type GitChangeInput,
  type GitChangedEvent,
  type GitCommitInput,
  type GitCompareResult,
  type GitDecorationResult,
  type GitDiffResult,
  type GitDiffSource,
  type GitFileStatus,
  type GitHistoryCountResult,
  type GitBranchDivergence,
  type GitBranchDivergenceInput,
  type GitHistoryContext,
  type GitHistoryAuthorsResult,
  type GitHistoryFilter,
  type GitHistoryPage,
  type GitHistoryScope,
  type GitHistorySelection,
  type GitMutationResult,
  type GitRecoveryInput,
  type GitRemote,
  type GitRemoteActionInput,
  type GitStatusResult,
  type GitTagCreateInput,
  type NotebookRunResult,
  FileChangedEventSchema,
  GitChangedEventSchema,
  ChatUpdatedEventSchema,
  ChatAgentUpdatedEventSchema,
  type ChatAgentUpdatedEvent,
  type ChatAgentWatchInput,
  type ApprovalResponseInput,
  type ChatDraftUpdateInput,
  type ChatAgentActionInput,
  type ChatAgentDetailInput,
  type ChatAgentDetailSnapshot,
  type ChatAgentDescriptor,
  type ChatSendInput,
  type ChatComposerSubmission,
  type ChatSubmissionKey,
  type ChatSubmissionRestoreInput,
  type ChatQueueActionInput,
  type ChatThreadConfigurationInput,
  type TerminalAgentManageInput,
  type ChatManageInput,
  type ChatManageResult,
  type ArchivedChatListResult,
  type ArchivedChatDeleteInput,
  type ArchivedChatDeleteResult,
  type ChatTabOpenInput,
  type ChatTabCreateInput,
  type ChatEmptyTabMoveInput,
  type ChatEmptyTabMoveResult,
  type ChatTabCreateResult,
  type ChatThread,
  type ChatThreadStatesInput,
  type ChatThreadSnapshot,
  type ChatTurnStartResult,
  type ChatUpdatedEvent,
  type ThreadId,
  type UserInputResponse,
  type BrowserCaptureArtifact,
  type BrowserCaptureOptions,
  type BrowserAnnotationResult,
  BrowserAnnotationResultSchema,
  type BrowserPickInput,
  type BrowserGuestCommand,
  type BrowserGuestRegistration,
  type BrowserFrameReadyInput,
  type BrowserLocalServer,
  type BrowserPreviewFrame,
} from '@hearth/contracts';

export interface HearthFilesApi {
  readonly external: {
    inspect(workspaceId: WorkspaceId, paths: readonly string[]): Promise<ExternalPathMetadata[]>;
    open(workspaceId: WorkspaceId, absolutePath: string): Promise<ExternalFileAccess | null>;
    preview(accessId: string): Promise<FilePreviewResource>;
    close(accessId: string): Promise<null>;
    openWith(accessId: string, applicationId: ExternalApplicationId): Promise<null>;
  };
  listDirectory(workspaceId: WorkspaceId, relativePath: string): Promise<DirectoryEntry[]>;
  search(input: FileSearchInput): Promise<FileSearchResult>;
  read(workspaceId: WorkspaceId, relativePath: string): Promise<FileReadResult>;
  preview: {
    open(workspaceId: WorkspaceId, relativePath: string): Promise<FilePreviewResource>;
    read(input: FilePreviewReadInput): Promise<Uint8Array>;
    close(resourceId: string): Promise<null>;
  };
  resolveReferences(
    workspaceId: WorkspaceId,
    relativePaths: readonly string[],
  ): Promise<FileReferenceResolution[]>;
  writeText(
    workspaceId: WorkspaceId,
    relativePath: string,
    content: string,
  ): Promise<FileWriteResult>;
  writeTextConditional(
    workspaceId: WorkspaceId,
    relativePath: string,
    content: string,
    baseline: FileDiskBaseline,
  ): Promise<FileConditionalWriteResult>;
  createEntry(
    workspaceId: WorkspaceId,
    parentRelativePath: string,
    name: string,
    kind: 'file' | 'directory',
  ): Promise<FileCreateOutcome>;
  renameEntry(
    workspaceId: WorkspaceId,
    relativePath: string,
    name: string,
  ): Promise<FileRenameOutcome>;
  copyEntry(
    workspaceId: WorkspaceId,
    sourceRelativePath: string,
    destinationDirectoryRelativePath: string,
  ): Promise<FileMutationResult>;
  copyNativeEntry(workspaceId: WorkspaceId, relativePath: string): Promise<null>;
  copyText(text: string): Promise<null>;
  download(workspaceId: WorkspaceId, relativePath: string): Promise<null>;
  revealEntry(workspaceId: WorkspaceId, relativePath: string): Promise<null>;
  openWith(
    workspaceId: WorkspaceId,
    relativePath: string,
    applicationId: ExternalApplicationId,
  ): Promise<null>;
  trashEntry(workspaceId: WorkspaceId, relativePath: string): Promise<null>;
  watch(workspaceId: WorkspaceId): Promise<null>;
  unwatch(workspaceId: WorkspaceId): Promise<null>;
  onChanged(listener: (event: FileChangedEvent) => void): () => void;
}

export interface HearthGitApi {
  exportPatch(input: GitExportPatchInput): Promise<GitExportPatchResult>;
  turnChanges(input: TurnChangesInput): Promise<TurnChangesResult>;
  watch(workspaceId: WorkspaceId): Promise<null>;
  unwatch(workspaceId: WorkspaceId): Promise<null>;
  onChanged(listener: (event: GitChangedEvent) => void): () => void;
  status(workspaceId: WorkspaceId): Promise<GitStatusResult>;
  decorations(workspaceId: WorkspaceId): Promise<GitDecorationResult>;
  compare(workspaceId: WorkspaceId, target: string): Promise<GitCompareResult | null>;
  historyContext(
    workspaceId: WorkspaceId,
    selection: GitHistorySelection,
  ): Promise<GitHistoryContext>;
  historyCount(workspaceId: WorkspaceId, scope: GitHistoryScope): Promise<GitHistoryCountResult>;
  history(
    workspaceId: WorkspaceId,
    scope: GitHistoryScope,
    filter: GitHistoryFilter,
    cursor?: string,
  ): Promise<GitHistoryPage>;
  historyAuthors(
    workspaceId: WorkspaceId,
    scope: GitHistoryScope,
  ): Promise<GitHistoryAuthorsResult>;
  commitFiles(
    workspaceId: WorkspaceId,
    commit: string,
  ): Promise<
    Array<{
      path: string;
      previousPath?: string;
      status: GitFileStatus;
      additions?: number;
      deletions?: number;
    }>
  >;
  branches(workspaceId: WorkspaceId, includeDivergence?: boolean): Promise<GitBranch[]>;
  /** Reads bounded branch graph details for the visible list range. */
  branchDivergence(input: GitBranchDivergenceInput): Promise<GitBranchDivergence[]>;
  remotes(workspaceId: WorkspaceId): Promise<GitRemote[]>;
  diff(workspaceId: WorkspaceId, source: GitDiffSource): Promise<GitDiffResult>;
  change(input: GitChangeInput): Promise<GitMutationResult>;
  commit(input: GitCommitInput): Promise<GitMutationResult>;
  createTag(input: GitTagCreateInput): Promise<GitMutationResult>;
  branch(input: GitBranchActionInput): Promise<GitMutationResult>;
  recover(input: GitRecoveryInput): Promise<GitMutationResult>;
  remote(input: GitRemoteActionInput): Promise<GitMutationResult>;
  remoteWithSummary(
    input: GitRemoteActionInput,
  ): Promise<import('@hearth/contracts').GitRemoteNotificationResult>;
}

export interface HearthExternalApplicationsApi {
  list(): Promise<AvailableExternalApplication[]>;
}

export interface HearthClipboardApi {
  /** Reads bounded plain text from the operating system clipboard. */
  readText(): Promise<ClipboardReadResult>;
  /** Writes bounded plain text to the operating system clipboard. */
  writeText(text: string): Promise<null>;
}

export interface HearthNotebookApi {
  runPythonCell(input: {
    workspaceId: WorkspaceId;
    relativePath: string;
    code: string;
    preamble?: string;
  }): Promise<NotebookRunResult>;
}

export interface HearthTerminalApi {
  manageAgent(input: TerminalAgentManageInput): Promise<WorkspaceSession>;
  create(params: TerminalCreateParams): Promise<TerminalCreateResult>;
  createProviderTab(
    input: TerminalProviderTabCreateInput,
  ): Promise<TerminalProviderTabCreateResult>;
  write(params: TerminalWriteParams): Promise<TerminalWriteResult>;
  stageAnnotationDraft(
    params: TerminalAnnotationDraftParams,
  ): Promise<TerminalAnnotationDraftResult>;
  stageClipboardImage(sessionId: TerminalSessionId): Promise<TerminalClipboardImageResult | null>;
  resize(params: TerminalResizeParams): Promise<null>;
  signal(params: TerminalSignalParams): Promise<null>;
  inspectClose(params: TerminalCloseGuardParams): Promise<TerminalCloseGuardResult>;
  close(params: TerminalCloseParams): Promise<TerminalCloseResult>;
  closeTab(params: TerminalCloseTabParams): Promise<TerminalCloseTabResult>;
  list(params: TerminalListParams): Promise<TerminalListResult>;
  getSnapshot(params: TerminalGetSnapshotParams): Promise<TerminalSnapshot>;
  ackData(params: TerminalAckDataParams): Promise<null>;
  ready(params: TerminalReadyParams): Promise<null>;
  setVisibility(params: TerminalSetVisibilityParams): Promise<null>;
  clear(params: TerminalClearParams): Promise<TerminalClearResult>;
  resolveLinkTarget(params: TerminalClassifyLinkTargetParams): Promise<TerminalLinkClassification>;
  openLinkTarget(params: TerminalResolveLinkTargetParams): Promise<null>;
  onEvent(listener: (event: TerminalRuntimeEvent) => void): () => void;
}

export interface HearthNotificationApi {
  dispatch(request: SystemNotificationRequest): Promise<NotificationDispatchResult>;
  getPermissionStatus(): Promise<NotificationPermissionStatus>;
  requestPermission(): Promise<NotificationPermissionStatus>;
  openSystemSettings(): Promise<void>;
  onActivated(listener: (target: NotificationNavigationTarget) => void): () => void;
}

export interface HearthScriptsApi {
  discover(workspaceId: WorkspaceId): Promise<ScriptDiscoverResult>;
  createMany(input: ScriptCreateManyInput): Promise<ScriptCreateManyResult>;
  list(projectId: ProjectId): Promise<ScriptDefinition[]>;
  create(input: ScriptCreateInput): Promise<ScriptDefinition>;
  update(input: ScriptUpdateInput): Promise<ScriptDefinition>;
  delete(scriptId: ScriptId): Promise<{ removed: boolean }>;
  run(input: ScriptRunInput): Promise<ScriptRunResult>;
  listRuns(workspaceId?: WorkspaceId): Promise<ScriptRun[]>;
  stop(scriptId: ScriptId, workspaceId: WorkspaceId): Promise<ScriptStopResult>;
  onRunsChanged(listener: (event: ScriptRunsChangedEvent) => void): () => void;
}

export interface HearthSshTargetApi {
  passwordlessAuthorizations(): Promise<SshPasswordlessAuthorization[]>;
  startPasswordless(input: SshPasswordlessStart): Promise<{ operationId: string }>;
  cancelPasswordless(operationId: string): Promise<null>;
  disablePasswordless(id: SshConnectionProfileId): Promise<null>;
  connections(): Promise<SshConnectionState[]>;
  prompts(): Promise<SshPrompt[]>;
  connect(id: SshConnectionProfileId): Promise<SshConnectionState>;
  disconnect(id: SshConnectionProfileId): Promise<null>;
  answer(input: SshPromptAnswer): Promise<null>;
  onConnectionEvent(
    listener: (event: ReturnType<typeof SshConnectionEventSchema.parse>) => void,
  ): () => void;
  listForwards(): Promise<SshPortForward[]>;
  createForward(
    input: Pick<SshPortForward, 'connectionProfileId' | 'remoteHost' | 'remotePort'>,
  ): Promise<SshPortForward>;
  removeForward(id: string): Promise<null>;
  list(): Promise<SshTarget[]>;
  add(target: SshTargetCreate): Promise<SshTarget>;
  update(id: SshConnectionProfileId, patch: SshTargetUpdate): Promise<SshTarget>;
  remove(id: SshConnectionProfileId): Promise<{ removed: boolean }>;
  listConfigHosts(query?: string): Promise<SshConfigHostListResult>;
  importConfig(aliases?: string[]): Promise<{ targets: SshTarget[] }>;
  resolve(id: SshConnectionProfileId): Promise<SshResolvedConfig>;
}

export type ScopedProviderMethod = Extract<
  RuntimeMethod,
  | 'provider.list'
  | 'provider.update'
  | 'provider.refresh'
  | 'provider.accounts.loginProgress'
  | 'provider.accounts.loginInput'
  | 'provider.accounts.list'
  | 'provider.accounts.add'
  | 'provider.accounts.cancelAdd'
  | 'provider.accounts.reauthenticate'
  | 'provider.accounts.select'
  | 'provider.accounts.remove'
>;
export interface HearthProviderApi {
  requestForHost<M extends ScopedProviderMethod>(
    host: ExecutionHost,
    method: M,
    params: Extract<RuntimeRequest, { method: M }>['params'],
  ): Promise<RuntimeResult<M>>;

  list(): Promise<ProviderSettingsEntry[]>;
  authorizeMcp(input: {
    managedId: string;
    action: 'start' | 'cancel' | 'revoke';
  }): Promise<{ managedId: string; state: import('@hearth/contracts').McpAuthState }>;
  adoptMcp(input: McpEditReadInput): Promise<McpEditSnapshot>;
  onMcpChanged(
    listener: (value: {
      name?: string;
      managedId: string;
      state: import('@hearth/contracts').McpAuthState;
    }) => void,
  ): () => void;
  listMcp(providerInstanceId: ProviderInstanceId): Promise<McpInventory>;
  addMcp(input: McpAddInput): Promise<McpInventory>;
  setMcpEnabled(input: McpSetEnabledInput): Promise<McpInventory>;
  readMcpEdit(input: McpEditReadInput): Promise<McpEditSnapshot>;
  releaseMcpEdit(editId: string): Promise<{ released: true }>;
  updateMcp(input: McpEditUpdateInput): Promise<McpEditResult>;
  retryMcpEdit(operationId: string): Promise<McpEditResult>;
  removeMcp(editId: string): Promise<McpEditResult>;
  listSkills(forceReload?: boolean): Promise<ProviderSkillInventory>;
  checkSkillUpdates(force?: boolean): Promise<ProviderSkillInventory>;
  updateSkill(skillId: string): Promise<ProviderSkillInventory>;
  onSkillsChanged(listener: () => void): () => void;
  readSkill(skillId: string): Promise<ProviderSkillContent>;
  openSkill(skillId: string): Promise<void>;
  revealSkill(skillId: string): Promise<void>;
  setSkillEnabled(skillId: string, enabled: boolean): Promise<ProviderSkillInventory>;
  createPersonalSkill(name: string): Promise<DiscoveredProviderSkill>;
  update(patch: ProviderSettingsPatch): Promise<ProviderSettingsEntry>;
  delete(
    instanceId: ProviderInstanceId,
  ): Promise<{ removed: boolean; settings: ProviderApplicationSettings }>;
  refresh(instanceId?: ProviderInstanceId): Promise<ProviderSettingsEntry[]>;
  reportBackgroundActivity(activity: ProviderBackgroundActivity): Promise<null>;
  getApplicationSettings(): Promise<ProviderApplicationSettings>;
  updateApplicationSettings(
    patch: ProviderApplicationSettingsPatch,
  ): Promise<ProviderApplicationSettings>;
  listAccounts(): Promise<ProviderAccountState[]>;
  addAccount(providerInstanceId: ProviderInstanceId): Promise<ProviderAccountLoginResult>;
  cancelAccountLogin(providerInstanceId: ProviderInstanceId): Promise<ProviderAccountCancelResult>;
  reauthenticateAccount(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId,
  ): Promise<ProviderAccountLoginResult>;
  selectAccount(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId | null,
  ): Promise<ProviderAccountState>;
  removeAccount(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId,
  ): Promise<ProviderAccountState>;
  listAccountUsage(): Promise<ProviderAccountUsageSnapshot[]>;
  refreshAccountUsage(
    input: ProviderAccountUsageRefreshInput,
  ): Promise<ProviderAccountUsageSnapshot[]>;
  consumeCodexReset(input: CodexResetCreditConsumeInput): Promise<CodexResetCreditConsumeResult>;
  maintain(input: ProviderMaintenancePrepareInput): Promise<ProviderMaintenanceResult | null>;
  generateCommitMessage(input: GenerateCommitMessageInput): Promise<GenerateCommitMessageResult>;
  cancelCommitMessageGeneration(
    workspaceId: WorkspaceId,
  ): Promise<CancelCommitMessageGenerationResult>;
  onChanged(listener: (event: ProviderChangedEvent) => void): () => void;
  onAccountUsageUpdated(listener: (event: ProviderAccountUsageUpdatedEvent) => void): () => void;
}

export interface HearthChatApi {
  branch(input: ChatBranchInput): Promise<ChatTabCreateResult>;
  selectVersion(input: ChatVersionSelectInput): Promise<ChatTabCreateResult>;
  updateEditDraft(input: ChatEditDraftInput): Promise<ChatThreadSnapshot>;
  action(threadId: ThreadId, input: ChatAction): Promise<ChatActionResult>;
  /** Opens the native picker and imports selected files without exposing their source paths. */
  pickAttachments(threadId: ThreadId, imageCapacity: number): Promise<ChatAttachmentImportResult>;
  /** Imports dropped native files without exposing their source paths to Renderer state. */
  importAttachments(
    threadId: ThreadId,
    files: readonly File[],
    imageCapacity: number,
  ): Promise<ChatAttachmentImportResult>;
  manage(input: ChatManageInput): Promise<ChatManageResult>;
  manageAgent(input: ChatAgentActionInput): Promise<ChatAgentDescriptor>;
  readAgent(input: ChatAgentDetailInput): Promise<ChatAgentDetailSnapshot>;
  listArchived(): Promise<ArchivedChatListResult>;
  deleteArchived(input: ArchivedChatDeleteInput): Promise<ArchivedChatDeleteResult>;
  openTab(input: ChatTabOpenInput): Promise<ChatTabCreateResult>;
  createTab(input: ChatTabCreateInput): Promise<ChatTabCreateResult>;
  moveEmptyTab(input: ChatEmptyTabMoveInput): Promise<ChatEmptyTabMoveResult>;
  listProviderHistory(input: ProviderHistoryListInput): Promise<ProviderHistoryListResult>;
  previewProviderHistory(input: ProviderHistoryPreviewInput): Promise<ProviderHistoryPreviewResult>;
  importProviderHistory(input: ProviderHistoryImportInput): Promise<ChatTabCreateResult>;
  inspectSessionAccess(threadId: ThreadId): Promise<ChatSessionAccessResult>;
  getStates(input: ChatThreadStatesInput): Promise<ChatThread[]>;
  getThread(
    threadId: ThreadId,
    beforeCursor?: string,
    beforeActivityCursor?: string,
  ): Promise<ChatThreadSnapshot>;
  updateConfiguration(input: ChatThreadConfigurationInput): Promise<ChatThreadSnapshot>;
  updateDraft(input: ChatDraftUpdateInput): Promise<ChatThreadSnapshot>;
  send(input: ChatSendInput): Promise<ChatTurnStartResult>;
  getSubmission(
    input: ChatSubmissionKey,
  ): Promise<{ submission: ChatComposerSubmission | null; snapshot: ChatThreadSnapshot }>;
  cancelSubmission(input: ChatSendInput): Promise<ChatThreadSnapshot>;
  restoreSubmission(input: ChatSubmissionRestoreInput): Promise<ChatThreadSnapshot>;
  queueAction(input: ChatQueueActionInput): Promise<ChatThreadSnapshot>;
  interrupt(threadId: ThreadId): Promise<ChatThreadSnapshot>;
  respondApproval(input: ApprovalResponseInput): Promise<ChatThreadSnapshot>;
  respondUserInput(input: UserInputResponse): Promise<ChatThreadSnapshot>;
  watchAgent(input: ChatAgentWatchInput): Promise<null>;
  unwatchAgent(input: ChatAgentWatchInput): Promise<null>;
  onAgentUpdated(listener: (event: ChatAgentUpdatedEvent) => void): () => void;
  onUpdated(listener: (event: ChatUpdatedEvent) => void): () => void;
}

export interface HearthBrowserApi {
  setShortcutPolicy(policy: BrowserShortcutPolicy): Promise<null>;
  onShortcut(listener: (event: BrowserShortcutEvent) => void): () => void;
  /** Registers a guest only after Chromium has attached it to the trusted Renderer. */
  prepareNetwork(input: {
    workspaceId: WorkspaceId;
    tabId: BrowserTab['id'];
    profileId: string;
  }): Promise<string>;
  register(input: BrowserGuestRegistration): Promise<null>;
  /** Releases Main-owned resources before the Renderer removes a Browser tab. */
  closeTab(tabId: string): Promise<null>;
  command(input: BrowserGuestCommand): Promise<null>;
  onFindShortcut(listener: (event: { tabId: string; webContentsId: number }) => void): () => void;
  capture(tabId: string, options?: BrowserCaptureOptions): Promise<BrowserCaptureArtifact>;
  captureFrame(tabId: string): Promise<BrowserPreviewFrame>;
  /** True when the restored viewport is painted; false if the guest or request was superseded. */
  waitForFrame(input: BrowserFrameReadyInput): Promise<boolean>;
  /** Resolves when the continuous annotation session ends. */
  pickElement(input: BrowserPickInput): Promise<null>;
  /** Updates the active isolated annotation surface without restarting the picker. */
  setAnnotationTheme(tabId: string, theme: BrowserPickInput['theme']): Promise<null>;
  /** Streams each saved annotation while the picker remains active. */
  onAnnotationSaved(
    listener: (event: { tabId: string; result: BrowserAnnotationResult }) => void,
  ): () => void;
  onAnnotationDeleted(
    listener: (event: { tabId: string; annotationId: string }) => void,
  ): () => void;
  cancelPickElement(tabId: string): Promise<null>;
  /** Removes a saved marker from the active Guest when its queue item is consumed. */
  removeAnnotationMarker(tabId: string, annotationId: string): Promise<null>;
  togglePreview(tabId: string): Promise<boolean>;
  listLocalServers(workspaceId: WorkspaceId): Promise<BrowserLocalServer[]>;
}

export interface HearthDesktopApi {
  updates: {
    getSnapshot(): Promise<AppUpdateSnapshot>;
    check(): Promise<void>;
    download(): Promise<void>;
    install(): Promise<void>;
    onChanged(listener: (snapshot: AppUpdateSnapshot) => void): () => void;
  };
  readonly detachedTabs: {
    setHeaderRegions(target: DetachedTabTarget, regions: DetachedHeaderRegions): Promise<null>;
    focusMain(): Promise<null>;
    list(): Promise<DetachedTabState[]>;
    open(target: DetachedTabTarget): Promise<string | null>;
    focus(target: DetachedTabTarget): Promise<null>;
    relocate(source: DetachedTabTarget, destination: DetachedTabTarget): Promise<null>;
    control(
      target: DetachedTabTarget,
      action: 'close' | 'minimize' | 'toggle-width',
    ): Promise<null>;
    restore(target: DetachedTabTarget, activate: boolean): Promise<null>;
    ready(target: DetachedTabTarget, ticket?: string): Promise<null>;
    returned(target: DetachedTabTarget, success?: boolean): Promise<null>;
    setClosing(target: DetachedTabTarget, closing: boolean): Promise<null>;
    cancel(target: DetachedTabTarget, ticket?: string): Promise<null>;
    flushed(requestId: number, success: boolean): Promise<null>;
    onChanged(listener: (states: DetachedTabState[]) => void): () => void;
    onClose(listener: (target: DetachedTabTarget) => void): () => void;
    onReturn(
      listener: (value: { target: DetachedTabTarget; activate: boolean }) => void,
    ): () => void;
    onNotification(listener: (target: NotificationNavigationTarget) => void): () => void;
    onFreeze(listener: (frozen: boolean) => void): () => void;
    onFlush(listener: (requestId: number) => void): () => void;
  };

  /** Reads resource usage for Runtime-owned processes without exposing process control. */
  readonly resources: {
    getSnapshot(): Promise<ResourceUsageSnapshot>;
    terminateAll(): Promise<ResourceTerminateResult>;
    restart(): Promise<ResourceRestartResult>;
  };
  /** Returns the operating system platform hosting the desktop application. */
  getPlatform(): NodeJS.Platform;
  /** Returns the local user home directory for display-only path abbreviation. */
  getHomeDirectory(): Promise<string>;
  /** Returns the operating system languages in the user's preferred order. */
  getPreferredSystemLanguages(): Promise<string[]>;
  /** Synchronizes the active product locale used by native desktop dialogs. */
  setLocale(locale: DesktopLocale): Promise<null>;
  getAppVersion(): Promise<string>;
  pickProjectDirectory(): Promise<string | null>;
  getDefaultProjectParentDirectory(): Promise<string>;
  listProjects(): Promise<ProjectWithWorkspaces[]>;
  refreshProjects(): Promise<ProjectWithWorkspaces[]>;
  addProject(input: ProjectAddInput): Promise<ProjectAddResult>;
  cloneProject(input: ProjectCloneInput): Promise<ProjectWithWorkspaces>;
  createProject(input: ProjectCreateInput): Promise<ProjectWithWorkspaces>;
  onProjectCloneProgress(listener: (event: ProjectCloneProgressEvent) => void): () => void;
  syncProject(projectId: ProjectId): Promise<ProjectWithWorkspaces>;
  addRemoteProject(input: RemoteProjectAddInput): Promise<ProjectAddResult>;
  browseRemoteProjectDirectory(input: RemoteProjectDirectoryInput): Promise<ProjectDirectoryResult>;
  bindProjectHost(input: ProjectHostBindInput): Promise<ProjectWithWorkspaces>;
  syncProjectHost(bindingId: ProjectHostBindingId): Promise<ProjectWithWorkspaces>;
  unbindProjectHost(bindingId: ProjectHostBindingId): Promise<ProjectWithWorkspaces>;
  /** Reads and changes local Sidebar preferences through the supervised Runtime. */
  getSidebarState(): Promise<SidebarState>;
  pinSidebarItem(input: SidebarPinInput): Promise<SidebarState>;
  moveSidebarItem(input: SidebarMoveInput): Promise<SidebarState>;
  onSidebarChanged(listener: () => void): () => void;
  updateProject(input: ProjectUpdateInput): Promise<ProjectWithWorkspaces>;
  readProjectIcon(projectId: ProjectId): Promise<ProjectIconImage | null>;
  inspectProjectRemoval(projectId: ProjectId): Promise<ProjectRemoveInspection>;
  removeProject(projectId: ProjectId): Promise<ProjectWithWorkspaces[]>;
  getWorkspaceCreateOptions(
    projectId: ProjectId,
    bindingId?: ProjectHostBindingId,
  ): Promise<WorkspaceCreateOptions>;
  searchWorkspaceReferences(
    input: WorkspaceReferenceSearchInput,
  ): Promise<WorkspaceReferenceSearchResult>;
  createWorkspace(input: WorkspaceCreateInput): Promise<WorkspaceCreateResult>;
  updateWorkspace(input: WorkspaceUpdateInput): Promise<Workspace>;
  inspectWorkspaceRemoval(workspaceId: WorkspaceId): Promise<WorkspaceRemoveInspection>;
  removeWorkspace(input: WorkspaceRemoveInput): Promise<WorkspaceRemoveResult>;
  inspectWorkspaceDetach(workspaceId: WorkspaceId): Promise<WorkspaceRemoveInspection>;
  detachWorkspace(workspaceId: WorkspaceId): Promise<WorkspaceRemoveResult>;
  getWorkspaceSession(workspaceId: WorkspaceId): Promise<WorkspaceSession>;
  listWorkspaceAgentSummaries(): Promise<WorkspaceAgentSummary[]>;
  getAgentNavigationSnapshot(): Promise<AgentNavigationSnapshot>;
  getAgentHistory(input: AgentHistoryRead): Promise<AgentHistoryResult>;
  onAgentNavigation(listener: (event: AgentNavigationEnvelope) => void): () => void;
  listDirtyWorkspaceDrafts(): Promise<WorkspaceDirtyDraftRef[]>;
  updateWorkspaceSession(session: WorkspaceSession): Promise<WorkspaceSession>;
  getApplicationSession(): Promise<ApplicationSession>;
  updateApplicationSession(session: ApplicationSession): Promise<ApplicationSession>;
  /** Returns icon data, an unavailable result, or a pending status for an HTTP(S) origin. */
  readWebsiteFavicon(origin: string, rejectedUrls?: string[]): Promise<WebsiteFaviconResult>;
  /** Reads a public page title without browser cookies; null retains the original URL. */
  readWebsiteTitle(url: string): Promise<WebsiteTitleResult>;
  openExternal(url: string): Promise<void>;
  readonly clipboard: HearthClipboardApi;
  readonly terminal: HearthTerminalApi;
  readonly scripts: HearthScriptsApi;
  readonly notifications: HearthNotificationApi;
  readonly power: {
    get(): Promise<PowerStatus>;
    update(patch: PowerPreferencesPatch): Promise<PowerStatus>;
    onChanged(listener: (status: PowerStatus) => void): () => void;
  };
  readonly simulator: {
    onChanged(listener: (threadId: ThreadId) => void): () => void;
    displayMetrics(): Promise<{ cssPixelsPerMillimeter: number } | null>;
    openStream(target: SimulatorTarget, token: string): Promise<void>;
    closeStream(token: string): Promise<void>;
    snapshot(threadId: ThreadId): Promise<SimulatorSnapshot>;
    attach(threadId: ThreadId, deviceId: string, boot: boolean): Promise<SimulatorSnapshot>;
    detach(target: SimulatorTarget): Promise<SimulatorSnapshot>;
    shutdown(target: SimulatorTarget): Promise<SimulatorSnapshot>;
    preferences(
      threadId: ThreadId,
      patch: Partial<SimulatorPreferences>,
    ): Promise<SimulatorSnapshot>;
    screenshot(target: SimulatorTarget): Promise<SimulatorImage>;
    saveScreenshot(target: SimulatorTarget): Promise<boolean>;
    input(
      target: SimulatorTarget,
      action: SimulatorAction,
    ): Promise<{ accepted?: number; dropped?: number }>;
  };
  readonly github: {
    execute(
      command: import('@hearth/contracts').GitHubCommand,
    ): Promise<import('@hearth/contracts').GitHubResult>;
  };
  readonly plugins: {
    list(): Promise<import('@hearth/contracts').PluginSummary[]>;
    read(pluginId: string): Promise<import('@hearth/contracts').PluginDetail>;
    setEnabled(
      pluginId: string,
      enabled: boolean,
    ): Promise<import('@hearth/contracts').PluginSummary[]>;
    onChanged(listener: () => void): () => void;
  };
  readonly providers: HearthProviderApi;
  readonly chat: HearthChatApi;
  readonly browser: HearthBrowserApi;
  readonly sshTargets: HearthSshTargetApi;
  readonly files: HearthFilesApi;
  readonly git: HearthGitApi;
  readonly externalApplications: HearthExternalApplicationsApi;
  readonly notebook: HearthNotebookApi;
  readonly system: {
    setWindowsHeaderAppearance(appearance: WindowsHeaderAppearance): Promise<null>;
    getWindowsDetachedMaximized(target: DetachedTabTarget): Promise<boolean>;
    getWindowsMenuState(guestId?: number): Promise<WindowsMenuState>;
    executeWindowsMenuCommand(sessionId: string, command: WindowsMenuCommand): Promise<null>;
    /** Lists installed font families on the desktop host without exposing filesystem paths. */
    listFontFamilies(): Promise<string[]>;
    /** Returns whether the native application window currently occupies macOS full screen. */
    getWindowFullScreen(): Promise<boolean>;
    /** Observes native full-screen transitions that change the macOS title-bar controls. */
    onWindowFullScreenChange(listener: (fullScreen: boolean) => void): () => void;
    /** Applies the resolved Renderer appearance to native application icons. */
    setApplicationIconTheme(theme: 'light' | 'dark'): Promise<null>;
    onResume(listener: () => void): () => void;
  };
  readonly lifecycle: {
    notifyReady(): void;
    notifyPaintReady(): void;
    /** Releases optional Runtime maintenance after workbench recovery and paint. */
    notifyWorkspaceReady(): void;
    /** Invalidates volatile Renderer caches after Runtime replacement. */
    onRuntimeRestart(listener: () => void): () => void;
    onBeforeClose(
      listener: (request: { requestId: number; isQuitting: boolean }) => void,
    ): () => void;
    respondToClose(requestId: number, proceed: boolean): void;
  };
}

const terminal: HearthTerminalApi = {
  manageAgent: (input) => ipcRenderer.invoke('hearth:terminal:agent-manage', input),
  create: (params) => ipcRenderer.invoke('hearth:terminal:create', params),
  createProviderTab: (input) => ipcRenderer.invoke('hearth:terminal:create-provider-tab', input),
  write: (params) => ipcRenderer.invoke('hearth:terminal:write', params),
  stageAnnotationDraft: (params) => ipcRenderer.invoke('hearth:terminal:annotation-draft', params),
  stageClipboardImage: (sessionId) =>
    ipcRenderer.invoke('hearth:terminal:clipboard-image', sessionId),
  resize: (params) => ipcRenderer.invoke('hearth:terminal:resize', params),
  signal: (params) => ipcRenderer.invoke('hearth:terminal:signal', params),
  inspectClose: (params) => ipcRenderer.invoke('hearth:terminal:inspect-close', params),
  close: (params) => ipcRenderer.invoke('hearth:terminal:close', params),
  closeTab: (params) => ipcRenderer.invoke('hearth:terminal:close-tab', params),
  list: (params) => ipcRenderer.invoke('hearth:terminal:list', params),
  getSnapshot: (params) => ipcRenderer.invoke('hearth:terminal:get-snapshot', params),
  ackData: (params) => ipcRenderer.invoke('hearth:terminal:ack-data', params),
  ready: (params) => ipcRenderer.invoke('hearth:terminal:ready', params),
  setVisibility: (params) => ipcRenderer.invoke('hearth:terminal:set-visibility', params),
  clear: (params) => ipcRenderer.invoke('hearth:terminal:clear', params),
  resolveLinkTarget: (params) => ipcRenderer.invoke('hearth:terminal:resolve-link-target', params),
  openLinkTarget: (params) => ipcRenderer.invoke('hearth:terminal:open-link-target', params),
  onEvent: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = TerminalRuntimeEventSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:terminal:event', handler);
    return () => ipcRenderer.removeListener('hearth:terminal:event', handler);
  },
};

const scripts: HearthScriptsApi = {
  discover: (workspaceId) => ipcRenderer.invoke('hearth:script:discover', { workspaceId }),
  createMany: (input) => ipcRenderer.invoke('hearth:script:create-many', input),
  list: (projectId) => ipcRenderer.invoke('hearth:script:list', projectId),
  create: (input) => ipcRenderer.invoke('hearth:script:create', input),
  update: (input) => ipcRenderer.invoke('hearth:script:update', input),
  delete: (scriptId) => ipcRenderer.invoke('hearth:script:delete', scriptId),
  run: (input) => ipcRenderer.invoke('hearth:script:run', input),
  listRuns: (workspaceId) => ipcRenderer.invoke('hearth:script:runs-list', workspaceId),
  stop: (scriptId, workspaceId) =>
    ipcRenderer.invoke('hearth:script:stop', { scriptId, workspaceId }),
  onRunsChanged: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = ScriptRunsChangedEventSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:script:runs-changed', handler);
    return () => ipcRenderer.removeListener('hearth:script:runs-changed', handler);
  },
};

const sshTargets: HearthSshTargetApi = {
  passwordlessAuthorizations: () => ipcRenderer.invoke('hearth:ssh-passwordless:list'),
  startPasswordless: (input) => ipcRenderer.invoke('hearth:ssh-passwordless:start', input),
  cancelPasswordless: (operationId) =>
    ipcRenderer.invoke('hearth:ssh-passwordless:cancel', operationId),
  disablePasswordless: (id) => ipcRenderer.invoke('hearth:ssh-passwordless:disable', id),
  listForwards: () => ipcRenderer.invoke('hearth:ssh-forward:list'),
  createForward: (input) => ipcRenderer.invoke('hearth:ssh-forward:create', input),
  removeForward: (id) => ipcRenderer.invoke('hearth:ssh-forward:remove', id),
  connections: () => ipcRenderer.invoke('hearth:ssh-connection:list'),
  prompts: () => ipcRenderer.invoke('hearth:ssh-connection:prompts'),
  connect: (id) => ipcRenderer.invoke('hearth:ssh-connection:connect', id),
  disconnect: (id) => ipcRenderer.invoke('hearth:ssh-connection:disconnect', id),
  answer: (input) => ipcRenderer.invoke('hearth:ssh-connection:answer', input),
  onConnectionEvent: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = SshConnectionEventSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:ssh-connection:event', handler);
    return () => ipcRenderer.removeListener('hearth:ssh-connection:event', handler);
  },
  list: () => ipcRenderer.invoke('hearth:ssh-target:list'),
  add: (target) => ipcRenderer.invoke('hearth:ssh-target:add', target),
  update: (id, patch) => ipcRenderer.invoke('hearth:ssh-target:update', { id, patch }),
  remove: (id) => ipcRenderer.invoke('hearth:ssh-target:remove', id),
  listConfigHosts: (query) => ipcRenderer.invoke('hearth:ssh-target:list-config-hosts', query),
  importConfig: (aliases) => ipcRenderer.invoke('hearth:ssh-target:import-config', aliases),
  resolve: (id) => ipcRenderer.invoke('hearth:ssh-target:resolve', id),
};

const providers: HearthProviderApi = {
  requestForHost: (host, method, params) =>
    ipcRenderer.invoke('hearth:provider:host-request', { host, method, params }),
  list: () => ipcRenderer.invoke('hearth:provider:list'),
  listSkills: (forceReload) => ipcRenderer.invoke('hearth:provider:skills:list', forceReload),
  authorizeMcp: (input) => ipcRenderer.invoke('hearth:provider:mcp:authorize', input),
  adoptMcp: (input) => ipcRenderer.invoke('hearth:provider:mcp:adopt', input),
  onMcpChanged: (listener) => {
    const handler = (_event: import('electron').IpcRendererEvent, value: unknown) => {
      const parsed = McpAuthorizeResultSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:provider:mcp:changed', handler);
    return () => ipcRenderer.removeListener('hearth:provider:mcp:changed', handler);
  },
  listMcp: (providerInstanceId) =>
    ipcRenderer.invoke('hearth:provider:mcp:list', providerInstanceId),
  removeMcp: (editId) => ipcRenderer.invoke('hearth:provider:mcp:remove', { editId }),
  addMcp: (input) => ipcRenderer.invoke('hearth:provider:mcp:add', input),
  setMcpEnabled: (input) => ipcRenderer.invoke('hearth:provider:mcp:set-enabled', input),
  readMcpEdit: (input) => ipcRenderer.invoke('hearth:provider:mcp:edit-read', input),
  releaseMcpEdit: (editId) => ipcRenderer.invoke('hearth:provider:mcp:edit-release', { editId }),
  updateMcp: (input) => ipcRenderer.invoke('hearth:provider:mcp:edit-update', input),
  retryMcpEdit: (operationId) =>
    ipcRenderer.invoke('hearth:provider:mcp:edit-retry', { operationId }),
  checkSkillUpdates: (force) => ipcRenderer.invoke('hearth:provider:skills:check-updates', force),
  updateSkill: (skillId) => ipcRenderer.invoke('hearth:provider:skills:update', skillId),
  onSkillsChanged: (listener) => {
    const handler = () => listener();
    ipcRenderer.on('hearth:provider:skills:changed', handler);
    return () => ipcRenderer.removeListener('hearth:provider:skills:changed', handler);
  },
  readSkill: (skillId) => ipcRenderer.invoke('hearth:provider:skills:read', skillId),
  openSkill: (skillId) => ipcRenderer.invoke('hearth:provider:skills:open', skillId),
  revealSkill: (skillId) => ipcRenderer.invoke('hearth:provider:skills:reveal', skillId),
  setSkillEnabled: (skillId, enabled) =>
    ipcRenderer.invoke('hearth:provider:skills:set-enabled', { skillId, enabled }),
  createPersonalSkill: (name) =>
    ipcRenderer.invoke('hearth:provider:skills:create-personal', { name }),
  update: (patch) => ipcRenderer.invoke('hearth:provider:update', patch),
  delete: (instanceId) => ipcRenderer.invoke('hearth:provider:delete', instanceId),
  refresh: (instanceId) => ipcRenderer.invoke('hearth:provider:refresh', instanceId),
  reportBackgroundActivity: (activity) =>
    ipcRenderer.invoke('hearth:provider:background-activity', activity),
  getApplicationSettings: () => ipcRenderer.invoke('hearth:provider:application-settings:get'),
  updateApplicationSettings: (patch) =>
    ipcRenderer.invoke('hearth:provider:application-settings:update', patch),
  listAccounts: () => ipcRenderer.invoke('hearth:provider:accounts:list'),
  addAccount: (providerInstanceId) =>
    ipcRenderer.invoke('hearth:provider:accounts:add', { providerInstanceId }),
  cancelAccountLogin: (providerInstanceId) =>
    ipcRenderer.invoke('hearth:provider:accounts:cancel-add', { providerInstanceId }),
  reauthenticateAccount: (providerInstanceId, accountId) =>
    ipcRenderer.invoke('hearth:provider:accounts:reauthenticate', {
      providerInstanceId,
      accountId,
    }),
  selectAccount: (providerInstanceId, accountId) =>
    ipcRenderer.invoke('hearth:provider:accounts:select', { providerInstanceId, accountId }),
  removeAccount: (providerInstanceId, accountId) =>
    ipcRenderer.invoke('hearth:provider:accounts:remove', { providerInstanceId, accountId }),
  listAccountUsage: () => ipcRenderer.invoke('hearth:provider:accounts:usage:list'),
  refreshAccountUsage: (input) =>
    ipcRenderer.invoke('hearth:provider:accounts:usage:refresh', input),
  consumeCodexReset: (input) =>
    ipcRenderer.invoke('hearth:provider:accounts:usage:consume-codex-reset', input),
  maintain: (input) => ipcRenderer.invoke('hearth:provider:maintain', input),
  generateCommitMessage: (input) =>
    ipcRenderer.invoke('hearth:provider:generate-commit-message', input),
  cancelCommitMessageGeneration: (workspaceId) =>
    ipcRenderer.invoke('hearth:provider:cancel-commit-message-generation', workspaceId),
  onChanged: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = ProviderChangedEventSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:provider:changed', handler);
    return () => ipcRenderer.removeListener('hearth:provider:changed', handler);
  },
  onAccountUsageUpdated: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = ProviderAccountUsageUpdatedEventSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:provider:account-usage-updated', handler);
    return () => ipcRenderer.removeListener('hearth:provider:account-usage-updated', handler);
  },
};

const notifications: HearthNotificationApi = {
  dispatch: async (request) =>
    NotificationDispatchResultSchema.parse(
      await ipcRenderer.invoke(
        'hearth:notification:dispatch',
        SystemNotificationRequestSchema.parse(request),
      ),
    ),
  getPermissionStatus: async () =>
    NotificationPermissionStatusSchema.parse(
      await ipcRenderer.invoke('hearth:notification:get-permission-status'),
    ),
  requestPermission: async () =>
    NotificationPermissionStatusSchema.parse(
      await ipcRenderer.invoke('hearth:notification:request-permission'),
    ),
  openSystemSettings: () => ipcRenderer.invoke('hearth:notification:open-system-settings'),
  onActivated: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, target: NotificationNavigationTarget) =>
      listener(target);
    ipcRenderer.on('hearth:notification:activated', handler);
    return () => ipcRenderer.removeListener('hearth:notification:activated', handler);
  },
};

const chat: HearthChatApi = {
  branch: (input) => ipcRenderer.invoke('hearth:chat:branch', input),
  selectVersion: (input) => ipcRenderer.invoke('hearth:chat:version-select', input),
  updateEditDraft: (input) => ipcRenderer.invoke('hearth:chat:edit-draft', input),
  action: (threadId, input) => ipcRenderer.invoke('hearth:chat:action', threadId, input),
  pickAttachments: (threadId, imageCapacity) =>
    ipcRenderer.invoke('hearth:chat:attachments-pick', threadId, imageCapacity),
  importAttachments: (threadId, files, imageCapacity) => {
    const paths = files.map((file) => webUtils.getPathForFile(file));
    if (!paths.length || paths.some((path) => !path))
      return Promise.reject(new Error('Only files stored on this device can be attached.'));
    return ipcRenderer.invoke('hearth:chat:attachments-import', threadId, paths, imageCapacity);
  },
  createTab: (input) => ipcRenderer.invoke('hearth:chat:tab-create', input),
  moveEmptyTab: (input) => ipcRenderer.invoke('hearth:chat:tab-move-empty', input),
  listProviderHistory: (input) => ipcRenderer.invoke('hearth:chat:provider-history-list', input),
  previewProviderHistory: (input) =>
    ipcRenderer.invoke('hearth:chat:provider-history-preview', input),
  importProviderHistory: (input) =>
    ipcRenderer.invoke('hearth:chat:provider-history-import', input),
  inspectSessionAccess: (threadId) =>
    ipcRenderer.invoke('hearth:chat:session-access-inspect', threadId),
  manage: (input) => ipcRenderer.invoke('hearth:chat:manage', input),
  manageAgent: (input) => ipcRenderer.invoke('hearth:chat:agents-action', input),
  watchAgent: (input) => ipcRenderer.invoke('hearth:chat:agents-watch', input),
  unwatchAgent: (input) => ipcRenderer.invoke('hearth:chat:agents-unwatch', input),
  onAgentUpdated: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = ChatAgentUpdatedEventSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:chat:agent-updated', handler);
    return () => ipcRenderer.removeListener('hearth:chat:agent-updated', handler);
  },
  readAgent: (input) => ipcRenderer.invoke('hearth:chat:agents-read', input),
  listArchived: () => ipcRenderer.invoke('hearth:chat:archived-list'),
  deleteArchived: (input) => ipcRenderer.invoke('hearth:chat:archived-delete', input),
  openTab: (input) => ipcRenderer.invoke('hearth:chat:tab-open', input),
  getStates: (input) => ipcRenderer.invoke('hearth:chat:thread-states', input),
  getThread: (threadId, beforeCursor, beforeActivityCursor) =>
    ipcRenderer.invoke('hearth:chat:thread-get', {
      threadId,
      turnLimit: 25,
      ...(beforeCursor ? { beforeCursor } : {}),
      ...(beforeActivityCursor ? { beforeActivityCursor } : {}),
    }),
  updateConfiguration: (input) =>
    ipcRenderer.invoke('hearth:chat:thread-update-configuration', input),
  updateDraft: (input) => ipcRenderer.invoke('hearth:chat:draft-update', input),
  send: (input) => ipcRenderer.invoke('hearth:chat:turn-start', input),
  getSubmission: (input) => ipcRenderer.invoke('hearth:chat:submission-get', input),
  cancelSubmission: (input) => ipcRenderer.invoke('hearth:chat:submission-cancel', input),
  restoreSubmission: (input) => ipcRenderer.invoke('hearth:chat:submission-restore', input),
  queueAction: (input) => ipcRenderer.invoke('hearth:chat:queue-action', input),
  interrupt: (threadId) => ipcRenderer.invoke('hearth:chat:turn-interrupt', threadId),
  respondApproval: (input) => ipcRenderer.invoke('hearth:chat:approval-respond', input),
  respondUserInput: (input) => ipcRenderer.invoke('hearth:chat:user-input-respond', input),
  onUpdated: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = ChatUpdatedEventSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:chat:updated', handler);
    return () => ipcRenderer.removeListener('hearth:chat:updated', handler);
  },
};

const browser: HearthBrowserApi = {
  prepareNetwork: (input) => ipcRenderer.invoke('hearth:browser:prepare-network', input),
  setShortcutPolicy: (policy) => ipcRenderer.invoke('hearth:browser:shortcut-policy', policy),
  onShortcut: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = BrowserShortcutEventSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:browser:shortcut', handler);
    return () => ipcRenderer.removeListener('hearth:browser:shortcut', handler);
  },
  register: (input) => ipcRenderer.invoke('hearth:browser:register', input),
  closeTab: (tabId) => ipcRenderer.invoke('hearth:browser:close-tab', tabId),
  command: (input) => ipcRenderer.invoke('hearth:browser:command', input),
  onFindShortcut: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      if (!value || typeof value !== 'object') return;
      const candidate = value as { tabId?: unknown; webContentsId?: unknown };
      if (typeof candidate.tabId === 'string' && Number.isSafeInteger(candidate.webContentsId))
        listener({ tabId: candidate.tabId, webContentsId: candidate.webContentsId as number });
    };
    ipcRenderer.on('hearth:browser:find-shortcut', handler);
    return () => ipcRenderer.removeListener('hearth:browser:find-shortcut', handler);
  },
  capture: (tabId, options = { persist: true, copyToClipboard: false }) =>
    ipcRenderer.invoke('hearth:browser:capture', { tabId, options }),
  captureFrame: (tabId) => ipcRenderer.invoke('hearth:browser:capture-frame', tabId),
  waitForFrame: (input) => ipcRenderer.invoke('hearth:browser:wait-for-frame', input),
  pickElement: (input) => ipcRenderer.invoke('hearth:browser:pick-element', input),
  setAnnotationTheme: (tabId, theme) =>
    ipcRenderer.invoke('hearth:browser:set-annotation-theme', { tabId, theme }),
  onAnnotationSaved: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      if (!value || typeof value !== 'object') return;
      const event = value as { tabId?: unknown; result?: unknown };
      const result = BrowserAnnotationResultSchema.safeParse(event.result);
      if (typeof event.tabId === 'string' && result.success)
        listener({ tabId: event.tabId, result: result.data });
    };
    ipcRenderer.on('hearth:browser:annotation-saved', handler);
    return () => ipcRenderer.removeListener('hearth:browser:annotation-saved', handler);
  },
  onAnnotationDeleted: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      if (!value || typeof value !== 'object') return;
      const event = value as { tabId?: unknown; annotationId?: unknown };
      if (
        typeof event.tabId === 'string' &&
        typeof event.annotationId === 'string' &&
        event.annotationId.length > 0 &&
        event.annotationId.length <= 256
      )
        listener({ tabId: event.tabId, annotationId: event.annotationId });
    };
    ipcRenderer.on('hearth:browser:annotation-deleted', handler);
    return () => ipcRenderer.removeListener('hearth:browser:annotation-deleted', handler);
  },
  cancelPickElement: (tabId) => ipcRenderer.invoke('hearth:browser:cancel-pick-element', tabId),
  removeAnnotationMarker: (tabId, annotationId) =>
    ipcRenderer.invoke('hearth:browser:remove-annotation-marker', { tabId, annotationId }),
  togglePreview: (tabId) => ipcRenderer.invoke('hearth:browser:toggle-preview', tabId),
  listLocalServers: (workspaceId) =>
    ipcRenderer.invoke('hearth:browser:local-servers', workspaceId),
};

const files: HearthFilesApi = {
  download: (workspaceId, relativePath) =>
    ipcRenderer.invoke('hearth:files:download', { workspaceId, relativePath }),
  external: {
    inspect: async (workspaceId, paths) =>
      ExternalPathMetadataSchema.array()
        .max(100)
        .parse(await ipcRenderer.invoke('hearth:files:external:inspect', { workspaceId, paths })),
    open: async (workspaceId, absolutePath) => {
      const result = await ipcRenderer.invoke('hearth:files:external:open', {
        workspaceId,
        absolutePath,
      });
      return result === null ? null : ExternalFileAccessSchema.parse(result);
    },
    preview: async (accessId) =>
      FilePreviewResourceSchema.parse(
        await ipcRenderer.invoke('hearth:files:external:preview', { accessId }),
      ),
    close: (accessId) => ipcRenderer.invoke('hearth:files:external:close', { accessId }),
    openWith: (accessId, applicationId) =>
      ipcRenderer.invoke('hearth:files:external:open-with', { accessId, applicationId }),
  },
  preview: {
    open: async (workspaceId, relativePath) =>
      FilePreviewResourceSchema.parse(
        await ipcRenderer.invoke('hearth:files:preview:open', { workspaceId, relativePath }),
      ),
    read: (input) => ipcRenderer.invoke('hearth:files:preview:read', input),
    close: (resourceId) => ipcRenderer.invoke('hearth:files:preview:close', { resourceId }),
  },
  search: (input) => ipcRenderer.invoke('hearth:files:search', input),
  listDirectory: (workspaceId, relativePath) =>
    ipcRenderer.invoke('hearth:files:list-directory', {
      workspaceId,
      relativePath,
    }),
  read: (workspaceId, relativePath) =>
    ipcRenderer.invoke('hearth:files:read', { workspaceId, relativePath }),
  resolveReferences: (workspaceId, relativePaths) =>
    ipcRenderer.invoke('hearth:files:resolve-references', { workspaceId, relativePaths }),
  writeText: (workspaceId, relativePath, content) =>
    ipcRenderer.invoke('hearth:files:write-text', {
      workspaceId,
      relativePath,
      content,
    }),
  writeTextConditional: (workspaceId, relativePath, content, baseline) =>
    ipcRenderer.invoke('hearth:files:write-text-conditional', {
      workspaceId,
      relativePath,
      content,
      baseline,
    }),
  createEntry: async (workspaceId, parentRelativePath, name, kind) =>
    FileCreateOutcomeSchema.parse(
      await ipcRenderer.invoke('hearth:files:create-entry', {
        workspaceId,
        parentRelativePath,
        name,
        kind,
      }),
    ),
  renameEntry: async (workspaceId, relativePath, name) =>
    FileRenameOutcomeSchema.parse(
      await ipcRenderer.invoke('hearth:files:rename-entry', {
        workspaceId,
        relativePath,
        name,
      }),
    ),
  copyEntry: (workspaceId, sourceRelativePath, destinationDirectoryRelativePath) =>
    ipcRenderer.invoke('hearth:files:copy-entry', {
      workspaceId,
      sourceRelativePath,
      destinationDirectoryRelativePath,
    }),
  copyNativeEntry: (workspaceId, relativePath) =>
    ipcRenderer.invoke('hearth:files:copy-native-entry', {
      workspaceId,
      relativePath,
    }),
  copyText: (text) => ipcRenderer.invoke('hearth:files:copy-text', text),
  revealEntry: (workspaceId, relativePath) =>
    ipcRenderer.invoke('hearth:files:reveal-entry', {
      workspaceId,
      relativePath,
    }),
  openWith: (workspaceId, relativePath, applicationId) =>
    ipcRenderer.invoke('hearth:files:open-with', {
      workspaceId,
      relativePath,
      applicationId,
    }),
  trashEntry: (workspaceId, relativePath) =>
    ipcRenderer.invoke('hearth:files:trash-entry', {
      workspaceId,
      relativePath,
    }),
  watch: (workspaceId) => ipcRenderer.invoke('hearth:files:watch', workspaceId),
  unwatch: (workspaceId) => ipcRenderer.invoke('hearth:files:unwatch', workspaceId),
  onChanged: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = FileChangedEventSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:files:changed', handler);
    return () => ipcRenderer.removeListener('hearth:files:changed', handler);
  },
};

const git: HearthGitApi = {
  watch: (workspaceId) => ipcRenderer.invoke('hearth:git:watch', workspaceId),
  unwatch: (workspaceId) => ipcRenderer.invoke('hearth:git:unwatch', workspaceId),
  onChanged: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = GitChangedEventSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:git:changed', handler);
    return () => ipcRenderer.removeListener('hearth:git:changed', handler);
  },
  status: (workspaceId) => ipcRenderer.invoke('hearth:git:status', { workspaceId }),
  decorations: (workspaceId) => ipcRenderer.invoke('hearth:git:decorations', { workspaceId }),
  compare: (workspaceId, target) =>
    ipcRenderer.invoke('hearth:git:compare', { workspaceId, target }),
  historyContext: (workspaceId, selection) =>
    ipcRenderer.invoke('hearth:git:history-context', {
      workspaceId,
      selection,
    }),
  historyCount: (workspaceId, scope) =>
    ipcRenderer.invoke('hearth:git:history-count', { workspaceId, scope }),
  history: (workspaceId, scope, filter, cursor) =>
    ipcRenderer.invoke('hearth:git:history', {
      workspaceId,
      scope,
      filter,
      ...(cursor ? { cursor } : {}),
    }),
  historyAuthors: (workspaceId, scope) =>
    ipcRenderer.invoke('hearth:git:history-authors', { workspaceId, scope }),
  commitFiles: (workspaceId, commit) =>
    ipcRenderer.invoke('hearth:git:commit-files', { workspaceId, commit }),
  branches: (workspaceId, includeDivergence = true) =>
    ipcRenderer.invoke('hearth:git:branches', { workspaceId, includeDivergence }),
  branchDivergence: (input) => ipcRenderer.invoke('hearth:git:branch-divergence', input),
  remotes: (workspaceId) => ipcRenderer.invoke('hearth:git:remotes', { workspaceId }),
  exportPatch: (input) => ipcRenderer.invoke('hearth:git:export-patch', input),
  turnChanges: (input) => ipcRenderer.invoke('hearth:git:turn-changes', input),
  diff: (workspaceId, source) => ipcRenderer.invoke('hearth:git:diff', { workspaceId, source }),
  change: (input) => ipcRenderer.invoke('hearth:git:change', input),
  commit: (input) => ipcRenderer.invoke('hearth:git:commit', input),
  createTag: (input) => ipcRenderer.invoke('hearth:git:create-tag', input),
  branch: (input) => ipcRenderer.invoke('hearth:git:branch', input),
  recover: (input) => ipcRenderer.invoke('hearth:git:recover', input),
  remote: (input) => ipcRenderer.invoke('hearth:git:remote', input),
  remoteWithSummary: (input) => ipcRenderer.invoke('hearth:git:remote-notification', input),
};

const clipboardApi: HearthClipboardApi = {
  readText: () => ipcRenderer.invoke('hearth:clipboard:read-text'),
  writeText: (text) => ipcRenderer.invoke('hearth:clipboard:write-text', text),
};

function detachedListener<T>(channel: string, listener: (value: T) => void): () => void {
  const handler = (_event: Electron.IpcRendererEvent, value: T) => listener(value);
  ipcRenderer.on(channel, handler);
  return () => ipcRenderer.removeListener(channel, handler);
}

const desktopApi: HearthDesktopApi = {
  detachedTabs: {
    focusMain: () => ipcRenderer.invoke('hearth:detached-tabs:focus-main'),
    list: () => ipcRenderer.invoke('hearth:detached-tabs:list'),
    open: (target) => ipcRenderer.invoke('hearth:detached-tabs:open', target),
    focus: (target) => ipcRenderer.invoke('hearth:detached-tabs:focus', target),
    relocate: (source, destination) =>
      ipcRenderer.invoke('hearth:detached-tabs:relocate', source, destination),
    setHeaderRegions: (target, regions) =>
      ipcRenderer.invoke('hearth:detached-tabs:header-regions', target, regions),
    control: (target, action) => ipcRenderer.invoke('hearth:detached-tabs:control', target, action),
    restore: (target, activate) =>
      ipcRenderer.invoke('hearth:detached-tabs:restore', target, activate),
    ready: (target, ticket) => ipcRenderer.invoke('hearth:detached-tabs:ready', target, ticket),
    returned: (target, success = true) =>
      ipcRenderer.invoke('hearth:detached-tabs:returned', target, success),
    setClosing: (target, closing) =>
      ipcRenderer.invoke('hearth:detached-tabs:closing', target, closing),
    cancel: (target, ticket) => ipcRenderer.invoke('hearth:detached-tabs:cancel', target, ticket),
    flushed: (id, success) => ipcRenderer.invoke('hearth:detached-tabs:flushed', id, success),
    onChanged: (listener) => detachedListener('hearth:detached-tabs:changed', listener),
    onClose: (listener) => detachedListener('hearth:detached-tabs:close', listener),
    onReturn: (listener) => detachedListener('hearth:detached-tabs:return', listener),
    onNotification: (listener) => detachedListener('hearth:detached-tabs:notification', listener),
    onFreeze: (listener) => detachedListener('hearth:detached-tabs:freeze', listener),
    onFlush: (listener) => detachedListener('hearth:detached-tabs:flush', listener),
  },
  github: { execute: (command) => ipcRenderer.invoke('hearth:github:execute', command) },
  plugins: {
    list: () => ipcRenderer.invoke('hearth:plugins:list'),
    read: (pluginId) => ipcRenderer.invoke('hearth:plugins:read', pluginId),
    setEnabled: (pluginId, enabled) =>
      ipcRenderer.invoke('hearth:plugins:set-enabled', { pluginId, enabled }),
    onChanged: (listener) => {
      const handler = () => listener();
      ipcRenderer.on('hearth:plugins:changed', handler);
      return () => ipcRenderer.removeListener('hearth:plugins:changed', handler);
    },
  },
  getPlatform: () => process.platform,
  getHomeDirectory: () => ipcRenderer.invoke('hearth:system:home-directory'),
  getPreferredSystemLanguages: () => ipcRenderer.invoke('hearth:system:preferred-languages'),
  setLocale: (locale) => ipcRenderer.invoke('hearth:system:set-locale', locale),
  updates: {
    getSnapshot: async () =>
      AppUpdateSnapshotSchema.parse(await ipcRenderer.invoke('hearth:updates:snapshot')),
    check: () => ipcRenderer.invoke('hearth:updates:check'),
    download: () => ipcRenderer.invoke('hearth:updates:download'),
    install: () => ipcRenderer.invoke('hearth:updates:install'),
    onChanged: (listener) => {
      const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
        const parsed = AppUpdateSnapshotSchema.safeParse(value);
        if (parsed.success) listener(parsed.data);
      };
      ipcRenderer.on('hearth:updates:changed', handler);
      return () => ipcRenderer.removeListener('hearth:updates:changed', handler);
    },
  },
  getAppVersion: () => ipcRenderer.invoke('hearth:system:app-version'),
  pickProjectDirectory: () => ipcRenderer.invoke('hearth:project:pick-directory'),
  getDefaultProjectParentDirectory: () =>
    ipcRenderer.invoke('hearth:project:default-parent-directory'),
  listProjects: () => ipcRenderer.invoke('hearth:project:list'),
  refreshProjects: () => ipcRenderer.invoke('hearth:project:refresh-all'),
  addProject: (input) => ipcRenderer.invoke('hearth:project:add', input),
  cloneProject: (input) => ipcRenderer.invoke('hearth:project:clone', input),
  createProject: (input) => ipcRenderer.invoke('hearth:project:create', input),
  onProjectCloneProgress: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = ProjectCloneProgressEventSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:project:clone-progress', handler);
    return () => ipcRenderer.removeListener('hearth:project:clone-progress', handler);
  },
  syncProject: (projectId) => ipcRenderer.invoke('hearth:project:sync', projectId),
  addRemoteProject: (input) => ipcRenderer.invoke('hearth:project:host-add', input),
  browseRemoteProjectDirectory: (input) => ipcRenderer.invoke('hearth:project:host-browse', input),
  bindProjectHost: (input) => ipcRenderer.invoke('hearth:project:host-bind', input),
  syncProjectHost: (bindingId) => ipcRenderer.invoke('hearth:project:host-sync', bindingId),
  unbindProjectHost: (bindingId) => ipcRenderer.invoke('hearth:project:host-unbind', bindingId),
  getSidebarState: () => ipcRenderer.invoke('hearth:sidebar:get'),
  pinSidebarItem: (input) => ipcRenderer.invoke('hearth:sidebar:pin', input),
  moveSidebarItem: (input) => ipcRenderer.invoke('hearth:sidebar:move', input),
  onSidebarChanged: (listener) => {
    const handler = () => listener();
    ipcRenderer.on('hearth:sidebar:changed', handler);
    return () => ipcRenderer.removeListener('hearth:sidebar:changed', handler);
  },
  updateProject: (input) => ipcRenderer.invoke('hearth:project:update', input),
  readProjectIcon: (projectId) => ipcRenderer.invoke('hearth:project:icon-read', { projectId }),
  inspectProjectRemoval: (projectId) =>
    ipcRenderer.invoke('hearth:project:remove-inspect', projectId),
  removeProject: (projectId) => ipcRenderer.invoke('hearth:project:remove', projectId),
  getWorkspaceCreateOptions: (projectId, bindingId) =>
    ipcRenderer.invoke('hearth:workspace:create-options', projectId, bindingId),
  searchWorkspaceReferences: (input) =>
    ipcRenderer.invoke('hearth:workspace:references-search', input),
  createWorkspace: (input) => ipcRenderer.invoke('hearth:workspace:create', input),
  updateWorkspace: (input) => ipcRenderer.invoke('hearth:workspace:update', input),
  inspectWorkspaceRemoval: (workspaceId) =>
    ipcRenderer.invoke('hearth:workspace:remove-inspect', workspaceId),
  removeWorkspace: (input) => ipcRenderer.invoke('hearth:workspace:remove', input),
  inspectWorkspaceDetach: (workspaceId) =>
    ipcRenderer.invoke('hearth:workspace:detach-inspect', workspaceId),
  detachWorkspace: (workspaceId) => ipcRenderer.invoke('hearth:workspace:detach', workspaceId),
  getWorkspaceSession: (workspaceId) =>
    ipcRenderer.invoke('hearth:workspace-session:get', workspaceId),
  listWorkspaceAgentSummaries: () =>
    ipcRenderer.invoke('hearth:workspace-session:list-agent-summaries'),
  getAgentNavigationSnapshot: () => ipcRenderer.invoke('hearth:agent-navigation:snapshot'),
  getAgentHistory: (input) => ipcRenderer.invoke('hearth:agent-navigation:history', input),
  onAgentNavigation: (listener) => {
    const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
      const parsed = AgentNavigationEnvelopeSchema.safeParse(value);
      if (parsed.success) listener(parsed.data);
    };
    ipcRenderer.on('hearth:agent-navigation:changed', handler);
    return () => ipcRenderer.removeListener('hearth:agent-navigation:changed', handler);
  },
  listDirtyWorkspaceDrafts: () => ipcRenderer.invoke('hearth:workspace-session:list-dirty-drafts'),
  updateWorkspaceSession: (session) =>
    ipcRenderer.invoke('hearth:workspace-session:update', session),
  getApplicationSession: () => ipcRenderer.invoke('hearth:application-session:get'),
  updateApplicationSession: (session) =>
    ipcRenderer.invoke('hearth:application-session:update', session),
  readWebsiteTitle: (url) => ipcRenderer.invoke('hearth:website:title', { url }),
  readWebsiteFavicon: (origin, rejectedUrls) =>
    ipcRenderer.invoke('hearth:website:favicon', { origin, rejectedUrls }),
  openExternal: (url) => ipcRenderer.invoke('hearth:external:open', url),
  clipboard: clipboardApi,
  terminal,
  scripts,
  notifications,
  simulator: {
    onChanged: (listener) => {
      const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
        const result = SimulatorChangedEventSchema.safeParse(value);
        if (result.success) listener(result.data.threadId);
      };
      ipcRenderer.on('hearth:simulator:changed', handler);
      return () => ipcRenderer.removeListener('hearth:simulator:changed', handler);
    },
    displayMetrics: () => ipcRenderer.invoke('hearth:simulator:display-metrics'),
    closeStream: (token) => ipcRenderer.invoke('hearth:simulator:close-stream', token),
    openStream: (target, token) => ipcRenderer.invoke('hearth:simulator:stream', { target, token }),
    snapshot: async (threadId) =>
      SimulatorSnapshotSchema.parse(
        await ipcRenderer.invoke('hearth:simulator:snapshot', { threadId }),
      ),
    attach: async (threadId, deviceId, boot) =>
      SimulatorSnapshotSchema.parse(
        await ipcRenderer.invoke('hearth:simulator:attach', { threadId, deviceId, boot }),
      ),
    detach: async (input) =>
      SimulatorSnapshotSchema.parse(await ipcRenderer.invoke('hearth:simulator:detach', input)),
    shutdown: async (input) =>
      SimulatorSnapshotSchema.parse(await ipcRenderer.invoke('hearth:simulator:shutdown', input)),
    preferences: async (threadId, patch) =>
      SimulatorSnapshotSchema.parse(
        await ipcRenderer.invoke('hearth:simulator:preferences', { threadId, patch }),
      ),
    screenshot: async (input) =>
      SimulatorImageSchema.parse(await ipcRenderer.invoke('hearth:simulator:screenshot', input)),
    saveScreenshot: (input) => ipcRenderer.invoke('hearth:simulator:save-screenshot', input),
    input: (target, action) => ipcRenderer.invoke('hearth:simulator:input', { ...target, action }),
  },
  power: {
    get: async () => PowerStatusSchema.parse(await ipcRenderer.invoke('hearth:power:get')),
    update: async (patch) =>
      PowerStatusSchema.parse(
        await ipcRenderer.invoke('hearth:power:update', PowerPreferencesPatchSchema.parse(patch)),
      ),
    onChanged: (listener) => {
      const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
        const parsed = PowerStatusSchema.safeParse(value);
        if (parsed.success) listener(parsed.data);
      };
      ipcRenderer.on('hearth:power:changed', handler);
      return () => ipcRenderer.removeListener('hearth:power:changed', handler);
    },
  },
  providers,
  chat,
  browser,
  resources: {
    terminateAll: async () =>
      ResourceTerminateResultSchema.parse(
        await ipcRenderer.invoke('hearth:resources:terminate-all'),
      ),
    restart: async () =>
      ResourceRestartResultSchema.parse(await ipcRenderer.invoke('hearth:resources:restart')),
    getSnapshot: async () =>
      ResourceUsageSnapshotSchema.parse(await ipcRenderer.invoke('hearth:resources:snapshot')),
  },
  sshTargets,
  files,
  git,
  externalApplications: {
    list: async () =>
      AvailableExternalApplicationSchema.array().parse(
        await ipcRenderer.invoke('hearth:external-application:list'),
      ),
  },
  notebook: {
    runPythonCell: (input) => ipcRenderer.invoke('hearth:notebook:run-python-cell', input),
  },
  system: {
    setWindowsHeaderAppearance: (appearance) =>
      ipcRenderer.invoke('hearth:system:windows-header-appearance', appearance),
    getWindowsDetachedMaximized: (target) =>
      ipcRenderer.invoke('hearth:system:windows-detached-maximized', target),
    getWindowsMenuState: (guestId) =>
      ipcRenderer.invoke('hearth:system:windows-menu-state', guestId),
    executeWindowsMenuCommand: (sessionId, command) =>
      ipcRenderer.invoke('hearth:system:windows-menu-command', sessionId, command),
    listFontFamilies: () => ipcRenderer.invoke('hearth:system:font-families'),
    getWindowFullScreen: async () =>
      (await ipcRenderer.invoke('hearth:system:window-full-screen')) === true,
    onWindowFullScreenChange: (listener) => {
      const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
        if (typeof value === 'boolean') listener(value);
      };
      ipcRenderer.on('hearth:system:window-full-screen-changed', handler);
      return () => ipcRenderer.removeListener('hearth:system:window-full-screen-changed', handler);
    },
    setApplicationIconTheme: (theme) =>
      ipcRenderer.invoke('hearth:system:set-application-icon-theme', theme),
    onResume: (listener) => {
      const handler = () => listener();
      ipcRenderer.on('hearth:system:resume', handler);
      return () => ipcRenderer.removeListener('hearth:system:resume', handler);
    },
  },
  lifecycle: {
    notifyReady: () => ipcRenderer.send('hearth:lifecycle:ready'),
    notifyPaintReady: () => ipcRenderer.send('hearth:lifecycle:paint-ready'),
    notifyWorkspaceReady: () => ipcRenderer.send('hearth:lifecycle:workspace-ready'),
    onRuntimeRestart: (listener) => {
      const handler = (): void => listener();
      ipcRenderer.on('hearth:lifecycle:runtime-restart', handler);
      return () => ipcRenderer.removeListener('hearth:lifecycle:runtime-restart', handler);
    },
    onBeforeClose: (listener) => {
      const handler = (_event: Electron.IpcRendererEvent, value: unknown) => {
        const request = value as { requestId?: unknown; isQuitting?: unknown };
        if (!Number.isSafeInteger(request.requestId) || typeof request.isQuitting !== 'boolean')
          return;
        const requestId = request.requestId as number;
        ipcRenderer.send('hearth:lifecycle:close-ack', requestId);
        listener({ requestId, isQuitting: request.isQuitting });
      };
      ipcRenderer.on('hearth:lifecycle:before-close', handler);
      return () => ipcRenderer.removeListener('hearth:lifecycle:before-close', handler);
    },
    respondToClose: (requestId, proceed) =>
      ipcRenderer.send('hearth:lifecycle:close-response', {
        requestId,
        proceed,
      }),
  },
};

contextBridge.exposeInMainWorld('hearth', desktopApi);
ipcRenderer.on('hearth:simulator:port', (event, token: unknown) => {
  if (typeof token !== 'string' || !event.ports[0]) return;
  window.postMessage({ type: 'hearth:simulator:port', token }, window.location.origin, [
    event.ports[0],
  ]);
});
