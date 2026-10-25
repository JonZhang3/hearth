import { z } from 'zod';
import { SimulatorChangedEventSchema } from './simulator.ts';
import { ExecutionHostSchema } from './execution-host.ts';
import {
  ProviderApplicationSettingsSchema,
  ProviderAccountUsageSnapshotSchema,
  ProviderInstanceIdSchema,
  ProviderKindSchema,
  ProviderMaintenanceInfoSchema,
  ProviderSnapshotSchema,
  ThreadIdSchema,
  TurnIdSchema,
} from './provider.ts';
import { RuntimeInstanceIdSchema, TerminalRuntimeEventSchema } from './terminal.ts';
import { SshConnectionEventSchema } from './ssh.ts';
import { ScriptRunsChangedEventSchema } from './script.ts';
import { ProjectCloneProgressEventSchema, WorkspaceIdSchema } from './workspace.ts';
import { FileChangedEventSchema } from './files.ts';
import { GitChangedEventSchema } from './git.ts';
import {
  ChatActivitySchema,
  ChatAgentDescriptorSchema,
  ChatMessageIdSchema,
  ChatMessageSchema,
  ChatThreadSchema,
  AgentNavigationEventSchema,
} from './chat.ts';

export const RuntimeEventTypeSchema = z.enum([
  'simulator.changed',
  'provider.changed',
  'provider.skills.changed',
  'plugins.changed',
  'provider.mcp.changed',
  'provider.accountUsage.updated',
  'session.started',
  'session.state.changed',
  'session.exited',
  'thread.recovery.failed',
  'turn.started',
  'message.user.bound',
  'turn.completed',
  'turn.interrupted',
  'turn.failed',
  'content.delta',
  'content.completed',
  'plan.delta',
  'plan.completed',
  'item.started',
  'item.updated',
  'item.completed',
  'approval.requested',
  'approval.resolved',
  'userInput.requested',
  'userInput.resolved',
  'thread.forked',
  'turn.steer.accepted',
  'turn.steer.rejected',
  'agent.started',
  'agent.updated',
  'agent.completed',
  'agent.failed',
  'agent.canceled',
  'context.compaction.started',
  'context.compaction.completed',
  'context.compaction.failed',
  'context.compaction.resolved',
  'runtime.warning',
  'runtime.error',
  'thread.metadata.updated',
  'codex.plan.updated',
  'codex.diff.updated',
  'codex.command.updated',
  'codex.fileChange.updated',
  'codex.mcp.updated',
  'codex.hook.updated',
  'codex.usage.updated',
  'codex.rateLimits.updated',
  'codex.model.rerouted',
  'claude.task.updated',
  'claude.todo.updated',
  'claude.subagent.updated',
  'claude.hook.updated',
  'claude.files.updated',
  'claude.usage.updated',
  'claude.permission.denied',
  'claude.commands.changed',
  'opencode.message.updated',
  'opencode.todo.updated',
  'opencode.diff.updated',
  'opencode.permission.updated',
  'opencode.question.updated',
  'opencode.session.status',
  'opencode.usage.updated',
  'pi.queue.updated',
  'pi.compaction.updated',
  'pi.retry.updated',
  'pi.model.updated',
  'pi.thinking.updated',
  'pi.usage.updated',
  'pi.resources.updated',
  'pi.extensionUi.requested',
  'pi.extensionUi.updated',
]);
export type RuntimeEventType = z.infer<typeof RuntimeEventTypeSchema>;

/** Text-only content accepted by Chat projections from every Provider adapter. */
export const ProviderContentDeltaPayloadSchema = z.object({
  stream: z.enum(['assistant', 'reasoning']),
  delta: z.string().min(1),
  blockId: z.string().min(1).optional(),
});
export type ProviderContentDeltaPayload = z.infer<typeof ProviderContentDeltaPayloadSchema>;

/** Context-window usage normalized by Provider adapters before runtime projection. */
export const ProviderContextUsagePayloadSchema = z.object({
  usedTokens: z.number().nonnegative(),
  maxTokens: z.number().positive().optional(),
  totalProcessedTokens: z.number().nonnegative().optional(),
  compactsAutomatically: z.boolean().optional(),
});
export type ProviderContextUsagePayload = z.infer<typeof ProviderContextUsagePayloadSchema>;

