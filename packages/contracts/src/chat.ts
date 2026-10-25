import { z } from 'zod';
import { ChatDraftDocumentSchema } from './chat-content.ts';
import { AgentActivitySchema } from './agent.ts';
import {
  UserInputAnswerDetailsSchema,
  ModelSelectionOptionsSchema,
  ModelSelectionSchema,
  ProviderAccountIdSchema,
  ProviderInstanceIdSchema,
  ProviderKindSchema,
  RuntimeModeSchema,
  ThreadIdSchema,
  TurnIdSchema,
} from './provider.ts';
import { TerminalPaneIdSchema, TerminalSessionIdSchema, TerminalTabIdSchema } from './terminal.ts';
import {
  WorkspaceIdSchema,
  WorkspaceSessionSchema,
  WorkspaceTabGroupIdSchema,
} from './workspace.ts';
import { FileRelativePathSchema } from './files.ts';
import { SshConnectionProfileIdSchema } from './ssh.ts';

/** Maximum detail retained for one projected Chat activity. */
export const CHAT_ACTIVITY_DETAIL_MAX_LENGTH = 256 * 1024;
/** Maximum number of recent Messages returned in one Chat snapshot. */
export const CHAT_SNAPSHOT_MESSAGE_LIMIT = 20_000;
/** Maximum number of recent Activities returned in one Chat snapshot. */
export const CHAT_SNAPSHOT_ACTIVITY_LIMIT = 40_000;

export const ChatMessageIdSchema = z.string().min(1).brand<'ChatMessageId'>();
export type ChatMessageId = z.infer<typeof ChatMessageIdSchema>;
export const ChatCommandIdSchema = z.string().min(1).max(256).brand<'ChatCommandId'>();
export type ChatCommandId = z.infer<typeof ChatCommandIdSchema>;

/** Durable ownership of a Composer draft, independent of transport acknowledgments. */
export const ChatComposerSubmissionSchema = z.object({
  commandId: ChatCommandIdSchema,
  messageId: ChatMessageIdSchema,
  threadId: ThreadIdSchema,
  status: z.enum(['preparing', 'queued', 'starting', 'started', 'failed', 'cancelled']),
  wasQueued: z.boolean().default(false),
  dispatched: z.boolean().default(false),
  recovery: z.enum(['pending', 'restored', 'retained']).optional(),
  error: z.string().optional(),
  createdAt: z.string().datetime(),
  content: z.string(),
  document: ChatDraftDocumentSchema.optional(),
});
export type ChatComposerSubmission = z.infer<typeof ChatComposerSubmissionSchema>;
export const ChatSubmissionKeySchema = z.object({
  threadId: ThreadIdSchema,
  commandId: ChatCommandIdSchema,
});
export type ChatSubmissionKey = z.infer<typeof ChatSubmissionKeySchema>;
export const ChatSubmissionRestoreInputSchema = ChatSubmissionKeySchema.extend({
  expectedDraftRevision: z.number().int().nonnegative(),
  retain: z.boolean().optional(),
});
export type ChatSubmissionRestoreInput = z.infer<typeof ChatSubmissionRestoreInputSchema>;

/** A user submission retained until the current logical Turn has finished. */
export const ChatQueuedMessageSchema = z.object({
  commandId: ChatCommandIdSchema,
  messageId: ChatMessageIdSchema,
  content: z
    .string()
    .trim()
    .max(256 * 1024),
  document: ChatDraftDocumentSchema.optional(),
  createdAt: z.string().datetime(),
});
export type ChatQueuedMessage = z.infer<typeof ChatQueuedMessageSchema>;

export const ChatMessageQueueSchema = z.object({
  items: z.array(ChatQueuedMessageSchema),
  paused: z.boolean(),
  reason: z.enum(['stopped', 'failed', 'restarted', 'blocked', 'plan', 'archived']).optional(),
  error: z.string().optional(),
});
export type ChatMessageQueue = z.infer<typeof ChatMessageQueueSchema>;

export const ChatQueueActionInputSchema = z
  .object({
    threadId: ThreadIdSchema,
    action: z.enum(['remove', 'edit', 'resume']),
    messageId: ChatMessageIdSchema.optional(),
    expectedDraftRevision: z.number().int().nonnegative().optional(),
  })
  .superRefine((input, context) => {
    if (input.action !== 'resume' && !input.messageId)
      context.addIssue({
        code: 'custom',
        path: ['messageId'],
        message: 'Select a queued message.',
      });
    if (input.action === 'edit' && input.expectedDraftRevision === undefined)
      context.addIssue({
        code: 'custom',
        path: ['expectedDraftRevision'],
        message: 'Provide the draft revision.',
      });
  });
