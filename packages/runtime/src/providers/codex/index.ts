import { generateCodexTitle } from './title-generation.ts';
import type { TitleGenerationInput } from '../../provider-adapter.ts';
import { nativeSessionTitle } from '../../agent-session-title.ts';
import type { ChatPlugins } from '../../chat-plugins.ts';
import { allocateSessionMcpAliases } from '../../managed-mcp.ts';
import type { SessionMcpAccess } from '../../managed-mcp.ts';
import type { ForkContextInput } from '../../provider-adapter.ts';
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
import { getFastMode, getReasoningEffort, normalizeProviderWebSearch } from '@hearth/core';
import { ProviderToolActivityPayloadSchema, ThreadIdSchema, TurnIdSchema } from '@hearth/contracts';
import { randomUUID } from 'node:crypto';
import { existsSync, readdirSync } from 'node:fs';
import { homedir } from 'node:os';
import { isAbsolute, join, resolve } from 'node:path';
import type {
  ProviderAdapter,
  ProviderDiscoveredSkill,
  ProviderSkillDiscoveryInput,
  RecoverSessionInput,
  InterruptTurnInput,
  NativeHistorySession,
  NativeHistoryTranscript,
} from '../../provider-adapter';
import {
  historyText,
  historyTimestamp,
  historyToolActivity,
  normalizeHistoryMessage,
} from '../../provider-history-normalizer.ts';
import { HearthRuntimeError } from '../../errors';
import {
  asRecord,
  contentDeltaEvent,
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
} from '../shared';
import { CodexAppServerClient } from './client';
import type { InternalProcessRegistry } from '../../internal-process-registry.ts';
import {
  CHAT_AGENT_TOOLS,
  chatAgentToolJsonSchema,
  isChatAgentToolName,
  runChatAgentTool,
  type ChatAgentToolExecutor,
} from '../../chat-agent-tools.ts';
import {
  CodexAccountReadResultSchema,
  CodexModelListResultSchema,
  CodexObjectResultSchema,
  CodexThreadResultSchema,
  CodexTurnResultSchema,
} from './protocol';

const CODEX_AUTO_REVIEW_MIN_VERSION = [0, 115, 0] as const;

function codexVersionAtLeast(value: string | null, minimum: readonly number[]): boolean {
  const match = value?.match(/(\d+)\.(\d+)\.(\d+)/);
  if (!match) return false;
  const version = match.slice(1, 4).map(Number);
  for (let index = 0; index < minimum.length; index += 1) {
    if (version[index]! > minimum[index]!) return true;
    if (version[index]! < minimum[index]!) return false;
  }
  return true;
}

interface CodexContext {
  session: ProviderSession;
  sendGeneration?: number;
  client: CodexAppServerClient;
  providerThreadId: string;
  providerTurnId?: string;
  turnIds?: Map<string, TurnId>;
  itemTurnIds?: Map<string, TurnId>;
  compactionItemIds: Set<string>;
  manualCompaction: boolean;
  manualCompactionCompletion?: { resolve(): void; reject(error: Error): void };
  manualCompactionTurnIds?: Set<string>;
  childAgentThreads: Map<
    string,
    {
      parentAgentId: string | null;
      turnId?: TurnId;
      runId?: string;
      nativeTurnId?: string;
      startedItems?: Set<string>;
      nativeTurns?: Set<string>;
      operationRuns?: Map<string, string>;
      status?: 'running' | 'completed' | 'failed' | 'canceled';
    }
  >;
  pending: Map<
    string,
    {
      rpcId: string | number;
      threadId?: string;
      turnId?: string;
      kind: 'approval' | 'userInput';
      decisions?: unknown[];
      method?: string;
      schema?: Record<string, unknown>;
      itemId?: string;
    }
  >;
}

const MAX_MODEL_LIST_PAGES = 32;

/** Finds the persisted rollout without loading the native Thread into an app-server. */
function findCodexRolloutPath(homePath: string, threadId: string): string | undefined {
  const sessionsPath = join(homePath, 'sessions');
  if (!existsSync(sessionsPath)) return undefined;
  const matchInDirectory = (directory: string): string | undefined => {
    try {
      const name = readdirSync(directory).find((entry) => entry.endsWith(`-${threadId}.jsonl`));
      return name ? join(directory, name) : undefined;
    } catch {
      return undefined;
    }
  };
  const compactId = threadId.replaceAll('-', '');
  const timestamp = /^[0-9a-f]{32}$/i.test(compactId)
    ? Number.parseInt(compactId.slice(0, 12), 16)
    : Number.NaN;
  if (Number.isFinite(timestamp)) {
    const date = new Date(timestamp);
    const dateDirectories = new Set([
      join(
        sessionsPath,
        String(date.getFullYear()),
        String(date.getMonth() + 1).padStart(2, '0'),
        String(date.getDate()).padStart(2, '0'),
      ),
      join(
        sessionsPath,
        String(date.getUTCFullYear()),
        String(date.getUTCMonth() + 1).padStart(2, '0'),
        String(date.getUTCDate()).padStart(2, '0'),
      ),
    ]);
    for (const directory of dateDirectories) {
      const path = matchInDirectory(directory);
      if (path) return path;
    }
  }
  try {
    for (const year of readdirSync(sessionsPath).sort().reverse()) {
      const yearPath = join(sessionsPath, year);
      for (const month of readdirSync(yearPath).sort().reverse()) {
        const monthPath = join(yearPath, month);
        for (const day of readdirSync(monthPath).sort().reverse()) {
          const path = matchInDirectory(join(monthPath, day));
          if (path) return path;
        }
      }
    }
  } catch {
    return undefined;
  }
  return undefined;
}

/** Recognizes a Codex process holding the exact rollout file open. */
export function hasCodexRolloutOwner(output: string): boolean {
  return output
    .split('\n')
    .some((line) => line.startsWith('c') && line.slice(1).toLowerCase().includes('codex'));
}

const CODEX_PLAN_LABELS: Readonly<Record<string, string>> = {
  free: 'ChatGPT Free Subscription',
  go: 'ChatGPT Go Subscription',
  plus: 'ChatGPT Plus Subscription',
  pro: 'ChatGPT Pro 20x Subscription',
  prolite: 'ChatGPT Pro 5x Subscription',
  team: 'ChatGPT Team Subscription',
  self_serve_business_usage_based: 'ChatGPT Business Subscription',
  business: 'ChatGPT Business Subscription',
  enterprise_cbp_usage_based: 'ChatGPT Enterprise Subscription',
  enterprise: 'ChatGPT Enterprise Subscription',
  edu: 'ChatGPT Edu Subscription',
  unknown: 'ChatGPT Subscription',
};

/** Converts app-server account metadata into Renderer-safe authentication details. */
export function mapCodexAuth(
  accountResult: ReturnType<typeof CodexAccountReadResultSchema.parse>,
): ProviderAuth {
  const account = accountResult.account;
  if (!account) {
    return accountResult.requiresOpenaiAuth === true
      ? { status: 'unauthenticated', loginCommand: 'codex login' }
      : { status: 'unknown' };
  }
  if (account.type === 'chatgpt') {
    return {
      status: 'authenticated',
      ...(account.email?.trim() ? { account: account.email.trim() } : {}),
      ...(account.planType && CODEX_PLAN_LABELS[account.planType]
        ? { label: CODEX_PLAN_LABELS[account.planType] }
        : {}),
    };
  }
  if (account.type === 'apiKey') return { status: 'authenticated', label: 'OpenAI API Key' };
  if (account.type === 'amazonBedrock') return { status: 'authenticated', label: 'Amazon Bedrock' };
  return { status: 'authenticated' };
}

/** Mirrors Codex's display-title priority for generated names and unnamed threads. */
function codexHistoryTitle(
  thread: Record<string, unknown> | undefined,
  fallback = 'Codex session',
): string {
  return (
    readString(thread, 'name') ??
    readString(thread, 'title') ??
    readString(thread, 'preview') ??
    fallback
  );
}

/** Keeps a slow `model/list` refresh from consuming the whole Provider probe deadline. */
const CODEX_PROBE_MODELS_BUDGET_MS = 6_000;
/** Account details are optional for readiness, so their read gets a shorter budget. */
const CODEX_PROBE_ACCOUNT_BUDGET_MS = 4_000;

/** Resolves with `fallback` when `operation` is still pending after `budgetMs`. */
function withinBudget<T, F>(operation: Promise<T>, budgetMs: number, fallback: F): Promise<T | F> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const expired = new Promise<F>((resolve) => {
    timer = setTimeout(() => resolve(fallback), budgetMs);
  });
  // The abandoned request settles when the client closes; its rejection is intentionally ignored.
  operation.catch(() => undefined);
  return Promise.race([operation, expired]).finally(() => clearTimeout(timer));
}

export class CodexAdapter implements ProviderAdapter {
  chatPlugins?: ChatPlugins;
  readonly skillCatalogMode = 'file' as const;
  readonly kind = 'codex' as const;
  readonly capabilities: ProviderCapabilities = {
    provider: 'codex',
    resume: true,
    features: [
      'turn.steer',
      'session.compact',
      'thread.read',
      'thread.fork',
      'model.list',
      'skills.list',
      'mcp.status',
      'mcp.oauth',
      'account.usage',
      'account.rateLimits',
      'approval',
      'userInput',
    ],
  };
  readonly nativeTitleGeneration = 'none' as const;
  private readonly queue = makeEventQueue();
  readonly events: AsyncIterable<ProviderRuntimeEvent> = this.queue;
  private readonly sessions = new Map<ThreadId, CodexContext>();

  constructor(
    readonly config: ProviderInstanceConfig,
    private readonly processRegistry?: InternalProcessRegistry,
    private readonly chatAgentTools?: ChatAgentToolExecutor,
    private readonly environmentOverrides: NodeJS.ProcessEnv = {},
    private readonly sessionMcp?: SessionMcpAccess,
  ) {}

  hasSession(threadId: ThreadId): boolean {
    return this.sessions.has(threadId);
  }

  isSessionReady(threadId: ThreadId): boolean {
    return this.sessions.get(threadId)?.client.isReady !== false && this.sessions.has(threadId);
  }

