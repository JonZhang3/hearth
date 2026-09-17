import { z } from 'zod';
import { ChatActionSchema, ChatActionResultSchema } from './chat-content.ts';
import { AgentNavigationSnapshotSchema, AgentHistoryReadSchema, AgentHistoryResultSchema } from './chat.ts';
import { RuntimeEventEnvelopeSchema } from './events.ts';
import { SshConfigHostListResultSchema, SshConnectionProfileIdSchema, SshResolvedConfigSchema, SshTargetCreateSchema, SshTargetSchema, SshTargetUpdateSchema } from './ssh.ts';
import { TerminalAgentManageInputSchema, RuntimeInstanceIdSchema, TerminalAckDataParamsSchema, TerminalCloseGuardParamsSchema, TerminalCloseGuardResultSchema, TerminalCloseParamsSchema, TerminalCloseResultSchema, TerminalCloseTabParamsSchema, TerminalCloseTabResultSchema, TerminalClearParamsSchema, TerminalClearResultSchema, TerminalCreateParamsSchema, TerminalCreateResultSchema, TerminalGetSnapshotParamsSchema, TerminalListParamsSchema, TerminalListResultSchema, TerminalReadyParamsSchema, TerminalResizeParamsSchema, TerminalLinkClassificationSchema, TerminalSetVisibilityParamsSchema, TerminalShutdownAllResultSchema, TerminalSignalParamsSchema, TerminalClassifyLinkTargetParamsSchema, TerminalLinkTargetSchema, TerminalResolveLinkTargetParamsSchema, TerminalSnapshotSchema, TerminalWriteParamsSchema, TerminalWriteResultSchema } from './terminal.ts';
import { ApplicationSessionSchema, ProjectAddInputSchema, ProjectAddResultSchema, ProjectCloneInputSchema, ProjectCreateInputSchema, ProjectIdSchema, ProjectRemoveInspectionSchema, ProjectUpdateInputSchema, ProjectWithWorkspacesSchema, TerminalProviderTabCreateInputSchema, TerminalProviderTabCreateResultSchema, WorkspaceCreateInputSchema, WorkspaceCreateOptionsSchema, WorkspaceCreateResultSchema, WorkspaceDirtyDraftRefSchema, WorkspaceIdSchema, WorkspaceReferenceSearchInputSchema, WorkspaceReferenceSearchResultSchema, WorkspaceRemoveInputSchema, WorkspaceRemoveInspectionSchema, WorkspaceRemoveResultSchema, WorkspaceSchema, WorkspaceSessionSchema, WorkspaceUpdateInputSchema } from './workspace.ts';
import { ApprovalResponseInputSchema, CancelCommitMessageGenerationResultSchema, GenerateCommitMessageInputSchema, GenerateCommitMessageResultSchema, ProviderApplicationSettingsPatchSchema, ProviderApplicationSettingsSchema, ProviderBackgroundActivitySchema, ProviderHostPowerStateSchema, ProviderInstanceIdSchema, ProviderMaintenancePrepareInputSchema, ProviderMaintenancePreviewSchema, ProviderMaintenanceResolutionIdSchema, ProviderMaintenanceResultSchema, ProviderSettingsEntrySchema, ProviderSettingsPatchSchema, ThreadIdSchema, UserInputResponseSchema } from './provider.ts';
import { FileDiskBaselineSchema } from './file-baseline.ts';
import { DirectoryEntrySchema, FileConditionalWriteResultSchema, FileEntryNameSchema, FileMutationResultSchema, FileReadResultSchema, FileReferenceResolutionSchema, FileRelativePathSchema, FileRenameResultSchema, FileSearchInputSchema, FileSearchResultSchema, FileWriteResultSchema, NativeFileTargetSchema, NotebookRunResultSchema } from './files.ts';
import { GitBranchesInputSchema, GitBranchDivergenceInputSchema, GitBranchDivergenceSchema, GitBranchActionInputSchema, GitBranchSchema, GitChangeInputSchema, GitCommitInputSchema, GitCompareInputSchema, GitCompareResultSchema, GitDecorationResultSchema, GitDiffResultSchema, GitDiffSourceSchema, GitFileStatusSchema, GitHistoryAuthorsResultSchema, GitHistoryContextInputSchema, GitHistoryContextSchema, GitHistoryCountResultSchema, GitHistoryInputSchema, GitHistoryPageSchema, GitHistoryScopeSchema, GitMutationResultSchema, GitRecoveryInputSchema, GitRefSchema, GitRemoteActionInputSchema, GitTagCreateInputSchema, GitRemoteSchema, GitStatusResultSchema } from './git.ts';
import { ChatManageInputSchema, ChatManageResultSchema, ArchivedChatsSchema, ArchivedChatDeleteInputSchema, ArchivedChatDeleteResultSchema, ChatDraftUpdateInputSchema, ChatEmptyTabMoveInputSchema, ChatEmptyTabMoveResultSchema, ChatSendInputSchema, ChatTabOpenInputSchema, ChatTabCreateInputSchema, ChatTabCreateResultSchema, ChatThreadConfigurationInputSchema, ChatThreadReadInputSchema, ChatThreadSnapshotSchema, ChatThreadStatesInputSchema, ChatThreadStatesResultSchema, ChatTurnStartResultSchema, ProviderHistoryImportInputSchema, ProviderHistoryListInputSchema, ProviderHistoryListResultSchema, ProviderHistoryPreviewInputSchema, ProviderHistoryPreviewResultSchema, ProviderHistorySyncInputSchema, WorkspaceAgentSummariesSchema } from './chat.ts';
import { BrowserLocalServerSchema } from './browser.ts';

