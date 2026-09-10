import { z } from 'zod';
import { ChatDraftDocumentSchema } from './chat-content.ts';
import { AgentActivitySchema } from './agent.ts';
import { ModelSelectionOptionsSchema, ModelSelectionSchema, ProviderInstanceIdSchema, ProviderKindSchema, RuntimeModeSchema, ThreadIdSchema, TurnIdSchema } from './provider.ts';
import { TerminalPaneIdSchema, TerminalSessionIdSchema, TerminalTabIdSchema } from './terminal.ts';
import { WorkspaceIdSchema, WorkspaceSessionSchema, WorkspaceTabGroupIdSchema } from './workspace.ts';

/** Maximum detail retained for one projected Chat activity. */
export const CHAT_ACTIVITY_DETAIL_MAX_LENGTH = 256 * 1024;
/** Maximum number of recent Messages returned in one Chat snapshot. */
export const CHAT_SNAPSHOT_MESSAGE_LIMIT = 20_000;
/** Maximum number of recent Activities returned in one Chat snapshot. */
export const CHAT_SNAPSHOT_ACTIVITY_LIMIT = 40_000;

export const ChatMessageIdSchema = z.string().min(1).brand<'ChatMessageId'>();
export type ChatMessageId = z.infer<typeof ChatMessageIdSchema>;

export const ChatLatestTurnSchema = z.object({
  turnId: TurnIdSchema,
  state: z.enum(['running', 'interrupted', 'done', 'failed']),
  requestedAt: z.string().datetime(),
  startedAt: z.string().datetime().nullable(),
  completedAt: z.string().datetime().nullable(),
  assistantMessageId: ChatMessageIdSchema.nullable(),
});
export type ChatLatestTurn = z.infer<typeof ChatLatestTurnSchema>;

export const ChatMessageSchema = z.object({
  id: ChatMessageIdSchema,
  threadId: ThreadIdSchema,
  turnId: TurnIdSchema.optional(),
  itemId: z.string().min(1).optional(),
  blockId: z.string().min(1).optional(),
  ordinal: z.number().int().nonnegative().default(0),
  role: z.enum(['user', 'assistant']),
  stream: z.enum(['assistant', 'reasoning']).default('assistant'),
  content: z.string().max(4 * 1024 * 1024),
  document: ChatDraftDocumentSchema.optional(),
  canRevert: z.boolean().optional(),
  interactionMode: z.enum(['default', 'plan']).optional(),
  status: z.enum(['pending', 'streaming', 'done', 'failed']),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
  lastContentAt: z.string().datetime().optional(),
});
export type ChatMessage = z.infer<typeof ChatMessageSchema>;

export const ChatActivitySchema = z.object({
  id: z.string().min(1),
  threadId: ThreadIdSchema,
  turnId: TurnIdSchema.optional(),
  itemId: z.string().optional(),
  requestId: z.string().optional(),
  toolCallId: z.string().optional(),
  ordinal: z.number().int().nonnegative().default(0),
  kind: z.enum(['tool', 'approval', 'user-input', 'plan', 'diff', 'status', 'warning', 'error']),
  eventType: z.string().min(1),
  status: z.enum(['pending', 'running', 'done', 'failed', 'resolved']),
  title: z.string().min(1).max(512),
  detail: z.string().max(CHAT_ACTIVITY_DETAIL_MAX_LENGTH).optional(),
  payload: z.record(z.string(), z.unknown()),
  steps: z.array(z.object({ id: z.string(), title: z.string(), status: z.enum(['pending', 'in-progress', 'completed', 'cancelled']) })).optional(),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});
export type ChatActivity = z.infer<typeof ChatActivitySchema>;

export const ChatThreadStatusSchema = z.enum(['idle', 'running', 'interrupted', 'failed', 'recovery-failed']);
export type ChatThreadStatus = z.infer<typeof ChatThreadStatusSchema>;

