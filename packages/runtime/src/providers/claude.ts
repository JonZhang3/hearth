import { resolveProviderLaunch } from '../provider-command.ts';
import { claudeTaskListUpdate } from './claude-task-list';
import { claudeSessionTitle } from './claude-session-title.ts';
import type { ChatPlugins } from '../chat-plugins.ts';
import { allocateSessionMcpAliases } from '../managed-mcp.ts';
import { claudeManagedMcpSettings, claudeNativeMcpNames } from './claude-mcp-settings.ts';
import type { SessionMcpAccess } from '../managed-mcp.ts';
import type { ForkContextInput } from '../provider-adapter.ts';
import { randomUUID } from 'node:crypto';
import type { InternalProcessRegistry } from '../internal-process-registry.ts';
import { createTrackedClaudeProcess } from './claude-process.ts';
import { homedir, platform } from 'node:os';
import { isAbsolute, join } from 'node:path';
import { loadClaudeSdk } from './sdk-loader';
import type { PermissionUpdate, Query, SlashCommand } from '@anthropic-ai/claude-agent-sdk';
import type {
  ApprovalResponseInput,
  ChatResource,
  ProviderAuth,
  ProviderCapabilities,
  ProviderInstanceConfig,
  ProviderModel,
  ProviderRuntimeEvent,
  ProviderSession,
  ProviderSnapshot,
  SendTurnInput,
  StartSessionInput,
  ThreadId,
  TurnId,
  TurnStartResult,
  UserInputResponse,
} from '@hearth/contracts';
import { ThreadIdSchema, TurnIdSchema } from '@hearth/contracts';
import {
  getFastMode,
  getReasoningAuto,
  getReasoningEffort,
  REASONING_EFFORT_OFF,
} from '@hearth/core';
import type {
  InterruptTurnInput,
  NativeHistorySession,
  NativeHistoryTranscript,
  ProviderDiscoveredSkill,
  ProviderAdapter,
  ProviderSkillDiscoveryInput,
  RecoverSessionInput,
} from '../provider-adapter';
import {
  historyText,
  historyTimestamp,
  historyToolActivity,
  normalizeHistoryMessage,
} from '../provider-history-normalizer.ts';
import { AsyncQueue } from '../async-queue';
import { HearthRuntimeError } from '../errors';
import {
  asRecord,
  contextUsageEvent,
  id,
  makeEventQueue,
  now,
  providerEnvironment,
  readNonnegativeNumber,
  readPositiveNumber,
  readString,
  runCommand,
  runCommandResult,
  runtimeEvent,
  toolActivityEvent,
  toolItemType,
  toolPresentation,
} from './shared';
import type { CommandResult } from './shared';
import {
  CHAT_AGENT_TOOLS,
  runChatAgentTool,
  type ChatAgentToolExecutor,
} from '../chat-agent-tools.ts';
import { inspectNativeSessionProcess } from './native-session-access.ts';
import { CLAUDE_ULTRACODE_EFFORT, claudeModelsFromSdk } from './claude-model-catalog.ts';
import { scanProviderSkillRoots } from '../provider-skill-discovery.ts';
import { ClaudeContentStream } from './claude-content-stream';

type DecisionResolver = (value: unknown) => void;
type ClaudeSdk = Awaited<ReturnType<typeof loadClaudeSdk>>;
type ClaudeHistoryReader = ClaudeSdk['getSessionMessages'];

const readClaudeHistory: ClaudeHistoryReader = async (...args) =>
  (await loadClaudeSdk()).getSessionMessages(...args);
interface ClaudeContext {
  commands?: ChatResource[];
  sendGeneration?: number;
  planToolIds?: Set<string>;
  contentTurnId?: string;
  assistantTextTurnId?: TurnId;
  contentStreams?: Map<string, ClaudeContentStream>;
  session: ProviderSession;
  promptQueue: AsyncQueue<unknown>;
  queryRuntime: any;
  processObserver?: ReturnType<typeof createTrackedClaudeProcess>;
  pendingApprovals: Map<string, DecisionResolver>;
  pendingUserInputs: Map<string, DecisionResolver>;
  activeTools: Map<string, { toolName: string; input: unknown; ownerAgentId?: string }>;
  taskAgentIds: Map<string, string>;
  rejectedTaskTools?: Set<string>;
  taskToolAliases?: Map<string, string>;
  hiddenTaskIds?: Set<string>;
  hiddenToolIds?: Set<string>;
  sessionStateSupported?: boolean;
  nativeRunningTurnId?: TurnId;
  backgroundTasks?: string[];
  pendingResult?: Record<string, unknown>;
  taskAgentRuns?: Map<
    string,
    { turnId?: TurnId; runId: string; active: boolean; parentAgentId?: string; toolUseId?: string }
  >;
  contextUsedTokens?: number;
  contextMaxTokens?: number;
  requestInputTokens?: number;
  requestOutputTokens?: number;
  consumeTask: Promise<void>;
  compaction?: { resolve(): void; reject(error: Error): void };
  compactionEventOpen?: boolean;
}

function claudeInputTokens(value: unknown): number | undefined {
  const usage = asRecord(value);
  if (!usage) return undefined;
  const parts = [
    usage.input_tokens,
    usage.cache_read_input_tokens,
    usage.cache_creation_input_tokens,
  ].map(readNonnegativeNumber);
  return parts.some((part) => part !== undefined)
    ? parts.reduce<number>((sum, part) => sum + (part ?? 0), 0)
    : undefined;
}

function claudeOutputTokens(value: unknown): number | undefined {
  return readNonnegativeNumber(asRecord(value)?.output_tokens);
}

function claudeTotalTokens(value: unknown): number | undefined {
  const input = claudeInputTokens(value);
  const output = claudeOutputTokens(value);
  return input === undefined && output === undefined ? undefined : (input ?? 0) + (output ?? 0);
}

function claudeResultContextWindow(value: unknown): number | undefined {
  const modelUsage = asRecord(asRecord(value)?.modelUsage);
  if (!modelUsage) return undefined;
  const windows = Object.values(modelUsage).flatMap((entry) => {
    const tokens = readPositiveNumber(asRecord(entry)?.contextWindow);
    return tokens ? [tokens] : [];
  });
  return windows.length > 0 ? Math.max(...windows) : undefined;
}

/** SDK MCP server key; Claude exposes its tools as `mcp__<key>__<tool>`. */
const CLAUDE_AGENT_MCP_SERVER = 'hearth_agents';

const CLAUDE_SUBSCRIPTION_LABELS: Readonly<Record<string, string>> = {
  claudemaxsubscription: 'Claude Max Subscription',
  claudemax5xsubscription: 'Claude Max 5x Subscription',
  claudemax20xsubscription: 'Claude Max 20x Subscription',
  claudeenterprisesubscription: 'Claude Enterprise Subscription',
  claudeteamsubscription: 'Claude Team Subscription',
  claudeprosubscription: 'Claude Pro Subscription',
  claudefreesubscription: 'Claude Free Subscription',
  max: 'Claude Max Subscription',
  maxplan: 'Claude Max Subscription',
  max5: 'Claude Max 5x Subscription',
  max20: 'Claude Max 20x Subscription',
  enterprise: 'Claude Enterprise Subscription',
  team: 'Claude Team Subscription',
  pro: 'Claude Pro Subscription',
  free: 'Claude Free Subscription',
};

function isTruthyEnvironmentValue(value: string | undefined): boolean {
  const normalized = value?.trim().toLowerCase();
  return Boolean(normalized && !['0', 'false', 'no', 'off'].includes(normalized));
}

function claudeAutoModeAvailable(config: ProviderInstanceConfig): boolean {
  const environment = providerEnvironment(config);
  return (
    !isTruthyEnvironmentValue(environment.CLAUDE_CODE_USE_BEDROCK) &&
    !isTruthyEnvironmentValue(environment.CLAUDE_CODE_USE_VERTEX)
  );
}

function claudePermissionMode(
  mode: ProviderSession['runtimeMode'],
): 'default' | 'acceptEdits' | 'auto' | 'bypassPermissions' {
  if (mode === 'provider-default') return 'default';
  if (mode === 'claude-default') return 'default';
  if (mode === 'claude-accept-edits') return 'acceptEdits';
  if (mode === 'claude-auto') return 'auto';
  if (mode === 'claude-bypass') return 'bypassPermissions';
  throw new HearthRuntimeError(
    'PROVIDER_MODE_UNSUPPORTED',
    'The selected permission mode is not supported by Claude.',
    false,
    'claude',
  );
}

function toTitleCaseWords(value: string): string {
  return value
    .split(/[\s_-]+/g)
    .filter(Boolean)
    .map((word) => word[0]!.toUpperCase() + word.slice(1).toLowerCase())
    .join(' ');
}

/**
 * The CLI's `auth status --json` reports short codes (`pro`, `max5`), but the
 * Agent SDK's `initializationResult().account.subscriptionType` reports
 * human-readable names (`Claude Pro`) that don't match those dictionary keys.
 * Fall back to formatting the raw value instead of dropping the tier.
 */
function claudeSubscriptionLabel(subscriptionType: string): string {
  const normalized = subscriptionType.toLowerCase().replace(/[\s_-]+/g, '');
  const known = CLAUDE_SUBSCRIPTION_LABELS[normalized];
  if (known) return known;
  const tierName = toTitleCaseWords(subscriptionType).replace(/^Claude\s+/, '');
  return /subscription$/i.test(tierName) ? `Claude ${tierName}` : `Claude ${tierName} Subscription`;
}

const CLAUDE_API_PROVIDER_LABELS: Readonly<Record<string, string>> = {
  bedrock: 'Amazon Bedrock',
  vertex: 'Google Vertex AI',
  foundry: 'Microsoft Foundry',
  anthropicAws: 'Anthropic on AWS',
  anthropicGoogleCloud: 'Anthropic on Google Cloud',
  mantle: 'Mantle',
  gateway: 'Enterprise Gateway',
};

/** Non-secret authentication evidence returned by the Claude CLI status command. */
export interface ClaudeAuthEvidence {
  status: ProviderAuth['status'];
  email?: string;
  subscriptionType?: string;
  authMethod?: string;
  apiProvider?: string;
}

/** Parses the structured CLI status without exposing raw authentication output. */
export function parseClaudeAuthStatus(result: CommandResult): ClaudeAuthEvidence {
  let payload: Record<string, unknown> | undefined;
  try {
    payload = asRecord(JSON.parse(result.stdout));
  } catch {
    return { status: 'unknown' };
  }
  if (!payload || typeof payload.loggedIn !== 'boolean') return { status: 'unknown' };
  if (!payload.loggedIn) return { status: 'unauthenticated' };
  const account = asRecord(payload.account);
  const email = readString(account, 'email') ?? readString(payload, 'email');
  const subscriptionType =
    readString(account, 'subscriptionType') ?? readString(payload, 'subscriptionType');
  const authMethod = readString(payload, 'authMethod');
  const apiProvider = readString(payload, 'apiProvider');
  return {
    status: 'authenticated',
    ...(email ? { email } : {}),
    ...(subscriptionType ? { subscriptionType } : {}),
    ...(authMethod ? { authMethod } : {}),
    ...(apiProvider ? { apiProvider } : {}),
  };
}