export type ChatQueueActionInput = z.infer<typeof ChatQueueActionInputSchema>;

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
  /** Groups Provider continuation turns under the user-visible Turn that owns them. */
  logicalTurnId: TurnIdSchema.optional(),
  itemId: z.string().min(1).optional(),
  /** Session-scoped native boundary; content block IDs are not message boundaries. */
  nativeRefs: z
    .object({
      provider: ProviderKindSchema,
      sessionId: z.string().min(1),
      messageId: z.string().min(1).optional(),
      entryId: z.string().min(1).optional(),
      itemId: z.string().min(1).optional(),
      turnId: z.string().min(1).optional(),
    })
    .optional(),
  /** Exact native context before this prompt; inherited versions retain the original owner. */
  editBoundary: z
    .object({
      provider: ProviderKindSchema,
      sourceThreadId: ThreadIdSchema,
      sessionId: z.string().min(1),
      kind: z.enum(['empty', 'before-turn', 'before-message', 'before-entry', 'through-message']),
      nativeId: z.string().min(1).optional(),
      groupId: z.string().min(1).optional(),
    })
    .optional(),
  blockId: z.string().min(1).optional(),
  ordinal: z.number().int().nonnegative().default(0),
  /** Stable identity of a user message across conversation versions. */
  versionKey: z.string().optional(),
  /** Preserves completed Turn timing when native history is copied into another Chat. */
  turnTiming: z
    .object({
      startedAt: z.string().datetime(),
      completedAt: z.string().datetime(),
    })
    .optional(),
  role: z.enum(['user', 'assistant']),
  source: z.enum(['user', 'agent-notification']).default('user'),
  stream: z.enum(['assistant', 'reasoning']).default('assistant'),
  content: z.string().max(4 * 1024 * 1024),
  document: ChatDraftDocumentSchema.optional(),
  interactionMode: z.enum(['default', 'plan']).optional(),
  status: z.enum(['pending', 'streaming', 'done', 'failed']),
  interrupted: z.boolean().optional(),
  phase: z.enum(['commentary', 'final_answer']).optional(),
  proposedPlan: z.boolean().optional(),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
  lastContentAt: z.string().datetime().optional(),
});
export type ChatMessage = z.infer<typeof ChatMessageSchema>;

/** Presentation fields shared by pending requests and their read-only history. */
export const ChatInteractionSchema = z.object({
  description: z.string().optional(),
  url: z.string().url().optional(),
  options: z
    .array(z.object({ id: z.string(), label: z.string(), scope: z.string().optional() }))
    .optional(),
  questions: z
    .array(
      z.object({
        id: z.string(),
        title: z.string(),
        description: z.string().optional(),
        options: z
          .array(
            z.object({ value: z.string(), label: z.string(), description: z.string().optional() }),
          )
          .optional(),
        required: z.boolean().optional(),
        multiple: z.boolean().optional(),
        allowCustom: z.boolean().optional(),
        secret: z.boolean().optional(),
        prefill: z.string().optional(),
        multiline: z.boolean().optional(),
      }),
    )
    .optional(),
});
export type ChatInteraction = z.infer<typeof ChatInteractionSchema>;

export const ChatActivitySchema = z.object({
  id: z.string().min(1),
  threadId: ThreadIdSchema,
  turnId: TurnIdSchema.optional(),
  /** Groups Provider continuation turns under the user-visible Turn that owns them. */
  logicalTurnId: TurnIdSchema.optional(),
  itemId: z.string().optional(),
  requestId: z.string().optional(),
  toolCallId: z.string().optional(),
  ordinal: z.number().int().nonnegative().default(0),
  kind: z.enum([
    'tool',
    'approval',
    'user-input',
    'plan',
    'diff',
    'compaction',
    'status',
    'warning',
    'error',
  ]),
  eventType: z.string().min(1),
  status: z.enum(['pending', 'running', 'done', 'failed', 'resolved']),
  title: z.string().min(1).max(512),
  detail: z.string().max(CHAT_ACTIVITY_DETAIL_MAX_LENGTH).optional(),
  payload: z.record(z.string(), z.unknown()),
  interaction: ChatInteractionSchema.optional(),
  answerDetails: UserInputAnswerDetailsSchema.optional(),
  steps: z
    .array(
      z.object({
        id: z.string(),
        title: z.string(),
        status: z.enum(['pending', 'in-progress', 'completed', 'cancelled']),
      }),
    )
    .optional(),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});
export type ChatActivity = z.infer<typeof ChatActivitySchema>;

export const ChatThreadStatusSchema = z.enum([
  'idle',
  'running',
  'interrupted',
  'failed',
  'recovery-failed',
]);
export type ChatThreadStatus = z.infer<typeof ChatThreadStatusSchema>;

/** Immutable settings captured when a logical turn is accepted, including its continuations. */
export const ChatTurnConfigurationSchema = z.object({
  providerInstanceId: ProviderInstanceIdSchema.nullable(),
  providerAccountId: ProviderAccountIdSchema.nullable().optional(),
  modelId: z.string().min(1).nullable(),
  modelOptions: ModelSelectionOptionsSchema.default({}),
  runtimeMode: RuntimeModeSchema,
  interactionMode: z.enum(['default', 'plan']),
  autoAcceptPermissions: z.boolean().default(false),
});
export type ChatTurnConfiguration = z.infer<typeof ChatTurnConfigurationSchema>;