  /** Checks the rollout's native file owner without resuming or subscribing to the Thread. */
  async inspectSessionAccess(
    session: ProviderSession,
  ): Promise<{ status: 'available' | 'occupied' | 'unknown'; checkedAt: string }> {
    const checkedAt = now();
    if (session.resumeCursor?.provider !== 'codex') return { status: 'unknown', checkedAt };
    if (process.platform !== 'darwin' && process.platform !== 'linux')
      return { status: 'unknown', checkedAt };
    const configuredHome = this.config.homePath;
    const homePath = !configuredHome
      ? join(homedir(), '.codex')
      : configuredHome === '~'
        ? homedir()
        : configuredHome.startsWith('~/')
          ? join(homedir(), configuredHome.slice(2))
          : isAbsolute(configuredHome)
            ? configuredHome
            : resolve(configuredHome);
    const rolloutPath = findCodexRolloutPath(homePath, session.resumeCursor.threadId);
    if (!rolloutPath) return { status: 'unknown', checkedAt };
    try {
      const lsofPath = process.platform === 'darwin' ? '/usr/sbin/lsof' : 'lsof';
      const result = await runCommandResult(
        lsofPath,
        ['-n', '-Fpc', '--', rolloutPath],
        this.config,
        new AbortController().signal,
      );
      if (result.exitCode === 0)
        return {
          status: hasCodexRolloutOwner(result.stdout) ? 'occupied' : 'available',
          checkedAt,
        };
      if (result.exitCode === 1 && !result.stdout.trim()) return { status: 'available', checkedAt };
      return { status: 'unknown', checkedAt };
    } catch {
      return { status: 'unknown', checkedAt };
    }
  }

  /** Lists non-archived native threads through a short-lived app-server connection. */
  async listHistory(cwd: string): Promise<NativeHistorySession[]> {
    const client = this.createClient(cwd);
    try {
      await this.initialize(client);
      const response = asRecord(
        await client.request('thread/list', {
          cwd,
          limit: 200,
          archived: false,
          sortKey: 'updated_at',
        }),
      );
      const rows = Array.isArray(response?.data) ? response.data : [];
      return rows.flatMap((value): NativeHistorySession[] => {
        const thread = asRecord(value);
        const nativeSessionId = readString(thread, 'id');
        if (!nativeSessionId || !thread) return [];
        const updatedAt = historyTimestamp(
          thread.updatedAt ?? thread.updated_at ?? thread.createdAt ?? thread.created_at,
        );
        return [
          {
            nativeSessionId,
            title: codexHistoryTitle(thread),
            createdAt: historyTimestamp(thread.createdAt ?? thread.created_at, updatedAt),
            updatedAt,
            ...(typeof thread.turnCount === 'number' ? { messageCount: thread.turnCount } : {}),
            modelId: readString(thread, 'model'),
          },
        ];
      });
    } finally {
      await client.close();
    }
  }

  /** Reads all available turns from the selected native thread. */
  async readHistory(session: NativeHistorySession, cwd: string): Promise<NativeHistoryTranscript> {
    const resident = [...this.sessions.values()].find(
      (context) => context.providerThreadId === session.nativeSessionId && context.client.isReady,
    );
    const client = resident?.client ?? this.createClient(cwd);
    try {
      if (!resident) await this.initialize(client);
      const response = await this.readThreadHistory(client, session.nativeSessionId);
      const thread = asRecord(response?.thread);
      const turns: unknown[] = Array.isArray(thread?.turns) ? thread.turns : [];
      const messages: NativeHistoryTranscript['messages'] = [];
      const activities: NativeHistoryTranscript['activities'] = [];
      let sourceOrdinal = 0;
      turns.forEach((turnValue, turnIndex) => {
        const turn = asRecord(turnValue);
        const nativeTurnId = readString(turn, 'id');
        const items = Array.isArray(turn?.items) ? turn.items : [];
        const fallbackStartedAt = new Date(
          new Date(session.createdAt).getTime() + turnIndex * 1_000,
        ).toISOString();
        const durationValue = turn?.durationMs ?? turn?.duration_ms;
        const durationMs =
          typeof durationValue === 'number' && Number.isFinite(durationValue) && durationValue >= 0
            ? durationValue
            : undefined;
        const completedValue = turn?.completedAt ?? turn?.completed_at;
        const completedAt =
          completedValue === undefined || completedValue === null
            ? undefined
            : historyTimestamp(completedValue);
        const startedValue = turn?.startedAt ?? turn?.started_at;
        const startedAt =
          startedValue === undefined || startedValue === null
            ? completedAt && durationMs !== undefined
              ? new Date(Date.parse(completedAt) - durationMs).toISOString()
              : fallbackStartedAt
            : historyTimestamp(startedValue, fallbackStartedAt);
        const turnCompletedAt =
          completedAt ??
          (durationMs === undefined
            ? undefined
            : new Date(Date.parse(startedAt) + durationMs).toISOString());
        // A native Plan is the Turn's final assistant response, not tool progress.
        const lastAssistantResponseIndex = items.findLastIndex((value) => {
          const type = readString(asRecord(value), 'type');
          return type === 'agentMessage' || type === 'plan';
        });
        items.forEach((itemValue, itemIndex) => {
          const item = asRecord(itemValue);
          if (!item) return;
          const key =
            readString(item, 'id') ?? `${readString(turn, 'id') ?? turnIndex}:${itemIndex}`;
          const type = readString(item, 'type') ?? '';
          const timestamp = historyTimestamp(
            item.createdAt ?? item.created_at,
            new Date(Date.parse(startedAt) + itemIndex).toISOString(),
          );
          if (type === 'enteredReviewMode' || type === 'exitedReviewMode') return;
          if (type === 'plan') {
            const content = historyText(item);
            if (!content.trim()) return;
            messages.push({
              key,
              ...(nativeTurnId ? { nativeTurnId } : {}),
              providerRefs: {
                threadId: session.nativeSessionId,
                ...(nativeTurnId ? { turnId: nativeTurnId } : {}),
                itemId: key,
              },
              sourceOrdinal: sourceOrdinal++,
              role: 'assistant',
              proposedPlan: true,
              content,
              createdAt: timestamp,
              ...(itemIndex === lastAssistantResponseIndex && turnCompletedAt
                ? { updatedAt: turnCompletedAt }
                : {}),
            });
          } else if (type === 'userMessage' || type === 'agentMessage' || type === 'reasoning') {
            const normalized = normalizeHistoryMessage(
              key,
              type === 'userMessage' ? 'user' : 'assistant',
              type === 'reasoning'
                ? [{ type: 'reasoning', text: historyText(item) }]
                : (item.content ?? item.text),
              timestamp,
              sourceOrdinal,
            );
            for (const message of normalized.messages) {
              message.nativeTurnId = nativeTurnId;
              if (
                type === 'agentMessage' &&
                itemIndex === lastAssistantResponseIndex &&
                turnCompletedAt
              )
                message.updatedAt = turnCompletedAt;
              message.providerRefs = {
                threadId: session.nativeSessionId,
                ...(nativeTurnId ? { turnId: nativeTurnId } : {}),
                itemId: key,
                ...(message.key !== key ? { blockId: message.key } : {}),
              };
            }
            for (const activity of normalized.activities) {
              activity.nativeTurnId = nativeTurnId;
              activity.providerRefs = {
                threadId: session.nativeSessionId,
                ...(nativeTurnId ? { turnId: nativeTurnId } : {}),
                itemId: key,
              };
            }
            messages.push(...normalized.messages);
            activities.push(...normalized.activities);
            sourceOrdinal = normalized.nextSourceOrdinal;
          } else if (type === 'contextCompaction') {
            activities.push({
              key,
              nativeTurnId,
              providerRefs: {
                threadId: session.nativeSessionId,
                ...(nativeTurnId ? { turnId: nativeTurnId } : {}),
                itemId: key,
              },
              sourceOrdinal: sourceOrdinal++,
              kind: 'compaction',
              title: 'Context compacted',
              status: codexItemFailed(item) ? 'failed' : 'done',
              createdAt: timestamp,
              payload: { trigger: 'auto' },
            });
          } else {
            const presentation = codexToolPresentation(item);
            const failed = codexItemFailed(item);
            const payload = presentation
              ? ProviderToolActivityPayloadSchema.parse({
                  ...presentation,
                  toolCallId: key,
                  status: failed
                    ? 'failed'
                    : item.status === 'declined'
                      ? 'declined'
                      : item.status === 'interrupted'
                        ? 'stopped'
                        : 'completed',
                  data: { item },
                })
              : undefined;
            const activity: NativeHistoryTranscript['activities'][number] = payload
              ? {
                  key,
                  providerRefs: { itemId: key },
                  sourceOrdinal: sourceOrdinal++,
                  kind:
                    payload.itemType === 'file-change'
                      ? ('diff' as const)
                      : payload.itemType === 'plan'
                        ? ('plan' as const)
                        : ('tool' as const),
                  title: payload.title ?? payload.toolName,
                  detail: payload.detail,
                  status: failed ? ('failed' as const) : ('done' as const),
                  toolCallId: key,
                  createdAt: timestamp,
                  payload,
                }
              : historyToolActivity(key, type, item, timestamp, sourceOrdinal++);
            activity.nativeTurnId = nativeTurnId;
            activity.providerRefs = {
              threadId: session.nativeSessionId,
              ...(nativeTurnId ? { turnId: nativeTurnId } : {}),
              itemId: key,
            };
            activities.push(activity);
          }
        });
      });
      return {
        session: {
          ...session,
          title: codexHistoryTitle(thread, session.title),
          messageCount: messages.length,
          modelId: readString(thread, 'model') ?? session.modelId,
        },
        resumeCursor: { provider: 'codex', threadId: session.nativeSessionId },
        messages,
        activities,
      };
    } finally {
      if (!resident) await client.close();
    }
  }

