import { z } from 'zod';
import { AgentActivitySchema } from './agent.ts';
import { ProviderInstanceIdSchema } from './provider.ts';

const utf8Encoder = new TextEncoder();
import { SshConnectionProfileIdSchema } from './ssh.ts';
import { unicodeTextSchema } from './unicode-text.ts';

// Kept local to avoid a runtime import cycle: workspace owns TerminalTab persistence,
// while terminal sessions only need the same branded string representation.
const TerminalWorkspaceIdSchema = z.string().min(1).brand<'WorkspaceId'>();

export const RuntimeInstanceIdSchema = z.string().min(1).brand<'RuntimeInstanceId'>();
export type RuntimeInstanceId = z.infer<typeof RuntimeInstanceIdSchema>;
export const TerminalTabIdSchema = z.string().min(1).brand<'TerminalTabId'>();
export type TerminalTabId = z.infer<typeof TerminalTabIdSchema>;
export const TerminalPaneIdSchema = z.string().min(1).brand<'TerminalPaneId'>();
export type TerminalPaneId = z.infer<typeof TerminalPaneIdSchema>;
export const TerminalSessionIdSchema = z.string().min(1).brand<'TerminalSessionId'>();
export type TerminalSessionId = z.infer<typeof TerminalSessionIdSchema>;
export const TerminalLinkResolutionIdSchema = z.string().uuid().brand<'TerminalLinkResolutionId'>();
export type TerminalLinkResolutionId = z.infer<typeof TerminalLinkResolutionIdSchema>;
export const ShellProfileIdSchema = z.string().min(1).brand<'ShellProfileId'>();
export type ShellProfileId = z.infer<typeof ShellProfileIdSchema>;

export const TerminalAgentKindSchema = z.enum(['codex', 'claude', 'pi', 'opencode']);
export type TerminalAgentKind = z.infer<typeof TerminalAgentKindSchema>;

export const TerminalAgentActivitySchema = AgentActivitySchema;
export type TerminalAgentActivity = z.infer<typeof TerminalAgentActivitySchema>;
export const TerminalAgentChatTitleSourceSchema = z.enum(['native', 'prompt']);
export type TerminalAgentChatTitleSource = z.infer<typeof TerminalAgentChatTitleSourceSchema>;

/** Ephemeral Agent identity and activity owned by the live terminal session. */
export const TerminalAgentStateSchema = z.object({
  kind: TerminalAgentKindSchema,
  activity: TerminalAgentActivitySchema,
  generation: z.number().int().nonnegative(),
  statusSequence: z.number().int().nonnegative(),
  updatedAt: z.string().datetime(),
  lastResponseAt: z.string().datetime().optional(),
  completedAt: z.string().datetime().optional(),
  providerSessionId: z.string().min(1).max(512).optional(),
  modelId: z.string().min(1).max(512).optional(),
  chatTitle: unicodeTextSchema(80, 'Agent chat title').optional(),
  chatTitleSource: TerminalAgentChatTitleSourceSchema.optional(),
  /** One metadata read after the first observed prompt completes; retained across recovery. */
  titleReadState: z.enum(['pending', 'consumed']).optional(),
  customTitle: unicodeTextSchema(80, 'Agent title').optional(),
  lastAssistantMessage: unicodeTextSchema(4_096, 'Assistant message').optional(),
  interactionMessage: unicodeTextSchema(4_096, 'Interaction message').optional(),
  toolName: unicodeTextSchema(128, 'Tool name').optional(),
  toolInput: unicodeTextSchema(4_096, 'Tool input').optional(),
  replayed: z.boolean().optional(),
});
export type TerminalAgentState = z.infer<typeof TerminalAgentStateSchema>;

export const TerminalAgentProviderSessionSchema = z.object({
  key: z.literal('session_id'),
  id: z
    .string()
    .min(1)
    .max(512)
    .refine(
      (value) =>
        value.trim().length > 0 && !value.startsWith('-') && !/[\u0000-\u001f\u007f]/u.test(value),
      'Agent session id contains unsafe characters.',
    ),
  sessionFile: z
    .string()
    .min(1)
    .max(4_096)
    .refine(
      (value) => !/[\u0000-\u001f\u007f]/u.test(value),
      'Agent session file contains unsafe characters.',
    )
    .optional(),
});
export type TerminalAgentProviderSession = z.infer<typeof TerminalAgentProviderSessionSchema>;

export const TerminalAgentRecoveryResultSchema = z.object({
  status: z.enum(['none', 'attempted', 'resumed', 'skipped', 'failed']),
  agent: TerminalAgentKindSchema.optional(),
  message: z.string().optional(),
});
export type TerminalAgentRecoveryResult = z.infer<typeof TerminalAgentRecoveryResultSchema>;