export const ChatThreadSchema = z.object({
  composerBlock: z.literal('active-writer').optional(),
  id: ThreadIdSchema,
  workspaceId: WorkspaceIdSchema,
  parentThreadId: ThreadIdSchema.nullable().default(null),
  createdBy: z.enum(['user', 'agent']).default('user'),
  title: z.string().trim().min(1).max(160),
  manualTitle: z.boolean().default(false),
  /** Absent on legacy/imported conversations: never backfill them by polling. */
  titleRead: z
    .object({
      messageId: ChatMessageIdSchema,
      turnId: TurnIdSchema.optional(),
      consumed: z.boolean(),
      /** Internal scheduling metadata; never a user-facing Chat status. */
      status: z.enum(['pending', 'generating', 'completed']).optional(),
      attempts: z.number().int().min(0).max(2).optional(),
      lastAttemptTurnId: TurnIdSchema.optional(),
    })
    .optional(),
  nativeTitle: z.boolean().optional(),
  archivedAt: z.string().datetime().nullable().default(null),
  archiveOperation: z
    .object({ archived: z.boolean(), nativeDone: z.boolean() })
    .nullable()
    .default(null),
  providerInstanceId: ProviderInstanceIdSchema.nullable(),
  /** Managed account bound to this conversation; null is the system default, absent follows the active account. */
  providerAccountId: ProviderAccountIdSchema.nullable().optional(),
  modelId: z.string().min(1).nullable(),
  modelOptions: ModelSelectionOptionsSchema.default({}),
  runtimeMode: RuntimeModeSchema,
  interactionMode: z.enum(['default', 'plan']),
  autoAcceptPermissions: z.boolean().default(false),
  messageCount: z.number().int().nonnegative(),
  nextOrdinal: z.number().int().nonnegative().default(0),
  configurationLocked: z.boolean(),
  status: ChatThreadStatusSchema,
  activeTurnId: TurnIdSchema.nullable(),
  latestTurn: ChatLatestTurnSchema.nullable().default(null),
  /** Retained after completion so result projections do not use the next turn's settings. */
  turnConfiguration: ChatTurnConfigurationSchema.optional(),
  agentTurn: z
    .object({
      logicalTurnId: TurnIdSchema,
      phase: z.enum(['provider-running', 'waiting-agents', 'continuation-running', 'stopping']),
    })
    .nullable()
    .default(null),
  /** Native fork history can still refer to these owned asset paths after source deletion. */
  contextAttachmentReferences: z
    .array(
      z.object({
        threadId: ThreadIdSchema,
        imageIds: z.array(z.string().uuid()),
        fileIds: z.array(z.string().uuid()),
      }),
    )
    .optional(),
  /** Internal conversation versions share one navigation entry. */
  branch: z
    .object({
      rootThreadId: ThreadIdSchema,
      path: z.record(z.string(), ThreadIdSchema),
      active: z.boolean(),
      selectedAt: z.string().datetime(),
    })
    .optional(),
  editDraft: z
    .object({
      messageId: ChatMessageIdSchema,
      content: z.string().max(256 * 1024),
      document: ChatDraftDocumentSchema.optional(),
    })
    .optional(),
  branchOperationId: z.string().optional(),
  /** Native-only summary rows omitted from a branch's preserved display transcript. */
  historyExcludedMessageKeys: z.array(z.string()).optional(),
  branchRequestKey: z.string().optional(),
  /** Retains an independent edit command through a Runtime crash before Provider startup. */
  branchSubmission: z
    .object({
      dispatched: z.boolean().optional(),
      sourceThreadId: ThreadIdSchema,
      messageId: ChatMessageIdSchema,
      messageKey: z.string(),
      content: z.string().max(256 * 1024),
      document: ChatDraftDocumentSchema.optional(),
    })
    .optional(),
  /** Only live Runtime turns create actionable plan requests; history is display-only. */
  pendingPlanRequest: z
    .object({ id: z.string().min(1), messageId: ChatMessageIdSchema, turnId: TurnIdSchema })
    .optional(),
  implementedPlans: z
    .array(
      z.object({ messageId: z.string(), targetThreadId: z.string(), targetMessageId: z.string() }),
    )
    .optional(),
  dismissedPlanMessageIds: z.array(ChatMessageIdSchema).max(100).optional(),
  usage: z
    .object({
      usedTokens: z.number().nonnegative(),
      maxTokens: z.number().positive().optional(),
      totalProcessedTokens: z.number().nonnegative().optional(),
      modelId: z.string().optional(),
      compactsAutomatically: z.boolean().optional(),
    })
    .optional(),
  draft: z.string().max(256 * 1024),
  draftDocument: ChatDraftDocumentSchema.optional(),
  /** Failed startup messages whose content was restored to the Composer draft. */
  failedComposerMessageIds: z.array(ChatMessageIdSchema).optional(),
  composerSubmissions: z.array(ChatComposerSubmissionSchema).optional(),
  draftRevision: z.number().int().nonnegative().default(0),
  messageQueue: ChatMessageQueueSchema.optional(),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});