  async probe(signal: AbortSignal): Promise<ProviderSnapshot> {
    const checkedAt = now();
    let installed = false;
    try {
      const versionResult = await runCommand(
        this.config.binaryPath,
        ['--version'],
        this.config,
        signal,
      );
      installed = true;
      const client = this.createClient(process.cwd());
      const handleAbort = (): void => {
        // The finally block awaits cleanup and retries an unsuccessful abort-time close.
        void client.close().catch(() => undefined);
      };
      signal.addEventListener('abort', handleAbort, { once: true });
      try {
        await this.initialize(client);
        // Both requests may wait on the network inside Codex, so they run together with budgets
        // that keep the whole probe inside the registry deadline. A slow model refresh keeps the
        // cached catalog, and a slow account read leaves authentication unknown.
        const [models, account] = await Promise.all([
          withinBudget(this.listModelsWithClient(client), CODEX_PROBE_MODELS_BUDGET_MS, []),
          withinBudget(
            client
              .request('account/read', {})
              .then((value) => CodexAccountReadResultSchema.parse(value)),
            CODEX_PROBE_ACCOUNT_BUDGET_MS,
            undefined,
          ).catch(() => undefined),
        ]);
        const auth = account
          ? mapCodexAuth(account)
          : await runCommandResult(this.config.binaryPath, ['login', 'status'], this.config, signal)
              .then((result): ProviderAuth =>
                result.exitCode === 0
                  ? { status: 'authenticated' }
                  : /not logged in/i.test(`${result.stdout}\n${result.stderr}`)
                    ? { status: 'unauthenticated', loginCommand: 'codex login' }
                    : { status: 'unknown' },
              )
              .catch((): ProviderAuth => ({ status: 'unknown' }));
        const version = versionResult.stdout.trim() || versionResult.stderr.trim() || null;
        const autoReview = codexVersionAtLeast(version, CODEX_AUTO_REVIEW_MIN_VERSION);
        return {
          instanceId: this.config.instanceId,
          kind: 'codex',
          displayName: this.config.displayName,
          status: auth.status === 'unauthenticated' ? 'unauthenticated' : 'ready',
          installed: true,
          auth,
          version,
          models,
          capabilities: this.capabilities,
          supportsPlan: true,
          runtimeModes: [
            'codex-default',
            ...(autoReview ? (['codex-auto-review'] as const) : []),
            'codex-full-access',
          ],
          defaultRuntimeMode: autoReview ? 'codex-auto-review' : 'codex-default',
          checkedAt,
        };
      } finally {
        signal.removeEventListener('abort', handleAbort);
        await client.close();
      }
    } catch (error) {
      return {
        instanceId: this.config.instanceId,
        kind: 'codex',
        displayName: this.config.displayName,
        status: installed ? 'incompatible' : 'unavailable',
        installed,
        auth: { status: 'unknown' },
        version: null,
        models: [],
        capabilities: this.capabilities,
        supportsPlan: true,
        runtimeModes: ['codex-default', 'codex-full-access'],
        defaultRuntimeMode: 'codex-default',
        checkedAt,
        message: error instanceof Error ? error.message : String(error),
      };
    }
  }

  async startSession(input: StartSessionInput & { threadId: ThreadId }): Promise<ProviderSession> {
    return this.openSession(input, undefined);
  }

  /** Uses a management connection for dormant threads, never thread/resume. */
  private async titleRequest(
    session: ProviderSession,
    method: string,
    params: Record<string, unknown>,
  ): Promise<any> {
    const active = this.sessions.get(session.threadId);
    const client = active?.client ?? this.createClient(session.cwd);
    try {
      if (!active) await this.initialize(client);
      return await client.request(method, params);
    } finally {
      if (!active) await client.close();
    }
  }

  /** A separate connection preserves the active Chat notification handler. */
  async generateTitle(input: TitleGenerationInput): Promise<string> {
    return generateCodexTitle(this.createClient(input.cwd), input);
  }

  async readSessionTitle(session: ProviderSession): Promise<string | undefined> {
    if (session.resumeCursor?.provider !== 'codex') return undefined;
    const result = await this.titleRequest(session, 'thread/read', {
      threadId: session.resumeCursor.threadId,
    });
    return nativeSessionTitle(result.thread?.name);
  }

  async renameSession(session: ProviderSession, title: string): Promise<void> {
    if (session.resumeCursor?.provider !== 'codex') return;
    await this.titleRequest(session, 'thread/name/set', {
      threadId: session.resumeCursor.threadId,
      name: title,
    });
  }

  /** Archives an existing native Thread through its active writer or a temporary management connection. */
  async setSessionArchived(session: ProviderSession, archived: boolean): Promise<void> {
    if (session.resumeCursor?.provider !== 'codex') return;
    // A loaded thread must be archived through the client that owns its native writer.
    const active = this.sessions.get(session.threadId);
    if (active) {
      await active.client.request(archived ? 'thread/archive' : 'thread/unarchive', {
        threadId: session.resumeCursor.threadId,
      });
      return;
    }
    const client = this.createClient(session.cwd);
    try {
      await this.initialize(client);
      await client.request(archived ? 'thread/archive' : 'thread/unarchive', {
        threadId: session.resumeCursor.threadId,
      });
    } finally {
      await client.close();
    }
  }

  async recoverSession({ session }: RecoverSessionInput): Promise<ProviderSession> {
    if (session.resumeCursor?.provider !== 'codex')
      throw new HearthRuntimeError(
        'RECOVERY_CURSOR_INVALID',
        'Codex recovery cursor is missing.',
        false,
        'codex',
      );
    return this.openSession(
      {
        threadId: session.threadId,
        providerInstanceId: session.providerInstanceId,
        cwd: session.cwd,
        runtimeMode: session.runtimeMode,
        modelSelection: session.modelSelection,
      },
      session.resumeCursor.threadId,
    );
  }

  private async openSession(
    input: StartSessionInput & { threadId: ThreadId },
    resumeThreadId?: string,
    fork?: { threadId: string; lastTurnId?: string; beforeTurnId?: string },
  ): Promise<ProviderSession> {
    if (input.runtimeMode !== 'provider-default' && !input.runtimeMode.startsWith('codex-'))
      throw new HearthRuntimeError(
        'PROVIDER_MODE_UNSUPPORTED',
        'The selected permission mode is not supported by Codex.',
        false,
        'codex',
      );
    await this.stopSession(input.threadId);
    // Read the effective configuration before preparing overrides. Codex rejects disabled
    // placeholder tables without a transport, so absent native names must stay absent.
    const bindings = (await this.sessionMcp?.prepare(this.config, input.threadId)) ?? [];
    const nativeNames = new Set<string>();
    if (bindings.length) {
      const probe = this.createClient(input.cwd);
      try {
        await this.initialize(probe);
        const effective = asRecord(asRecord(await probe.request('config/read', {}))?.config);
        for (const name of Object.keys(asRecord(effective?.mcp_servers) ?? {}))
          nativeNames.add(name);
      } catch (error) {
        this.sessionMcp?.release(input.threadId);
        throw error;
      } finally {
        await probe.close();
      }
    }
    const aliases = allocateSessionMcpAliases(bindings, nativeNames);
    const overrides = aliases.flatMap((binding) => [
      ...(nativeNames.has(binding.name) ? [`mcp_servers.${binding.name}.enabled=false`] : []),
      `mcp_servers.${binding.alias}={enabled=${binding.enabled},url=${JSON.stringify(binding.url)},http_headers={Authorization=${JSON.stringify(binding.headers.Authorization)}}}`,
    ]);
    const pluginLaunch = await this.chatPlugins?.prepare(
      input.threadId,
      {
        agent: 'codex',
        accountId: null,
        executable: this.config.binaryPath,
        args: [],
        environment: {
          ...providerEnvironment(this.config, this.environmentOverrides),
          ...(this.config.homePath ? { CODEX_HOME: this.config.homePath } : {}),
        },
      },
      input.cwd,
    );
    for (let i = 0; i < (pluginLaunch?.args.length ?? 0); i += 2)
      overrides.push(pluginLaunch!.args[i + 1]!);
    const client = this.createClient(input.cwd, input.threadId, overrides);
    try {
      await this.initialize(client);
      if (aliases.length) {
        const effective = asRecord(
          asRecord(await client.request('config/read', {}))?.config,
        )?.mcp_servers;
        const entries = asRecord(effective);
        if (
          aliases.some(
            (binding) =>
              (entries?.[binding.name] !== undefined &&
                asRecord(entries[binding.name])?.enabled !== false) ||
              asRecord(entries?.[binding.alias])?.url !== binding.url ||
              asRecord(entries?.[binding.alias])?.enabled !== binding.enabled,
          )
        )
          throw new HearthRuntimeError(
            'MCP_INTERFACE_UNAVAILABLE',
            'MCP_INTERFACE_UNAVAILABLE',
            false,
          );
      }
      const effort = getReasoningEffort(input.modelSelection);
      const serviceTier = getFastMode(input.modelSelection);
      const openResult = CodexThreadResultSchema.parse(
        await client.request(
          fork ? 'thread/fork' : resumeThreadId ? 'thread/resume' : 'thread/start',
          {
            ...(fork
              ? { ...fork, excludeTurns: true }
              : resumeThreadId
                ? { threadId: resumeThreadId, excludeTurns: true }
                : {}),
            cwd: input.cwd,
            // Enable the native plan tool for new, resumed, and forked Hearth sessions.
            config: { 'tools.update_plan.enabled': true },
            approvalPolicy: input.runtimeMode === 'codex-full-access' ? 'never' : 'on-request',
            sandbox:
              input.runtimeMode === 'codex-full-access' ? 'danger-full-access' : 'workspace-write',
            ...(input.runtimeMode === 'codex-auto-review'
              ? { approvalsReviewer: 'auto_review' }
              : {}),
            ...(input.modelSelection ? { model: input.modelSelection.model } : {}),
            ...(effort ? { effort } : {}),
            ...(serviceTier ? { serviceTier } : {}),
            ...(!resumeThreadId && !fork && this.chatAgentTools
              ? {
                  dynamicTools: CHAT_AGENT_TOOLS.map((tool) => ({
                    type: 'function',
                    name: tool.name,
                    description: tool.description,
                    inputSchema: chatAgentToolJsonSchema(tool),
                    deferLoading: false,
                  })),
                }
              : {}),
          },
        ),
      );
      const providerThreadId = openResult.thread.id;
      const timestamp = now();
      const session: ProviderSession = {
        threadId: input.threadId,
        providerInstanceId: this.config.instanceId,
        provider: 'codex',
        status: 'ready',
        cwd: input.cwd,
        runtimeMode: input.runtimeMode,
        ...(input.modelSelection ? { modelSelection: input.modelSelection } : {}),
        resumeCursor: { provider: 'codex', threadId: providerThreadId },
        createdAt: timestamp,
        updatedAt: timestamp,
      };
      const context: CodexContext = {
        session,
        client,
        providerThreadId,
        pending: new Map(),
        compactionItemIds: new Set(),
        manualCompaction: false,
        childAgentThreads: new Map(),
      };
      this.sessions.set(input.threadId, context);
      client.onNotification((method, params) => this.handleNotification(context, method, params));
      client.onServerRequest((rpcId, method, params) =>
        this.handleServerRequest(context, rpcId, method, params),
      );
      client.onExit((error) => this.handleProcessExit(context, error));
      this.queue.push(
        runtimeEvent(
          this.config,
          'thread.metadata.updated',
          {
            title: (openResult.thread as Record<string, unknown>).name,
            modelId: (openResult as Record<string, unknown>).model,
          },
          { threadId: input.threadId },
        ),
      );
      this.queue.push(
        runtimeEvent(
          this.config,
          'session.started',
          { resume: session.resumeCursor },
          { threadId: input.threadId },
        ),
      );
      return session;
    } catch (error) {
      try {
        await client.close();
      } finally {
        this.sessionMcp?.release(input.threadId);
      }
      throw error;
    }
  }

