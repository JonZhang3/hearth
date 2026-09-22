import { randomUUID } from 'node:crypto';
import {
  forkSession,
  getSessionMessages,
  listSessions,
  query,
} from '@anthropic-ai/claude-agent-sdk';
import type { PermissionUpdate } from '@anthropic-ai/claude-agent-sdk';
import type {
  ApprovalResponseInput,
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
  ProviderAdapter,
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
  contentDeltaEvent,
  id,
  makeEventQueue,
  now,
  providerEnvironment,
  readString,
  runCommand,
  runCommandResult,
  runtimeEvent,
  toolActivityEvent,
  toolItemType,
  toolPresentation,
} from './shared';
import type { CommandResult } from './shared';
import { inspectNativeSessionProcess } from './native-session-access.ts';

type DecisionResolver = (value: unknown) => void;
type ClaudeHistoryReader = typeof getSessionMessages;
interface ClaudeContext {
  planToolIds?: Set<string>;
  streamingMessageId?: string;
  session: ProviderSession;
  promptQueue: AsyncQueue<unknown>;
  queryRuntime: any;
  pendingApprovals: Map<string, DecisionResolver>;
  pendingUserInputs: Map<string, DecisionResolver>;
  activeTools: Map<string, { toolName: string; input: unknown }>;
  consumeTask: Promise<void>;
}

// REASONING_EFFORT_OFF isn't a real Claude Agent SDK `EffortLevel` — it's synthesized here so the
// composer can offer "no extended thinking" as a normal step; openSession() maps it to
// `thinking:{type:'disabled'}` instead of the (invalid) `effort:'off'`.
const CLAUDE_REASONING_EFFORTS = [
  REASONING_EFFORT_OFF,
  'low',
  'medium',
  'high',
  'xhigh',
  'max',
] as const;
const CLAUDE_REASONING_MODELS = [
  ['claude-fable-5', 'Claude Fable 5'],
  ['claude-opus-5', 'Claude Opus 5'],
  ['claude-opus-4-8', 'Claude Opus 4.8'],
  ['claude-opus-4-7', 'Claude Opus 4.7'],
  ['claude-opus-4-6', 'Claude Opus 4.6'],
  ['claude-opus-4-5', 'Claude Opus 4.5'],
  ['claude-sonnet-5', 'Claude Sonnet 5'],
  ['claude-sonnet-4-6', 'Claude Sonnet 4.6'],
] as const;
const CLAUDE_MODELS: readonly ProviderModel[] = [
  ...CLAUDE_REASONING_MODELS.map(([modelId, name]): ProviderModel => ({
    id: modelId,
    name,
    provider: 'anthropic',
    reasoning: true,
    isDefault: modelId === 'claude-sonnet-5',
    reasoningEfforts: [...CLAUDE_REASONING_EFFORTS],
    defaultReasoningEffort: 'medium',
    // Adaptive thinking is gated to specific newer models (SDK docs: "Opus 4.6+") with no
    // reliable static mapping from this hardcoded ID list — left false here and populated from
    // live SDK discovery in mergeModelCatalog instead, which is the real source of truth.
    supportsAutoReasoning: false,
    serviceTiers: [],
    availability: 'unknown',
  })),
  {
    id: 'claude-haiku-4-5',
    name: 'Claude Haiku 4.5',
    provider: 'anthropic',
    reasoning: false,
    isDefault: false,
    reasoningEfforts: [],
    supportsAutoReasoning: false,
    serviceTiers: [],
    availability: 'unknown',
  },
];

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