export type ChatThread = z.infer<typeof ChatThreadSchema>;

export const ChatAgentStatusSchema = z.enum([
  'pending',
  'running',
  'waiting',
  'idle',
  'completed',
  'failed',
  'canceled',
  'interrupted',
]);
export type ChatAgentStatus = z.infer<typeof ChatAgentStatusSchema>;

const ChatAgentDescriptorBaseSchema = z.object({
  id: z.string().min(1),
  workspaceId: WorkspaceIdSchema,
  parentThreadId: ThreadIdSchema,
  parentAgentId: z.string().min(1).nullable().default(null),
  originTurnId: TurnIdSchema.nullable().default(null),
  /** Identifies one execution of a reusable Provider child, independently of its conversation. */
  agentRunId: z.string().min(1).optional(),
  providerInstanceId: ProviderInstanceIdSchema.nullable(),
  providerKind: ProviderKindSchema.nullable(),
  modelId: z.string().min(1).nullable(),
  title: z.string().trim().min(1).max(160),
  description: z.string().max(2_000).nullable().default(null),
  subtitle: z.string().max(512).nullable().default(null),
  status: ChatAgentStatusSchema,
  progress: z.string().max(2_000).nullable().default(null),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});

export const ManagedChatAgentDescriptorSchema = ChatAgentDescriptorBaseSchema.extend({
  kind: z.literal('managed'),
  threadId: ThreadIdSchema,
  detailMode: z.literal('chat-thread'),
});

export const ProviderChatAgentDescriptorSchema = ChatAgentDescriptorBaseSchema.extend({
  kind: z.literal('provider'),
  threadId: z.null(),
  detailMode: z.enum(['provider-timeline', 'provider-summary']),
});

export const ChatAgentDescriptorSchema = z.discriminatedUnion('kind', [
  ManagedChatAgentDescriptorSchema,
  ProviderChatAgentDescriptorSchema,
]);

/** Durable execution snapshots carried by paginated Chat activities. */
export const ChatAgentExecutionSchema = z.object({
  runId: z.string().min(1),
  agent: ChatAgentDescriptorSchema,
  continued: z.boolean().default(false),
});
export type ChatAgentExecution = z.infer<typeof ChatAgentExecutionSchema>;

export const ChatAgentTurnSummarySchema = z.object({
  executions: z.array(ChatAgentExecutionSchema),
});
export type ChatAgentDescriptor = z.infer<typeof ChatAgentDescriptorSchema>;

export const ChatAgentPageOptionsSchema = z.object({
  direction: z.enum(['tail', 'before', 'after']).optional(),
  cursor: z.string().max(2048).optional(),
  limit: z.number().int().min(1).max(500).optional(),
});
export type ChatAgentPageOptions = z.infer<typeof ChatAgentPageOptionsSchema>;
export const ChatAgentWatchInputSchema = z.object({
  parentThreadId: ThreadIdSchema,
  agentId: z.string().min(1),
  subscriptionId: z.string().min(1).max(128),
});
export type ChatAgentWatchInput = z.infer<typeof ChatAgentWatchInputSchema>;
export const ChatAgentDetailInputSchema = z.object({
  parentThreadId: ThreadIdSchema,
  agentId: z.string().min(1),
  ...ChatAgentPageOptionsSchema.shape,
});
export type ChatAgentDetailInput = z.infer<typeof ChatAgentDetailInputSchema>;
export const ChatAgentDetailSnapshotSchema = z.object({
  workspacePath: z.string().optional(),
  children: z.array(ChatAgentDescriptorSchema).optional(),
  parentAgent: ChatAgentDescriptorSchema.optional(),
  page: z
    .object({
      startCursor: z.string().nullable(),
      endCursor: z.string().nullable(),
      hasOlder: z.boolean(),
      hasNewer: z.boolean(),
    })
    .optional(),
  agent: ChatAgentDescriptorSchema,
  snapshotSequence: z.number().int().nonnegative(),
  messages: z.array(ChatMessageSchema).max(CHAT_SNAPSHOT_MESSAGE_LIMIT),
  activities: z.array(ChatActivitySchema).max(CHAT_SNAPSHOT_ACTIVITY_LIMIT),
});
export type ChatAgentDetailSnapshot = z.infer<typeof ChatAgentDetailSnapshotSchema>;

export const ChatThreadStatesInputSchema = z.object({
  threadIds: z.array(ThreadIdSchema).max(200),
});
export type ChatThreadStatesInput = z.infer<typeof ChatThreadStatesInputSchema>;

export const ChatThreadStatesResultSchema = z.array(ChatThreadSchema).max(200);
export type ChatThreadStatesResult = z.infer<typeof ChatThreadStatesResultSchema>;