export const ChatThreadSchema = z.object({
  id: ThreadIdSchema,
  workspaceId: WorkspaceIdSchema,
  title: z.string().trim().min(1).max(160),
  manualTitle: z.boolean().default(false),
  archivedAt: z.string().datetime().nullable().default(null),
  archiveOperation: z.object({ archived: z.boolean(), nativeDone: z.boolean() }).nullable().default(null),
  providerInstanceId: ProviderInstanceIdSchema.nullable(),
  modelId: z.string().min(1).nullable(),
  modelOptions: ModelSelectionOptionsSchema.default({}),
  runtimeMode: RuntimeModeSchema,
  interactionMode: z.enum(['default', 'plan']),
  messageCount: z.number().int().nonnegative(),
  nextOrdinal: z.number().int().nonnegative().default(0),
  configurationLocked: z.boolean(),
  status: ChatThreadStatusSchema,
  activeTurnId: TurnIdSchema.nullable(),
  latestTurn: ChatLatestTurnSchema.nullable().default(null),
  retiredTurnIds: z.array(TurnIdSchema).optional(),
  usage: z.object({ usedTokens: z.number().nonnegative(), maxTokens: z.number().positive().optional() }).optional(),
  revision: z.number().int().nonnegative(),
  draft: z.string().max(256 * 1024),
  draftDocument: ChatDraftDocumentSchema.optional(),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});
export type ChatThread = z.infer<typeof ChatThreadSchema>;

export const ChatThreadStatesInputSchema = z.object({
  threadIds: z.array(ThreadIdSchema).max(200),
});
export type ChatThreadStatesInput = z.infer<typeof ChatThreadStatesInputSchema>;

export const ChatThreadStatesResultSchema = z.array(ChatThreadSchema).max(200);
export type ChatThreadStatesResult = z.infer<typeof ChatThreadStatesResultSchema>;

export const WorkspaceAgentActivitySchema = AgentActivitySchema;
export type WorkspaceAgentActivity = z.infer<typeof WorkspaceAgentActivitySchema>;

const WorkspaceAgentSummaryBaseSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  title: z.string().min(1),
  providerKind: ProviderKindSchema.nullable(),
  modelId: z.string().nullable().optional(),
  providerInstanceId: ProviderInstanceIdSchema.nullable(),
  activity: WorkspaceAgentActivitySchema,
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
  lastResponseAt: z.string().datetime().nullable(),
  completionId: z.string().min(1).nullable(),
});

/** Lightweight navigation and presentation metadata for one open Agent surface. */
export const WorkspaceAgentSummarySchema = z.discriminatedUnion('kind', [
  WorkspaceAgentSummaryBaseSchema.extend({
    kind: z.literal('chat'),
    canArchive: z.boolean().optional(),
    tabId: z.string().min(1).nullable(),
    threadId: ThreadIdSchema,
    revision: z.number().int().nonnegative(),
  }),
  WorkspaceAgentSummaryBaseSchema.extend({
    kind: z.literal('terminal'),
    providerSessionId: z.string().optional(),
    tabId: TerminalTabIdSchema,
    paneId: TerminalPaneIdSchema,
    sessionId: TerminalSessionIdSchema.nullable(),
    statusSequence: z.number().int().nonnegative(),
  }),
]);
export type WorkspaceAgentSummary = z.infer<typeof WorkspaceAgentSummarySchema>;
export const WorkspaceAgentSummariesSchema = z.array(WorkspaceAgentSummarySchema);