export const ProcessIdentitySchema = z.object({
  pid: z.number().int().positive(),
  creationTime: z.number().nonnegative(),
});
export type ProcessIdentity = z.infer<typeof ProcessIdentitySchema>;

export const TerminalExecutionTargetSchema = z.discriminatedUnion('kind', [
  z.object({ kind: z.literal('local') }),
  z.object({ kind: z.literal('wsl'), distro: z.string().min(1) }),
  z.object({ kind: z.literal('ssh'), connectionProfileId: SshConnectionProfileIdSchema }),
]);
export type TerminalExecutionTarget = z.infer<typeof TerminalExecutionTargetSchema>;

export const TerminalCwdSchema = z.discriminatedUnion('kind', [
  z.object({ kind: z.literal('workspace') }),
  z.object({ kind: z.literal('fixed'), path: z.string().min(1) }),
]);
export type TerminalCwd = z.infer<typeof TerminalCwdSchema>;

export const TerminalPaneConfigSchema = z.object({
  id: TerminalPaneIdSchema,
  providerInstanceId: ProviderInstanceIdSchema.optional(),
  target: TerminalExecutionTargetSchema,
  shellProfileId: ShellProfileIdSchema.optional(),
  cwd: TerminalCwdSchema,
  createdAt: z.string().datetime(),
});
export type TerminalPaneConfig = z.infer<typeof TerminalPaneConfigSchema>;

export type TerminalLayoutNode =
  | { kind: 'leaf'; paneId: TerminalPaneId }
  | {
      kind: 'split';
      direction: 'horizontal' | 'vertical';
      ratio: number;
      first: TerminalLayoutNode;
      second: TerminalLayoutNode;
    };

export const TerminalLayoutNodeSchema: z.ZodType<TerminalLayoutNode> = z.lazy(() =>
  z.discriminatedUnion('kind', [
    z.object({ kind: z.literal('leaf'), paneId: TerminalPaneIdSchema }),
    z.object({
      kind: z.literal('split'),
      direction: z.enum(['horizontal', 'vertical']),
      ratio: z.number().min(0.1).max(0.9),
      first: TerminalLayoutNodeSchema,
      second: TerminalLayoutNodeSchema,
    }),
  ]),
);

export const TerminalTabSchema = z.object({
  id: TerminalTabIdSchema,
  kind: z.literal('terminal'),
  title: z.string().min(1),
  customTitle: z.string().min(1).nullable().default(null),
  createdAt: z.string().datetime(),
  activePaneId: TerminalPaneIdSchema,
  layout: TerminalLayoutNodeSchema,
  panes: z.array(TerminalPaneConfigSchema).min(1),
});
export type TerminalTab = z.infer<typeof TerminalTabSchema>;

export const TerminalSessionStateSchema = z.enum([
  'creating',
  'running',
  'closing',
  'exited',
  'failed',
]);
export type TerminalSessionState = z.infer<typeof TerminalSessionStateSchema>;
export const TerminalRemoteVerdictSchema = z.enum(['live', 'unverifiable', 'exited']);
export type TerminalRemoteVerdict = z.infer<typeof TerminalRemoteVerdictSchema>;

export const TerminalExitSchema = z.object({
  code: z.number().int().optional(),
  signal: z.string().optional(),
  reason: z.enum([
    'process-exited',
    'user-closed',
    'application-shutdown',
    'runtime-lost',
    'transport-lost',
    'spawn-failed',
  ]),
  remoteVerdict: TerminalRemoteVerdictSchema.optional(),
});
export type TerminalExit = z.infer<typeof TerminalExitSchema>;

export const TerminalSessionSchema = z.object({
  id: TerminalSessionIdSchema,
  runtimeInstanceId: RuntimeInstanceIdSchema,
  workspaceId: TerminalWorkspaceIdSchema,
  tabId: TerminalTabIdSchema,
  paneId: TerminalPaneIdSchema,
  target: TerminalExecutionTargetSchema,
  state: TerminalSessionStateSchema,
  cols: z.number().int().positive(),
  rows: z.number().int().positive(),
  cwd: z.string(),
  process: ProcessIdentitySchema.optional(),
  providerInstanceId: ProviderInstanceIdSchema.optional(),
  agent: TerminalAgentStateSchema.optional(),
  terminalTitle: z.string().min(1).max(128).optional(),
  createdAt: z.string().datetime(),
  exitedAt: z.string().datetime().optional(),
  exit: TerminalExitSchema.optional(),
  remoteVerdict: TerminalRemoteVerdictSchema.optional(),
});
export type TerminalSession = z.infer<typeof TerminalSessionSchema>;

