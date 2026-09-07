import { z } from 'zod';
import { ModelSelectionOptionsSchema, ModelSelectionSchema, ProviderInstanceIdSchema, RuntimeModeSchema, ThreadIdSchema, TurnIdSchema } from './provider.ts';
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
  state: z.enum(['running', 'interrupted', 'completed', 'error']),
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
  status: z.enum(['pending', 'streaming', 'completed', 'failed']),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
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
  status: z.enum(['pending', 'running', 'completed', 'failed', 'resolved']),
  title: z.string().min(1).max(512),
  detail: z.string().max(CHAT_ACTIVITY_DETAIL_MAX_LENGTH).optional(),
  payload: z.record(z.string(), z.unknown()),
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
  revision: z.number().int().nonnegative(),
  draft: z.string().max(256 * 1024),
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

export const ChatThreadReadInputSchema = z.object({
  threadId: ThreadIdSchema,
  turnLimit: z.number().int().min(1).max(100).default(25),
  beforeCursor: z.string().regex(/^\d+$/).optional(),
});
export type ChatThreadReadInput = z.infer<typeof ChatThreadReadInputSchema>;

export const ChatThreadSnapshotSchema = z.object({
  thread: ChatThreadSchema,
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
  content: z.string().trim().min(1).max(256 * 1024),
  expectedRevision: z.number().int().nonnegative(),
});
export type ChatSendInput = z.infer<typeof ChatSendInputSchema>;

export const ChatDraftUpdateInputSchema = z.object({
  threadId: ThreadIdSchema,
  draft: z.string().max(256 * 1024),
});
export type ChatDraftUpdateInput = z.infer<typeof ChatDraftUpdateInputSchema>;

export const ChatTurnStartResultSchema = z.object({
  snapshot: ChatThreadSnapshotSchema,
  turnId: TurnIdSchema,
});
export type ChatTurnStartResult = z.infer<typeof ChatTurnStartResultSchema>;

export const ChatModelSelectionSchema = ModelSelectionSchema;