/** Structured web activity shared by live events and historical timeline rendering. */
export const ProviderWebSearchSchema = z.object({
  operation: z.enum(['unknown', 'search', 'openPage', 'findInPage']),
  queries: z.array(z.string()),
  url: z.string().optional(),
  pattern: z.string().optional(),
  results: z.array(
    z.object({
      title: z.string(),
      url: z.string().optional(),
      snippet: z.string().optional(),
    }),
  ),
});
export type ProviderWebSearch = z.infer<typeof ProviderWebSearchSchema>;

/** Transport-neutral presentation data for one logical Provider tool call. */
export const ProviderToolActivityPayloadSchema = z.object({
  toolName: z.string().trim().min(1),
  toolCallId: z.string().min(1).optional(),
  itemType: z
    .enum([
      'command',
      'file-read',
      'file-change',
      'search',
      'mcp',
      'subagent',
      'web-search',
      'image-view',
      'plan',
      'compaction',
      'tool',
    ])
    .default('tool'),
  action: z.enum(['read', 'edit', 'run', 'search', 'tool']),
  title: z.string().trim().min(1).max(512).optional(),
  target: z.string().optional(),
  detail: z.string().optional(),
  input: z.unknown().optional(),
  result: z
    .object({
      structured: z.unknown().optional(),
      images: z
        .array(
          z.object({
            mimeType: z.enum(['image/png', 'image/jpeg', 'image/gif', 'image/webp']),
            data: z.string().max(14 * 1024 * 1024),
          }),
        )
        .max(8)
        .optional(),
      links: z.array(z.object({ url: z.string(), label: z.string() })).optional(),
    })
    .optional(),
  webSearch: ProviderWebSearchSchema.optional(),
  outputDelta: z.string().optional(),
  exitCode: z.number().int().optional(),
  changedFiles: z.array(z.string()).optional(),
  status: z.enum(['inProgress', 'completed', 'failed', 'declined', 'stopped']),
  data: z.record(z.string(), z.unknown()).optional(),
});
export type ProviderToolActivityPayload = z.infer<typeof ProviderToolActivityPayloadSchema>;

export const ProviderRuntimeEventSchema = z.object({
  eventId: z.string().min(1),
  host: ExecutionHostSchema.optional(),
  type: RuntimeEventTypeSchema,
  createdAt: z.string().datetime(),
  provider: ProviderKindSchema.optional(),
  providerInstanceId: ProviderInstanceIdSchema.optional(),
  threadId: ThreadIdSchema.optional(),
  turnId: TurnIdSchema.optional(),
  agentId: z.string().min(1).optional(),
  agentRunId: z.string().min(1).optional(),
  parentAgentId: z.string().min(1).optional(),
  itemId: z.string().optional(),
  requestId: z.string().optional(),
  payload: z.record(z.string(), z.unknown()),
  providerRefs: z.record(z.string(), z.string()).optional(),
});
export type ProviderRuntimeEvent = z.infer<typeof ProviderRuntimeEventSchema>;
/** Narrow Renderer-facing event emitted after a Provider snapshot changes. */
export const ProviderChangedEventSchema = ProviderRuntimeEventSchema.extend({
  type: z.literal('provider.changed'),
  providerInstanceId: ProviderInstanceIdSchema,
  payload: z.object({
    snapshot: ProviderSnapshotSchema,
    terminalLaunchable: z.boolean(),
    applicationSettings: ProviderApplicationSettingsSchema,
    maintenance: ProviderMaintenanceInfoSchema,
  }),
});
export type ProviderChangedEvent = z.infer<typeof ProviderChangedEventSchema>;
/** Narrow Renderer-facing event emitted after an account quota snapshot changes. */
export const ProviderAccountUsageUpdatedEventSchema = ProviderRuntimeEventSchema.extend({
  type: z.literal('provider.accountUsage.updated'),
  providerInstanceId: ProviderInstanceIdSchema,
  payload: z.object({ snapshot: ProviderAccountUsageSnapshotSchema }),
});
export type ProviderAccountUsageUpdatedEvent = z.infer<
  typeof ProviderAccountUsageUpdatedEventSchema