export const TerminalCreateParamsSchema = z.object({
  workspaceId: TerminalWorkspaceIdSchema,
  tabId: TerminalTabIdSchema,
  paneId: TerminalPaneIdSchema,
  target: TerminalExecutionTargetSchema,
  shellProfileId: ShellProfileIdSchema.optional(),
  cwd: TerminalCwdSchema,
  cols: z.number().int().positive().max(1000),
  rows: z.number().int().positive().max(1000),
});
export type TerminalCreateParams = z.infer<typeof TerminalCreateParamsSchema>;
export const TerminalCreateResultSchema = z.object({
  session: TerminalSessionSchema,
  shellName: z.string().min(1),
  disposition: z.enum(['created', 'existing']),
  agentRecovery: TerminalAgentRecoveryResultSchema.default({ status: 'none' }),
});
export type TerminalCreateResult = z.infer<typeof TerminalCreateResultSchema>;

export const TerminalWriteParamsSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  // Optional correlation only; never forwarded into the PTY input stream.
  traceId: z
    .string()
    .max(80)
    .regex(/^[a-zA-Z0-9-]+$/)
    .optional(),
  data: z
    .string()
    .refine(
      (value) => utf8Encoder.encode(value).byteLength <= 64 * 1024,
      'Terminal input exceeds 64 KiB.',
    ),
});
export type TerminalWriteParams = z.infer<typeof TerminalWriteParamsSchema>;
export const TerminalWriteResultSchema = z.object({ accepted: z.boolean() });
export type TerminalWriteResult = z.infer<typeof TerminalWriteResultSchema>;
export const TerminalAnnotationDraftParamsSchema = z.object({
  workspaceId: TerminalWorkspaceIdSchema,
  tabId: TerminalTabIdSchema,
  paneId: TerminalPaneIdSchema,
  sessionId: TerminalSessionIdSchema,
  prompt: z.string().min(1).max(60_000),
  screenshots: z
    .array(
      z
        .string()
        .regex(/^data:image\/png;base64,[A-Za-z0-9+/]+={0,2}$/)
        .max(14_000_000),
    )
    .min(1)
    .max(20),
});
export type TerminalAnnotationDraftParams = z.infer<typeof TerminalAnnotationDraftParamsSchema>;
export const TerminalAnnotationDraftResultSchema = z.object({ accepted: z.boolean() });
export type TerminalAnnotationDraftResult = z.infer<typeof TerminalAnnotationDraftResultSchema>;
export const TerminalClipboardImageParamsSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  dataUrl: z
    .string()
    .regex(/^data:image\/png;base64,[A-Za-z0-9+/]+={0,2}$/)
    .max(14_000_000),
});
export type TerminalClipboardImageParams = z.infer<typeof TerminalClipboardImageParamsSchema>;
export const TerminalClipboardImageResultSchema = z.object({ path: z.string().min(1).max(4096) });
export type TerminalClipboardImageResult = z.infer<typeof TerminalClipboardImageResultSchema>;
export const TerminalResizeParamsSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  cols: z.number().int().positive().max(1000),
  rows: z.number().int().positive().max(1000),
});
export type TerminalResizeParams = z.infer<typeof TerminalResizeParamsSchema>;
export const TerminalSignalParamsSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  signal: z.enum(['SIGINT', 'SIGTERM', 'SIGKILL', 'SIGWINCH']),
});
export type TerminalSignalParams = z.infer<typeof TerminalSignalParamsSchema>;
export const TerminalCloseParamsSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  deleteHistory: z.boolean(),
  confirmedRunningProcess: z.boolean().optional(),
});
export type TerminalCloseParams = z.infer<typeof TerminalCloseParamsSchema>;
export const TerminalCloseResultSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  state: z.literal('exited'),
  forced: z.boolean(),
});
export type TerminalCloseResult = z.infer<typeof TerminalCloseResultSchema>;
export const TerminalCloseGuardParamsSchema = z.object({ sessionId: TerminalSessionIdSchema });
export type TerminalCloseGuardParams = z.infer<typeof TerminalCloseGuardParamsSchema>;
export const TerminalCloseGuardResultSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  requiresConfirmation: z.boolean(),
  processName: z.string().min(1).optional(),
  cwd: z.string(),
});
export type TerminalCloseGuardResult = z.infer<typeof TerminalCloseGuardResultSchema>;
export const TerminalCloseTabParamsSchema = z.object({
  workspaceId: TerminalWorkspaceIdSchema,
  tabId: TerminalTabIdSchema,
  confirmedRunningProcess: z.boolean().default(false),
});
export type TerminalCloseTabParams = z.infer<typeof TerminalCloseTabParamsSchema>;
export const TerminalCloseTabResultSchema = z.discriminatedUnion('status', [
  z.object({
    status: z.literal('confirmation-required'),
    processes: z.array(TerminalCloseGuardResultSchema),
  }),
  z.object({
    status: z.literal('closed'),
    sessionIds: z.array(TerminalSessionIdSchema),
    forced: z.boolean(),
  }),
]);
export type TerminalCloseTabResult = z.infer<typeof TerminalCloseTabResultSchema>;
export const TerminalListParamsSchema = z.object({
  workspaceId: TerminalWorkspaceIdSchema.optional(),
  tabId: TerminalTabIdSchema.optional(),
});
export type TerminalListParams = z.infer<typeof TerminalListParamsSchema>;
export const TerminalListResultSchema = z.object({ sessions: z.array(TerminalSessionSchema) });
export type TerminalListResult = z.infer<typeof TerminalListResultSchema>;
export const TerminalGetSnapshotParamsSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  scrollbackRows: z.number().int().min(0).max(100_000).optional(),
});
export type TerminalGetSnapshotParams = z.infer<typeof TerminalGetSnapshotParamsSchema>;
export const TerminalSnapshotSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  ansi: z.string(),
  cols: z.number().int().positive(),
  rows: z.number().int().positive(),
  throughSequence: z.number().int().nonnegative(),
  screen: z.enum(['normal', 'alternate']),
  keyboardFlags: z.number().int().nonnegative().optional(),
  createdAt: z.string().datetime(),
  cwd: z.string().optional(),
  restoreAnsi: z.string().optional(),
});
export type TerminalSnapshot = z.infer<typeof TerminalSnapshotSchema>;
export const TerminalAckDataParamsSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  throughSequence: z.number().int().nonnegative(),
  processedBytes: z.number().int().nonnegative(),
});
export type TerminalAckDataParams = z.infer<typeof TerminalAckDataParamsSchema>;
export const TerminalReadyParamsSchema = z.object({ sessionId: TerminalSessionIdSchema });
export type TerminalReadyParams = z.infer<typeof TerminalReadyParamsSchema>;
export const TerminalSetVisibilityParamsSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  visible: z.boolean(),
});
export type TerminalSetVisibilityParams = z.infer<typeof TerminalSetVisibilityParamsSchema>;
export const TerminalClearParamsSchema = z.object({ sessionId: TerminalSessionIdSchema });
export type TerminalClearParams = z.infer<typeof TerminalClearParamsSchema>;
export const TerminalClearResultSchema = z.object({
  throughSequence: z.number().int().nonnegative(),
});
export type TerminalClearResult = z.infer<typeof TerminalClearResultSchema>;
export const TerminalClassifyLinkTargetParamsSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  pathText: z.string().min(1).max(4_096),
});
export type TerminalClassifyLinkTargetParams = z.infer<
  typeof TerminalClassifyLinkTargetParamsSchema