  async sendTurn(input: SendTurnInput): Promise<TurnStartResult> {
    const context = this.requireSession(input.threadId);
    const generation = context.sendGeneration ?? 0;
    const pluginCalls = this.chatPlugins?.calls(input) ?? input.pluginCalls;
    if (pluginCalls?.length) input = { ...input, pluginCalls };
    const resolved = pluginCalls?.length
      ? await this.chatPlugins?.resolve(input, async (call) => {
          const response = (await context.client.request('skills/list', {
            cwds: [context.session.cwd],
            forceReload: true,
          })) as any;
          const skill = response.data
            ?.flatMap((entry: any) => entry.skills ?? [])
            .find(
              (skill: any) =>
                skill.name === call.name &&
                skill.enabled !== false &&
                skill.pluginId === call.pluginId,
            );
          if (skill) call.path = skill.path;
          return Boolean(skill);
        })
      : undefined;
    input = resolved?.input ?? input;
    if (
      this.sessions.get(input.threadId) !== context ||
      (context.sendGeneration ?? 0) !== generation
    )
      throw new HearthRuntimeError('TURN_CANCELLED', 'Codex turn was cancelled before it started.');
    this.chatPlugins?.assertEnabled(pluginCalls);

    const runtimeMode = input.runtimeMode ?? context.session.runtimeMode;
    const permissionOverrides = this.turnPermissionOverrides(runtimeMode);
    const effort = getReasoningEffort(input.modelSelection);
    const serviceTier = getFastMode(input.modelSelection);
    const response = CodexTurnResultSchema.parse(
      await context.client.request('turn/start', {
        threadId: context.providerThreadId,
        input: [
          ...(resolved?.skill
            ? [{ type: 'skill', name: resolved.skill.name, path: resolved.skill.path }]
            : []),
          ...(input.input ? [{ type: 'text', text: input.input }] : []),
          ...(input.images ?? []).map((image) => ({
            type: 'image',
            url: `data:${image.mimeType};base64,${image.data}`,
          })),
        ],
        ...(input.interactionMode
          ? {
              collaborationMode: {
                mode: input.interactionMode,
                settings: {
                  model: input.modelSelection?.model ?? context.session.modelSelection?.model,
                  reasoning_effort: effort ?? null,
                  developer_instructions: null,
                },
              },
            }
          : {}),
        ...permissionOverrides,
        ...(input.modelSelection ? { model: input.modelSelection.model } : {}),
        ...(effort ? { effort } : {}),
        ...(serviceTier ? { serviceTier } : {}),
      }),
    );
    const providerTurnId = response.turn.id;
    const turnId = TurnIdSchema.parse(id());
    context.providerTurnId = providerTurnId;
    (context.turnIds ??= new Map()).set(providerTurnId, turnId);
    context.session = {
      ...context.session,
      status: 'running',
      activeTurnId: turnId,
      runtimeMode,
      updatedAt: now(),
    };
    this.queue.push(
      runtimeEvent(
        this.config,
        'turn.started',
        {},
        {
          threadId: input.threadId,
          turnId,
          providerRefs: { threadId: context.providerThreadId, turnId: providerTurnId },
        },
      ),
    );
    return { threadId: input.threadId, turnId, resumeCursor: context.session.resumeCursor };
  }

  /** Maps the shared access mode to Codex turn-level approval and sandbox overrides. */
  private turnPermissionOverrides(
    runtimeMode: ProviderSession['runtimeMode'],
  ): Record<string, unknown> {
    if (runtimeMode === 'codex-full-access') {
      return { approvalPolicy: 'never', sandboxPolicy: { type: 'dangerFullAccess' } };
    }
    if (
      runtimeMode === 'provider-default' ||
      runtimeMode === 'codex-default' ||
      runtimeMode === 'codex-auto-review'
    ) {
      return {
        approvalPolicy: 'on-request',
        sandboxPolicy: {
          type: 'workspaceWrite',
          writableRoots: [],
          networkAccess: false,
          excludeTmpdirEnvVar: false,
          excludeSlashTmp: false,
        },
        ...(runtimeMode === 'codex-auto-review' ? { approvalsReviewer: 'auto_review' } : {}),
      };
    }
    throw new HearthRuntimeError(
      'PROVIDER_MODE_UNSUPPORTED',
      'The selected permission mode is not supported by Codex.',
      false,
      'codex',
    );
  }

  async interruptTurn(input: InterruptTurnInput): Promise<void> {
    const context = this.requireSession(input.threadId);
    context.sendGeneration = (context.sendGeneration ?? 0) + 1;
    if (!context.session.activeTurnId || !context.providerTurnId) return;
    await context.client.request('turn/interrupt', {
      threadId: context.providerThreadId,
      turnId: context.providerTurnId,
    });
  }

  async compact(input: { threadId: ThreadId }): Promise<void> {
    const context = this.requireSession(input.threadId);
    if (context.manualCompaction)
      throw new HearthRuntimeError(
        'COMPACTION_ALREADY_ACTIVE',
        'Codex context compaction is already running.',
        false,
        'codex',
      );
    const completion = new Promise<void>((resolve, reject) => {
      context.manualCompactionCompletion = { resolve, reject };
    });
    context.manualCompaction = true;
    try {
      await context.client.request(
        'thread/compact/start',
        { threadId: context.providerThreadId },
        5 * 60_000,
      );
      await completion;
    } catch (error) {
      context.manualCompactionCompletion = undefined;
      context.manualCompaction = false;
      throw error;
    }
  }

  async cancelCompaction(threadId: ThreadId): Promise<void> {
    await this.stopSession(threadId);
  }

  async steerTurn(input: {
    threadId: ThreadId;
    turnId: TurnStartResult['turnId'];
    input: string;
  }): Promise<void> {
    const context = this.requireSession(input.threadId);
    if (context.session.activeTurnId !== input.turnId || !context.providerTurnId) {
      throw new HearthRuntimeError(
        'TURN_NOT_ACTIVE',
        `Turn ${input.turnId} is not the active Codex turn.`,
        false,
        'codex',
      );
    }
    try {
      await context.client.request('turn/steer', {
        threadId: context.providerThreadId,
        expectedTurnId: context.providerTurnId,
        input: [{ type: 'text', text: input.input }],
      });
      this.queue.push(
        runtimeEvent(
          this.config,
          'turn.steer.accepted',
          { input: input.input },
          { threadId: input.threadId, turnId: input.turnId },
        ),
      );
    } catch (error) {
      this.queue.push(
        runtimeEvent(
          this.config,
          'turn.steer.rejected',
          { input: input.input, message: error instanceof Error ? error.message : String(error) },
          { threadId: input.threadId, turnId: input.turnId },
        ),
      );
      throw error;
    }
  }

  async readThread(threadId: ThreadId): Promise<unknown> {
    const context = this.requireSession(threadId);
    return this.readThreadHistory(context.client, context.providerThreadId);
  }

  /** Metadata selects the history protocol before any full-history request is made. */
  private async readThreadHistory(client: CodexAppServerClient, threadId: string) {
    const response = CodexObjectResultSchema.parse(
      await client.request('thread/read', { threadId }),
    );
    const thread = asRecord(response.thread);
    if (!thread) throw new Error('The Provider returned an invalid thread.');
    if (thread.historyMode !== 'paginated')
      return CodexObjectResultSchema.parse(
        await client.request('thread/read', { threadId, includeTurns: true }),
      );
    const turns: unknown[] = [];
    let cursor: string | undefined;
    const cursors = new Set<string>();
    do {
      const page = asRecord(
        await client.request('thread/turns/list', {
          threadId,
          itemsView: 'full',
          sortDirection: 'asc',
          limit: 100,
          ...(cursor ? { cursor } : {}),
        }),
      );
      if (!Array.isArray(page?.data))
        throw new Error('The Provider returned an invalid history page.');
      turns.push(...page.data);
      cursor = readString(page, 'nextCursor');
      if (cursor && cursors.has(cursor))
        throw new Error('The Provider repeated a history page cursor.');
      if (cursor) cursors.add(cursor);
    } while (cursor);
    return { ...response, thread: { ...thread, turns } };
  }

  /** Forks a resolved conversation prefix into a caller-owned Thread. */
  async forkContext(input: ForkContextInput): Promise<ProviderSession> {
    return this.forkThread(input);
  }