/** Combines authoritative CLI status with non-secret SDK account metadata. */
export function mapClaudeAuth(value: unknown, evidence: ClaudeAuthEvidence): ProviderAuth {
  if (evidence.status === 'unauthenticated')
    return { status: 'unauthenticated', loginCommand: 'claude auth login' };
  if (evidence.status === 'unknown') return { status: 'unknown' };
  const account = asRecord(value);
  const email = readString(account, 'email') ?? evidence.email;
  const subscriptionType = readString(account, 'subscriptionType') ?? evidence.subscriptionType;
  const apiProvider = readString(account, 'apiProvider') ?? evidence.apiProvider;
  const subscriptionLabel = subscriptionType
    ? claudeSubscriptionLabel(subscriptionType)
    : undefined;
  const providerLabel =
    apiProvider && apiProvider !== 'firstParty'
      ? CLAUDE_API_PROVIDER_LABELS[apiProvider]
      : undefined;
  const apiKeySource = readString(account, 'apiKeySource');
  const tokenSource = readString(account, 'tokenSource');
  const normalizedAuthMethod = evidence.authMethod?.toLowerCase().replace(/[\s_-]+/g, '');
  const isApiKey =
    Boolean(apiKeySource) ||
    normalizedAuthMethod === 'apikey' ||
    normalizedAuthMethod === 'anthropicapikey';
  const isToken =
    Boolean(tokenSource) ||
    normalizedAuthMethod === 'oauthtoken' ||
    normalizedAuthMethod === 'anthropicauthtoken';
  const label =
    subscriptionLabel ??
    providerLabel ??
    (isApiKey ? 'Anthropic API Key' : undefined) ??
    (isToken ? 'Claude Auth Token' : undefined) ??
    (normalizedAuthMethod === 'claude.ai' || normalizedAuthMethod === 'claudeai'
      ? 'Claude Account'
      : undefined);
  return {
    status: 'authenticated',
    ...(email ? { account: email } : {}),
    ...(label ? { label } : {}),
  };
}

/** The SDK command inventory advertises Skills, including plugin-qualified names. */
function claudeSkillResources(commands: readonly SlashCommand[]): ChatResource[] {
  return commands.map((command) => ({
    kind: 'skill',
    name: command.name,
    description: command.description,
    execution: 'native',
    invocation: command.name,
    ...(command.argumentHint ? { argumentHint: command.argumentHint } : {}),
    ...(command.aliases?.length ? { aliases: command.aliases } : {}),
  }));
}

export class ClaudeAdapter implements ProviderAdapter {
  chatPlugins?: ChatPlugins;
  readonly skillCatalogMode = 'file' as const;
  readonly kind = 'claude' as const;
  readonly capabilities: ProviderCapabilities = {
    provider: 'claude',
    resume: true,
    features: [
      'turn.steer',
      'session.compact',
      'session.fork',
      'files.rewind',
      'session.configure',
      'models.list',
      'commands.list',
      'agents.list',
      'skills.reload',
      'mcp.status',
      'usage.context',
      'permission',
      'userInput',
    ],
  };
  private readonly queue = makeEventQueue();
  readonly events: AsyncIterable<ProviderRuntimeEvent> = this.queue;
  private readonly sessions = new Map<ThreadId, ClaudeContext>();
  private fastModeModelIds = new Set<string>();

  hasSession(threadId: ThreadId): boolean {
    return this.sessions.has(threadId);
  }

  /** Detects an explicitly resumed Claude process without starting the Agent SDK. */
  inspectSessionAccess(session: ProviderSession) {
    if (session.resumeCursor?.provider !== 'claude')
      return Promise.resolve({ status: 'unknown' as const, checkedAt: now() });
    return inspectNativeSessionProcess(this.config, {
      processNames: ['claude'],
      sessionIdentities: [session.resumeCursor.sessionId],
    });
  }

  /** Creates a Claude adapter with an overridable native history reader for isolated transcript parsing. */
  constructor(
    readonly config: ProviderInstanceConfig,
    private readonly historyReader: ClaudeHistoryReader = readClaudeHistory,
    private readonly chatAgentTools?: ChatAgentToolExecutor,
    private readonly environmentOverrides: NodeJS.ProcessEnv = {},
    private readonly processRegistry?: InternalProcessRegistry,
    private readonly sessionMcp?: SessionMcpAccess,
  ) {}

  async readSessionTitle(session: ProviderSession): Promise<string | undefined> {
    if (session.resumeCursor?.provider !== 'claude') return undefined;
    return claudeSessionTitle(
      providerEnvironment(this.config, this.environmentOverrides),
      session.resumeCursor.sessionId,
      session.cwd,
    );
  }

  async renameSession(session: ProviderSession, title: string): Promise<void> {
    if (session.resumeCursor?.provider !== 'claude') return;
    await claudeSessionTitle(
      providerEnvironment(this.config, this.environmentOverrides),
      session.resumeCursor.sessionId,
      session.cwd,
      title,
    );
  }

  /** Lists top-level sessions scoped by the SDK to the selected Workspace directory. */
  async listHistory(cwd: string): Promise<NativeHistorySession[]> {
    const { listSessions } = await loadClaudeSdk();
    const sessions = await listSessions({ dir: cwd, limit: 200, includeWorktrees: false });
    return sessions.map((session) => ({
      nativeSessionId: session.sessionId,
      title: session.customTitle || session.summary || session.firstPrompt || 'Claude session',
      createdAt: historyTimestamp(session.createdAt, historyTimestamp(session.lastModified)),
      updatedAt: historyTimestamp(session.lastModified),
    }));
  }

  /** Loads the selected transcript and keeps subagent messages attached to tool history. */
  async readHistory(session: NativeHistorySession, cwd: string): Promise<NativeHistoryTranscript> {
    const rows: Awaited<ReturnType<ClaudeHistoryReader>> = [];
    const seen = new Set<string>();
    for (let offset = 0; ; offset += 1_000) {
      const page = await this.historyReader(session.nativeSessionId, {
        dir: cwd,
        limit: 1_000,
        offset,
      });
      if (page.some((row) => seen.has(row.uuid)))
        throw new Error('The Provider repeated a history page.');
      for (const row of page) seen.add(row.uuid);
      rows.push(...page);
      if (page.length < 1_000) break;
    }
    const messages: NativeHistoryTranscript['messages'] = [];
    const activities: NativeHistoryTranscript['activities'] = [];
    // Claude persists a final Plan as an ExitPlanMode tool block even though live events expose it as assistant content.
    const plansByToolId = new Map<string, string>();
    for (const row of rows) {
      if (row.parent_tool_use_id) continue;
      const content = asRecord(row.message)?.content;
      if (!Array.isArray(content)) continue;
      for (const blockValue of content) {
        const block = asRecord(blockValue);
        if (block?.type !== 'tool_use' || readString(block, 'name') !== 'ExitPlanMode') continue;
        const toolId = readString(block, 'id');
        const plan = readString(asRecord(block.input), 'plan');
        if (toolId && plan?.trim()) plansByToolId.set(toolId, plan.trim());
      }
    }
    let sourceOrdinal = 0;
    // Native sessions can switch models; the latest assistant selection is the resume choice.
    let modelId: string | undefined;
    rows.forEach((row, index) => {
      const record = asRecord(row.message);
      const timestamp = historyTimestamp(
        record?.timestamp,
        new Date(new Date(session.createdAt).getTime() + index).toISOString(),
      );
      const content = record?.content ?? row.message;
      const notification =
        row.type === 'user' && typeof content === 'string'
          ? parseTaskNotificationText(content)
          : undefined;
      if (notification) {
        const itemId = notification.toolUseId ?? row.uuid;
        const failed = notification.status === 'failed' || notification.status === 'stopped';
        const activity = historyToolActivity(
          itemId,
          'taskNotification',
          {
            name: 'agent',
            tool_use_id: notification.toolUseId,
            status: failed ? 'failed' : 'completed',
            title: notification.summary,
            result: notification.result,
          },
          timestamp,
          sourceOrdinal++,
        );
        activities.push({
          ...activity,
          providerRefs: { sessionId: session.nativeSessionId, messageId: row.uuid, itemId },
        });
        return;
      }
      const visibleContent = Array.isArray(content)
        ? content.filter((blockValue) => {
            const block = asRecord(blockValue);
            return !(
              block?.type === 'tool_result' &&
              plansByToolId.has(readString(block, 'tool_use_id') ?? '')
            );
          })
        : content;
      const normalized = normalizeHistoryMessage(
        row.uuid,
        row.type,
        visibleContent,
        timestamp,
        sourceOrdinal,
      );
      const retainedActivities = normalized.activities.filter((activity) => {
        const plan = plansByToolId.get(activity.key);
        if (!plan) return true;
        normalized.messages.push({
          key: activity.key,
          sourceOrdinal: activity.sourceOrdinal,
          role: 'assistant',
          proposedPlan: true,
          content: plan,
          createdAt: timestamp,
        });
        return false;
      });
      normalized.messages.sort(
        (left, right) =>
          left.sourceOrdinal - right.sourceOrdinal || left.key.localeCompare(right.key),
      );
      for (const message of normalized.messages)
        message.providerRefs = {
          sessionId: session.nativeSessionId,
          messageId: row.uuid,
          itemId: message.key,
        };
      for (const activity of retainedActivities)
        activity.providerRefs = {
          sessionId: session.nativeSessionId,
          messageId: row.uuid,
          itemId: activity.key,
        };
      if (row.type === 'assistant') modelId = readString(record, 'model') ?? modelId;
      if (row.type === 'system') {
        activities.push({
          key: row.uuid,
          providerRefs: {
            sessionId: session.nativeSessionId,
            messageId: row.uuid,
            itemId: row.uuid,
          },
          sourceOrdinal: sourceOrdinal++,
          kind: 'status',
          title: 'System event',
          detail: historyText(record?.content ?? row.message) || undefined,
          status: 'resolved',
          createdAt: timestamp,
        });
      } else if (row.parent_tool_use_id) {
        const detail = normalized.messages.map(({ content }) => content).join('\n');
        activities.push({
          key: row.uuid,
          providerRefs: {
            sessionId: session.nativeSessionId,
            messageId: row.uuid,
            itemId: row.parent_tool_use_id,
          },
          sourceOrdinal: sourceOrdinal++,
          kind: 'tool',
          title: 'Subagent activity',
          detail: detail || undefined,
          status: 'done',
          toolCallId: row.parent_tool_use_id,
          createdAt: timestamp,
          payload: {
            toolName: 'agent',
            toolCallId: row.parent_tool_use_id,
            itemType: 'subagent',
            action: 'tool',
            title: 'Subagent activity',
            ...(detail ? { detail, outputDelta: detail } : {}),
            status: 'completed',
          },
        });
      } else {
        messages.push(...normalized.messages);
        activities.push(...retainedActivities);
        sourceOrdinal = normalized.nextSourceOrdinal;
      }
    });
    return {
      session: { ...session, messageCount: messages.length, ...(modelId ? { modelId } : {}) },
      resumeCursor: { provider: 'claude', sessionId: session.nativeSessionId },
      messages,
      activities,
    };
  }