export const RUNTIME_PROTOCOL_VERSION = 1 as const;
export const RuntimeReadyEventSchema = z.object({
  type: z.literal('runtime.ready'),
  protocolVersion: z.literal(RUNTIME_PROTOCOL_VERSION),
  runtimeInstanceId: RuntimeInstanceIdSchema,
});
export type RuntimeReadyEvent = z.infer<typeof RuntimeReadyEventSchema>;

const EmptyParamsSchema = z.object({});
const request = <M extends string, S extends z.ZodType>(method: M, params: S) =>
  z.object({
    kind: z.literal('request'),
    id: z.string().min(1),
    method: z.literal(method),
    params,
  });

export const RuntimeRequestSchema = z.discriminatedUnion('method', [
  request('runtime.getStatus', EmptyParamsSchema),
  request('runtime.flush', EmptyParamsSchema),
  request('project.list', EmptyParamsSchema),
  request('project.refreshAll', EmptyParamsSchema),
  request('project.add', ProjectAddInputSchema),
  request('project.clone', ProjectCloneInputSchema),
  request('project.create', ProjectCreateInputSchema),
  request('project.sync', z.object({ projectId: ProjectIdSchema })),
  request('project.update', ProjectUpdateInputSchema),
  request('project.remove.inspect', z.object({ projectId: ProjectIdSchema })),
  request('project.remove', z.object({ projectId: ProjectIdSchema })),
  request('workspace.createOptions', z.object({ projectId: ProjectIdSchema })),
  request('workspace.references.search', WorkspaceReferenceSearchInputSchema),
  request('workspace.create', WorkspaceCreateInputSchema),
  request('workspace.update', WorkspaceUpdateInputSchema),
  request('workspace.remove.inspect', z.object({ workspaceId: WorkspaceIdSchema })),
  request('workspace.remove', WorkspaceRemoveInputSchema),
  request('workspaceSession.get', z.object({ workspaceId: WorkspaceIdSchema })),
  request('workspaceSession.listAgentSummaries', EmptyParamsSchema),
  request('workspaceSession.agentSnapshot', EmptyParamsSchema),
  request('workspaceSession.agentHistory', AgentHistoryReadSchema),
  request('workspaceSession.listDirtyDrafts', EmptyParamsSchema),
  request('workspaceSession.update', z.object({ session: WorkspaceSessionSchema })),
  request('applicationSession.get', EmptyParamsSchema),
  request('applicationSession.update', z.object({ session: ApplicationSessionSchema })),
  request('browser.localServers.list', z.object({ workspaceId: WorkspaceIdSchema })),
  request('provider.list', EmptyParamsSchema),
  request('provider.update', z.object({ patch: ProviderSettingsPatchSchema })),
  request('provider.delete', z.object({ instanceId: ProviderInstanceIdSchema })),
  request('provider.refresh', z.object({ instanceId: ProviderInstanceIdSchema.optional() })),
  request('provider.backgroundActivity.report', ProviderBackgroundActivitySchema),
  request('provider.hostPower.update', ProviderHostPowerStateSchema),
  request('provider.applicationSettings.get', EmptyParamsSchema),
  request('provider.applicationSettings.update', z.object({ patch: ProviderApplicationSettingsPatchSchema })),
  request('provider.maintenance.prepare', z.object({ input: ProviderMaintenancePrepareInputSchema })),
  request('provider.maintenance.execute', z.object({ resolutionId: ProviderMaintenanceResolutionIdSchema })),
  request('provider.generateCommitMessage', GenerateCommitMessageInputSchema),
  request('provider.cancelCommitMessageGeneration', GenerateCommitMessageInputSchema),
  request('chat.tab.create', ChatTabCreateInputSchema),
  request('chat.tab.moveEmpty', ChatEmptyTabMoveInputSchema),
  request('chat.providerHistory.list', ProviderHistoryListInputSchema),
  request('chat.providerHistory.preview', ProviderHistoryPreviewInputSchema),
  request('chat.providerHistory.import', ProviderHistoryImportInputSchema),
  request('chat.providerHistory.sync', ProviderHistorySyncInputSchema),
  request('chat.action', z.object({ threadId: ThreadIdSchema, input: ChatActionSchema })),
  request('chat.manage', ChatManageInputSchema),
  request('chat.archived.list', z.object({})),
  request('chat.archived.delete', ArchivedChatDeleteInputSchema),
  request('chat.tab.open', ChatTabOpenInputSchema),
  request('chat.thread.states', ChatThreadStatesInputSchema),
  request('chat.thread.get', ChatThreadReadInputSchema),
  request('chat.thread.updateConfiguration', ChatThreadConfigurationInputSchema),
  request('chat.draft.update', ChatDraftUpdateInputSchema),
  request('chat.turn.start', ChatSendInputSchema),
  request('chat.turn.interrupt', z.object({ threadId: ThreadIdSchema })),
  request('chat.approval.respond', ApprovalResponseInputSchema),
  request('chat.userInput.respond', UserInputResponseSchema),
  request(
    'files.listDirectory',
    z.object({
      workspaceId: WorkspaceIdSchema,
      relativePath: FileRelativePathSchema,
    }),
  ),
  request('files.search', FileSearchInputSchema),
  request(
    'files.read',
    z.object({
      workspaceId: WorkspaceIdSchema,
      relativePath: FileRelativePathSchema,
    }),
  ),
  request(
    'files.resolveReferences',
    z.object({
      workspaceId: WorkspaceIdSchema,
      relativePaths: z.array(FileRelativePathSchema).max(100),
    }),
  ),
  request(
    'files.writeText',
    z.object({
      workspaceId: WorkspaceIdSchema,
      relativePath: FileRelativePathSchema,
      content: z.string(),
    }),
  ),
  request(
    'files.writeTextConditional',
    z.object({
      workspaceId: WorkspaceIdSchema,
      relativePath: FileRelativePathSchema,
      content: z.string(),
      baseline: FileDiskBaselineSchema,
    }),
  ),
  request(
    'files.createEntry',
    z.object({
      workspaceId: WorkspaceIdSchema,
      parentRelativePath: FileRelativePathSchema,
      name: FileEntryNameSchema,
      kind: z.enum(['file', 'directory']),
    }),
  ),
  request(
    'files.renameEntry',
    z.object({
      workspaceId: WorkspaceIdSchema,
      relativePath: FileRelativePathSchema,
      name: FileEntryNameSchema,
    }),
  ),
  request(
    'files.copyEntry',
    z.object({
      workspaceId: WorkspaceIdSchema,
      sourceRelativePath: FileRelativePathSchema,
      destinationDirectoryRelativePath: FileRelativePathSchema,
    }),
  ),
  request(
    'files.resolveNativeTarget',
    z.object({
      workspaceId: WorkspaceIdSchema,
      relativePath: FileRelativePathSchema,
      purpose: z.enum(['clipboard', 'reveal', 'trash', 'open']),
    }),
  ),
  request('files.watch', z.object({ workspaceId: WorkspaceIdSchema })),
  request('files.unwatch', z.object({ workspaceId: WorkspaceIdSchema })),
  request('git.status', z.object({ workspaceId: WorkspaceIdSchema })),
  request('git.decorations', z.object({ workspaceId: WorkspaceIdSchema })),
  request('git.watch', z.object({ workspaceId: WorkspaceIdSchema })),
  request('git.unwatch', z.object({ workspaceId: WorkspaceIdSchema })),
  request('git.compare', GitCompareInputSchema),
  request('git.historyContext', GitHistoryContextInputSchema),
  request('git.historyCount', z.object({ workspaceId: WorkspaceIdSchema, scope: GitHistoryScopeSchema })),
  request('git.history', GitHistoryInputSchema),
  request('git.historyAuthors', z.object({ workspaceId: WorkspaceIdSchema, scope: GitHistoryScopeSchema })),
  request('git.commitFiles', z.object({ workspaceId: WorkspaceIdSchema, commit: GitRefSchema })),
  request('git.branches', GitBranchesInputSchema),
  request('git.branchDivergence', GitBranchDivergenceInputSchema),
  request('git.remotes', z.object({ workspaceId: WorkspaceIdSchema })),
  request('git.diff', z.object({ workspaceId: WorkspaceIdSchema, source: GitDiffSourceSchema })),
  request('git.change', GitChangeInputSchema),
  request('git.commit', GitCommitInputSchema),
  request('git.createTag', GitTagCreateInputSchema),
  request('git.branch', GitBranchActionInputSchema),
  request('git.recover', GitRecoveryInputSchema),
  request('git.remote', GitRemoteActionInputSchema),
  request(
    'notebook.runPythonCell',
    z.object({
      workspaceId: WorkspaceIdSchema,
      relativePath: FileRelativePathSchema,
      code: z.string(),
      preamble: z.string().optional(),
    }),
  ),
  request('sshTarget.list', EmptyParamsSchema),
  request('sshTarget.add', z.object({ target: SshTargetCreateSchema })),
  request(
    'sshTarget.update',
    z.object({
      id: SshConnectionProfileIdSchema,
      patch: SshTargetUpdateSchema,
    }),
  ),
  request('sshTarget.remove', z.object({ id: SshConnectionProfileIdSchema })),
  request('sshTarget.listConfigHosts', z.object({ query: z.string().max(256).optional() })),
  request('sshTarget.importConfig', z.object({ aliases: z.array(z.string().min(1)).max(100).optional() })),
  request('sshTarget.resolve', z.object({ id: SshConnectionProfileIdSchema })),
  request('terminal.create', TerminalCreateParamsSchema),
  request('terminal.providerTab.create', TerminalProviderTabCreateInputSchema),
  request('terminal.write', TerminalWriteParamsSchema),
  request('terminal.resize', TerminalResizeParamsSchema),
  request('terminal.signal', TerminalSignalParamsSchema),
  request('terminal.inspectClose', TerminalCloseGuardParamsSchema),
  request('terminal.agent.manage', TerminalAgentManageInputSchema),
  request('terminal.close', TerminalCloseParamsSchema),
  request('terminal.closeTab', TerminalCloseTabParamsSchema),
  request('terminal.list', TerminalListParamsSchema),
  request('terminal.getSnapshot', TerminalGetSnapshotParamsSchema),
  request('terminal.ackData', TerminalAckDataParamsSchema),
  request('terminal.ready', TerminalReadyParamsSchema),
  request('terminal.setVisibility', TerminalSetVisibilityParamsSchema),
  request('terminal.clear', TerminalClearParamsSchema),
  request('terminal.classifyLinkTarget', TerminalClassifyLinkTargetParamsSchema),
  request('terminal.resolveLinkTarget', TerminalResolveLinkTargetParamsSchema),
  request('terminal.shutdownAll', EmptyParamsSchema),
]);
export type RuntimeRequest = z.infer<typeof RuntimeRequestSchema>;
export type RuntimeMethod = RuntimeRequest['method'];