>;
export const TerminalResolveLinkTargetParamsSchema = TerminalClassifyLinkTargetParamsSchema.extend({
  resolutionId: TerminalLinkResolutionIdSchema,
});
export type TerminalResolveLinkTargetParams = z.infer<typeof TerminalResolveLinkTargetParamsSchema>;
export const TerminalLinkClassificationSchema = z.union([
  z.object({ status: z.literal('unavailable') }).strict(),
  z
    .object({
      status: z.literal('external-candidate'),
      scope: z.literal('external'),
      resolutionId: TerminalLinkResolutionIdSchema,
    })
    .strict(),
  z
    .object({
      status: z.literal('resolved'),
      kind: z.enum(['workspace', 'file', 'directory']),
      scope: z.literal('workspace'),
      resolutionId: TerminalLinkResolutionIdSchema,
      workspaceId: TerminalWorkspaceIdSchema,
      relativePath: z.string().optional(),
    })
    .strict(),
]);
export type TerminalLinkClassification = z.infer<typeof TerminalLinkClassificationSchema>;
export const TerminalLinkTargetSchema = z.union([
  z.object({ status: z.literal('unavailable') }),
  z.object({
    status: z.literal('resolved'),
    kind: z.enum(['workspace', 'file', 'directory']),
    scope: z.literal('workspace'),
    absolutePath: z.string().min(1),
    workspaceId: TerminalWorkspaceIdSchema,
    relativePath: z.string().optional(),
  }),
  z.object({
    status: z.literal('resolved'),
    kind: z.enum(['file', 'directory']),
    scope: z.literal('external'),
    absolutePath: z.string().min(1),
  }),
]);
export type TerminalLinkTarget = z.infer<typeof TerminalLinkTargetSchema>;
export const TerminalShutdownAllResultSchema = z.object({
  sessions: z.array(
    z.object({
      sessionId: TerminalSessionIdSchema,
      state: z.enum(['exited', 'closing']),
      forced: z.boolean(),
    }),
  ),
});
export type TerminalShutdownAllResult = z.infer<typeof TerminalShutdownAllResultSchema>;