  async probe(signal: AbortSignal): Promise<ProviderSnapshot> {
    const checkedAt = now();
    const autoMode = claudeAutoModeAvailable(this.config);
    const runtimeModes = [
      'claude-default',
      'claude-accept-edits',
      ...(autoMode ? (['claude-auto'] as const) : []),
      'claude-bypass',
    ] as const;
    let installed = false;
    let version: string | null = null;
    try {
      const output = await runCommand(
        this.config.binaryPath,
        ['--version'],
        this.config,
        signal,
        undefined,
        this.environmentOverrides,
      );
      installed = true;
      version = output.stdout.trim() || output.stderr.trim() || null;
      const authEvidence = parseClaudeAuthStatus(
        await runCommandResult(
          this.config.binaryPath,
          ['auth', 'status', '--json'],
          this.config,
          signal,
          undefined,
          this.environmentOverrides,
        ),
      );
      if (authEvidence.status === 'unauthenticated') {
        this.fastModeModelIds.clear();
        return {
          instanceId: this.config.instanceId,
          kind: 'claude',
          displayName: this.config.displayName,
          status: 'unauthenticated',
          installed: true,
          auth: mapClaudeAuth(undefined, authEvidence),
          version,
          models: [],
          capabilities: this.capabilities,
          supportsPlan: true,
          runtimeModes: [...runtimeModes],
          defaultRuntimeMode: autoMode ? 'claude-auto' : 'claude-default',
          checkedAt,
        };
      }
      let discovery: { account: unknown; models: ProviderModel[] };
      try {
        discovery = await this.discoverModels(signal);
        if (discovery.models.length === 0) throw new Error('Claude returned no models.');
      } catch (error) {
        this.fastModeModelIds.clear();
        return {
          instanceId: this.config.instanceId,
          kind: 'claude',
          displayName: this.config.displayName,
          status: 'error',
          installed: true,
          auth: mapClaudeAuth(undefined, authEvidence),
          version,
          models: [],
          capabilities: this.capabilities,
          supportsPlan: true,
          runtimeModes: [...runtimeModes],
          defaultRuntimeMode: autoMode ? 'claude-auto' : 'claude-default',
          checkedAt,
          message: error instanceof Error ? error.message : String(error),
        };
      }
      const models = discovery.models;
      this.fastModeModelIds = new Set(
        models.filter((model) => model.serviceTiers.length).map((model) => model.id),
      );
      const auth = mapClaudeAuth(discovery.account, authEvidence);
      return {
        instanceId: this.config.instanceId,
        kind: 'claude',
        displayName: this.config.displayName,
        status: auth.status === 'unauthenticated' ? 'unauthenticated' : 'ready',
        installed: true,
        auth,
        version,
        models,
        capabilities: this.capabilities,
        supportsPlan: true,
        runtimeModes: [...runtimeModes],
        defaultRuntimeMode: autoMode ? 'claude-auto' : 'claude-default',
        checkedAt,
      };
    } catch (error) {
      return {
        instanceId: this.config.instanceId,
        kind: 'claude',
        displayName: this.config.displayName,
        status: installed ? 'error' : 'unavailable',
        installed,
        auth: { status: 'unknown' },
        version,
        models: [],
        capabilities: this.capabilities,
        supportsPlan: true,
        runtimeModes: [...runtimeModes],
        defaultRuntimeMode: autoMode ? 'claude-auto' : 'claude-default',
        checkedAt,
        message: error instanceof Error ? error.message : String(error),
      };
    }
  }

  /** Reads local SDK initialization metadata without sending a user prompt. */
  private async discoverModels(
    signal: AbortSignal,
  ): Promise<{ account: unknown; models: ProviderModel[] }> {
    return this.withMetadataQuery(process.cwd(), signal, async (runtime) => {
      const initialization = asRecord(await runtime.initializationResult());
      const listed = await runtime.supportedModels().catch(() => undefined);
      const nativeModels =
        Array.isArray(listed) && listed.length > 0
          ? listed
          : Array.isArray(initialization?.models)
            ? initialization.models
            : [];
      return {
        account: initialization?.account,
        models: claudeModelsFromSdk(nativeModels),
      };
    });
  }

  /** Reads SDK-advertised Skills without resuming a Chat or sending a user prompt. */
  async discoverResources(cwd: string, signal: AbortSignal): Promise<ChatResource[]> {
    return this.withMetadataQuery(
      cwd,
      AbortSignal.any([signal, AbortSignal.timeout(20_000)]),
      async (runtime) => claudeSkillResources(await runtime.supportedCommands()),
    );
  }

  /** Owns initialization-only SDK queries, including process tracking and cancellation cleanup. */
  private async withMetadataQuery<T>(
    cwd: string,
    signal: AbortSignal,
    readMetadata: (runtime: Query) => Promise<T>,
  ): Promise<T> {
    const { query } = await loadClaudeSdk();
    signal.throwIfAborted();
    const abortController = new AbortController();
    const abort = () => abortController.abort(signal.reason);
    signal.addEventListener('abort', abort, { once: true });
    const prompt = (async function* (): AsyncGenerator<any> {
      if (abortController.signal.aborted) return;
      await new Promise<void>((resolve) =>
        abortController.signal.addEventListener('abort', () => resolve(), { once: true }),
      );
    })();
    const processObserver = this.processRegistry
      ? createTrackedClaudeProcess(this.processRegistry, { label: this.config.displayName })
      : undefined;
    let runtime: Query | undefined;
    try {
      runtime = query({
        prompt,
        options: {
          cwd,
          ...(processObserver ? { spawnClaudeCodeProcess: processObserver.spawn } : {}),
          pathToClaudeCodeExecutable:
            (
              await resolveProviderLaunch(
                this.config.binaryPath,
                '@anthropic-ai/claude-code',
                providerEnvironment(this.config, this.environmentOverrides),
              )
            ).args[0] ?? this.config.binaryPath,
          env: providerEnvironment(this.config, this.environmentOverrides),
          settingSources: ['user', 'project', 'local'],
          persistSession: false,
          allowedTools: [],
          abortController,
          ...(this.extraArgs() ? { extraArgs: this.extraArgs() } : {}),
        },
      } as any);
      return await readMetadata(runtime);
    } catch (error) {
      throw processObserver ? await processObserver.withDiagnostics(error) : error;
    } finally {
      signal.removeEventListener('abort', abort);
      if (!abortController.signal.aborted) abortController.abort();
      runtime?.close();
    }
  }

  startSession(
    input: StartSessionInput & { threadId: ThreadId; title?: string },
  ): Promise<ProviderSession> {
    return this.openSession(input);
  }

  recoverSession({ session }: RecoverSessionInput): Promise<ProviderSession> {
    if (session.resumeCursor?.provider !== 'claude')
      throw new HearthRuntimeError(
        'RECOVERY_CURSOR_INVALID',
        'Claude recovery cursor is missing.',
        false,
        'claude',
      );
    return this.openSession(
      {
        threadId: session.threadId,
        providerInstanceId: session.providerInstanceId,
        cwd: session.cwd,
        runtimeMode: session.runtimeMode,
        modelSelection: session.modelSelection,
      },
      session.resumeCursor.sessionId,
      session.resumeCursor.resumeSessionAt,
    );
  }

  private async openSession(
    input: StartSessionInput & { threadId: ThreadId; title?: string },
    resume?: string,
    resumeSessionAt?: string,
  ): Promise<ProviderSession> {
    const sdk = await loadClaudeSdk();
    await this.stopSession(input.threadId).catch(() => undefined);
    const pluginLaunch = await this.chatPlugins?.prepare(
      input.threadId,
      {
        agent: 'claude',
        accountId: null,
        executable: this.config.binaryPath,
        args: [],
        environment: providerEnvironment(this.config, this.environmentOverrides),
      },
      input.cwd,
    );
    const pluginPaths = (pluginLaunch?.args ?? []).filter((_, i) => i % 2 === 1);
    const promptQueue = new AsyncQueue<unknown>();
    const pendingApprovals = new Map<string, DecisionResolver>();
    const pendingUserInputs = new Map<string, DecisionResolver>();
    const sessionId = resume ?? randomUUID();
    const prompt = promptQueue as AsyncIterable<any>;
    const canUseTool = (
      toolName: string,
      toolInput: Record<string, unknown>,
      options: { signal: AbortSignal; toolUseID?: string },
    ) =>
      this.handlePermission(
        input.threadId,
        toolName,
        toolInput,
        options,
        pendingApprovals,
        pendingUserInputs,
      );
    const permissionMode = claudePermissionMode(input.runtimeMode);
    const effort = getReasoningEffort(input.modelSelection);
    const thinkingDisabled = effort === REASONING_EFFORT_OFF;
    const ultracode = effort === CLAUDE_ULTRACODE_EFFORT;
    const fastMode = Boolean(getFastMode(input.modelSelection));
    const fastModeSupported = this.fastModeModelIds.has(input.modelSelection?.model ?? '');
    const auto = getReasoningAuto(input.modelSelection);
    const thinking =
      auto || ultracode || (effort && !thinkingDisabled)
        ? { type: 'adaptive' as const }
        : thinkingDisabled
          ? { type: 'disabled' as const }
          : undefined;
    const processObserver = this.processRegistry
      ? createTrackedClaudeProcess(this.processRegistry, {
          threadId: input.threadId,
          label: this.config.displayName,
        })
      : undefined;
    const bindings = (await this.sessionMcp?.prepare(this.config, input.threadId)) ?? [];
    let queryRuntime: any;
    try {
      const launchArgs = [...this.config.launchArgs];
      const aliases = bindings.length
        ? allocateSessionMcpAliases(
            bindings,
            await claudeNativeMcpNames(
              providerEnvironment(this.config, this.environmentOverrides),
              launchArgs,
              input.cwd,
            ),
          )
        : [];
      const sessionServers = Object.fromEntries(
        aliases.map((binding) => [
          binding.alias,
          { type: 'http', url: binding.url, headers: binding.headers },
        ]),
      );
      const mcpSettings = bindings.length
        ? await claudeManagedMcpSettings(bindings, launchArgs, input.cwd)
        : {};
      queryRuntime = sdk.query({
        prompt,
        options: {
          cwd: input.cwd,
          ...(!resume && input.title ? { title: input.title } : {}),
          ...(pluginPaths.length
            ? { plugins: pluginPaths.map((path) => ({ type: 'local' as const, path })) }
            : {}),
          ...(processObserver ? { spawnClaudeCodeProcess: processObserver.spawn } : {}),
          pathToClaudeCodeExecutable:
            (
              await resolveProviderLaunch(
                this.config.binaryPath,
                '@anthropic-ai/claude-code',
                providerEnvironment(this.config, this.environmentOverrides),
              )
            ).args[0] ?? this.config.binaryPath,
          env: {
            ...providerEnvironment(this.config, this.environmentOverrides),
            // Chat owns its client identity; prevent the SDK from assigning its default label.
            CLAUDE_CODE_ENTRYPOINT: 'hearth',
            // Request authoritative idle after background agents and their parent continuation.
            CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS: '1',
            // Newer CLI/model defaults omit native task tools unless explicitly enabled.
            CLAUDE_CODE_ENABLE_TODO_TOOLS: '1',
          },
          settingSources: ['user', 'project', 'local'],
          includePartialMessages: true,
          forwardSubagentText: true,
          canUseTool,
          permissionMode,
          ...(this.chatAgentTools
            ? {
                allowedTools: CHAT_AGENT_TOOLS.map(
                  ({ name }) => `mcp__${CLAUDE_AGENT_MCP_SERVER}__${name}`,
                ),
              }
            : {}),
          ...(permissionMode === 'bypassPermissions'
            ? { allowDangerouslySkipPermissions: true }
            : {}),
          ...(input.modelSelection ? { model: input.modelSelection.model } : {}),
          ...(effort && !thinkingDisabled ? { effort: ultracode ? 'xhigh' : effort } : {}),
          ...(fastModeSupported || ultracode || bindings.length
            ? {
                settings: {
                  ...mcpSettings,
                  ...(fastModeSupported ? { fastMode } : {}),
                  ...(ultracode ? { ultracode: true } : {}),
                },
              }
            : {}),
          ...(thinking ? { thinking } : {}),
          ...(this.chatAgentTools || bindings.length
            ? {
                mcpServers: {
                  ...sessionServers,
                  ...(this.chatAgentTools
                    ? { [CLAUDE_AGENT_MCP_SERVER]: this.managedAgentMcpServer(input.threadId, sdk) }
                    : {}),
                },
              }
            : {}),
          ...(this.extraArgs(launchArgs) ? { extraArgs: this.extraArgs(launchArgs) } : {}),
          ...(resume ? { resume } : { sessionId }),
          ...(resumeSessionAt ? { resumeSessionAt } : {}),
        },
      } as any);
    } catch (error) {
      queryRuntime?.close();
      this.sessionMcp?.release(input.threadId);
      throw error;
    }
    const timestamp = now();
    const session: ProviderSession = {
      threadId: input.threadId,
      providerInstanceId: this.config.instanceId,
      provider: 'claude',
      status: 'ready',
      cwd: input.cwd,
      runtimeMode: input.runtimeMode,
      ...(input.modelSelection ? { modelSelection: input.modelSelection } : {}),
      resumeCursor: {
        provider: 'claude',
        sessionId,
        ...(resumeSessionAt ? { resumeSessionAt } : {}),
      },
      createdAt: timestamp,
      updatedAt: timestamp,
    };
    const context = {
      session,
      promptQueue,
      queryRuntime,
      processObserver,
      pendingApprovals,
      pendingUserInputs,
      activeTools: new Map(),
      taskAgentIds: new Map(),
      consumeTask: Promise.resolve(),
    } as ClaudeContext;
    this.sessions.set(input.threadId, context);
    context.consumeTask = this.consume(context);
    this.queue.push(
      runtimeEvent(
        this.config,
        'session.started',
        { resume: session.resumeCursor },
        { threadId: input.threadId },
      ),
    );
    return session;
  }