/** Bounded history reads use a versioned keyset instead of an offset into mutable history. */
export const AgentHistoryCursorSchema = z.object({ version: z.number().int().nonnegative(), sortAt: z.string(), threadId: ThreadIdSchema });
export const AgentHistoryReadSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  limit: z.number().int().min(1).max(100).default(50),
  cursor: AgentHistoryCursorSchema.optional(),
  anchorId: ThreadIdSchema.optional(),
  anchorCursor: AgentHistoryCursorSchema.optional(),
});
export type AgentHistoryRead = z.infer<typeof AgentHistoryReadSchema>;
export const AgentNavigationSnapshotSchema = z.object({ runtimeInstanceId: z.string(), sequence: z.number().int().nonnegative(), items: WorkspaceAgentSummariesSchema });
export type AgentNavigationSnapshot = z.infer<typeof AgentNavigationSnapshotSchema>;
export const AgentHistoryPageSchema = AgentNavigationSnapshotSchema.extend({
  workspaceId: WorkspaceIdSchema,
  version: z.number().int().nonnegative(),
  nextCursor: AgentHistoryCursorSchema.nullable(),
  startCursor: AgentHistoryCursorSchema.nullable(),
  reset: z.boolean(),
});
export type AgentHistoryPage = z.infer<typeof AgentHistoryPageSchema>;
export const AgentNavigationChangeSchema = z.discriminatedUnion('operation', [
  z.object({ operation: z.literal('upsert'), summary: WorkspaceAgentSummarySchema, active: z.boolean() }),
  z.object({ operation: z.literal('remove'), key: z.string(), workspaceId: WorkspaceIdSchema }),
  z.object({ operation: z.literal('invalidate'), workspaceId: WorkspaceIdSchema, version: z.number().int().nonnegative() }),
]);
export type AgentNavigationChange = z.infer<typeof AgentNavigationChangeSchema>;
export const AgentNavigationEventSchema = z.object({
  type: z.literal('agent.navigation.changed'), eventId: z.string(), createdAt: z.string(),
  changes: z.array(AgentNavigationChangeSchema),
});
export const AgentNavigationEnvelopeSchema = z.object({ runtimeInstanceId: z.string(), sequence: z.number().int().nonnegative(), event: AgentNavigationEventSchema });
export type AgentNavigationEnvelope = z.infer<typeof AgentNavigationEnvelopeSchema>;

export const ChatThreadReadInputSchema = z.object({
  threadId: ThreadIdSchema,
  turnLimit: z.number().int().min(1).max(100).default(25),
  beforeCursor: z.string().regex(/^\d+$/).optional(),
});
export type ChatThreadReadInput = z.infer<typeof ChatThreadReadInputSchema>;

export const ChatThreadSnapshotSchema = z.object({
  thread: ChatThreadSchema,
  capabilities: z.object({ images: z.boolean(), plan: z.boolean(), skills: z.boolean(), commands: z.boolean(), revert: z.boolean() }).optional(),
  messages: z.array(ChatMessageSchema).max(CHAT_SNAPSHOT_MESSAGE_LIMIT),
  activities: z.array(ChatActivitySchema).max(CHAT_SNAPSHOT_ACTIVITY_LIMIT),
  page: z.object({
    beforeCursor: z.string().min(1).nullable(),
    hasMore: z.boolean(),
  }).optional(),
});
export type ChatThreadSnapshot = z.infer<typeof ChatThreadSnapshotSchema>;

const ChatThreadCreateFieldsSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  providerInstanceId: ProviderInstanceIdSchema.optional(),
  modelId: z.string().min(1).optional(),
  modelOptions: ModelSelectionOptionsSchema.optional(),
  runtimeMode: RuntimeModeSchema.default('approval-required'),
  interactionMode: z.enum(['default', 'plan']).default('default'),
});

/** Validates that Provider and model are always selected as one configuration. */
function validateModelSelection(value: { providerInstanceId?: string; modelId?: string; modelOptions?: Record<string, unknown> }, context: z.RefinementCtx): void {
  if ((value.providerInstanceId === undefined) !== (value.modelId === undefined)) {
    context.addIssue({ code: 'custom', message: 'Provider and model must be selected together.' });
  }
  if (Object.keys(value.modelOptions ?? {}).length > 0 && !value.modelId) {
    context.addIssue({ code: 'custom', message: 'Model options require a Provider and model.' });
  }
}

export const ChatThreadCreateInputSchema = ChatThreadCreateFieldsSchema.superRefine(validateModelSelection);
export type ChatThreadCreateInput = z.infer<typeof ChatThreadCreateInputSchema>;