export const WorkspaceAgentActivitySchema = AgentActivitySchema;
export type WorkspaceAgentActivity = z.infer<typeof WorkspaceAgentActivitySchema>;

const WorkspaceAgentSummaryBaseSchema = z.object({
  /** Execution confirmed by the owning runtime; absent on older remote hosts. */
  executionLive: z.boolean().optional(),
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
    // Shared ordering key for Chat history and live summaries.
    sortAt: z.string().datetime(),
    tabId: z.string().min(1).nullable(),
    threadId: ThreadIdSchema,
    sequence: z.number().int().nonnegative(),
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

export const AGENT_HISTORY_PAGE_SIZE = 8;
export const AgentHistoryCursorSchema = z.object({
  sortAt: z.string().min(1).max(100),
  threadId: ThreadIdSchema,
});
export type AgentHistoryCursor = z.infer<typeof AgentHistoryCursorSchema>;

/** Reads one page of non-archived Chat summaries in stable Sidebar order. */
export const AgentHistoryReadSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  cursor: AgentHistoryCursorSchema.optional(),
});
export type AgentHistoryRead = z.infer<typeof AgentHistoryReadSchema>;
export const AgentNavigationSnapshotSchema = z.object({
  runtimeInstanceId: z.string(),
  sequence: z.number().int().nonnegative(),
  items: WorkspaceAgentSummariesSchema,
});
export type AgentNavigationSnapshot = z.infer<typeof AgentNavigationSnapshotSchema>;
export const AgentHistoryResultSchema = AgentNavigationSnapshotSchema.extend({
  workspaceId: WorkspaceIdSchema,
  nextCursor: AgentHistoryCursorSchema.nullable(),
});
export type AgentHistoryResult = z.infer<typeof AgentHistoryResultSchema>;
export const AgentNavigationChangeSchema = z.discriminatedUnion('operation', [
  z.object({
    operation: z.literal('upsert'),
    summary: WorkspaceAgentSummarySchema,
    active: z.boolean(),
  }),
  z.object({ operation: z.literal('remove'), key: z.string(), workspaceId: WorkspaceIdSchema }),
  z.object({
    operation: z.literal('invalidate'),
    workspaceId: WorkspaceIdSchema,
    version: z.number().int().nonnegative(),
    /** Lost event streams also invalidate cached Chat content, beyond navigation metadata. */
    refreshChats: z.boolean().optional(),
  }),
]);
export type AgentNavigationChange = z.infer<typeof AgentNavigationChangeSchema>;
export const AgentNavigationEventSchema = z.object({
  type: z.literal('agent.navigation.changed'),
  eventId: z.string(),
  createdAt: z.string(),
  changes: z.array(AgentNavigationChangeSchema),
});
export const AgentNavigationEnvelopeSchema = z.object({
  runtimeInstanceId: z.string(),
  sequence: z.number().int().nonnegative(),
  event: AgentNavigationEventSchema,
});
export type AgentNavigationEnvelope = z.infer<typeof AgentNavigationEnvelopeSchema>;

/** Matches the full activity ordering; numeric cursors remain accepted for older clients. */
export const ChatActivityPageCursorSchema = z.tuple([
  z.number().int().nonnegative(),
  z.string().datetime(),
  z.string().min(1),
]);
const ChatActivityCursorInputSchema = z.string().refine((value) => {
  if (/^\d+$/.test(value)) return true;
  try {
    return ChatActivityPageCursorSchema.safeParse(JSON.parse(value)).success;
  } catch {
    return false;
  }
}, 'Invalid activity cursor');

export const ChatThreadReadInputSchema = z.object({
  threadId: ThreadIdSchema,
  turnLimit: z.number().int().min(1).max(100).default(25),
  beforeCursor: z.string().regex(/^\d+$/).optional(),
  beforeActivityCursor: ChatActivityCursorInputSchema.optional(),
});
export type ChatThreadReadInput = z.infer<typeof ChatThreadReadInputSchema>;

export const ChatThreadSnapshotSchema = z.object({
  snapshotSequence: z.number().int().nonnegative(),
  versions: z
    .array(
      z.object({
        messageKey: z.string(),
        currentThreadId: ThreadIdSchema,
        choices: z.array(ThreadIdSchema),
      }),
    )
    .optional(),
  thread: ChatThreadSchema,
  agents: z.array(ChatAgentDescriptorSchema).max(500).default([]),
  activePlan: ChatMessageSchema.optional(),
  pendingInteractions: z.array(ChatActivitySchema).optional(),
  capabilities: z
    .object({
      images: z.boolean(),
      plan: z.boolean(),
      skills: z.boolean(),
      commands: z.boolean(),
      compact: z.boolean(),
      mcp: z.boolean(),
    })
    .optional(),
  messages: z.array(ChatMessageSchema).max(CHAT_SNAPSHOT_MESSAGE_LIMIT),
  activities: z.array(ChatActivitySchema).max(CHAT_SNAPSHOT_ACTIVITY_LIMIT),
  page: z
    .object({
      beforeCursor: z.string().min(1).nullable(),
      hasMore: z.boolean(),
      beforeActivityCursor: z.string().nullable().optional(),
      activityPageBeforeCursor: z.string().nullable().optional(),
      threadSequence: z.number().int().nonnegative(),
    })
    .optional(),
});
export type ChatThreadSnapshot = z.infer<typeof ChatThreadSnapshotSchema>;