  private managedAgentMcpServer(threadId: ThreadId, { createSdkMcpServer, tool }: ClaudeSdk) {
    const execute = this.chatAgentTools!;
    return createSdkMcpServer({
      name: 'hearth-agents',
      version: '1.0.0',
      alwaysLoad: true,
      tools: CHAT_AGENT_TOOLS.map((spec) =>
        tool(spec.name, spec.description, spec.shape, async (input: Record<string, unknown>) => {
          const { text, isError } = await runChatAgentTool(execute, threadId, spec.name, input);
          return { content: [{ type: 'text' as const, text }], ...(isError ? { isError } : {}) };
        }),
      ),
    });
  }

  /** Converts validated line-based launch arguments to the SDK's flag map. */
  private extraArgs(args = this.config.launchArgs): Record<string, string | null> | undefined {
    const entries = args.flatMap((argument) => {
      const match = /^--([A-Za-z0-9][A-Za-z0-9-]*)(?:=(.*))?$/.exec(argument);
      return match ? [[match[1], match[2] ?? null] as const] : [];
    });
    return entries.length > 0 ? Object.fromEntries(entries) : undefined;
  }

  async sendTurn(input: SendTurnInput): Promise<TurnStartResult> {
    const pluginCalls = this.chatPlugins?.calls(input) ?? input.pluginCalls;
    if (pluginCalls?.length) input = { ...input, pluginCalls };
    let context = this.requireSession(input.threadId);
    if (
      input.modelSelection &&
      (getReasoningEffort(input.modelSelection) !==
        getReasoningEffort(context.session.modelSelection) ||
        getFastMode(input.modelSelection) !== getFastMode(context.session.modelSelection) ||
        getReasoningAuto(input.modelSelection) !== getReasoningAuto(context.session.modelSelection))
    ) {
      const session = context.session;
      await this.stopSession(input.threadId, false);
      await this.recoverSession({ session: { ...session, modelSelection: input.modelSelection } });
      context = this.requireSession(input.threadId);
    }
    const generation = context.sendGeneration ?? 0;
    if (this.chatPlugins && pluginCalls?.length) {
      input =
        (
          await this.chatPlugins?.resolve(input, async (call) => {
            if (typeof context.queryRuntime.supportedCommands !== 'function') return false;
            const commands = await context.queryRuntime.supportedCommands();
            return commands.some((command: { name: string }) => command.name === call.command);
          })
        )?.input ?? input;
    }

    const turnId = context.session.activeTurnId ?? TurnIdSchema.parse(id());
    const runtimeMode = input.runtimeMode ?? context.session.runtimeMode;
    const modelChanged = Boolean(
      input.modelSelection?.model &&
      input.modelSelection.model !== context.session.modelSelection?.model,
    );
    if (modelChanged && input.modelSelection?.model && context.queryRuntime.setModel)
      await context.queryRuntime.setModel(input.modelSelection.model);
    if (modelChanged) {
      context.contextUsedTokens = undefined;
      context.contextMaxTokens = undefined;
    }
    if (context.queryRuntime.setPermissionMode) {
      const permissionMode =
        input.interactionMode === 'plan' ? 'plan' : claudePermissionMode(runtimeMode);
      await context.queryRuntime.setPermissionMode(permissionMode);
    }
    if (
      this.sessions.get(input.threadId) !== context ||
      (context.sendGeneration ?? 0) !== generation
    )
      throw new HearthRuntimeError(
        'TURN_CANCELLED',
        'Claude turn was cancelled before it started.',
      );
    this.chatPlugins?.assertEnabled(pluginCalls);
    if (!context.session.activeTurnId)
      this.queue.push(
        runtimeEvent(this.config, 'turn.started', {}, { threadId: input.threadId, turnId }),
      );
    context.session = {
      ...context.session,
      status: 'running',
      activeTurnId: turnId,
      runtimeMode,
      modelSelection: input.modelSelection ?? context.session.modelSelection,
      updatedAt: now(),
    };
    context.requestInputTokens = undefined;
    context.requestOutputTokens = undefined;
    const messageId = randomUUID();
    this.queue.push(
      runtimeEvent(
        this.config,
        'message.user.bound',
        {},
        {
          threadId: input.threadId,
          turnId,
          providerRefs: {
            sessionId: (context.session.resumeCursor as { sessionId: string }).sessionId,
            messageId,
          },
        },
      ),
    );
    context.promptQueue.push({
      type: 'user',
      uuid: messageId,
      session_id: (context.session.resumeCursor as { sessionId: string }).sessionId,
      parent_tool_use_id: null,
      message: {
        role: 'user',
        content: [
          ...(input.input ? [{ type: 'text', text: input.input }] : []),
          ...(input.images ?? []).map((image) => ({
            type: 'image',
            source: { type: 'base64', media_type: image.mimeType, data: image.data },
          })),
        ],
      },
    });
    return {
      threadId: input.threadId,
      turnId,
      resumeCursor: context.session.resumeCursor,
    };
  }

  async interruptTurn(input: InterruptTurnInput): Promise<void> {
    const context = this.requireSession(input.threadId);
    context.sendGeneration = (context.sendGeneration ?? 0) + 1;
    await context.queryRuntime.interrupt();
  }

  async compact(input: { threadId: ThreadId }): Promise<void> {
    const context = this.requireSession(input.threadId);
    if (context.compaction)
      throw new HearthRuntimeError(
        'COMPACTION_ALREADY_ACTIVE',
        'Claude context compaction is already running.',
        false,
        'claude',
      );
    const completion = new Promise<void>((resolve, reject) => {
      context.compaction = { resolve, reject };
    });
    context.promptQueue.push({
      type: 'user',
      session_id: (context.session.resumeCursor as { sessionId: string }).sessionId,
      parent_tool_use_id: null,
      message: { role: 'user', content: [{ type: 'text', text: '/compact' }] },
    });
    await completion;
  }

  async cancelCompaction(threadId: ThreadId): Promise<void> {
    const context = this.requireSession(threadId);
    await context.queryRuntime.interrupt();
    context.compaction?.reject(new Error('Context compaction was cancelled.'));
    context.compaction = undefined;
  }

  async steerTurn(input: { threadId: ThreadId; input: string }): Promise<void> {
    const context = this.requireSession(input.threadId);
    if (!context.session.activeTurnId)
      throw new HearthRuntimeError(
        'TURN_NOT_ACTIVE',
        'Claude has no active turn to steer.',
        false,
        'claude',
      );
    context.promptQueue.push({
      type: 'user',
      session_id: (context.session.resumeCursor as { sessionId: string }).sessionId,
      parent_tool_use_id: null,
      message: { role: 'user', content: [{ type: 'text', text: input.input }] },
    });
    this.queue.push(
      runtimeEvent(
        this.config,
        'turn.steer.accepted',
        { input: input.input },
        { threadId: input.threadId, turnId: context.session.activeTurnId },
      ),
    );
  }

  /** Forks a resolved conversation prefix into a caller-owned Thread. */
  async forkContext(input: ForkContextInput): Promise<ProviderSession> {
    return this.forkThread({ ...input, upToMessageId: input.inclusiveMessageId });
  }

  async forkThread(input: {
    threadId: ThreadId;
    targetThreadId?: ThreadId;
    upToMessageId?: string;
    title?: string;
  }): Promise<ProviderSession> {
    const source = this.requireSession(input.threadId);
    if (source.session.activeTurnId)
      throw new HearthRuntimeError(
        'TURN_ALREADY_ACTIVE',
        'Cannot fork a running Claude session.',
        false,
        'claude',
      );
    const cursor = source.session.resumeCursor;
    if (cursor?.provider !== 'claude')
      throw new HearthRuntimeError(
        'RECOVERY_CURSOR_INVALID',
        'Claude session id is missing.',
        false,
        'claude',
      );
    const result = await this.forkNativeSession(cursor.sessionId, {
      dir: source.session.cwd,
      ...(input.upToMessageId ? { upToMessageId: input.upToMessageId } : {}),
      ...(input.title ? { title: input.title } : {}),
    });
    const childThreadId = input.targetThreadId ?? ThreadIdSchema.parse(randomUUID());
    const child = await this.openSession(
      {
        threadId: childThreadId,
        providerInstanceId: source.session.providerInstanceId,
        cwd: source.session.cwd,
        runtimeMode: source.session.runtimeMode,
        autoAcceptPermissions: source.session.autoAcceptPermissions,
        modelSelection: source.session.modelSelection,
      },
      result.sessionId,
    );
    this.queue.push(
      runtimeEvent(
        this.config,
        'thread.forked',
        { sourceThreadId: input.threadId, forkPoint: input.upToMessageId },
        { threadId: childThreadId },
      ),
    );
    return child;
  }