export const RuntimeResultSchemas = {
  'chat.action': ChatActionResultSchema,
  'runtime.getStatus': z.object({
    protocolVersion: z.literal(RUNTIME_PROTOCOL_VERSION),
    runtimeInstanceId: RuntimeInstanceIdSchema,
    startedAt: z.string().datetime(),
    pid: z.number().int().positive(),
  }),
  'runtime.flush': z.null(),
  'project.list': z.array(ProjectWithWorkspacesSchema),
  'project.refreshAll': z.array(ProjectWithWorkspacesSchema),
  'project.add': ProjectAddResultSchema,
  'project.clone': ProjectWithWorkspacesSchema,
  'project.create': ProjectWithWorkspacesSchema,
  'project.sync': ProjectWithWorkspacesSchema,
  'project.update': ProjectWithWorkspacesSchema,
  'project.remove.inspect': ProjectRemoveInspectionSchema,
  'project.remove': z.array(ProjectWithWorkspacesSchema),
  'workspace.createOptions': WorkspaceCreateOptionsSchema,
  'workspace.references.search': WorkspaceReferenceSearchResultSchema,
  'workspace.create': WorkspaceCreateResultSchema,
  'workspace.update': WorkspaceSchema,
  'workspace.remove.inspect': WorkspaceRemoveInspectionSchema,
  'workspace.remove': WorkspaceRemoveResultSchema,
  'workspaceSession.get': WorkspaceSessionSchema,
  'workspaceSession.listAgentSummaries': WorkspaceAgentSummariesSchema,
  'workspaceSession.agentSnapshot': AgentNavigationSnapshotSchema,
  'workspaceSession.agentHistory': AgentHistoryResultSchema,
  'workspaceSession.listDirtyDrafts': z.array(WorkspaceDirtyDraftRefSchema),
  'workspaceSession.update': WorkspaceSessionSchema,
  'applicationSession.get': ApplicationSessionSchema,
  'applicationSession.update': ApplicationSessionSchema,
  'browser.localServers.list': z.array(BrowserLocalServerSchema).max(8),
  'sshTarget.list': z.array(SshTargetSchema),
  'provider.list': z.array(ProviderSettingsEntrySchema),
  'provider.update': ProviderSettingsEntrySchema,
  'provider.delete': z.object({
    removed: z.boolean(),
    settings: ProviderApplicationSettingsSchema,
  }),
  'provider.refresh': z.array(ProviderSettingsEntrySchema),
  'provider.backgroundActivity.report': z.null(),
  'provider.hostPower.update': z.null(),
  'provider.applicationSettings.get': ProviderApplicationSettingsSchema,
  'provider.applicationSettings.update': ProviderApplicationSettingsSchema,
  'provider.maintenance.prepare': ProviderMaintenancePreviewSchema,
  'provider.maintenance.execute': ProviderMaintenanceResultSchema,
  'provider.generateCommitMessage': GenerateCommitMessageResultSchema,
  'provider.cancelCommitMessageGeneration': CancelCommitMessageGenerationResultSchema,
  'chat.tab.create': ChatTabCreateResultSchema,
  'chat.tab.moveEmpty': ChatEmptyTabMoveResultSchema,
  'chat.providerHistory.list': ProviderHistoryListResultSchema,
  'chat.providerHistory.preview': ProviderHistoryPreviewResultSchema,
  'chat.providerHistory.import': ChatTabCreateResultSchema,
  'chat.providerHistory.sync': ChatThreadSnapshotSchema,
  'chat.manage': ChatManageResultSchema,
  'chat.archived.list': ArchivedChatsSchema,
  'chat.archived.delete': ArchivedChatDeleteResultSchema,
  'chat.tab.open': ChatTabCreateResultSchema,
  'chat.thread.states': ChatThreadStatesResultSchema,
  'chat.thread.get': ChatThreadSnapshotSchema,
  'chat.thread.updateConfiguration': ChatThreadSnapshotSchema,
  'chat.draft.update': ChatThreadSnapshotSchema,
  'chat.turn.start': ChatTurnStartResultSchema,
  'chat.turn.interrupt': ChatThreadSnapshotSchema,
  'chat.approval.respond': ChatThreadSnapshotSchema,
  'chat.userInput.respond': ChatThreadSnapshotSchema,
  'files.listDirectory': z.array(DirectoryEntrySchema),
  'files.search': FileSearchResultSchema,
  'files.read': FileReadResultSchema,
  'files.resolveReferences': z.array(FileReferenceResolutionSchema),
  'files.writeText': FileWriteResultSchema,
  'files.writeTextConditional': FileConditionalWriteResultSchema,
  'files.createEntry': FileMutationResultSchema,
  'files.renameEntry': FileRenameResultSchema,
  'files.copyEntry': FileMutationResultSchema,
  'files.resolveNativeTarget': NativeFileTargetSchema,
  'files.watch': z.null(),
  'files.unwatch': z.null(),
  'git.status': GitStatusResultSchema,
  'git.decorations': GitDecorationResultSchema,
  'git.watch': z.null(),
  'git.unwatch': z.null(),
  'git.compare': GitCompareResultSchema.nullable(),
  'git.historyContext': GitHistoryContextSchema,
  'git.historyCount': GitHistoryCountResultSchema,
  'git.history': GitHistoryPageSchema,
  'git.historyAuthors': GitHistoryAuthorsResultSchema,
  'git.commitFiles': z
    .array(
      GitDiffResultSchema.pick({ path: true }).extend({
        previousPath: FileRelativePathSchema.optional(),
        status: GitFileStatusSchema,
      }),
    )
    .max(1_000),
  'git.branches': z.array(GitBranchSchema).max(20_000),
  'git.branchDivergence': z.array(GitBranchDivergenceSchema).max(64),
  'git.remotes': z.array(GitRemoteSchema).max(1_000),
  'git.diff': GitDiffResultSchema,
  'git.change': GitMutationResultSchema,
  'git.commit': GitMutationResultSchema,
  'git.createTag': GitMutationResultSchema,
  'git.branch': GitMutationResultSchema,
  'git.recover': GitMutationResultSchema,
  'git.remote': GitMutationResultSchema,
  'notebook.runPythonCell': NotebookRunResultSchema,
  'sshTarget.add': SshTargetSchema,
  'sshTarget.update': SshTargetSchema,
  'sshTarget.remove': z.object({ removed: z.boolean() }),
  'sshTarget.listConfigHosts': SshConfigHostListResultSchema,
  'sshTarget.importConfig': z.object({ targets: z.array(SshTargetSchema) }),
  'sshTarget.resolve': SshResolvedConfigSchema,
  'terminal.create': TerminalCreateResultSchema,
  'terminal.providerTab.create': TerminalProviderTabCreateResultSchema,
  'terminal.write': TerminalWriteResultSchema,
  'terminal.resize': z.null(),
  'terminal.signal': z.null(),
  'terminal.inspectClose': TerminalCloseGuardResultSchema,
  'terminal.agent.manage': WorkspaceSessionSchema,
  'terminal.close': TerminalCloseResultSchema,
  'terminal.closeTab': TerminalCloseTabResultSchema,
  'terminal.list': TerminalListResultSchema,
  'terminal.getSnapshot': TerminalSnapshotSchema,
  'terminal.ackData': z.null(),
  'terminal.ready': z.null(),
  'terminal.setVisibility': z.null(),
  'terminal.clear': TerminalClearResultSchema,
  'terminal.classifyLinkTarget': TerminalLinkClassificationSchema,
  'terminal.resolveLinkTarget': TerminalLinkTargetSchema,
  'terminal.shutdownAll': TerminalShutdownAllResultSchema,
} satisfies Record<RuntimeMethod, z.ZodType>;