>;
export const ChatUpdatedEventSchema = z.object({
  eventId: z.string().min(1),
  type: z.literal('chat.updated'),
  /** Authoritative plan content, independent of the loaded Timeline page. */
  activePlan: ChatMessageSchema.nullable().optional(),
  turnChanges: z
    .object({ turnId: TurnIdSchema, revision: z.number().int().nonnegative() })
    .optional(),
  createdAt: z.string().datetime(),
  workspaceId: WorkspaceIdSchema,
  threadId: ThreadIdSchema,
  sequence: z.number().int().nonnegative(),
  thread: ChatThreadSchema,
  messages: z.array(ChatMessageSchema).optional(),
  /** Appends require this complete snapshot sequence and the exact prior content length. */
  baseSequence: z.number().int().nonnegative().optional(),
  messageAppends: z
    .array(
      z.object({
        messageId: ChatMessageIdSchema,
        contentLength: z.number().int().nonnegative(),
        text: z.string(),
        updatedAt: z.string().datetime(),
        lastContentAt: z.string().datetime().optional(),
      }),
    )
    .optional(),
  activities: z.array(ChatActivitySchema).optional(),
  agents: z.array(ChatAgentDescriptorSchema).optional(),
  removedMessageIds: z.array(ChatMessageIdSchema).optional(),
  removedActivityIds: z.array(z.string().min(1)).optional(),
  invalidate: z.boolean().optional(),
  summaryChange: z.enum(['immediate', 'response', 'none']).optional(),
});
export type ChatUpdatedEvent = z.infer<typeof ChatUpdatedEventSchema>;
/** A local removal invalidates navigation without changing the native Provider session. */
export const ChatRemovedEventSchema = z.object({
  eventId: z.string().min(1),
  type: z.literal('chat.removed'),
  createdAt: z.string().datetime(),
  workspaceId: WorkspaceIdSchema,
  threadId: ThreadIdSchema,
});
/** Updates one subscribed child timeline independently of parent traffic. */
export const ChatAgentUpdatedEventSchema = z.object({
  type: z.literal('chat.agent.updated'),
  eventId: z.string(),
  createdAt: z.string(),
  workspaceId: WorkspaceIdSchema,
  threadId: ThreadIdSchema,
  agentId: z.string(),
  subscriptionId: z.string(),
  baseSequence: z.number().int().nonnegative(),
  sequence: z.number().int().nonnegative(),
  agent: ChatAgentDescriptorSchema,
  messages: z.array(ChatMessageSchema).optional(),
  activities: z.array(ChatActivitySchema).optional(),
  invalidate: z.boolean().optional(),
  reset: z.boolean().optional(),
});
export type ChatAgentUpdatedEvent = z.infer<typeof ChatAgentUpdatedEventSchema>;

export const RuntimeEventSchema = z.union([
  z.object({ type: z.literal('sidebar.changed') }),
  SshConnectionEventSchema,
  ChatRemovedEventSchema,
  ProviderRuntimeEventSchema,
  ChatUpdatedEventSchema,
  ChatAgentUpdatedEventSchema,
  AgentNavigationEventSchema,
  TerminalRuntimeEventSchema,
  ScriptRunsChangedEventSchema,
  SimulatorChangedEventSchema,
  ProjectCloneProgressEventSchema,
  FileChangedEventSchema,
  GitChangedEventSchema,
]);
export type RuntimeEvent = z.infer<typeof RuntimeEventSchema>;
export const RuntimeEventEnvelopeSchema = z.object({
  kind: z.literal('event'),
  runtimeInstanceId: RuntimeInstanceIdSchema,
  sequence: z.number().int().nonnegative(),
  event: RuntimeEventSchema,
});
export type RuntimeEventEnvelope = z.infer<typeof RuntimeEventEnvelopeSchema>;