export const ChatTabCreateInputSchema = ChatThreadCreateFieldsSchema.extend({
  tabId: z.string().min(1),
  targetGroupId: WorkspaceTabGroupIdSchema,
}).superRefine(validateModelSelection);
export type ChatTabCreateInput = z.infer<typeof ChatTabCreateInputSchema>;

export const ChatTabCreateResultSchema = z.object({
  workspaceSession: WorkspaceSessionSchema,
  snapshot: ChatThreadSnapshotSchema,
});
export type ChatTabCreateResult = z.infer<typeof ChatTabCreateResultSchema>;

export const ChatThreadConfigurationInputSchema = z.object({
  threadId: ThreadIdSchema,
  expectedRevision: z.number().int().nonnegative(),
  providerInstanceId: ProviderInstanceIdSchema,
  modelId: z.string().min(1),
  modelOptions: ModelSelectionOptionsSchema.optional(),
  runtimeMode: RuntimeModeSchema.optional(),
  interactionMode: z.enum(['default', 'plan']).optional(),
});
export type ChatThreadConfigurationInput = z.infer<typeof ChatThreadConfigurationInputSchema>;

export const ChatSendInputSchema = z.object({
  threadId: ThreadIdSchema,
  messageId: ChatMessageIdSchema,
  content: z.string().trim().max(256 * 1024),
  document: ChatDraftDocumentSchema.optional(),
  expectedRevision: z.number().int().nonnegative(),
});
export type ChatSendInput = z.infer<typeof ChatSendInputSchema>;

export const ChatDraftUpdateInputSchema = z.object({
  threadId: ThreadIdSchema,
  draft: z.string().max(256 * 1024),
  document: ChatDraftDocumentSchema.optional(),
});
export type ChatDraftUpdateInput = z.infer<typeof ChatDraftUpdateInputSchema>;

export const ChatTurnStartResultSchema = z.object({
  snapshot: ChatThreadSnapshotSchema,
  turnId: TurnIdSchema,
});
export type ChatTurnStartResult = z.infer<typeof ChatTurnStartResultSchema>;

export const ChatModelSelectionSchema = ModelSelectionSchema;

/** Opens a durable Thread without creating another conversation. */
export const ChatTabOpenInputSchema = z.object({
  workspaceId: WorkspaceIdSchema, threadId: ThreadIdSchema,
  tabId: z.string().min(1), targetGroupId: WorkspaceTabGroupIdSchema,
});
export type ChatTabOpenInput = z.infer<typeof ChatTabOpenInputSchema>;


export const ChatManageInputSchema = z.discriminatedUnion('action', [
  z.object({ action: z.literal('rename'), threadId: ThreadIdSchema, title: z.string().trim().min(1).max(160) }),
  z.object({ action: z.literal('archive'), threadId: ThreadIdSchema }),
  z.object({ action: z.literal('restore'), threadId: ThreadIdSchema }),
]);
export type ChatManageInput = z.infer<typeof ChatManageInputSchema>;
export const ChatManageResultSchema = z.object({ thread: ChatThreadSchema, workspaceSession: WorkspaceSessionSchema.nullable() });
export type ChatManageResult = z.infer<typeof ChatManageResultSchema>;
export const ArchivedChatSchema = z.object({ thread: ChatThreadSchema, projectId: z.string(), projectName: z.string(), workspaceName: z.string(), providerName: z.string(), providerKind: ProviderKindSchema.nullable() });
export type ArchivedChat = z.infer<typeof ArchivedChatSchema>;
export const ArchivedChatsSchema = z.array(ArchivedChatSchema);
export const ArchivedChatDeleteInputSchema = z.object({ threadIds: z.array(ThreadIdSchema).min(1) });
export type ArchivedChatDeleteInput = z.infer<typeof ArchivedChatDeleteInputSchema>;
export const ArchivedChatDeleteResultSchema = z.object({ deleted: z.array(ThreadIdSchema), failures: z.array(z.object({ threadId: ThreadIdSchema, message: z.string() })) });
export type ArchivedChatDeleteResult = z.infer<typeof ArchivedChatDeleteResultSchema>;