export type RuntimeResult<M extends RuntimeMethod> = z.infer<(typeof RuntimeResultSchemas)[M]>;
export function parseRuntimeResult<M extends RuntimeMethod>(method: M, value: unknown): RuntimeResult<M> {
  return RuntimeResultSchemas[method].parse(value) as RuntimeResult<M>;
}

export const RuntimeErrorSchema = z.object({
  code: z.string().min(1),
  message: z.string().min(1),
  retryable: z.boolean(),
  provider: z.string().optional(),
  details: z.record(z.string(), z.unknown()).optional(),
});
export type RuntimeError = z.infer<typeof RuntimeErrorSchema>;
export const RuntimeResponseSchema = z.discriminatedUnion('ok', [
  z.object({
    kind: z.literal('response'),
    id: z.string().min(1),
    ok: z.literal(true),
    result: z.unknown(),
  }),
  z.object({
    kind: z.literal('response'),
    id: z.string().min(1),
    ok: z.literal(false),
    error: RuntimeErrorSchema,
  }),
]);
export type RuntimeResponse = z.infer<typeof RuntimeResponseSchema>;
export const RuntimeWireMessageSchema = z.union([RuntimeRequestSchema, RuntimeResponseSchema, RuntimeEventEnvelopeSchema]);
export type RuntimeWireMessage = z.infer<typeof RuntimeWireMessageSchema>;
export function isRuntimeReadyEvent(value: unknown): value is RuntimeReadyEvent {
  return RuntimeReadyEventSchema.safeParse(value).success;
}