  /** Keeps native transcript I/O separate from starting the fork's writer process. */
  private async forkNativeSession(...args: Parameters<ClaudeSdk['forkSession']>) {
    return (await loadClaudeSdk()).forkSession(...args);
  }

  async rewindFiles(input: {
    threadId: ThreadId;
    userMessageId: string;
    dryRun: boolean;
  }): Promise<unknown> {
    const context = this.requireSession(input.threadId);
    const result = await context.queryRuntime.rewindFiles(input.userMessageId, {
      dryRun: input.dryRun,
    });
    if (!input.dryRun)
      this.queue.push(
        runtimeEvent(
          this.config,
          'claude.files.updated',
          { operation: 'rewind', userMessageId: input.userMessageId, result },
          { threadId: input.threadId },
        ),
      );
    return result;
  }

  async configure(input: {
    threadId: ThreadId;
    model?: string;
    permissionMode?: string;
    maxThinkingTokens?: number | null;
  }): Promise<void> {
    const context = this.requireSession(input.threadId);
    if (input.model !== undefined) {
      await context.queryRuntime.setModel(input.model);
      context.session = {
        ...context.session,
        modelSelection: {
          instanceId: this.config.instanceId,
          model: input.model,
        },
        updatedAt: now(),
      };
      this.queue.push(
        runtimeEvent(
          this.config,
          'session.state.changed',
          { modelSelection: context.session.modelSelection },
          { threadId: input.threadId },
        ),
      );
    }
    if (input.permissionMode !== undefined)
      await context.queryRuntime.setPermissionMode(input.permissionMode);
    if (input.maxThinkingTokens !== undefined)
      await context.queryRuntime.setMaxThinkingTokens(input.maxThinkingTokens);
  }

  async models(threadId: ThreadId): Promise<unknown> {
    return this.requireSession(threadId).queryRuntime.supportedModels();
  }
  async commands(threadId: ThreadId): Promise<ChatResource[]> {
    const context = this.requireSession(threadId);
    if (context.commands) return context.commands;
    const initial = claudeSkillResources(await context.queryRuntime.supportedCommands());
    // SDK initialization is a snapshot; streamed updates own the live catalog.
    return context.commands ?? initial;
  }
  async discoverSkills(
    signal: AbortSignal,
    input: ProviderSkillDiscoveryInput,
  ): Promise<ProviderDiscoveredSkill[]> {
    if (signal.aborted) throw signal.reason;
    const environment = providerEnvironment(this.config, this.environmentOverrides);
    const home = environment.HOME || homedir();
    const configuredDirectory = environment.CLAUDE_CONFIG_DIR;
    const configDirectory =
      configuredDirectory && isAbsolute(configuredDirectory)
        ? configuredDirectory
        : join(home, '.claude');
    const managedRoots =
      platform() === 'darwin'
        ? ['/Library/Application Support/ClaudeCode/.claude/skills']
        : platform() === 'win32'
          ? [join(process.env.ProgramData || 'C:\\ProgramData', 'ClaudeCode', '.claude', 'skills')]
          : ['/etc/claude-code/.claude/skills'];
    return scanProviderSkillRoots([
      ...(input.includeProject
        ? [
            { path: join(input.cwd, '.agents', 'skills'), scope: 'project' as const },
            { path: join(input.cwd, '.claude', 'skills'), scope: 'project' as const },
          ]
        : []),
      { path: join(home, '.agents', 'skills'), scope: 'personal' },
      { path: join(configDirectory, 'skills'), scope: 'personal' },
      {
        path: join(configDirectory, 'plugins', 'cache'),
        scope: 'plugin',
        sourceName: 'Claude plugin',
      },
      ...managedRoots.map((path) => ({ path, scope: 'managed' as const })),
    ]).map((skill) =>
      skill.path?.includes(`${join(configDirectory, 'skills', 'synced')}`)
        ? { ...skill, scope: 'builtin' as const, sourceName: 'claude.ai' }
        : skill,
    );
  }
  async agents(threadId: ThreadId): Promise<unknown> {
    return this.requireSession(threadId).queryRuntime.supportedAgents();
  }
  async reloadSkills(threadId: ThreadId): Promise<unknown> {
    return this.requireSession(threadId).queryRuntime.reloadSkills();
  }
  async mcpStatus(threadId: ThreadId): Promise<unknown> {
    return this.requireSession(threadId).queryRuntime.mcpServerStatus();
  }
  async contextUsage(threadId: ThreadId): Promise<unknown> {
    return this.requireSession(threadId).queryRuntime.getContextUsage();
  }

  async respondPermission(input: ApprovalResponseInput): Promise<void> {
    const context = this.requireSession(input.threadId);
    const resolve = context.pendingApprovals.get(input.requestId);
    if (!resolve)
      throw new HearthRuntimeError(
        'APPROVAL_NOT_FOUND',
        `Unknown Claude approval ${input.requestId}.`,
        false,
        'claude',
      );
    context.pendingApprovals.delete(input.requestId);
    resolve(input.decision);
    this.queue.push(
      runtimeEvent(
        this.config,
        'approval.resolved',
        { decision: input.decision },
        { threadId: input.threadId, requestId: input.requestId },
      ),
    );
  }

  async respondUserInput(input: UserInputResponse): Promise<void> {
    const context = this.requireSession(input.threadId);
    const resolve = context.pendingUserInputs.get(input.requestId);
    if (!resolve)
      throw new HearthRuntimeError(
        'USER_INPUT_NOT_FOUND',
        `Unknown Claude user input ${input.requestId}.`,
        false,
        'claude',
      );
    context.pendingUserInputs.delete(input.requestId);
    resolve(input.answers);
    this.queue.push(
      runtimeEvent(
        this.config,
        'userInput.resolved',
        { answers: input.answers },
        { threadId: input.threadId, requestId: input.requestId },
      ),
    );
  }

  async stopSession(threadId: ThreadId, emitExit = true): Promise<void> {
    this.chatPlugins?.forget(threadId);
    const context = this.sessions.get(threadId);
    if (!context) return;
    context.sendGeneration = (context.sendGeneration ?? 0) + 1;
    context.compaction?.reject(new Error('Claude session stopped during context compaction.'));
    context.compaction = undefined;
    context.promptQueue.close();
    context.queryRuntime.close();
    this.sessionMcp?.release(threadId);
    this.sessions.delete(threadId);
    if (emitExit)
      this.queue.push(
        runtimeEvent(this.config, 'session.exited', { reason: 'stopped' }, { threadId }),
      );
  }

  async dispose(): Promise<void> {
    await Promise.all([...this.sessions.keys()].map((threadId) => this.stopSession(threadId)));
    this.queue.close();
  }

  private async consume(context: ClaudeContext): Promise<void> {
    try {
      for await (const message of context.queryRuntime as AsyncIterable<any>)
        await this.handleMessage(context, message);
    } catch (error) {
      const failure = context.processObserver
        ? await context.processObserver.withDiagnostics(error)
        : error instanceof Error
          ? error
          : new Error(String(error));
      context.compaction?.reject(failure);
      context.compaction = undefined;
      this.queue.push(
        runtimeEvent(
          this.config,
          'runtime.error',
          { message: failure.message },
          {
            threadId: context.session.threadId,
            turnId: context.session.activeTurnId,
          },
        ),
      );
    } finally {
      if (this.sessions.get(context.session.threadId) !== context) return;
      const turnId = context.session.activeTurnId;
      if (turnId)
        this.queue.push(
          runtimeEvent(
            this.config,
            'turn.interrupted',
            {
              message: 'Claude query exited unexpectedly.',
              unexpectedExit: true,
            },
            { threadId: context.session.threadId, turnId },
          ),
        );
      for (const resolve of context.pendingApprovals.values()) resolve('cancel');
      for (const resolve of context.pendingUserInputs.values()) resolve({});
      context.pendingApprovals.clear();
      context.pendingUserInputs.clear();
      this.sessionMcp?.release(context.session.threadId);
      this.sessions.delete(context.session.threadId);
      this.queue.push(
        runtimeEvent(
          this.config,
          'session.exited',
          { reason: 'crashed' },
          { threadId: context.session.threadId },
        ),
      );
    }
  }

  private emitContextUsage(
    context: ClaudeContext,
    usedTokens: number,
    turnId?: TurnId,
    maxTokens = context.contextMaxTokens,
  ): void {
    context.contextUsedTokens = usedTokens;
    if (maxTokens) context.contextMaxTokens = maxTokens;
    this.queue.push(
      contextUsageEvent(
        this.config,
        'claude.usage.updated',
        { usedTokens, ...(maxTokens ? { maxTokens } : {}) },
        { threadId: context.session.threadId, turnId },
      ),
    );
  }

  private async calibrateContextUsage(
    context: ClaudeContext,
    result: Record<string, unknown>,
    turnId: TurnId,
  ): Promise<void> {
    let stats: Record<string, unknown> | undefined;
    try {
      stats = asRecord(await context.queryRuntime.getContextUsage());
    } catch {
      // Streaming counters remain authoritative when final SDK calibration is unavailable.
    }
    const resultUsage = asRecord(result.usage);
    const iterations = Array.isArray(resultUsage?.iterations) ? resultUsage.iterations : [];
    const lastIteration = iterations.length > 0 ? iterations[iterations.length - 1] : undefined;
    const usedTokens =
      readNonnegativeNumber(stats?.totalTokens ?? stats?.total_tokens) ??
      claudeTotalTokens(lastIteration) ??
      claudeTotalTokens(resultUsage) ??
      context.contextUsedTokens;
    const maxTokens =
      readPositiveNumber(stats?.maxTokens ?? stats?.max_tokens) ??
      claudeResultContextWindow(result) ??
      context.contextMaxTokens;
    if (usedTokens !== undefined) this.emitContextUsage(context, usedTokens, turnId, maxTokens);
  }