const TerminalEventBaseSchema = z.object({
  eventId: z.string().min(1),
  createdAt: z.string().datetime(),
});
export const TerminalDataEventSchema = TerminalEventBaseSchema.extend({
  type: z.literal('terminal.data'),
  sessionId: TerminalSessionIdSchema,
  sequence: z.number().int().positive(),
  data: z.string(),
  byteLength: z.number().int().nonnegative(),
});
export type TerminalDataEvent = z.infer<typeof TerminalDataEventSchema>;
export const TerminalExitEventSchema = TerminalEventBaseSchema.extend({
  type: z.literal('terminal.exit'),
  sessionId: TerminalSessionIdSchema,
  lastSequence: z.number().int().nonnegative(),
  exit: TerminalExitSchema,
});
export type TerminalExitEvent = z.infer<typeof TerminalExitEventSchema>;
export const TerminalSnapshotRequiredEventSchema = TerminalEventBaseSchema.extend({
  type: z.literal('terminal.snapshotRequired'),
  sessionId: TerminalSessionIdSchema,
  reason: z.enum(['renderer-attached', 'became-visible', 'output-gap', 'queue-overflow']),
  latestSequence: z.number().int().nonnegative(),
});
export type TerminalSnapshotRequiredEvent = z.infer<typeof TerminalSnapshotRequiredEventSchema>;
export const TerminalSessionChangedEventSchema = TerminalEventBaseSchema.extend({
  type: z.literal('terminal.sessionChanged'),
  session: TerminalSessionSchema,
});
export type TerminalSessionChangedEvent = z.infer<typeof TerminalSessionChangedEventSchema>;
export const TerminalRuntimeLostEventSchema = TerminalEventBaseSchema.extend({
  type: z.literal('terminal.runtimeLost'),
  runtimeInstanceId: RuntimeInstanceIdSchema,
});
export type TerminalRuntimeLostEvent = z.infer<typeof TerminalRuntimeLostEventSchema>;
export const TerminalRuntimeEventSchema = z.discriminatedUnion('type', [
  TerminalDataEventSchema,
  TerminalExitEventSchema,
  TerminalSnapshotRequiredEventSchema,
  TerminalSessionChangedEventSchema,
  TerminalRuntimeLostEventSchema,
]);
export type TerminalRuntimeEvent = z.infer<typeof TerminalRuntimeEventSchema>;

export const ResourceOwnershipRecordSchema = z.object({
  workspaceId: TerminalWorkspaceIdSchema,
  tabId: TerminalTabIdSchema,
  paneId: TerminalPaneIdSchema,
  sessionId: TerminalSessionIdSchema,
  target: TerminalExecutionTargetSchema,
  rootProcess: ProcessIdentitySchema.optional(),
  ownershipScope: z.discriminatedUnion('kind', [
    z.object({ kind: z.literal('process-group'), id: z.number().int() }),
    z.object({ kind: z.literal('windows-job'), id: z.string().min(1) }),
    z.object({
      kind: z.literal('wsl-scope'),
      distro: z.string().min(1),
      rootPid: z.number().int().positive(),
      incarnation: z.string().min(1),
      leaseId: z.string().min(1),
    }),
    z.object({ kind: z.literal('ssh-transport'), localProcess: ProcessIdentitySchema }),
  ]),
  state: TerminalSessionStateSchema,
  createdAt: z.string().datetime(),
});
export type ResourceOwnershipRecord = z.infer<typeof ResourceOwnershipRecordSchema>;

export const TerminalAgentManageInputSchema = z.object({
  sessionId: TerminalSessionIdSchema,
  providerSessionId: z.string().optional(),
  action: z.enum(['rename', 'close']),
  title: z.string().trim().min(1).max(80).optional(),
});
export type TerminalAgentManageInput = z.infer<typeof TerminalAgentManageInputSchema>;