export const ChatAgentCreateInputSchema = z.object({
  parentThreadId: ThreadIdSchema,
  title: z.string().trim().min(1).max(160),
  prompt: z
    .string()
    .trim()
    .min(1)
    .max(256 * 1024),
  workspaceId: WorkspaceIdSchema.optional(),
  providerInstanceId: ProviderInstanceIdSchema.optional(),
  modelId: z.string().min(1).optional(),
  modelOptions: ModelSelectionOptionsSchema.optional(),
});
export type ChatAgentCreateInput = z.infer<typeof ChatAgentCreateInputSchema>;

export const ChatAgentPromptInputSchema = z.object({
  parentThreadId: ThreadIdSchema,
  threadId: ThreadIdSchema,
  prompt: z
    .string()
    .trim()
    .min(1)
    .max(256 * 1024),
});
export type ChatAgentPromptInput = z.infer<typeof ChatAgentPromptInputSchema>;
export const ChatAgentPromptResultSchema = z.object({
  commandId: z.string().min(1),
  status: z.literal('queued'),
});
export type ChatAgentPromptResult = z.infer<typeof ChatAgentPromptResultSchema>;

export const ChatAgentActionInputSchema = z.object({
  action: z.enum(['cancel', 'detach', 'archive']),
  parentThreadId: ThreadIdSchema,
  threadId: ThreadIdSchema,
});
export type ChatAgentActionInput = z.infer<typeof ChatAgentActionInputSchema>;

export const ChatAgentListInputSchema = z.object({ parentThreadId: ThreadIdSchema });
export type ChatAgentListInput = z.infer<typeof ChatAgentListInputSchema>;
export const ChatAgentListResultSchema = z.array(ChatAgentDescriptorSchema).max(500);
export type ChatAgentListResult = z.infer<typeof ChatAgentListResultSchema>;

const ChatThreadCreateFieldsSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  providerInstanceId: ProviderInstanceIdSchema.optional(),
  modelId: z.string().min(1).optional(),
  modelOptions: ModelSelectionOptionsSchema.optional(),
  runtimeMode: RuntimeModeSchema.default('provider-default'),
  interactionMode: z.enum(['default', 'plan']).default('default'),
  autoAcceptPermissions: z.boolean().default(false),
});

/** Validates that Provider and model are always selected as one configuration. */
function validateModelSelection(
  value: { providerInstanceId?: string; modelId?: string; modelOptions?: Record<string, unknown> },
  context: z.RefinementCtx,
): void {
  if ((value.providerInstanceId === undefined) !== (value.modelId === undefined)) {
    context.addIssue({ code: 'custom', message: 'Provider and model must be selected together.' });
  }
  if (Object.keys(value.modelOptions ?? {}).length > 0 && !value.modelId) {
    context.addIssue({ code: 'custom', message: 'Model options require a Provider and model.' });
  }
}

export const ChatThreadCreateInputSchema =
  ChatThreadCreateFieldsSchema.superRefine(validateModelSelection);
export type ChatThreadCreateInput = Omit<
  z.infer<typeof ChatThreadCreateInputSchema>,
  'autoAcceptPermissions'
> & {
  autoAcceptPermissions?: boolean;
};

export const ChatTabOpenModeSchema = z.enum(['preview', 'pinned']);
export type ChatTabOpenMode = z.infer<typeof ChatTabOpenModeSchema>;

export const ChatTabCreateInputSchema = ChatThreadCreateFieldsSchema.extend({
  tabId: z.string().min(1),
  targetGroupId: WorkspaceTabGroupIdSchema,
  openMode: ChatTabOpenModeSchema.default('pinned'),
}).superRefine(validateModelSelection);
export type ChatTabCreateInput = Omit<
  z.infer<typeof ChatTabCreateInputSchema>,
  'openMode' | 'autoAcceptPermissions'
> & {
  openMode?: ChatTabOpenMode;
  autoAcceptPermissions?: boolean;
};

export const ChatTabCreateResultSchema = z.object({
  workspaceSession: WorkspaceSessionSchema,
  snapshot: ChatThreadSnapshotSchema,
});
export type ChatTabCreateResult = z.infer<typeof ChatTabCreateResultSchema>;

/** Moves one unsent local Chat tab to another Workspace without changing its identity. */
export const ChatEmptyTabMoveInputSchema = z.object({
  threadId: ThreadIdSchema,
  tabId: z.string().min(1),
  targetWorkspaceId: WorkspaceIdSchema,
  targetGroupId: WorkspaceTabGroupIdSchema,
});
export type ChatEmptyTabMoveInput = z.infer<typeof ChatEmptyTabMoveInputSchema>;