export class ClaudeAdapter implements ProviderAdapter {
  readonly kind = 'claude' as const;
  readonly capabilities: ProviderCapabilities = {
    provider: 'claude',
    resume: true,
    features: [
      'turn.steer',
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
    private readonly historyReader: ClaudeHistoryReader = getSessionMessages,
  ) {}

  /** Lists top-level sessions scoped by the SDK to the selected Workspace directory. */
  async listHistory(cwd: string): Promise<NativeHistorySession[]> {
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
    const rows = await this.historyReader(session.nativeSessionId, {
      dir: cwd,
      limit: 10_000,
      offset: 0,
    });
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
    try {
      const output = await runCommand(this.config.binaryPath, ['--version'], this.config, signal);
      const authEvidence = parseClaudeAuthStatus(
        await runCommandResult(
          this.config.binaryPath,
          ['auth', 'status', '--json'],
          this.config,
          signal,
        ),
      );
      if (authEvidence.status === 'unauthenticated') {
        return {
          instanceId: this.config.instanceId,
          kind: 'claude',
          displayName: this.config.displayName,
          status: 'unauthenticated',
          installed: true,
          auth: mapClaudeAuth(undefined, authEvidence),
          version: output.stdout.trim() || output.stderr.trim() || null,
          models: CLAUDE_MODELS.map((model) => ({ ...model })),
          capabilities: this.capabilities,
          checkedAt,
        };
      }
      const discovery = await this.discoverModels(signal).catch((error) => ({
        models: CLAUDE_MODELS.map((model) => ({ ...model })),
        account: undefined,
        message: error instanceof Error ? error.message : String(error),
      }));
      const auth = mapClaudeAuth(discovery.account, authEvidence);
      return {
        instanceId: this.config.instanceId,
        kind: 'claude',
        displayName: this.config.displayName,
        status: auth.status === 'unauthenticated' ? 'unauthenticated' : 'ready',
        installed: true,
        auth,
        version: output.stdout.trim() || output.stderr.trim() || null,
        models: discovery.models,
        capabilities: this.capabilities,
        checkedAt,
        ...('message' in discovery ? { message: discovery.message } : {}),
      };
    } catch (error) {
      return {
        instanceId: this.config.instanceId,
        kind: 'claude',
        displayName: this.config.displayName,
        status: 'unavailable',
        installed: false,
        auth: { status: 'unknown' },
        version: null,
        models: [],
        capabilities: this.capabilities,
        checkedAt,
        message: error instanceof Error ? error.message : String(error),
      };
    }
  }

  /** Reads local SDK initialization metadata without sending a user prompt. */
  private async discoverModels(
    signal: AbortSignal,
  ): Promise<{ models: ProviderModel[]; account: unknown }> {
    const abortController = new AbortController();
    const abort = () => abortController.abort(signal.reason);
    signal.addEventListener('abort', abort, { once: true });
    const prompt = (async function* (): AsyncGenerator<any> {
      await new Promise<void>((resolve) =>
        abortController.signal.addEventListener('abort', () => resolve(), { once: true }),
      );
    })();
    const runtime: any = query({
      prompt,
      options: {
        cwd: process.cwd(),
        pathToClaudeCodeExecutable: this.config.binaryPath,
        env: providerEnvironment(this.config),
        settingSources: ['user', 'project', 'local'],
        persistSession: false,
        allowedTools: [],
        abortController,
        ...(this.extraArgs() ? { extraArgs: this.extraArgs() } : {}),
      },
    } as any);
    try {
      const initialization = asRecord(await runtime.initializationResult());
      const sdkModels = Array.isArray(initialization?.models) ? initialization.models : [];
      const models = this.mergeModelCatalog(sdkModels);
      return {
        models: models.length > 0 ? models : CLAUDE_MODELS.map((model) => ({ ...model })),
        account: initialization?.account,
      };
    } finally {
      signal.removeEventListener('abort', abort);
      if (!abortController.signal.aborted) abortController.abort();
      runtime.close();
    }
  }

  /** Merges maintained ordering with account-specific SDK model availability. */
  private mergeModelCatalog(values: readonly unknown[]): ProviderModel[] {
    const discovered = new Map<string, ProviderModel>();
    for (const value of values) {
      const model = asRecord(value);
      const rawId = readString(model, 'resolvedModel') ?? readString(model, 'value');
      if (!rawId || ['default', 'sonnet', 'opus', 'haiku'].includes(rawId)) continue;
      const liveEfforts = Array.isArray(model?.supportedEffortLevels)
        ? model.supportedEffortLevels.filter(
            (effort): effort is string => typeof effort === 'string',
          )
        : [];
      // Prepend the synthetic off step (see CLAUDE_REASONING_EFFORTS) only when the model has
      // real effort levels to turn off in the first place.
      const efforts = liveEfforts.length > 0 ? [REASONING_EFFORT_OFF, ...liveEfforts] : [];
      discovered.set(rawId, {
        id: rawId,
        name: readString(model, 'displayName') ?? rawId,
        provider: 'anthropic',
        reasoning: model?.supportsEffort === true || liveEfforts.length > 0,
        isDefault: rawId === 'claude-sonnet-5',
        reasoningEfforts: efforts,
        defaultReasoningEffort: liveEfforts.includes('medium') ? 'medium' : liveEfforts[0],
        supportsAutoReasoning: model?.supportsAdaptiveThinking === true,
        serviceTiers: model?.supportsFastMode === true ? ['fast'] : [],
        defaultServiceTier: model?.supportsFastMode === true ? 'default' : undefined,
        availability: 'available',
      });
    }
    if (discovered.size === 0) return [];
    const catalog = CLAUDE_MODELS.map(
      (model) => discovered.get(model.id) ?? { ...model, availability: 'unavailable' as const },
    );
    for (const model of discovered.values())
      if (!catalog.some(({ id: modelId }) => modelId === model.id)) catalog.push(model);
    return catalog;
  }

  startSession(input: StartSessionInput & { threadId: ThreadId }): Promise<ProviderSession> {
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
    input: StartSessionInput & { threadId: ThreadId },
    resume?: string,
    resumeSessionAt?: string,
  ): Promise<ProviderSession> {
    await this.stopSession(input.threadId).catch(() => undefined);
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
    const permissionMode =
      input.runtimeMode === 'full-access'
        ? 'bypassPermissions'
        : input.runtimeMode === 'auto-accept-edits'
          ? 'acceptEdits'
          : 'default';
    const effort = getReasoningEffort(input.modelSelection);
    const thinkingDisabled = effort === REASONING_EFFORT_OFF;
    const fastMode = Boolean(getFastMode(input.modelSelection));
    const auto = getReasoningAuto(input.modelSelection);
    const thinking = auto
      ? { type: 'adaptive' as const }
      : thinkingDisabled
        ? { type: 'disabled' as const }
        : undefined;
    const queryRuntime: any = query({
      prompt,
      options: {
        cwd: input.cwd,
        pathToClaudeCodeExecutable: this.config.binaryPath,
        env: providerEnvironment(this.config),
        settingSources: ['user', 'project', 'local'],
        includePartialMessages: true,
        enableFileCheckpointing: true,
        canUseTool,
        permissionMode,
        ...(permissionMode === 'bypassPermissions'
          ? { allowDangerouslySkipPermissions: true }
          : {}),
        ...(input.modelSelection ? { model: input.modelSelection.model } : {}),
        ...(effort && !thinkingDisabled ? { effort } : {}),
        ...(fastMode ? { settings: { fastMode: true } } : {}),
        ...(thinking ? { thinking } : {}),
        ...(this.extraArgs() ? { extraArgs: this.extraArgs() } : {}),
        ...(resume ? { resume } : { sessionId }),
        ...(resumeSessionAt ? { resumeSessionAt } : {}),
      },
    } as any);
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
      pendingApprovals,
      pendingUserInputs,
      activeTools: new Map(),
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

  /** Converts validated line-based launch arguments to the SDK's flag map. */
  private extraArgs(): Record<string, string | null> | undefined {
    const entries = this.config.launchArgs.flatMap((argument) => {
      const match = /^--([A-Za-z0-9][A-Za-z0-9-]*)(?:=(.*))?$/.exec(argument);
      return match ? [[match[1], match[2] ?? null] as const] : [];
    });
    return entries.length > 0 ? Object.fromEntries(entries) : undefined;
  }

  async sendTurn(input: SendTurnInput): Promise<TurnStartResult> {
    let context = this.requireSession(input.threadId);
    if (
      input.modelSelection &&
      getReasoningEffort(input.modelSelection) !==
        getReasoningEffort(context.session.modelSelection)
    ) {
      const session = context.session;
      await this.stopSession(input.threadId, false);
      await this.recoverSession({ session: { ...session, modelSelection: input.modelSelection } });
      context = this.requireSession(input.threadId);
    }
    const turnId = context.session.activeTurnId ?? TurnIdSchema.parse(id());
    const runtimeMode = input.runtimeMode ?? context.session.runtimeMode;
    if (input.modelSelection?.model && context.queryRuntime.setModel)
      await context.queryRuntime.setModel(input.modelSelection.model);
    if (context.queryRuntime.setPermissionMode) {
      const permissionMode =
        input.interactionMode === 'plan'
          ? 'plan'
          : runtimeMode === 'full-access'
            ? 'bypassPermissions'
            : runtimeMode === 'auto-accept-edits'
              ? 'acceptEdits'
              : 'default';
      await context.queryRuntime.setPermissionMode(permissionMode);
    }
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
    context.promptQueue.push({
      type: 'user',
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
    await context.queryRuntime.interrupt();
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

  async forkThread(input: {
    threadId: ThreadId;
    upToMessageId?: string;
    title?: string;
  }): Promise<ProviderSession> {
    const source = this.requireSession(input.threadId);
    const cursor = source.session.resumeCursor;
    if (cursor?.provider !== 'claude')
      throw new HearthRuntimeError(
        'RECOVERY_CURSOR_INVALID',
        'Claude session id is missing.',
        false,
        'claude',
      );
    const result = await forkSession(cursor.sessionId, {
      dir: source.session.cwd,
      ...(input.upToMessageId ? { upToMessageId: input.upToMessageId } : {}),
      ...(input.title ? { title: input.title } : {}),
    });
    const childThreadId = ThreadIdSchema.parse(randomUUID());
    const child = await this.openSession(
      {
        threadId: childThreadId,
        providerInstanceId: source.session.providerInstanceId,
        cwd: source.session.cwd,
        runtimeMode: source.session.runtimeMode,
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

  /** Captures the last persisted assistant boundary, including an empty first-turn session. */
  async captureHistory(threadId: ThreadId): Promise<Record<string, unknown>> {
    return { cursor: this.requireSession(threadId).session.resumeCursor };
  }

  /** Forks at the saved message before rebinding the same product Thread to the restored session. */
  async restoreHistory(
    threadId: ThreadId,
    point: Record<string, unknown>,
  ): Promise<ProviderSession> {
    const session = this.requireSession(threadId).session;
    const cursor = point.cursor as {
      provider: string;
      sessionId: string;
      resumeSessionAt?: string;
    };
    if (cursor.provider !== 'claude')
      throw new HearthRuntimeError('RECOVERY_CURSOR_INVALID', 'Invalid conversation checkpoint.');
    const fork = cursor.resumeSessionAt
      ? await forkSession(cursor.sessionId, {
          dir: session.cwd,
          upToMessageId: cursor.resumeSessionAt,
        })
      : undefined;
    await this.stopSession(threadId, false);
    return this.openSession(
      {
        threadId,
        providerInstanceId: session.providerInstanceId,
        cwd: session.cwd,
        runtimeMode: session.runtimeMode,
        modelSelection: session.modelSelection,
      },
      fork?.sessionId,
    );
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
  async commands(threadId: ThreadId): Promise<unknown> {
    return this.requireSession(threadId).queryRuntime.supportedCommands();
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
    const context = this.sessions.get(threadId);
    if (!context) return;
    context.promptQueue.close();
    context.queryRuntime.close();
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
        this.handleMessage(context, message);
    } catch (error) {
      this.queue.push(
        runtimeEvent(
          this.config,
          'runtime.error',
          { message: error instanceof Error ? error.message : String(error) },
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

  private handleMessage(context: ClaudeContext, message: unknown): void {
    const record = asRecord(message);
    const type = readString(record, 'type');
    if (
      typeof record?.parent_tool_use_id === 'string' &&
      ['assistant', 'user', 'stream_event'].includes(type ?? '')
    )
      return;
    const subtype = readString(record, 'subtype');
    const kind = subtype ?? type;
    const turnId = context.session.activeTurnId;
    if (type === 'system' && subtype === 'init') {
      this.queue.push(
        runtimeEvent(
          this.config,
          'thread.metadata.updated',
          { modelId: record?.model },
          { threadId: context.session.threadId },
        ),
      );
    }
    if (type === 'stream_event') {
      const event = asRecord(record?.event);
      if (event?.type === 'message_start')
        context.streamingMessageId =
          readString(asRecord(event.message), 'id') ?? readString(record, 'uuid');
      const delta = asRecord(event?.delta);
      const deltaType = readString(delta, 'type');
      const blockIndex = typeof event?.index === 'number' ? String(event.index) : undefined;
      const messageId = context.streamingMessageId ?? readString(record, 'uuid');
      const blockId = [messageId, blockIndex].filter(Boolean).join(':') || undefined;
      const text =
        deltaType === 'text_delta'
          ? readString(delta, 'text')
          : deltaType === 'thinking_delta'
            ? readString(delta, 'thinking')
            : undefined;
      if (text)
        this.queue.push(
          contentDeltaEvent(
            this.config,
            {
              delta: text,
              stream: deltaType === 'thinking_delta' ? 'reasoning' : 'assistant',
              ...(blockId ? { blockId } : {}),
            },
            {
              threadId: context.session.threadId,
              turnId,
              ...(messageId ? { itemId: messageId } : {}),
            },
          ),
        );
      const eventType = readString(event, 'type');
      if (eventType === 'rate_limit_event')
        this.queue.push(
          runtimeEvent(
            this.config,
            'claude.usage.updated',
            { event },
            { threadId: context.session.threadId, turnId },
          ),
        );
    } else if (type === 'assistant') {
      const messageBody = asRecord(record?.message);
      const content = Array.isArray(messageBody?.content) ? messageBody.content : [];
      if (messageBody?.usage)
        this.queue.push(
          runtimeEvent(
            this.config,
            'claude.usage.updated',
            { message: messageBody },
            { threadId: context.session.threadId, turnId },
          ),
        );
      for (const [index, block] of content.entries()) {
        const item = asRecord(block);
        const text =
          item?.type === 'text'
            ? readString(item, 'text')
            : item?.type === 'thinking'
              ? readString(item, 'thinking')
              : undefined;
        if (text !== undefined) {
          const messageId =
            readString(messageBody, 'id') ??
            context.streamingMessageId ??
            readString(record, 'uuid');
          this.queue.push(
            runtimeEvent(
              this.config,
              'content.completed',
              {
                delta: text,
                stream: item?.type === 'thinking' ? 'reasoning' : 'assistant',
                blockId: [messageId, String(index)].filter(Boolean).join(':'),
              },
              { threadId: context.session.threadId, turnId },
            ),
          );
        }
        if (item?.type === 'tool_use') {
          const itemId = readString(item, 'id');
          const toolName = readString(item, 'name') ?? 'Tool';
          const input = item?.input;
          if (toolName === 'ExitPlanMode') {
            if (itemId) (context.planToolIds ??= new Set()).add(itemId);
            const plan = readString(asRecord(input), 'plan');
            if (plan?.trim())
              this.queue.push(
                runtimeEvent(
                  this.config,
                  'plan.completed',
                  { delta: plan.trim(), blockId: itemId ?? 'proposed-plan' },
                  { threadId: context.session.threadId, turnId, itemId },
                ),
              );
            continue;
          }
          if (itemId) context.activeTools.set(itemId, { toolName, input });
          this.queue.push(
            toolActivityEvent(
              this.config,
              'item.started',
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
          if (itemId) context.activeTools.delete(itemId);
        }
      }
    } else if (
      kind === 'tool_progress' ||
      kind === 'task_progress' ||
      kind === 'task_notification'
    ) {
      this.queue.push(
        runtimeEvent(
          this.config,
          'claude.task.updated',
          { message: record },
          { threadId: context.session.threadId, turnId },
        ),
      );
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
      if (readString(record, 'subagent_type') || readString(record, 'agent_id')) {
        this.queue.push(
          runtimeEvent(
            this.config,
            'claude.subagent.updated',
            { message: record },
            { threadId: context.session.threadId, turnId },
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
    } else if (kind === 'files_persisted') {
      this.queue.push(
        runtimeEvent(
          this.config,
          'claude.files.updated',
          { message: record },
          { threadId: context.session.threadId, turnId },
        ),
      );
    } else if (kind === 'rate_limit_event' || kind === 'usage') {
      this.queue.push(
        runtimeEvent(
          this.config,
          'claude.usage.updated',
          { message: record },
          { threadId: context.session.threadId, turnId },
        ),
      );
    } else if (kind === 'commands_changed') {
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
    } else if (type === 'result' && turnId) {
      const failed = record?.is_error === true;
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
      if (plan?.trim())
        this.queue.push(
          runtimeEvent(
            this.config,
            'plan.completed',
            { delta: plan.trim(), blockId: options.toolUseID ?? 'proposed-plan' },
            { threadId, turnId: context.session.activeTurnId, itemId: options.toolUseID },
          ),
        );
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
    if (context.session.runtimeMode === 'full-access')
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