  /** Shares content reconciliation without mixing parent and child native message state. */
  private prepareContent(
    context: ClaudeContext,
    record: Record<string, unknown>,
    turnId: TurnId | undefined,
    agentId?: string,
  ): Map<number, ProviderRuntimeEvent[]> {
    if (context.contentTurnId !== context.session.activeTurnId) {
      context.contentTurnId = context.session.activeTurnId;
      for (const key of context.contentStreams?.keys() ?? [])
        if (!key || !context.taskAgentRuns?.get(key)?.active) context.contentStreams?.delete(key);
    }
    const streams = (context.contentStreams ??= new Map());
    const key = agentId ?? '';
    let stream = streams.get(key);
    if (!stream) {
      stream = new ClaudeContentStream();
      streams.set(key, stream);
    }
    const snapshots = new Map<number, ProviderRuntimeEvent[]>();
    for (const { type, itemId, snapshotIndex, ...payload } of stream.consume(record)) {
      if (!agentId && payload.stream === 'assistant' && payload.delta.trim())
        context.assistantTextTurnId = turnId;
      const event = runtimeEvent(this.config, type, payload, {
        threadId: context.session.threadId,
        turnId,
        itemId,
        ...(agentId ? { agentId, agentRunId: context.taskAgentRuns?.get(agentId)?.runId } : {}),
      });
      // Snapshot-only responses may interleave text and tools. Defer those text
      // events to the matching content entry so ordinal assignment keeps that order.
      if (snapshotIndex !== undefined) {
        const events = snapshots.get(snapshotIndex) ?? [];
        events.push(event);
        snapshots.set(snapshotIndex, events);
      } else this.queue.push(event);
    }
    return snapshots;
  }

  /** Routes one Claude sidechain frame into the owning Provider child timeline. */
  private handleSidechainMessage(
    context: ClaudeContext,
    record: Record<string, unknown>,
    agentId: string,
  ): void {
    if (context.hiddenToolIds?.has(agentId)) return;
    // A declared task owns its sidechain. Older CLIs may omit task declarations,
    // but still must provide an Agent/Task tool call as ownership evidence.
    const declared = context.taskToolAliases?.has(agentId) || context.taskAgentRuns?.has(agentId);
    const ownerTool = context.activeTools.get(agentId)?.toolName.toLowerCase();
    if (
      context.rejectedTaskTools?.has(agentId) ||
      (!declared && !['agent', 'task'].includes(ownerTool ?? ''))
    )
      return;
    const toolUseId = agentId;
    agentId = context.taskToolAliases?.get(agentId) ?? agentId;
    const type = readString(record, 'type');
    const runs = (context.taskAgentRuns ??= new Map());
    if (!runs.has(agentId))
      runs.set(agentId, { turnId: context.session.activeTurnId, runId: agentId, active: true });
    const run = runs.get(agentId);
    // Retired aliases still identify the conversation, but cannot write into its current run.
    if (run?.toolUseId && run.toolUseId !== toolUseId) return;
    const turnId =
      run?.turnId ?? context.session.activeTurnId ?? TurnIdSchema.parse(`agent:${agentId}`);
    const refs = {
      threadId: context.session.threadId,
      turnId,
      agentId,
      agentRunId: run?.runId,
      parentAgentId: run?.parentAgentId,
    };
    const contentEvents = this.prepareContent(context, record, turnId, agentId);
    if (type === 'stream_event') {
      const event = asRecord(record.event) ?? {};
      const eventType = readString(event, 'type');
      const block = asRecord(event.content_block);
      if (eventType === 'content_block_start' && block?.type === 'tool_use') {
        const itemId = readString(block, 'id');
        const toolName = readString(block, 'name') ?? 'Tool';
        if (itemId)
          context.activeTools.set(itemId, { toolName, input: block.input, ownerAgentId: agentId });
        this.queue.push(
          toolActivityEvent(
            this.config,
            'item.started',
            {
              toolName,
              ...(itemId ? { toolCallId: itemId } : {}),
              itemType: toolItemType(toolName),
              ...toolPresentation(toolName, block.input),
              status: 'inProgress',
              data: { item: block },
            },
            { ...refs, itemId },
          ),
        );
      }
      return;
    }

    const messageBody = asRecord(record.message);
    const content = Array.isArray(messageBody?.content) ? messageBody.content : [];
    if (type === 'assistant') {
      const progress: string[] = [];
      for (const [index, value] of content.entries()) {
        for (const event of contentEvents.get(index) ?? []) this.queue.push(event);
        const item = asRecord(value);
        const text = item?.type === 'text' ? readString(item, 'text') : undefined;
        if (text?.trim()) progress.push(text.trim());
        if (item?.type === 'tool_use') {
          const itemId = readString(item, 'id');
          const toolName = readString(item, 'name') ?? 'Tool';
          if (itemId)
            context.activeTools.set(itemId, { toolName, input: item.input, ownerAgentId: agentId });
          this.queue.push(
            toolActivityEvent(
              this.config,
              'item.started',
              {
                toolName,
                ...(itemId ? { toolCallId: itemId } : {}),
                itemType: toolItemType(toolName),
                ...toolPresentation(toolName, item.input),
                status: 'inProgress',
                data: { item },
              },
              { ...refs, itemId },
            ),
          );
        }
      }
      if (progress.length > 0)
        this.queue.push(
          toolActivityEvent(
            this.config,
            'item.updated',
            {
              toolName: 'agent',
              toolCallId: toolUseId,
              itemType: 'subagent',
              action: 'tool',
              outputDelta: `${progress.join('\n\n')}\n`,
              status: 'inProgress',
              data: { agentId },
            },
            {
              threadId: context.session.threadId,
              turnId,
              itemId: toolUseId,
              ...(run?.parentAgentId
                ? {
                    agentId: run.parentAgentId,
                    agentRunId: runs.get(run.parentAgentId)?.runId,
                  }
                : {}),
            },
          ),
        );
      return;
    }

    if (type !== 'user') return;
    for (const value of content) {
      const item = asRecord(value);
      if (item?.type !== 'tool_result') continue;
      const itemId = readString(item, 'tool_use_id');
      const activeTool = itemId ? context.activeTools.get(itemId) : undefined;
      const toolName = activeTool?.toolName ?? readString(item, 'tool_name') ?? 'Tool';
      this.queue.push(
        toolActivityEvent(
          this.config,
          'item.completed',
          {
            toolName,
            ...(itemId ? { toolCallId: itemId } : {}),
            itemType: toolItemType(toolName),
            ...toolPresentation(toolName, activeTool?.input),
            input: activeTool?.input,
            status: item?.is_error === true ? 'failed' : 'completed',
            ...toolResultDetail(item),
            data: { item },
          },
          { ...refs, itemId },
        ),
      );
      if (itemId) context.activeTools.delete(itemId);
    }
  }