export const ChatEmptyTabMoveResultSchema = z.object({
  sourceWorkspaceSession: WorkspaceSessionSchema,
  targetWorkspaceSession: WorkspaceSessionSchema,
  snapshot: ChatThreadSnapshotSchema,
  replacedTargetTabId: z.string().min(1).optional(),
});
export type ChatEmptyTabMoveResult = z.infer<typeof ChatEmptyTabMoveResultSchema>;

/** Lightweight Renderer-safe metadata for one resumable native Provider session. */
export const ProviderHistorySessionSchema = z.object({
  sessionKey: z.string().min(1).max(4_096),
  providerInstanceId: ProviderInstanceIdSchema,
  providerAccountId: ProviderAccountIdSchema.nullable().optional(),
  providerKind: ProviderKindSchema,
  providerName: z.string().min(1),
  title: z.string().trim().min(1).max(160),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
  messageCount: z.number().int().nonnegative().optional(),
  modelId: z.string().min(1).optional(),
  importedThreadId: ThreadIdSchema.optional(),
});
export type ProviderHistorySession = z.infer<typeof ProviderHistorySessionSchema>;

export const ProviderHistoryListInputSchema = z.object({ workspaceId: WorkspaceIdSchema });
export type ProviderHistoryListInput = z.infer<typeof ProviderHistoryListInputSchema>;
export const ProviderHistoryListResultSchema = z.object({
  sessions: z.array(ProviderHistorySessionSchema).max(1_000),
  failures: z.array(
    z.object({
      providerInstanceId: ProviderInstanceIdSchema,
      providerName: z.string().min(1),
      message: z.string().min(1),
    }),
  ),
});
export type ProviderHistoryListResult = z.infer<typeof ProviderHistoryListResultSchema>;

export const ProviderHistoryPreviewMessageSchema = z.object({
  role: z.enum(['user', 'assistant']),
  content: z.string().trim().min(1).max(2_000),
  createdAt: z.string().datetime(),
});
export type ProviderHistoryPreviewMessage = z.infer<typeof ProviderHistoryPreviewMessageSchema>;

export const ProviderHistoryPreviewInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  providerInstanceId: ProviderInstanceIdSchema,
  sessionKey: z.string().min(1).max(4_096),
});
export type ProviderHistoryPreviewInput = z.infer<typeof ProviderHistoryPreviewInputSchema>;

export const ProviderHistoryPreviewResultSchema = z.object({
  firstPrompt: ProviderHistoryPreviewMessageSchema.optional(),
  recentMessages: z.array(ProviderHistoryPreviewMessageSchema).max(3),
  messageCount: z.number().int().nonnegative(),
  modelId: z.string().min(1).optional(),
});
export type ProviderHistoryPreviewResult = z.infer<typeof ProviderHistoryPreviewResultSchema>;

export const ProviderHistoryImportInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  providerInstanceId: ProviderInstanceIdSchema,
  sessionKey: z.string().min(1).max(4_096),
  tabId: z.string().min(1),
  targetGroupId: WorkspaceTabGroupIdSchema,
});
export type ProviderHistoryImportInput = z.infer<typeof ProviderHistoryImportInputSchema>;

export const ChatSessionAccessResultSchema = z.object({
  status: z.enum(['available', 'occupied', 'unknown', 'account_missing']),
  checkedAt: z.string().datetime(),
});
export type ChatSessionAccessResult = z.infer<typeof ChatSessionAccessResultSchema>;

export const ChatThreadConfigurationInputSchema = z.object({
  threadId: ThreadIdSchema,
  providerInstanceId: ProviderInstanceIdSchema,
  providerAccountId: ProviderAccountIdSchema.nullable().optional(),
  modelId: z.string().min(1),
  modelOptions: ModelSelectionOptionsSchema.optional(),
  runtimeMode: RuntimeModeSchema.optional(),
  interactionMode: z.enum(['default', 'plan']).optional(),
  autoAcceptPermissions: z.boolean().optional(),
});
export type ChatThreadConfigurationInput = z.infer<typeof ChatThreadConfigurationInputSchema>;

export const ChatSendInputSchema = z.object({
  commandId: ChatCommandIdSchema,
  threadId: ThreadIdSchema,
  messageId: ChatMessageIdSchema,
  content: z
    .string()
    .trim()
    .max(256 * 1024),
  source: z.enum(['user', 'agent-notification']).optional(),
  document: ChatDraftDocumentSchema.optional(),
  createdAt: z.string().datetime(),
  /** Ordinary Composer submissions may be queued; internal and Plan commands remain explicit. */
  allowQueue: z.boolean().optional(),
  expectedDraftRevision: z.number().int().nonnegative().optional(),
  /** Original editor payload; only ordinary Composer sends participate in draft recovery. */
  composerDraft: z
    .object({
      text: z.string().max(256 * 1024),
      document: ChatDraftDocumentSchema.optional(),
    })
    .optional(),
});
export type ChatSendInput = z.infer<typeof ChatSendInputSchema>;