  async forkThread(input: {
    threadId: ThreadId;
    targetThreadId?: ThreadId;
    lastTurnId?: string;
    beforeTurnId?: string;
  }): Promise<ProviderSession> {
    const source = this.requireSession(input.threadId);
    if (source.session.activeTurnId)
      throw new HearthRuntimeError(
        'TURN_ALREADY_ACTIVE',
        'Cannot fork a running Codex turn.',
        false,
        'codex',
      );
    // Fork acquires the child writer. Create it on its owning client without resuming it again.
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
      undefined,
      {
        threadId: source.providerThreadId,
        ...(input.lastTurnId ? { lastTurnId: input.lastTurnId } : {}),
        ...(input.beforeTurnId ? { beforeTurnId: input.beforeTurnId } : {}),
      },
    );
    this.queue.push(
      runtimeEvent(
        this.config,
        'thread.forked',
        { sourceThreadId: input.threadId, forkPoint: input.lastTurnId },
        { threadId: childThreadId },
      ),
    );
    return child;
  }

  async listSkills(input: { threadId: ThreadId; forceReload?: boolean }): Promise<unknown> {
    const context = this.requireSession(input.threadId);
    return CodexObjectResultSchema.parse(
      await context.client.request('skills/list', {
        cwds: [context.session.cwd],
        forceReload: input.forceReload ?? false,
      }),
    );
  }

  async discoverSkills(
    signal: AbortSignal,
    input: ProviderSkillDiscoveryInput,
  ): Promise<ProviderDiscoveredSkill[]> {
    const client = this.createClient(input.cwd);
    const handleAbort = (): void => {
      // The finally block awaits cleanup and retries an unsuccessful abort-time close.
      void client.close().catch(() => undefined);
    };
    signal.addEventListener('abort', handleAbort, { once: true });
    try {
      await this.initialize(client);
      const value = CodexObjectResultSchema.parse(
        await client.request('skills/list', {
          cwds: [input.cwd],
          forceReload: input.forceReload,
        }),
      );
      const skills: ProviderDiscoveredSkill[] = [];
      const collect = (candidate: unknown): void => {
        if (Array.isArray(candidate)) {
          for (const item of candidate) collect(item);
          return;
        }
        if (!candidate || typeof candidate !== 'object') return;
        const record = candidate as Record<string, unknown>;
        if (
          typeof record.name === 'string' &&
          typeof record.description === 'string' &&
          typeof record.path === 'string' &&
          typeof record.scope === 'string'
        ) {
          if (!input.includeProject && record.scope === 'repo') return;
          skills.push({
            name: record.name,
            description: record.description,
            scope:
              record.scope === 'repo'
                ? 'project'
                : typeof record.pluginId === 'string'
                  ? 'plugin'
                  : record.scope === 'admin'
                    ? 'managed'
                    : record.scope === 'system'
                      ? 'builtin'
                      : 'personal',
            path: record.path,
            ...(typeof record.pluginId === 'string' ? { sourceName: record.pluginId } : {}),
            enabled: record.enabled !== false,
          });
          return;
        }
        for (const child of Object.values(record)) collect(child);
      };
      collect(value);
      return skills;
    } finally {
      signal.removeEventListener('abort', handleAbort);
      await client.close();
    }
  }

  /** Lists skills through a temporary connection without loading a conversation writer. */
  async discoverResources(_cwd: string, signal: AbortSignal): Promise<ChatResource[]> {
    if (signal.aborted) throw signal.reason;
    return [];
  }

  async mcpStatus(threadId: ThreadId): Promise<unknown> {
    return CodexObjectResultSchema.parse(
      await this.requireSession(threadId).client.request('mcpServerStatus/list', {}),
    );
  }

  async startMcpOAuth(input: { threadId: ThreadId; serverName: string }): Promise<unknown> {
    return CodexObjectResultSchema.parse(
      await this.requireSession(input.threadId).client.request('mcpServer/oauth/login', {
        name: input.serverName,
      }),
    );
  }

  async accountUsage(): Promise<unknown> {
    return this.withClient(async (client) =>
      CodexObjectResultSchema.parse(await client.request('account/usage/read', {})),
    );
  }
  async accountRateLimits(): Promise<unknown> {
    return this.withClient(async (client) =>
      CodexObjectResultSchema.parse(await client.request('account/rateLimits/read', undefined)),
    );
  }

  async modelDetails(includeHidden = false): Promise<unknown> {
    return this.withClient(async (client) => {
      return { models: await this.listModelRecordsWithClient(client, includeHidden) };
    });
  }

  async respondApproval(input: ApprovalResponseInput): Promise<void> {
    const context = this.requireSession(input.threadId);
    const pending = context.pending.get(input.requestId);
    if (!pending || pending.kind !== 'approval')
      throw new HearthRuntimeError(
        'APPROVAL_NOT_FOUND',
        `Unknown Codex approval ${input.requestId}.`,
        false,
        'codex',
      );
    const decision = input.decision.startsWith('option:')
      ? pending.decisions?.[Number(input.decision.slice(7))]
      : input.decision;
    if (
      decision === undefined ||
      (pending.decisions &&
        !pending.decisions.some((value) => JSON.stringify(value) === JSON.stringify(decision)))
    )
      throw new HearthRuntimeError(
        'APPROVAL_DECISION_INVALID',
        'This approval option is unavailable.',
      );
    context.client.respond(
      pending.rpcId,
      pending.method === 'mcpServer/elicitation/request'
        ? {
            action:
              decision === 'accept' ||
              decision === 'acceptForSession' ||
              decision === 'acceptAlways'
                ? 'accept'
                : decision === 'decline'
                  ? 'decline'
                  : 'cancel',
            ...(decision === 'accept' ||
            decision === 'acceptForSession' ||
            decision === 'acceptAlways'
              ? {
                  content: {},
                  ...(decision === 'acceptForSession'
                    ? { _meta: { persist: 'session' } }
                    : decision === 'acceptAlways'
                      ? { _meta: { persist: 'always' } }
                      : {}),
                }
              : {}),
          }
        : { decision },
    );
    context.pending.delete(input.requestId);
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
    const pending = context.pending.get(input.requestId);
    if (!pending || pending.kind !== 'userInput')
      throw new HearthRuntimeError(
        'USER_INPUT_NOT_FOUND',
        `Unknown Codex user input ${input.requestId}.`,
        false,
        'codex',
      );
    if (pending.method === 'mcpServer/elicitation/request') {
      const properties = asRecord(pending.schema?.properties) ?? {};
      const content: Record<string, unknown> = {};
      for (const [key, values] of Object.entries(input.answers)) {
        const field = asRecord(properties[key]);
        const value = values[0];
        if (value === undefined || !field) continue;
        const parsed =
          field.type === 'boolean'
            ? value === 'true'
            : field.type === 'number' || field.type === 'integer'
              ? Number(value)
              : value;
        if (
          (typeof parsed === 'number' &&
            (!Number.isFinite(parsed) ||
              (field.type === 'integer' && !Number.isInteger(parsed)))) ||
          (field.type === 'boolean' && value !== 'true' && value !== 'false') ||
          (Array.isArray(field.enum) && !field.enum.includes(parsed))
        )
          throw new HearthRuntimeError(
            'CHAT_ANSWER_INVALID',
            'The response does not match the requested value type.',
          );
        content[key] = parsed;
      }
      if (
        Array.isArray(pending.schema?.required) &&
        pending.schema.required.some((key) => typeof key !== 'string' || !(key in content))
      )
        throw new HearthRuntimeError('CHAT_ANSWER_INVALID', 'Answer every required field.');
      context.client.respond(pending.rpcId, { action: 'accept', content });
      context.pending.delete(input.requestId);
      this.queue.push(
        runtimeEvent(
          this.config,
          'userInput.resolved',
          { answers: input.answers },
          { threadId: input.threadId, requestId: input.requestId },
        ),
      );
      return;
    }
    context.client.respond(pending.rpcId, {
      answers: Object.fromEntries(
        Object.entries(input.answers).map(([key, answers]) => [key, { answers }]),
      ),
    });
    context.pending.delete(input.requestId);
    this.queue.push(
      runtimeEvent(
        this.config,
        'userInput.resolved',
        { answers: input.answers },
        { threadId: input.threadId, requestId: input.requestId },
      ),
    );
  }

  async stopSession(threadId: ThreadId): Promise<void> {
    this.chatPlugins?.forget(threadId);
    const context = this.sessions.get(threadId);
    if (!context) return;
    context.sendGeneration = (context.sendGeneration ?? 0) + 1;
    context.manualCompactionCompletion?.reject(
      new Error('Codex session stopped during context compaction.'),
    );
    context.manualCompactionCompletion = undefined;
    context.manualCompaction = false;
    await context.client.close();
    this.sessionMcp?.release(threadId);
    this.sessions.delete(threadId);
    this.queue.push(
      runtimeEvent(this.config, 'session.exited', { reason: 'stopped' }, { threadId }),
    );
  }

  async dispose(): Promise<void> {
    await Promise.all([...this.sessions.keys()].map((threadId) => this.stopSession(threadId)));
    this.queue.close();
  }

  private createClient(
    cwd: string,
    threadId?: ThreadId,
    configOverrides: string[] = [],
  ): CodexAppServerClient {
    const home = this.config.homePath ? { CODEX_HOME: this.config.homePath } : {};
    return new CodexAppServerClient(
      this.config.binaryPath,
      cwd,
      { ...providerEnvironment(this.config, this.environmentOverrides), ...home },
      this.processRegistry,
      { threadId, label: this.config.displayName },
      configOverrides,
    );
  }

  private async initialize(client: CodexAppServerClient): Promise<void> {
    await client.request('initialize', {
      clientInfo: { name: 'hearth', title: 'Hearth', version: '1.0.0' },
      capabilities: { experimentalApi: true },
    });
    client.notify('initialized', {});
  }

  private parseModels(value: { data?: unknown[]; models?: unknown[] }): ProviderModel[] {
    const data = Array.isArray(value?.data)
      ? value.data
      : Array.isArray(value?.models)
        ? value.models
        : [];
    return data.flatMap((model) => {
      const record = asRecord(model);
      const modelId =
        readString(record, 'model') ?? readString(record, 'slug') ?? readString(record, 'id');
      if (!modelId || record?.hidden === true || record?.visibility === 'hidden') return [];
      const reasoningEfforts = (
        Array.isArray(record?.supportedReasoningEfforts) ? record.supportedReasoningEfforts : []
      ).flatMap((option) => {
        if (typeof option === 'string') return [option];
        const value = asRecord(option);
        return readString(value, 'reasoningEffort') ? [readString(value, 'reasoningEffort')!] : [];
      });
      const tierValues = [record?.serviceTiers, record?.supportedServiceTiers]
        .filter(Array.isArray)
        .flat();
      const serviceTiers = tierValues.flatMap((option) => {
        if (typeof option === 'string') return option === 'fast' ? [option] : [];
        const tier = asRecord(option);
        const tierId = readString(tier, 'id');
        return tierId && (tierId === 'fast' || readString(tier, 'name')?.toLowerCase() === 'fast')
          ? [tierId]
          : [];
      });
      if (tierValues.length === 0 && Array.isArray(record?.additionalSpeedTiers)) {
        for (const option of record.additionalSpeedTiers) {
          if (option === 'fast') serviceTiers.push('fast');
        }
      }
      return [
        {
          id: modelId,
          name: readString(record, 'displayName') ?? modelId,
          description: readString(record, 'description'),
          reasoning: reasoningEfforts.length > 0,
          isDefault: record?.isDefault === true,
          reasoningEfforts,
          defaultReasoningEffort: readString(record, 'defaultReasoningEffort'),
          supportsAutoReasoning: false,
          serviceTiers: [...new Set(serviceTiers)],
          availability: 'available' as const,
        },
      ];
    });
  }

  /** Applies the same pagination guard to public details and the selectable catalog. */
  private async listModelRecordsWithClient(
    client: CodexAppServerClient,
    includeHidden?: boolean,
  ): Promise<unknown[]> {
    const records: unknown[] = [];
    let cursor: string | undefined;
    const visitedCursors = new Set<string>();
    for (let pageIndex = 0; pageIndex < MAX_MODEL_LIST_PAGES; pageIndex += 1) {
      const page = CodexModelListResultSchema.parse(
        await client.request('model/list', {
          ...(includeHidden === undefined ? {} : { includeHidden }),
          ...(cursor ? { cursor } : {}),
          limit: 100,
        }),
      );
      records.push(...(page.data ?? page.models ?? []));
      const nextCursor = page.nextCursor ?? undefined;
      if (!nextCursor || visitedCursors.has(nextCursor)) break;
      visitedCursors.add(nextCursor);
      cursor = nextCursor;
    }
    return records;
  }

  private async listModelsWithClient(client: CodexAppServerClient): Promise<ProviderModel[]> {
    const models = this.parseModels({ data: await this.listModelRecordsWithClient(client) });
    const unique = [...new Map(models.map((model) => [model.id, model])).values()];
    return unique;
  }

  private async withClient<T>(operation: (client: CodexAppServerClient) => Promise<T>): Promise<T> {
    const client = this.createClient(process.cwd());
    try {
      await this.initialize(client);
      return await operation(client);
    } finally {
      await client.close();
    }
  }

  private handleServerRequest(
    context: CodexContext,
    rpcId: string | number,
    method: string,
    params: unknown,
  ): void {
    if (method === 'item/tool/call' && this.chatAgentTools) {
      const request = asRecord(params);
      const tool = readString(request, 'tool');
      const respond = ({ text, isError }: { text: string; isError: boolean }) =>
        context.client.respond(rpcId, {
          contentItems: [{ type: 'inputText', text }],
          success: !isError,
        });
      if (!isChatAgentToolName(tool)) {
        respond({ text: 'Unknown managed Agent tool.', isError: true });
        return;
      }
      void runChatAgentTool(
        this.chatAgentTools,
        context.session.threadId,
        tool,
        asRecord(request?.arguments) ?? {},
      ).then(respond);
      return;
    }
    const requestId = id();
    const request = asRecord(params);
    const requestMeta = asRecord(request?._meta);
    const schema = asRecord(request?.requestedSchema);
    const fields = asRecord(schema?.properties);
    const elicitationForm =
      method === 'mcpServer/elicitation/request' &&
      request?.mode !== 'url' &&
      fields &&
      Object.keys(fields).length > 0;
    // Reject unsupported form shapes immediately instead of presenting an unanswerable request.
    if (
      elicitationForm &&
      Object.values(fields).some((value) => {
        const field = asRecord(value);
        return (
          !field ||
          !['string', 'number', 'integer', 'boolean'].includes(String(field.type)) ||
          (Array.isArray(field.enum) &&
            field.enum.some((entry) => !['string', 'number', 'boolean'].includes(typeof entry)))
        );
      })
    ) {
      context.client.respond(rpcId, { action: 'cancel' });
      this.queue.push(
        runtimeEvent(
          this.config,
          'runtime.warning',
          { message: 'This input form contains unsupported field types and was cancelled.' },
          { threadId: context.session.threadId, turnId: context.session.activeTurnId },
        ),
      );
      return;
    }
    const kind =
      method === 'item/tool/requestUserInput' || elicitationForm
        ? 'userInput'
        : method.includes('requestApproval') || method === 'mcpServer/elicitation/request'
          ? 'approval'
          : undefined;
    if (!kind) {
      context.client.respondError(rpcId, -32601, `Unsupported method ${method}`);
      return;
    }
    const parsed = CodexObjectResultSchema.safeParse(params);
    if (!parsed.success) {
      context.client.respondError(rpcId, -32602, `Invalid params for ${method}`);
      return;
    }
    const record = parsed.data;
    const elicitationDecisions =
      method !== 'mcpServer/elicitation/request'
        ? undefined
        : request?.mode === 'url'
          ? ['decline', 'cancel']
          : [
              'accept',
              ...(requestMeta?.persist === 'session' ||
              (Array.isArray(requestMeta?.persist) && requestMeta.persist.includes('session'))
                ? ['acceptForSession']
                : []),
              ...(requestMeta?.persist === 'always' ||
              (Array.isArray(requestMeta?.persist) && requestMeta.persist.includes('always'))
                ? ['acceptAlways']
                : []),
              'decline',
              'cancel',
            ];
    context.pending.set(requestId, {
      rpcId,
      threadId: readString(record, 'threadId') ?? context.providerThreadId,
      turnId: readString(record, 'turnId') ?? context.providerTurnId,
      kind,
      method,
      itemId: readString(record, 'itemId'),
      ...(schema ? { schema } : {}),
      ...(Array.isArray(record.availableDecisions)
        ? { decisions: record.availableDecisions }
        : elicitationDecisions
          ? { decisions: elicitationDecisions }
          : {}),
    });
    const providerTurnId = readString(record, 'turnId') ?? context.providerTurnId;
    const refs = {
      threadId: context.session.threadId,
      turnId: context.session.activeTurnId,
      itemId: readString(record, 'itemId'),
      requestId,
      ...(providerTurnId
        ? { providerRefs: { threadId: context.providerThreadId, turnId: providerTurnId } }
        : {}),
    };
    const required = Array.isArray(schema?.required) ? schema.required : [];
    const questions = elicitationForm
      ? Object.entries(fields).map(([key, value]) => {
          const field = asRecord(value);
          const values = Array.isArray(field?.enum)
            ? field.enum
            : field?.type === 'boolean'
              ? [true, false]
              : undefined;
          return {
            id: key,
            title: readString(field, 'title') ?? key,
            header: readString(field, 'description'),
            required: required.includes(key),
            allowCustom: !values,
            options: values?.map((value) => ({ value: String(value), label: String(value) })),
          };
        })
      : undefined;
    this.queue.push(
      runtimeEvent(
        this.config,
        kind === 'approval' ? 'approval.requested' : 'userInput.requested',
        {
          method,
          params: questions ? { questions } : params,
          ...(method === 'mcpServer/elicitation/request' && !questions
            ? { options: elicitationDecisions }
            : {}),
        },
        refs,
      ),
    );
  }

  /** Keeps background item events attached to their originating Turn after it settles. */
  private resolveEventTurn(
    context: CodexContext,
    nativeTurnId?: string,
    itemId?: string,
  ): TurnId | undefined {
    const turns = (context.turnIds ??= new Map());
    const items = (context.itemTurnIds ??= new Map());
    if (context.providerTurnId && context.session.activeTurnId)
      turns.set(context.providerTurnId, context.session.activeTurnId);
    const turnId =
      (nativeTurnId ? turns.get(nativeTurnId) : undefined) ??
      (itemId ? items.get(itemId) : undefined) ??
      (!nativeTurnId ? context.session.activeTurnId : undefined);
    if (itemId && turnId) items.set(itemId, turnId);
    return turnId;
  }

  private handleNotification(context: CodexContext, method: string, params: unknown): void {
    const parsed = CodexObjectResultSchema.safeParse(params);
    if (!parsed.success) {
      this.queue.push(
        runtimeEvent(
          this.config,
          'runtime.warning',
          { method, message: 'Codex sent malformed notification params.' },
          { threadId: context.session.threadId },
        ),
      );
      return;
    }
    const record = parsed.data;
    const childAgentThreads = (context.childAgentThreads ??= new Map());
    const sourceThreadId = readString(record, 'threadId');
    const childThread =
      sourceThreadId && sourceThreadId !== context.providerThreadId
        ? childAgentThreads.get(sourceThreadId)
        : undefined;
    if (sourceThreadId && sourceThreadId !== context.providerThreadId && !childThread) return;
    const itemId = readString(record, 'itemId') ?? readString(asRecord(record?.item), 'id');
    const providerTurnId =
      readString(record, 'turnId') ??
      readString(asRecord(record?.turn), 'id') ??
      context.providerTurnId;
    const turnId =
      childThread && sourceThreadId
        ? (childThread.turnId ??
          context.session.activeTurnId ??
          TurnIdSchema.parse(`agent:${sourceThreadId}`))
        : this.resolveEventTurn(
            context,
            readString(record, 'turnId') ?? readString(asRecord(record.turn), 'id'),
            itemId,
          );
    const ownedProviderTurnId =
      turnId && turnId !== context.session.activeTurnId && !childThread
        ? ([...(context.turnIds ?? [])].find(([, localId]) => localId === turnId)?.[0] ??
          providerTurnId)
        : providerTurnId;
    const refs = {
      threadId: context.session.threadId,
      ...(turnId ? { turnId } : {}),
      ...(childThread && sourceThreadId
        ? {
            agentId: sourceThreadId,
            agentRunId: childThread.runId,
            ...(childThread.parentAgentId ? { parentAgentId: childThread.parentAgentId } : {}),
          }
        : {}),
      ...(itemId ? { itemId } : {}),
      ...(ownedProviderTurnId
        ? { providerRefs: { threadId: context.providerThreadId, turnId: ownedProviderTurnId } }
        : {}),
    };
    if (method === 'turn/started' && childThread && sourceThreadId) {
      const nativeId = readString(asRecord(record.turn), 'id') ?? readString(record, 'turnId');
      if (nativeId && childThread.nativeTurnId !== nativeId) {
        if (childThread.nativeTurns?.has(nativeId)) return;
        (childThread.nativeTurns ??= new Set()).add(nativeId);
        if (childThread.nativeTurnId || !childThread.runId) {
          childThread.runId = nativeId;
          childThread.turnId = context.session.activeTurnId ?? childThread.turnId;
        }
        childThread.nativeTurnId = nativeId;
        childThread.status = 'running';
        this.queue.push(
          runtimeEvent(
            this.config,
            'agent.started',
            { status: 'running' },
            {
              ...refs,
              turnId: childThread.turnId ?? turnId,
              agentRunId: childThread.runId,
            },
          ),
        );
      }
      return;
    }
    // An accepted follow-up has no native turn yet; remembered turns still belong to older runs.
    const childNativeTurnId =
      readString(record, 'turnId') ?? readString(asRecord(record.turn), 'id');
    if (
      childThread &&
      childNativeTurnId &&
      childNativeTurnId !== childThread.nativeTurnId &&
      (childThread.nativeTurnId || childThread.nativeTurns?.has(childNativeTurnId))
    )
      return;
    if (method === 'thread/name/updated') {
      if (record.threadId !== context.providerThreadId) return;
      this.queue.push(
        runtimeEvent(
          this.config,
          'thread.metadata.updated',
          { title: record.threadName },
          { threadId: context.session.threadId },
        ),
      );
    } else if (method === 'item/tool/requestUserInput/answered') {
      for (const [requestId, pending] of context.pending ?? []) {
        if (
          pending.kind === 'userInput' &&
          (pending.rpcId === record.requestId ||
            (pending.itemId && pending.itemId === record.itemId))
        ) {
          context.pending.delete(requestId);
          this.queue.push(
            runtimeEvent(
              this.config,
              'userInput.resolved',
              { answers: record.answers },
              { ...refs, requestId },
            ),
          );
        }
      }
    } else if (method === 'turn/completed') {
      const providerStatus =
        readString(record, 'status') ?? readString(asRecord(record?.turn), 'status');
      if (childThread && sourceThreadId) {
        const nativeId = readString(asRecord(record.turn), 'id') ?? readString(record, 'turnId');
        if (nativeId && childThread.nativeTurnId && nativeId !== childThread.nativeTurnId) return;
        for (const [key, pending] of context.pending ?? [])
          if (
            pending.threadId === sourceThreadId &&
            (!pending.turnId || pending.turnId === nativeId)
          )
            context.pending.delete(key);
        if (nativeId) (childThread.nativeTurns ??= new Set()).add(nativeId);
        const eventType =
          providerStatus === 'failed'
            ? 'agent.failed'
            : providerStatus === 'interrupted'
              ? 'agent.canceled'
              : 'agent.completed';
        childThread.status =
          eventType === 'agent.failed'
            ? 'failed'
            : eventType === 'agent.canceled'
              ? 'canceled'
              : 'completed';
        this.queue.push(
          runtimeEvent(
            this.config,
            eventType,
            {
              status:
                eventType === 'agent.failed'
                  ? 'failed'
                  : eventType === 'agent.canceled'
                    ? 'canceled'
                    : 'completed',
            },
            refs,
          ),
        );
        return;
      }
      if (context.manualCompaction) {
        this.settleManualCompaction(
          context,
          providerTurnId,
          providerStatus === 'failed' || providerStatus === 'interrupted'
            ? new Error(
                readString(asRecord(asRecord(record.turn)?.error), 'message') ??
                  `Codex context compaction ${providerStatus}.`,
              )
            : undefined,
        );
        if (providerTurnId) context.manualCompactionTurnIds?.delete(providerTurnId);
        return;
      }
      if (providerTurnId && context.manualCompactionTurnIds?.delete(providerTurnId)) return;
      // A repeated completion for an earlier Turn must not stop the current one.
      if (!turnId || turnId !== context.session.activeTurnId) return;
      for (const [key, pending] of context.pending ?? [])
        if (
          (!pending.threadId || pending.threadId === context.providerThreadId) &&
          (!pending.turnId || pending.turnId === providerTurnId)
        )
          context.pending.delete(key);
      const eventType =
        providerStatus === 'interrupted'
          ? 'turn.interrupted'
          : providerStatus === 'failed'
            ? 'turn.failed'
            : 'turn.completed';
      context.session = {
        ...context.session,
        status:
          eventType === 'turn.failed'
            ? 'error'
            : eventType === 'turn.interrupted'
              ? 'interrupted'
              : 'ready',
        activeTurnId: undefined,
        updatedAt: now(),
      };
      this.queue.push(
        runtimeEvent(
          this.config,
          eventType,
          eventType === 'turn.failed'
            ? {
                message:
                  readString(asRecord(asRecord(record.turn)?.error), 'message') ??
                  'Codex turn failed.',
                params,
              }
            : { params },
          refs,
        ),
      );
      context.providerTurnId = undefined;
    } else if (
      method === 'item/agentMessage/delta' ||
      method === 'item/reasoning/textDelta' ||
      method === 'item/reasoning/summaryTextDelta'
    ) {
      const delta = readString(record, 'delta');
      if (delta)
        this.queue.push(
          contentDeltaEvent(
            this.config,
            {
              delta,
              stream: method.includes('reasoning') ? 'reasoning' : 'assistant',
              ...(itemId ? { blockId: itemId } : {}),
            },
            refs,
          ),
        );
    } else if (method === 'item/plan/delta') {
      const delta = readString(record, 'delta');
      if (delta)
        this.queue.push(
          runtimeEvent(
            this.config,
            'plan.delta',
            { delta, blockId: itemId ?? 'proposed-plan' },
            refs,
          ),
        );
    } else if (method === 'turn/plan/updated') {
      this.queue.push(runtimeEvent(this.config, 'codex.plan.updated', { params }, refs));
    } else if (method === 'turn/diff/updated') {
      this.queue.push(runtimeEvent(this.config, 'codex.diff.updated', { params }, refs));
    } else if (method === 'item/commandExecution/outputDelta') {
      const delta = readString(record, 'delta');
      if (delta)
        this.queue.push(
          toolActivityEvent(
            this.config,
            'item.updated',
            {
              toolName: 'commandExecution',
              toolCallId: itemId,
              itemType: 'command',
              action: 'run',
              status: 'inProgress',
              outputDelta: delta,
            },
            refs,
          ),
        );
    } else if (
      method.includes('commandExecution') ||
      method.startsWith('command/') ||
      method.startsWith('process/')
    ) {
      this.queue.push(runtimeEvent(this.config, 'codex.command.updated', { method, params }, refs));
    } else if (method.includes('fileChange')) {
      const changes = Array.isArray(record.changes)
        ? record.changes.flatMap((value) => {
            const change = asRecord(value);
            return change ? [change] : [];
          })
        : [];
      const changedFiles = changes.flatMap((change) => {
        const path = readString(change, 'path');
        return path ? [path] : [];
      });
      const patches = changes.flatMap((change) => {
        const diff = readString(change, 'diff');
        return diff ? [diff] : [];
      });
      const delta = readString(record, 'delta');
      this.queue.push(
        toolActivityEvent(
          this.config,
          'item.updated',
          {
            toolName: 'fileChange',
            ...(itemId ? { toolCallId: itemId } : {}),
            itemType: 'file-change',
            action: 'edit',
            status: 'inProgress',
            ...(changedFiles.length > 0 ? { changedFiles: [...new Set(changedFiles)] } : {}),
            ...(delta
              ? { outputDelta: delta }
              : patches.length > 0
                ? { detail: patches.join('\n') }
                : {}),
            data: { method, params },
          },
          refs,
        ),
      );
    } else if (method.includes('mcp')) {
      this.queue.push(runtimeEvent(this.config, 'codex.mcp.updated', { method, params }, refs));
    } else if (method.startsWith('hook/')) {
      this.queue.push(runtimeEvent(this.config, 'codex.hook.updated', { method, params }, refs));
    } else if (method === 'thread/tokenUsage/updated') {
      const usage = asRecord(asRecord(params)?.tokenUsage);
      const last = asRecord(usage?.last);
      const total = asRecord(usage?.total);
      const usedTokens = readNonnegativeNumber(last?.totalTokens ?? last?.total_tokens);
      const maxTokens = readPositiveNumber(
        usage?.modelContextWindow ?? usage?.model_context_window,
      );
      const totalProcessedTokens = readNonnegativeNumber(total?.totalTokens ?? total?.total_tokens);
      if (usedTokens !== undefined)
        this.queue.push(
          contextUsageEvent(
            this.config,
            'codex.usage.updated',
            {
              usedTokens,
              compactsAutomatically: true,
              ...(maxTokens ? { maxTokens } : {}),
              ...(totalProcessedTokens !== undefined ? { totalProcessedTokens } : {}),
            },
            refs,
          ),
        );
    } else if (method === 'thread/compacted') {
      if (context.manualCompaction) {
        this.settleManualCompaction(context, providerTurnId);
        return;
      }
      if (providerTurnId && context.manualCompactionTurnIds?.has(providerTurnId)) return;
      const pendingItemId = context.compactionItemIds.values().next().value;
      if (typeof pendingItemId === 'string') {
        context.compactionItemIds.delete(pendingItemId);
        this.queue.push(
          runtimeEvent(
            this.config,
            'context.compaction.completed',
            { trigger: 'auto' },
            { ...refs, itemId: pendingItemId },
          ),
        );
      }
    } else if (method === 'account/rateLimits/updated') {
      this.queue.push(runtimeEvent(this.config, 'codex.rateLimits.updated', { params }, refs));
    } else if (method === 'model/rerouted') {
      this.queue.push(runtimeEvent(this.config, 'codex.model.rerouted', { params }, refs));
    } else if (
      method === 'warning' ||
      method === 'configWarning' ||
      method === 'deprecationNotice'
    ) {
      this.queue.push(runtimeEvent(this.config, 'runtime.warning', { method, params }, refs));
    } else if (method === 'item/started' || method === 'item/completed') {
      const item = asRecord(record.item);
      const itemId = readString(item, 'id') ?? readString(record, 'itemId');
      const itemType = readString(item, 'type');
      if (itemType === 'userMessage' && itemId && !childThread && turnId)
        this.queue.push(
          runtimeEvent(
            this.config,
            'message.user.bound',
            {},
            {
              threadId: context.session.threadId,
              turnId,
              providerRefs: {
                threadId: context.providerThreadId,
                itemId,
                ...(ownedProviderTurnId ? { turnId: ownedProviderTurnId } : {}),
              },
            },
          ),
        );
      const receiverThreadIds = Array.isArray(item?.receiverThreadIds)
        ? item.receiverThreadIds.filter(
            (value): value is string => typeof value === 'string' && value.length > 0,
          )
        : [];
      const activityThreadId = readString(item, 'agentThreadId');
      const childIds = [
        ...new Set(
          itemType === 'collabAgentToolCall'
            ? receiverThreadIds
            : activityThreadId
              ? [activityThreadId]
              : [],
        ),
      ].filter((childId) => childId !== context.providerThreadId);
      if (itemType === 'collabAgentToolCall' || itemType === 'subAgentActivity') {
        for (const childId of childIds) {
          const knownChild = childAgentThreads.get(childId);
          const tool = readString(item, 'tool');
          const explicitTask =
            ['spawnAgent', 'sendInput', 'resumeAgent'].includes(tool ?? '') &&
            method === 'item/completed' &&
            !codexItemFailed(item) &&
            turnId === context.session.activeTurnId &&
            Boolean(itemId) &&
            !knownChild?.startedItems?.has(itemId!);
          const startedItems = knownChild?.startedItems ?? new Set<string>();
          if (explicitTask && itemId) startedItems.add(itemId);
          const restart = explicitTask && knownChild?.status !== 'running';
          const operationRuns = knownChild?.operationRuns ?? new Map<string, string>();
          const operationRun = itemId ? operationRuns.get(itemId) : undefined;
          if (
            !explicitTask &&
            operationRun &&
            knownChild?.runId &&
            operationRun !== knownChild.runId
          )
            continue;
          const runId = restart ? itemId! : (knownChild?.runId ?? itemId ?? id());
          if (itemId) operationRuns.set(itemId, runId);
          childAgentThreads.set(childId, {
            ...knownChild,
            parentAgentId: knownChild
              ? knownChild.parentAgentId
              : childThread
                ? (sourceThreadId ?? null)
                : null,
            startedItems,
            operationRuns,
            turnId: restart ? turnId : (knownChild?.turnId ?? turnId),
            runId,
            ...(restart ? { nativeTurnId: undefined, status: 'running' as const } : {}),
          });
          const activityKind = readString(item, 'kind');
          const failed = method === 'item/completed' && codexItemFailed(item);
          const agentState = asRecord(asRecord(item?.agentsStates)?.[childId]);
          const agentStatus = readString(agentState, 'status')?.toLowerCase();
          const eventType = failed
            ? 'agent.failed'
            : activityKind === 'interrupted' || item?.status === 'interrupted'
              ? 'agent.canceled'
              : agentStatus === 'failed' || agentStatus === 'notfound'
                ? 'agent.failed'
                : agentStatus === 'shutdown' || agentStatus === 'canceled'
                  ? 'agent.canceled'
                  : agentStatus === 'completed' || activityKind === 'completed'
                    ? 'agent.completed'
                    : 'agent.started';
          if (
            eventType === 'agent.started' &&
            knownChild?.status &&
            knownChild.status !== 'running' &&
            !restart
          )
            continue;
          childAgentThreads.get(childId)!.status =
            eventType === 'agent.completed'
              ? 'completed'
              : eventType === 'agent.failed'
                ? 'failed'
                : eventType === 'agent.canceled'
                  ? 'canceled'
                  : 'running';
          const agentRefs = {
            threadId: context.session.threadId,
            turnId: childAgentThreads.get(childId)!.turnId,
            agentRunId: childAgentThreads.get(childId)!.runId,
            agentId: childId,
            ...(childThread && sourceThreadId ? { parentAgentId: sourceThreadId } : {}),
            itemId,
          };
          const agentDetails = {
            title: readString(item, 'agentType') ?? readString(item, 'name') ?? 'Agent',
            description: readString(item, 'prompt') ?? readString(item, 'description') ?? undefined,
            prompt: readString(item, 'prompt') ?? undefined,
          };
          // A fast task may already be terminal when acceptance arrives. Register its
          // execution first so the projection does not mistake its result for a stale run.
          if (restart && eventType !== 'agent.started')
            this.queue.push(
              runtimeEvent(
                this.config,
                'agent.started',
                { ...agentDetails, status: 'running' },
                agentRefs,
              ),
            );
          this.queue.push(
            runtimeEvent(
              this.config,
              eventType,
              { ...agentDetails, status: childAgentThreads.get(childId)!.status },
              agentRefs,
            ),
          );
        }
      }
      if (item?.type === 'contextCompaction' && context.manualCompaction) {
        if (providerTurnId) (context.manualCompactionTurnIds ??= new Set()).add(providerTurnId);
        if (method === 'item/completed') this.settleManualCompaction(context, providerTurnId);
        return;
      }
      if (item?.type === 'contextCompaction') {
        if (providerTurnId && context.manualCompactionTurnIds?.has(providerTurnId)) return;
        if (method === 'item/started') {
          if (itemId) context.compactionItemIds.add(itemId);
          this.queue.push(
            runtimeEvent(
              this.config,
              'context.compaction.started',
              { trigger: 'auto' },
              { ...refs, ...(itemId ? { itemId } : {}) },
            ),
          );
        } else if (!itemId || context.compactionItemIds.delete(itemId)) {
          this.queue.push(
            runtimeEvent(
              this.config,
              'context.compaction.completed',
              { trigger: 'auto' },
              { ...refs, ...(itemId ? { itemId } : {}) },
            ),
          );
        }
        return;
      }
      if (
        method === 'item/completed' &&
        item?.type === 'agentMessage' &&
        typeof item.text === 'string'
      ) {
        this.queue.push(
          runtimeEvent(
            this.config,
            'content.completed',
            { delta: item.text, blockId: itemId, phase: item.phase },
            refs,
          ),
        );
        return;
      }
      if (method === 'item/completed' && item?.type === 'plan' && typeof item.text === 'string') {
        this.queue.push(
          runtimeEvent(
            this.config,
            'plan.completed',
            { delta: item.text, blockId: itemId ?? 'proposed-plan' },
            refs,
          ),
        );
        return;
      }
      const presentation = codexToolPresentation(item);
      if (presentation) {
        this.queue.push(
          toolActivityEvent(
            this.config,
            method === 'item/started' ? 'item.started' : 'item.completed',
            {
              ...presentation,
              ...(itemId ? { toolCallId: itemId } : {}),
              itemType: presentation.itemType,
              status:
                method === 'item/started'
                  ? 'inProgress'
                  : item?.status === 'declined'
                    ? 'declined'
                    : item?.status === 'interrupted'
                      ? 'stopped'
                      : codexItemFailed(item)
                        ? 'failed'
                        : 'completed',
              data: { params },
            },
            { ...refs, ...(itemId ? { itemId } : {}) },
          ),
        );
      }
    } else if (method === 'error') {
      this.queue.push(runtimeEvent(this.config, 'runtime.error', { params }, refs));
    }
  }

  private handleProcessExit(context: CodexContext, error: Error): void {
    if (this.sessions.get(context.session.threadId) !== context) return;
    this.sessionMcp?.release(context.session.threadId);
    const turnId = context.session.activeTurnId;
    if (turnId)
      this.queue.push(
        runtimeEvent(
          this.config,
          'turn.interrupted',
          { message: error.message, unexpectedExit: true },
          { threadId: context.session.threadId, turnId },
        ),
      );
    this.queue.push(
      runtimeEvent(
        this.config,
        'session.exited',
        { reason: 'crashed', message: error.message },
        { threadId: context.session.threadId },
      ),
    );
    context.session = {
      ...context.session,
      status: 'interrupted',
      activeTurnId: undefined,
      lastError: error.message,
      updatedAt: now(),
    };
    context.manualCompactionCompletion?.reject(error);
    context.manualCompactionCompletion = undefined;
    context.manualCompaction = false;
    this.sessions.delete(context.session.threadId);
  }

  private settleManualCompaction(
    context: CodexContext,
    providerTurnId?: string,
    error?: Error,
  ): void {
    const completion = context.manualCompactionCompletion;
    if (!completion) return;
    if (providerTurnId) (context.manualCompactionTurnIds ??= new Set()).add(providerTurnId);
    context.manualCompactionCompletion = undefined;
    context.manualCompaction = false;
    if (error) completion.reject(error);
    else completion.resolve();
  }

  private requireSession(threadId: ThreadId): CodexContext {
    const context = this.sessions.get(threadId);
    if (!context)
      throw new HearthRuntimeError(
        'SESSION_NOT_FOUND',
        `No Codex session for ${threadId}.`,
        false,
        'codex',
      );
    return context;
  }
}

