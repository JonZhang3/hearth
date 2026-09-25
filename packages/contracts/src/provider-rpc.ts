import { z } from 'zod';
import {
  ApprovalDecisionSchema,
  ProviderInstanceIdSchema,
  ThreadIdSchema,
  TurnIdSchema,
  UserInputResponseSchema,
} from './provider.ts';

const request = <M extends string, S extends z.ZodType>(method: M, params: S) =>
  z.object({
    kind: z.literal('request'),
    id: z.string().min(1),
    method: z.literal(method),
    params,
  });
const thread = z.object({ threadId: ThreadIdSchema });
const instance = z.object({ instanceId: ProviderInstanceIdSchema });
const approval = z.object({
  threadId: ThreadIdSchema,
  requestId: z.string().min(1),
  decision: ApprovalDecisionSchema,
});

/** Provider-specific RPC methods. Each method maps to one native provider operation. */
export const ProviderSpecificRequestSchema = z.discriminatedUnion('method', [
  request(
    'codex.turn.steer',
    z.object({ threadId: ThreadIdSchema, turnId: TurnIdSchema, input: z.string().min(1) }),
  ),
  request('codex.thread.read', thread),
  request(
    'codex.thread.fork',
    z.object({ threadId: ThreadIdSchema, lastTurnId: z.string().min(1).optional() }),
  ),
  request(
    'codex.thread.revert',
    z.object({ threadId: ThreadIdSchema, beforeTurnId: z.string().min(1) }),
  ),
  request(
    'codex.model.list',
    z.object({ instanceId: ProviderInstanceIdSchema, includeHidden: z.boolean().optional() }),
  ),
  request(
    'codex.skills.list',
    z.object({ threadId: ThreadIdSchema, forceReload: z.boolean().optional() }),
  ),
  request('codex.mcp.status', thread),
  request(
    'codex.mcp.startOAuth',
    z.object({ threadId: ThreadIdSchema, serverName: z.string().min(1) }),
  ),
  request('codex.account.usage', instance),
  request('codex.account.rateLimits', instance),
  request('codex.approval.respond', approval),
  request('codex.userInput.respond', UserInputResponseSchema),

  request('claude.turn.steer', z.object({ threadId: ThreadIdSchema, input: z.string().min(1) })),
  request(
    'claude.session.fork',
    z.object({
      threadId: ThreadIdSchema,
      upToMessageId: z.string().min(1).optional(),
      title: z.string().min(1).optional(),
    }),
  ),
  request(
    'claude.files.previewRewind',
    z.object({ threadId: ThreadIdSchema, userMessageId: z.string().min(1) }),
  ),
  request(
    'claude.files.rewind',
    z.object({ threadId: ThreadIdSchema, userMessageId: z.string().min(1) }),
  ),
  request(
    'claude.session.configure',
    z.object({
      threadId: ThreadIdSchema,
      model: z.string().min(1).optional(),
      permissionMode: z
        .enum(['default', 'acceptEdits', 'auto', 'plan', 'bypassPermissions'])
        .optional(),
      maxThinkingTokens: z.number().int().nonnegative().nullable().optional(),
    }),
  ),
  request('claude.models.list', thread),
  request('claude.commands.list', thread),
  request('claude.agents.list', thread),
  request('claude.skills.reload', thread),
  request('claude.mcp.status', thread),
  request('claude.usage.context', thread),
  request('claude.permission.respond', approval),
  request('claude.userInput.respond', UserInputResponseSchema),

  request('opencode.turn.steer', z.object({ threadId: ThreadIdSchema, input: z.string().min(1) })),
  request('opencode.session.messages', thread),
  request(
    'opencode.session.fork',
    z.object({ threadId: ThreadIdSchema, messageId: z.string().min(1).optional() }),
  ),
  request(
    'opencode.session.revert',
    z.object({
      threadId: ThreadIdSchema,
      messageId: z.string().min(1),
      partId: z.string().min(1).optional(),
    }),
  ),
  request('opencode.session.unrevert', thread),
  request(
    'opencode.session.diff',
    z.object({ threadId: ThreadIdSchema, messageId: z.string().min(1).optional() }),
  ),
  request('opencode.commands.list', thread),
  request(
    'opencode.commands.run',
    z.object({
      threadId: ThreadIdSchema,
      command: z.string().min(1),
      arguments: z.string().optional(),
      agent: z.string().optional(),
      model: z.string().optional(),
    }),
  ),
  request('opencode.agents.list', thread),
  request('opencode.mcp.status', thread),
  request('opencode.mcp.connect', z.object({ threadId: ThreadIdSchema, name: z.string().min(1) })),
  request(
    'opencode.mcp.disconnect',
    z.object({ threadId: ThreadIdSchema, name: z.string().min(1) }),
  ),
  request(
    'opencode.mcp.startOAuth',
    z.object({ threadId: ThreadIdSchema, name: z.string().min(1) }),
  ),
  request(
    'opencode.mcp.completeOAuth',
    z.object({ threadId: ThreadIdSchema, name: z.string().min(1), code: z.string().min(1) }),
  ),
  request('opencode.permission.respond', approval),
  request('opencode.question.respond', UserInputResponseSchema),

  request('pi.turn.steer', z.object({ threadId: ThreadIdSchema, input: z.string().min(1) })),
  request('pi.turn.followUp', z.object({ threadId: ThreadIdSchema, input: z.string().min(1) })),
  request('pi.turn.clearQueue', thread),
  request(
    'pi.session.fork',
    z.object({
      threadId: ThreadIdSchema,
      entryId: z.string().min(1),
      position: z.enum(['before', 'at']).optional(),
    }),
  ),
  request(
    'pi.session.navigateTree',
    z.object({
      threadId: ThreadIdSchema,
      entryId: z.string().min(1),
      summarize: z.boolean().optional(),
    }),
  ),
  request(
    'pi.session.compact',
    z.object({ threadId: ThreadIdSchema, instructions: z.string().min(1).optional() }),
  ),
  request('pi.session.stats', thread),
  request('pi.session.setModel', z.object({ threadId: ThreadIdSchema, model: z.string().min(1) })),
  request(
    'pi.session.setThinkingLevel',
    z.object({
      threadId: ThreadIdSchema,
      level: z.enum(['off', 'minimal', 'low', 'medium', 'high', 'xhigh']),
    }),
  ),
  request('pi.resources.listSkills', thread),
  request('pi.resources.listExtensions', thread),
  request('pi.resources.listAgents', thread),
  request('pi.resources.listCommands', thread),
  request('pi.resources.reload', thread),
  request(
    'pi.commands.run',
    z.object({
      threadId: ThreadIdSchema,
      command: z.string().min(1),
      arguments: z.string().optional(),
    }),
  ),
  request(
    'pi.extensionUi.respond',
    z.object({
      threadId: ThreadIdSchema,
      requestId: z.string().min(1),
      value: z.unknown().optional(),
      cancelled: z.boolean().optional(),
    }),
  ),
]);

export type ProviderSpecificRequest = z.infer<typeof ProviderSpecificRequestSchema>;