export const ChatDraftUpdateInputSchema = z.object({
  threadId: ThreadIdSchema,
  draft: z.string().max(256 * 1024),
  document: ChatDraftDocumentSchema.optional(),
  expectedDraftRevision: z.number().int().nonnegative(),
  /** Persist restoration markers atomically with their recovered draft. */
  failedComposerMessageIds: z.array(ChatMessageIdSchema).optional(),
});
export type ChatDraftUpdateInput = z.infer<typeof ChatDraftUpdateInputSchema>;

export const ChatTurnStartResultSchema = z.object({
  commandId: ChatCommandIdSchema,
  sequence: z.number().int().positive(),
  disposition: z.enum(['preparing', 'started', 'queued', 'rejected']).optional(),
  error: z.string().optional(),
});
export type ChatTurnStartResult = z.infer<typeof ChatTurnStartResultSchema>;

export const ChatModelSelectionSchema = ModelSelectionSchema;

/** Opens a durable Thread without creating another conversation. */
export const ChatTabOpenInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  threadId: ThreadIdSchema,
  tabId: z.string().min(1),
  targetGroupId: WorkspaceTabGroupIdSchema,
  openMode: ChatTabOpenModeSchema.default('pinned'),
});
export type ChatTabOpenInput = Omit<z.infer<typeof ChatTabOpenInputSchema>, 'openMode'> & {
  openMode?: ChatTabOpenMode;
};

export const ChatManageInputSchema = z.discriminatedUnion('action', [
  z.object({
    action: z.literal('rename'),
    threadId: ThreadIdSchema,
    title: z.string().trim().min(1).max(160),
  }),
  z.object({ action: z.literal('archive'), threadId: ThreadIdSchema }),
  z.object({ action: z.literal('restore'), threadId: ThreadIdSchema }),
  z.object({ action: z.literal('remove'), threadId: ThreadIdSchema }),
]);
export type ChatManageInput = z.infer<typeof ChatManageInputSchema>;
export const ChatManageResultSchema = z.object({
  thread: ChatThreadSchema,
  workspaceSession: WorkspaceSessionSchema.nullable(),
});
export type ChatManageResult = z.infer<typeof ChatManageResultSchema>;
export const ArchivedChatSchema = z.object({
  thread: ChatThreadSchema,
  projectId: z.string(),
  projectName: z.string(),
  workspaceName: z.string(),
  providerName: z.string(),
  providerKind: ProviderKindSchema.nullable(),
});
export type ArchivedChat = z.infer<typeof ArchivedChatSchema>;
export const ArchivedChatsSchema = z.array(ArchivedChatSchema);
/** Keeps available archives usable while identifying hosts whose results are incomplete. */
export const ArchivedChatListResultSchema = z.object({
  items: ArchivedChatsSchema,
  failures: z.array(
    z.object({
      connectionProfileId: SshConnectionProfileIdSchema,
      code: z.string(),
      message: z.string(),
    }),
  ),
});
export type ArchivedChatListResult = z.infer<typeof ArchivedChatListResultSchema>;
export const ArchivedChatDeleteInputSchema = z.object({
  threadIds: z.array(ThreadIdSchema).min(1),
});
export type ArchivedChatDeleteInput = z.infer<typeof ArchivedChatDeleteInputSchema>;
export const ArchivedChatDeleteResultSchema = z.object({
  deleted: z.array(ThreadIdSchema),
  failures: z.array(z.object({ threadId: ThreadIdSchema, message: z.string() })),
});
export type ArchivedChatDeleteResult = z.infer<typeof ArchivedChatDeleteResultSchema>;

/** Creates an independent native context without changing the source transcript. */
export const ChatBranchInputSchema = z.object({
  threadId: ThreadIdSchema,
  messageId: ChatMessageIdSchema,
  operationId: z.string().uuid(),
  targetGroupId: WorkspaceTabGroupIdSchema,
  tabId: z.string().min(1),
  edit: z
    .object({ content: z.string().max(256 * 1024), document: ChatDraftDocumentSchema.optional() })
    .optional(),
});
export type ChatBranchInput = z.infer<typeof ChatBranchInputSchema>;
export const ChatVersionSelectInputSchema = z.object({
  threadId: ThreadIdSchema,
  messageKey: z.string().min(1),
  variantThreadId: ThreadIdSchema,
});
export type ChatVersionSelectInput = z.infer<typeof ChatVersionSelectInputSchema>;
export const ChatEditDraftInputSchema = z.object({
  threadId: ThreadIdSchema,
  draft: ChatThreadSchema.shape.editDraft.nullable(),
});
export type ChatEditDraftInput = z.infer<typeof ChatEditDraftInputSchema>;