  private async handleMessage(context: ClaudeContext, message: unknown): Promise<void> {
    const record = asRecord(message) ?? {};
    const type = readString(record, 'type');
    const parentToolUseId = readString(record, 'parent_tool_use_id');
    if (parentToolUseId) {
      this.handleSidechainMessage(context, record, parentToolUseId);
      return;
    }
    const subtype = readString(record, 'subtype');
    const kind = subtype ?? type;
    // Main-session init also brackets provider-triggered work after the last user turn.
    if (
      type === 'system' &&
      subtype === 'init' &&
      !context.session.activeTurnId &&
      !context.compaction
    ) {
      const autonomousTurnId = TurnIdSchema.parse(id());
      context.pendingResult = undefined;
      context.nativeRunningTurnId = autonomousTurnId;
      context.session = {
        ...context.session,
        activeTurnId: autonomousTurnId,
        status: 'running',
        updatedAt: now(),
      };
      this.queue.push(
        runtimeEvent(
          this.config,
          'turn.started',
          {},
          {
            threadId: context.session.threadId,
            turnId: autonomousTurnId,
          },
        ),
      );
    }
    const turnId = context.session.activeTurnId;
    if (type === 'system' && subtype === 'session_state_changed') {
      context.sessionStateSupported = true;
      if (record.state === 'running' || record.state === 'requires_action')
        context.nativeRunningTurnId = turnId;
      if (
        record.state === 'idle' &&
        turnId &&
        (context.pendingResult || context.nativeRunningTurnId === turnId)
      ) {
        // An authoritative idle also closes tasks whose individual terminal edge was lost.
        // Idle records cessation without inventing a successful child result.
        for (const [agentId, run] of context.taskAgentRuns ?? []) {
          if (!run.active || run.turnId !== turnId) continue;
          run.active = false;
          this.queue.push(
            runtimeEvent(
              this.config,
              'agent.updated',
              { status: 'idle' },
              {
                threadId: context.session.threadId,
                turnId,
                agentId,
                agentRunId: run.runId,
              },
            ),
          );
        }
        context.backgroundTasks = [];
        await this.completeTurn(context, context.pendingResult ?? {});
      }
      return;
    }
    if (type === 'system' && subtype === 'background_tasks_changed') {
      // This is a process-scoped replacement set, independent of the task edge stream.
      context.backgroundTasks = (Array.isArray(record.tasks) ? record.tasks : []).flatMap(
        (value) => {
          const task = asRecord(value);
          return task &&
            (task.task_type === 'local_agent' || task.task_type === 'local_workflow') &&
            typeof task.task_id === 'string'
            ? [task.task_id]
            : [];
        },
      );
      await this.completeLegacyTurnIfIdle(context);
      return;
    }
    if (type === 'system' && subtype === 'init') {
      this.queue.push(
        runtimeEvent(
          this.config,
          'thread.metadata.updated',
          { modelId: record?.model, title: record?.session_title },
          { threadId: context.session.threadId },
        ),
      );
    }
    if (type === 'system' && subtype === 'status' && record.status === 'compacting') {
      if (!context.compaction && !context.compactionEventOpen) {
        context.compactionEventOpen = true;
        this.queue.push(
          runtimeEvent(
            this.config,
            'context.compaction.started',
            { trigger: 'auto' },
            { threadId: context.session.threadId, turnId },
          ),
        );
      }
    }
    if (type === 'system' && subtype === 'status' && record.compact_result === 'failed') {
      const compactError =
        readString(record, 'compact_error') ??
        readString(asRecord(record.compact_error), 'message') ??
        'Claude context compaction failed.';
      if (context.compaction) {
        context.compaction.reject(new Error(compactError));
        context.compaction = undefined;
      } else if (context.compactionEventOpen) {
        this.queue.push(
          runtimeEvent(
            this.config,
            'context.compaction.failed',
            { trigger: 'auto', message: compactError },
            { threadId: context.session.threadId, turnId },
          ),
        );
      }
      context.compactionEventOpen = false;
    }
    if (type === 'system' && subtype === 'compact_boundary') {
      const postTokens = readNonnegativeNumber(asRecord(record.compact_metadata)?.post_tokens);
      context.requestInputTokens = undefined;
      context.requestOutputTokens = undefined;
      if (postTokens !== undefined) this.emitContextUsage(context, postTokens, turnId);
      if (context.compaction) {
        context.compaction.resolve();
        context.compaction = undefined;
      } else {
        context.compactionEventOpen = false;
        this.queue.push(
          runtimeEvent(
            this.config,
            'context.compaction.completed',
            { trigger: 'auto' },
            { threadId: context.session.threadId, turnId },
          ),
        );
      }
    }
    const contentEvents =
      type === 'stream_event' || type === 'assistant'
        ? this.prepareContent(context, record, turnId)
        : new Map<number, ProviderRuntimeEvent[]>();
    if (type === 'stream_event') {
      const event = asRecord(record.event) ?? {};
      const block = asRecord(event.content_block);
      if (event.type === 'content_block_start' && block?.type === 'tool_use') {
        const itemId = readString(block, 'id');
        const toolName = readString(block, 'name') ?? 'Tool';
        if (itemId && toolName === 'ExitPlanMode') {
          (context.planToolIds ??= new Set()).add(itemId);
        } else if (itemId) {
          // Reserve the tool's chronological position before later text blocks arrive.
          const existing = context.activeTools.has(itemId);
          context.activeTools.set(itemId, { toolName, input: block.input });
          this.queue.push(
            toolActivityEvent(
              this.config,
              existing ? 'item.updated' : 'item.started',
              {
                toolName,
                toolCallId: itemId,
                itemType: toolItemType(toolName),
                ...toolPresentation(toolName, block.input),
                status: 'inProgress',
                data: { item: block },
              },
              { threadId: context.session.threadId, turnId, itemId },
            ),
          );
        }
      }
      if (event?.type === 'message_start') {
        const usage = asRecord(asRecord(event.message)?.usage);
        context.requestInputTokens = claudeInputTokens(usage);
        context.requestOutputTokens = claudeOutputTokens(usage) ?? 0;
        if (context.requestInputTokens !== undefined)
          this.emitContextUsage(
            context,
            context.requestInputTokens + context.requestOutputTokens,
            turnId,
          );
      }
      if (readString(event, 'type') === 'message_delta') {
        const outputTokens = claudeOutputTokens(asRecord(event.usage));
        if (outputTokens !== undefined) context.requestOutputTokens = outputTokens;
        if (context.requestInputTokens !== undefined)
          this.emitContextUsage(
            context,
            context.requestInputTokens + (context.requestOutputTokens ?? 0),
            turnId,
          );
      }
    } else if (type === 'assistant') {
      const messageBody = asRecord(record?.message);
      const content = Array.isArray(messageBody?.content) ? messageBody.content : [];
      if (messageBody?.usage) {
        context.requestInputTokens = claudeInputTokens(messageBody.usage);
        context.requestOutputTokens = claudeOutputTokens(messageBody.usage);
        const usedTokens = claudeTotalTokens(messageBody.usage);
        if (usedTokens !== undefined) this.emitContextUsage(context, usedTokens, turnId);
      }
      for (const [index, block] of content.entries()) {
        for (const event of contentEvents.get(index) ?? []) this.queue.push(event);
        const item = asRecord(block);
        if (item?.type === 'tool_use') {
          const itemId = readString(item, 'id');
          const toolName = readString(item, 'name') ?? 'Tool';
          const input = item?.input;
          if (toolName === 'ExitPlanMode') {
            if (itemId) (context.planToolIds ??= new Set()).add(itemId);
            const plan = readString(asRecord(input), 'plan');
            if (plan?.trim()) {
              context.assistantTextTurnId = turnId;
              this.queue.push(
                runtimeEvent(
                  this.config,
                  'plan.completed',
                  { delta: plan.trim(), blockId: itemId ?? 'proposed-plan' },
                  { threadId: context.session.threadId, turnId, itemId },
                ),
              );
            }
            continue;
          }
          const existing = itemId ? context.activeTools.has(itemId) : false;
          if (itemId) context.activeTools.set(itemId, { toolName, input });
          this.queue.push(
            toolActivityEvent(
              this.config,
              existing ? 'item.updated' : 'item.started',
              {
                toolName,
                toolCallId: itemId,
                itemType: toolItemType(toolName),
                ...toolPresentation(toolName, input),
                status: 'inProgress',
                data: { item },
              },
              {
                threadId: context.session.threadId,
                turnId,
                itemId,
              },
            ),
          );
        }
      }
      const uuid = readString(record, 'uuid');
      if (uuid && context.session.resumeCursor?.provider === 'claude') {
        const resumeCursor = {
          ...context.session.resumeCursor,
          resumeSessionAt: uuid,
        };
        context.session = { ...context.session, resumeCursor };
        this.queue.push(
          runtimeEvent(
            this.config,
            'session.state.changed',
            { resumeCursor },
            {
              threadId: context.session.threadId,
              turnId,
              providerRefs: {
                sessionId: resumeCursor.sessionId,
                messageId: uuid,
              },
            },
          ),
        );
      }
    } else if (type === 'user') {
      const messageBody = asRecord(record?.message);
      const content = Array.isArray(messageBody?.content) ? messageBody.content : [];
      for (const block of content) {
        const item = asRecord(block);
        if (item?.type === 'tool_result') {
          const itemId = readString(item, 'tool_use_id');
          if (itemId && context.planToolIds?.has(itemId)) continue;
          const activeTool = itemId ? context.activeTools.get(itemId) : undefined;
          const toolName = activeTool?.toolName ?? 'Tool';
          this.queue.push(
            toolActivityEvent(
              this.config,
              'item.completed',
              {
                toolName,
                ...(itemId ? { toolCallId: itemId } : {}),
                itemType: toolItemType(toolName),
                ...toolPresentation(toolName, activeTool?.input),
                input: activeTool?.input,
                status: item?.is_error === true ? 'failed' : 'completed',
                ...toolResultDetail(item),
                data: { item },
              },
              {
                threadId: context.session.threadId,
                turnId,
                itemId,
              },
            ),
          );
          const update = claudeTaskListUpdate(
            toolName,
            activeTool?.input,
            record.tool_use_result,
            item?.is_error === true,
          );
          if (update && itemId) {
            this.queue.push(
              runtimeEvent(
                this.config,
                'claude.todo.updated',
                {
                  update,
                  sourceToolCallId: itemId,
                },
                { threadId: context.session.threadId, turnId },
              ),
            );
          }
          if (itemId) context.activeTools.delete(itemId);
        }
      }
    } else if (
      kind === 'tool_progress' ||
      kind === 'task_started' ||
      kind === 'task_updated' ||
      kind === 'task_progress' ||
      kind === 'task_notification'
    ) {
      if (kind === 'tool_progress') {
        const itemId = readString(record, 'tool_use_id');
        const activeTool = itemId ? context.activeTools.get(itemId) : undefined;
        const toolName = activeTool?.toolName ?? readString(record, 'tool_name') ?? 'Tool';
        this.queue.push(
          toolActivityEvent(
            this.config,
            'item.updated',
            {
              toolName,
              ...(itemId ? { toolCallId: itemId } : {}),
              itemType: toolItemType(toolName),
              ...toolPresentation(toolName, activeTool?.input),
              input: activeTool?.input,
              status: 'inProgress',
              ...(readString(record, 'summary') ? { detail: readString(record, 'summary') } : {}),
              data: { message: record },
            },
            {
              threadId: context.session.threadId,
              turnId,
              itemId,
            },
          ),
        );
      }
      if (kind !== 'tool_progress') {
        const taskId = readString(record, 'task_id');
        const announcedToolId = readString(record, 'tool_use_id');
        const taskType = readString(record, 'task_type');
        // Hidden maintenance work must not create transcript rows through later task edges or aliases.
        if (kind === 'task_started' && record.skip_transcript === true) {
          if (taskId) (context.hiddenTaskIds ??= new Set()).add(taskId);
          if (announcedToolId) (context.hiddenToolIds ??= new Set()).add(announcedToolId);
          return;
        }
        if (
          (taskId && context.hiddenTaskIds?.has(taskId)) ||
          (announcedToolId && context.hiddenToolIds?.has(announcedToolId))
        )
          return;
        const existingTaskId = taskId ? context.taskAgentIds.get(taskId) : undefined;
        const declared =
          kind === 'task_started' &&
          Boolean(announcedToolId) &&
          (taskType === 'local_agent' ||
            taskType === 'local_workflow' ||
            (!taskType && Boolean(readString(record, 'subagent_type'))));
        if (kind === 'task_started' && !declared && announcedToolId)
          (context.rejectedTaskTools ??= new Set()).add(announcedToolId);
        if (declared && taskId && announcedToolId) {
          const canonicalId = existingTaskId ?? announcedToolId;
          context.taskAgentIds.set(taskId, canonicalId);
          (context.taskToolAliases ??= new Map()).set(announcedToolId, canonicalId);
        }
        const toolCallId =
          (taskId ? context.taskAgentIds.get(taskId) : undefined) ??
          (declared || (announcedToolId && context.taskAgentRuns?.has(announcedToolId))
            ? announcedToolId
            : undefined);
        if (!toolCallId) return;
        const runs = (context.taskAgentRuns ??= new Map());
        if (kind === 'task_started') {
          runs.set(toolCallId, {
            turnId,
            runId:
              !existingTaskId && runs.get(toolCallId)?.active ? runs.get(toolCallId)!.runId : id(),
            active: true,
            toolUseId: announcedToolId ?? runs.get(toolCallId)?.toolUseId,
            parentAgentId:
              (announcedToolId
                ? context.activeTools.get(announcedToolId)?.ownerAgentId
                : undefined) ?? runs.get(toolCallId)?.parentAgentId,
          });
          context.contentStreams?.delete(toolCallId);
        }
        const run = runs.get(toolCallId);
        if (
          kind !== 'task_started' &&
          announcedToolId &&
          run?.toolUseId &&
          announcedToolId !== run.toolUseId
        )
          return;
        const taskTurnId = run?.turnId ?? turnId;
        const patch = asRecord(record.patch);
        const nativeStatus = readString(patch, 'status') ?? readString(record, 'status');
        const status =
          nativeStatus === 'failed'
            ? 'failed'
            : nativeStatus === 'stopped' || nativeStatus === 'killed'
              ? 'stopped'
              : nativeStatus === 'completed'
                ? 'completed'
                : 'inProgress';
        if (run && status !== 'inProgress') run.active = false;
        const description = readString(record, 'description') ?? readString(patch, 'description');
        const summary = readString(record, 'summary');
        const subagentType = readString(record, 'subagent_type');
        const prompt = readString(record, 'prompt');
        const agentEventType =
          kind === 'task_started'
            ? 'agent.started'
            : status === 'completed'
              ? 'agent.completed'
              : status === 'failed'
                ? 'agent.failed'
                : status === 'stopped'
                  ? 'agent.canceled'
                  : 'agent.updated';
        this.queue.push(
          runtimeEvent(
            this.config,
            agentEventType,
            {
              status,
              ...(description ? { description, title: description } : {}),
              ...(prompt ? { prompt } : {}),
              ...(summary ? { summary } : {}),
              ...(subagentType ? { subagentType, subtitle: subagentType } : {}),
              ...(record.usage && typeof record.usage === 'object' ? { usage: record.usage } : {}),
            },
            {
              threadId: context.session.threadId,
              turnId: taskTurnId,
              agentId: toolCallId,
              agentRunId: run?.runId,
              parentAgentId: run?.parentAgentId,
              itemId: toolCallId,
            },
          ),
        );
        this.queue.push(
          toolActivityEvent(
            this.config,
            status === 'inProgress'
              ? kind === 'task_started'
                ? 'item.started'
                : 'item.updated'
              : 'item.completed',
            {
              toolName: 'agent',
              toolCallId: run?.toolUseId ?? announcedToolId ?? toolCallId,
              itemType: 'subagent',
              action: 'tool',
              ...(description ? { title: description } : {}),
              ...(summary ? { outputDelta: `${summary}\n` } : {}),
              status,
              data: {
                agentId: toolCallId,
                ...(taskId ? { taskId } : {}),
                ...(description ? { description } : {}),
                ...(subagentType ? { subagentType } : {}),
                ...(record.usage && typeof record.usage === 'object'
                  ? { usage: record.usage }
                  : {}),
              },
            },
            {
              threadId: context.session.threadId,
              turnId: taskTurnId,
              itemId: run?.toolUseId ?? announcedToolId ?? toolCallId,
              ...(run?.parentAgentId
                ? { agentId: run.parentAgentId, agentRunId: runs.get(run.parentAgentId)?.runId }
                : {}),
            },
          ),
        );
      }
    } else if (kind === 'hook_started' || kind === 'hook_progress' || kind === 'hook_response') {
      this.queue.push(
        runtimeEvent(
          this.config,
          'claude.hook.updated',
          { message: record },
          { threadId: context.session.threadId, turnId },
        ),
      );
    } else if (kind === 'informational' && record.level === 'warning') {
      const message = readString(record, 'content');
      if (message)
        this.queue.push(
          runtimeEvent(
            this.config,
            'runtime.warning',
            { message },
            { threadId: context.session.threadId, turnId },
          ),
        );
    } else if (kind === 'files_persisted') {
      this.queue.push(
        runtimeEvent(
          this.config,
          'claude.files.updated',
          { message: record },
          { threadId: context.session.threadId, turnId },
        ),
      );
    } else if (kind === 'usage') {
      const usedTokens = claudeTotalTokens(record.usage ?? record);
      if (usedTokens !== undefined) this.emitContextUsage(context, usedTokens, turnId);
    } else if (kind === 'commands_changed') {
      if (Array.isArray(record.commands))
        context.commands = claudeSkillResources(record.commands as SlashCommand[]);
      this.queue.push(
        runtimeEvent(
          this.config,
          'claude.commands.changed',
          { message: record },
          { threadId: context.session.threadId },
        ),
      );
    } else if (kind === 'permission_denial') {
      this.queue.push(
        runtimeEvent(
          this.config,
          'claude.permission.denied',
          { message: record },
          { threadId: context.session.threadId, turnId },
        ),
      );
    } else if (type === 'result' && context.compaction && record?.is_error === true) {
      context.compaction.reject(
        new Error(readString(record, 'result') ?? 'Claude context compaction failed.'),
      );
      context.compaction = undefined;
    } else if (type === 'result' && turnId) {
      const resultText = readString(record, 'result')?.trim();
      if (
        record.is_error !== true &&
        readNonnegativeNumber(asRecord(record.usage)?.output_tokens) === 0 &&
        resultText &&
        context.assistantTextTurnId !== turnId
      ) {
        // Some native commands return text only in their result envelope.
        context.assistantTextTurnId = turnId;
        this.queue.push(
          runtimeEvent(
            this.config,
            'content.completed',
            { stream: 'assistant', delta: resultText, blockId: `command-result:${turnId}` },
            { threadId: context.session.threadId, turnId, itemId: readString(record, 'uuid') },
          ),
        );
      }
      context.pendingResult = record;
      if (record.is_error === true) await this.completeTurn(context, record);
      else await this.completeLegacyTurnIfIdle(context);
    }
    if (kind === 'task_notification' || kind === 'task_updated')
      await this.completeLegacyTurnIfIdle(context);
  }