const CODEX_TOOL_ITEM_TYPES = new Set([
  'commandExecution',
  'fileChange',
  'mcpToolCall',
  'dynamicToolCall',
  'collabAgentToolCall',
  'subAgentActivity',
  'webSearch',
  'imageView',
  'imageGeneration',
  'sleep',
]);

/** Maps Codex App Server item variants to one transport-neutral tool Activity. */
function codexToolPresentation(item: Record<string, unknown> | undefined) {
  if (!item) return undefined;
  const itemType = readString(item, 'type') ?? '';
  if (!CODEX_TOOL_ITEM_TYPES.has(itemType)) return undefined;
  const toolName = readString(item, 'name') ?? readString(item, 'tool') ?? (itemType || 'Tool');
  const input = item.input ?? item.arguments;
  const base = toolPresentation(toolName, input);
  const webSearch = normalizeProviderWebSearch(item);
  const target =
    base.target ??
    readString(item, 'command') ??
    readString(item, 'path') ??
    readString(item, 'server');
  const detail =
    readString(item, 'aggregatedOutput') ??
    readString(item, 'output') ??
    readString(item, 'error') ??
    (Array.isArray(item.changes)
      ? item.changes
          .flatMap((value) => {
            const diff = readString(asRecord(value), 'diff');
            return diff ? [diff] : [];
          })
          .join('\n') || undefined
      : undefined);
  const canonicalType =
    itemType === 'webSearch'
      ? 'web-search'
      : itemType === 'imageView'
        ? 'image-view'
        : itemType === 'mcpToolCall'
          ? 'mcp'
          : itemType === 'fileChange'
            ? 'file-change'
            : toolItemType(toolName);
  const changedFiles = Array.isArray(item.changes)
    ? item.changes.flatMap((value) => {
        const path = readString(asRecord(value), 'path');
        return path ? [path] : [];
      })
    : undefined;
  return {
    toolName,
    itemType: canonicalType as ReturnType<typeof toolItemType>,
    ...base,
    ...(webSearch ? { webSearch } : {}),
    ...(typeof item.exitCode === 'number' ? { exitCode: item.exitCode } : {}),
    ...(changedFiles ? { changedFiles } : {}),
    ...(target ? { target } : {}),
    ...(detail ? { detail } : {}),
  };
}

/** Detects failure markers shared by Codex item completion variants. */
function codexItemFailed(item: Record<string, unknown> | undefined): boolean {
  const status = readString(item, 'status');
  return (
    status === 'failed' ||
    status === 'error' ||
    item?.isError === true ||
    (typeof item?.exitCode === 'number' && item.exitCode !== 0)
  );
}