  /** Older CLIs have no authoritative idle signal; retain the Turn while known children run. */
  private async completeLegacyTurnIfIdle(context: ClaudeContext): Promise<void> {
    if (context.sessionStateSupported || !context.pendingResult) return;
    const busy =
      context.backgroundTasks !== undefined
        ? context.backgroundTasks.length > 0
        : [...(context.taskAgentRuns?.values() ?? [])].some(
            (run) => run.active && run.turnId === context.session.activeTurnId,
          );
    if (!busy) await this.completeTurn(context, context.pendingResult);
  }

  /** Releases the parent identity only when the native execution is actually over. */
  private async completeTurn(
    context: ClaudeContext,
    record: Record<string, unknown>,
  ): Promise<void> {
    const turnId = context.session.activeTurnId;
    if (!turnId) return;
    context.pendingResult = undefined;
    context.nativeRunningTurnId = undefined;
    const failed = record?.is_error === true;
    await this.calibrateContextUsage(context, record, turnId);
    if (Array.isArray(record?.permission_denials) && record.permission_denials.length > 0) {
      this.queue.push(
        runtimeEvent(
          this.config,
          'claude.permission.denied',
          { denials: record.permission_denials },
          { threadId: context.session.threadId, turnId },
        ),
      );
    }
    const cursor =
      context.session.resumeCursor?.provider === 'claude'
        ? context.session.resumeCursor
        : undefined;
    this.queue.push(
      runtimeEvent(
        this.config,
        failed ? 'turn.failed' : 'turn.completed',
        failed ? { message: readString(record, 'result') ?? 'Claude turn failed.' } : {},
        {
          threadId: context.session.threadId,
          turnId,
          ...(cursor
            ? {
                providerRefs: {
                  sessionId: cursor.sessionId,
                  ...(cursor.resumeSessionAt ? { messageId: cursor.resumeSessionAt } : {}),
                },
              }
            : {}),
        },
      ),
    );
    context.session = {
      ...context.session,
      status: failed ? 'error' : 'ready',
      activeTurnId: undefined,
      updatedAt: now(),
    };
  }

  private handlePermission(
    threadId: ThreadId,
    toolName: string,
    toolInput: Record<string, unknown>,
    options: {
      signal: AbortSignal;
      toolUseID?: string;
      suggestions?: PermissionUpdate[];
    },
    approvals: Map<string, DecisionResolver>,
    userInputs: Map<string, DecisionResolver>,
  ): Promise<unknown> {
    const requestId = id();
    if (toolName === 'ExitPlanMode') {
      const context = this.requireSession(threadId);
      if (options.toolUseID) (context.planToolIds ??= new Set()).add(options.toolUseID);
      const plan = readString(asRecord(toolInput), 'plan');
      if (plan?.trim()) {
        context.assistantTextTurnId = context.session.activeTurnId;
        this.queue.push(
          runtimeEvent(
            this.config,
            'plan.completed',
            { delta: plan.trim(), blockId: options.toolUseID ?? 'proposed-plan' },
            { threadId, turnId: context.session.activeTurnId, itemId: options.toolUseID },
          ),
        );
      }
      return Promise.resolve({
        behavior: 'deny',
        message:
          'The proposed plan was captured. Stop and wait for user feedback or a later explicit implementation request.',
      });
    }
    if (toolName === 'AskUserQuestion') {
      this.queue.push(
        runtimeEvent(
          this.config,
          'userInput.requested',
          { toolName, input: toolInput },
          { threadId, requestId, itemId: options.toolUseID },
        ),
      );
      return new Promise((resolve) => {
        userInputs.set(requestId, (answers) =>
          resolve({
            behavior: 'allow',
            updatedInput: { ...toolInput, answers },
          }),
        );
        options.signal.addEventListener(
          'abort',
          () => {
            userInputs.delete(requestId);
            this.queue.push(
              runtimeEvent(
                this.config,
                'userInput.resolved',
                { cancelled: true },
                { threadId, requestId },
              ),
            );
            resolve({ behavior: 'deny', message: 'Cancelled.' });
          },
          { once: true },
        );
      });
    }
    const context = this.requireSession(threadId);
    if (context.session.runtimeMode === 'claude-bypass')
      return Promise.resolve({ behavior: 'allow', updatedInput: toolInput });
    this.queue.push(
      runtimeEvent(
        this.config,
        'approval.requested',
        {
          toolName,
          input: toolInput,
          options: options.suggestions?.length
            ? ['accept', 'acceptForSession', 'decline']
            : ['accept', 'decline'],
        },
        { threadId, turnId: context.session.activeTurnId, requestId, itemId: options.toolUseID },
      ),
    );
    return new Promise((resolve) => {
      approvals.set(requestId, (decision) => {
        if (decision === 'acceptForSession') {
          const updatedPermissions = options.suggestions?.map((suggestion) => ({
            ...suggestion,
            destination: 'session' as const,
          }));
          if (!updatedPermissions?.length) {
            this.queue.push(
              runtimeEvent(
                this.config,
                'runtime.warning',
                {
                  message:
                    'Claude did not provide a session permission update; this approval applies once.',
                  operation: 'claude.permission.acceptForSession',
                },
                { threadId, itemId: options.toolUseID },
              ),
            );
          }
          resolve({
            behavior: 'allow',
            updatedInput: toolInput,
            ...(updatedPermissions?.length ? { updatedPermissions } : {}),
          });
          return;
        }
        resolve(
          decision === 'accept'
            ? { behavior: 'allow', updatedInput: toolInput }
            : { behavior: 'deny', message: 'User denied tool execution.' },
        );
      });
      options.signal.addEventListener(
        'abort',
        () => {
          approvals.delete(requestId);
          this.queue.push(
            runtimeEvent(
              this.config,
              'approval.resolved',
              { decision: 'cancel' },
              { threadId, requestId },
            ),
          );
          resolve({ behavior: 'deny', message: 'Cancelled.' });
        },
        { once: true },
      );
    });
  }

  private requireSession(threadId: ThreadId): ClaudeContext {
    const context = this.sessions.get(threadId);
    if (!context)
      throw new HearthRuntimeError(
        'SESSION_NOT_FOUND',
        `No Claude session for ${threadId}.`,
        false,
        'claude',
      );
    return context;
  }
}

/** Converts Claude tool-result content into a compact Activity detail. */
function toolResultDetail(item: Record<string, unknown>): { detail?: string } {
  if (typeof item.content === 'string')
    return item.content.trim() ? { detail: item.content.trim() } : {};
  const content = Array.isArray(item.content) ? item.content : [];
  const detail = content
    .flatMap((entry) => {
      const block = asRecord(entry);
      return typeof block?.text === 'string' ? [block.text] : [];
    })
    .join('\n')
    .trim();
  return detail ? { detail } : {};
}

/**
 * Claude appends a background agent's completion to the transcript as a plain-string `user`-role
 * message so the model can react to it. It is a status update the CLI generated, not text the
 * human actually typed, so history replay must route it to the matching Agent tool activity
 * instead of rendering it as a chat bubble.
 */
function parseTaskNotificationText(
  text: string,
): { toolUseId?: string; status?: string; summary?: string; result?: string } | undefined {
  const trimmed = text.trim();
  if (!trimmed.startsWith('<task-notification>') || !trimmed.endsWith('</task-notification>'))
    return undefined;
  const tag = (name: string) =>
    trimmed.match(new RegExp(`<${name}>([\\s\\S]*?)</${name}>`))?.[1]?.trim() || undefined;
  return {
    toolUseId: tag('tool-use-id'),
    status: tag('status'),
    summary: tag('summary'),
    result: tag('result'),
  };
}
