import { allocateSessionMcpAliases } from '../managed-mcp.ts';
import type { SessionMcpAccess } from '../managed-mcp.ts';
import { loadPiSdk, loadPiAi, loadPiMcpSupport } from './sdk-loader.ts';
import type { SessionStartEvent } from '@earendil-works/pi-coding-agent';
import type { ForkContextInput } from '../provider-adapter.ts';
import { homedir } from 'node:os';
import { join } from 'node:path';
import { spawn } from 'node:child_process';
import type {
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
} from '@hearth/contracts';
import { getReasoningEffort, REASONING_EFFORT_OFF } from '@hearth/core';
import { TurnIdSchema } from '@hearth/contracts';
import { ThreadIdSchema } from '@hearth/contracts';
import { randomUUID } from 'node:crypto';
import type {
  InterruptTurnInput,
  NativeHistorySession,
  NativeHistoryTranscript,
  ProviderDiscoveredSkill,
  ProviderAdapter,
  ProviderSkillDiscoveryInput,
  RecoverSessionInput,
} from '../provider-adapter';
import { historyTimestamp, normalizeHistoryMessage } from '../provider-history-normalizer.ts';
import { HearthRuntimeError } from '../errors';
import type { InternalProcessRegistry } from '../internal-process-registry.ts';
import {
  CHAT_AGENT_TOOLS,
  runChatAgentTool,
  type ChatAgentToolExecutor,
  type ChatAgentToolName,
} from '../chat-agent-tools.ts';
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
  runtimeEvent,
  toolActivityEvent,
  toolItemType,
  toolPresentation,
} from './shared';
import { inspectNativeSessionProcess } from './native-session-access.ts';

interface PiContext {
  /** The first submitted user object is resolved after the SDK persists its entry. */
  submittedUserMessage?: Record<string, unknown>;
  submittedUserEntryId?: string;
  currentMessageId?: string;
  session: ProviderSession;
  sdkSession: any;
  sessionRuntime: any;
  unsubscribe: () => void;
  extensionUi: Map<string, (value: unknown) => void>;
  usagePollGeneration: number;
  usagePollTimer?: ReturnType<typeof setTimeout>;
  lastUsage?: { usedTokens: number; maxTokens?: number };
  manualCompaction: boolean;
  outcome?: { status: 'completed' | 'failed' | 'interrupted'; message?: string };
  promptPending?: boolean;
  settledWhilePrompting?: boolean;
  abortRequested?: boolean;
}

const PI_USAGE_POLL_INTERVAL_MS = 3_000;

export class PiAdapter implements ProviderAdapter {
  readonly skillCatalogMode = 'native' as const;
  readonly kind = 'pi' as const;
  readonly capabilities: ProviderCapabilities = {
    provider: 'pi',
    resume: true,
    features: [
      'turn.steer',
      'turn.followUp',
      'turn.clearQueue',
      'session.fork',
      'session.compact',
      'session.stats',
      'session.setModel',
      'session.setThinkingLevel',
      'resources.skills',
      'resources.extensions',
      'resources.agents',
      'resources.commands',
      'resources.reload',
      'commands.run',
      'extensionUi',
    ],
  };
  private readonly queue = makeEventQueue();
  readonly events: AsyncIterable<ProviderRuntimeEvent> = this.queue;
  private readonly sessions = new Map<ThreadId, PiContext>();

  hasSession(threadId: ThreadId): boolean {
    return this.sessions.has(threadId);
  }

  /** Detects a Pi process launched with this persisted session identity. */
  inspectSessionAccess(session: ProviderSession) {
    if (session.resumeCursor?.provider !== 'pi')
      return Promise.resolve({ status: 'unknown' as const, checkedAt: now() });
    return inspectNativeSessionProcess(this.config, {
      processNames: ['pi', 'pi-coding-agent'],
      sessionIdentities: [session.resumeCursor.sessionId, session.resumeCursor.sessionFile],
    });
  }

  constructor(
    readonly config: ProviderInstanceConfig,
    private readonly processRegistry?: InternalProcessRegistry,
    private readonly chatAgentTools?: ChatAgentToolExecutor,
    private readonly sessionMcp?: SessionMcpAccess,
  ) {}

  /** Lists sessions from the configured Pi data directory for the selected Workspace. */
  async listHistory(cwd: string): Promise<NativeHistorySession[]> {
    const sdk: any = await loadPiSdk();
    const sessionDir = resolvePiSessionDirectory(cwd, this.agentDir());
    const sessions = await sdk.SessionManager.list(cwd, sessionDir);
    return sessions
      .filter((session: any) => !session.parentSessionPath)
      .map((session: any) => ({
        nativeSessionId: session.id,
        locator: session.path,
        title: session.name || session.firstMessage || 'Pi session',
        createdAt: historyTimestamp(session.created),
        updatedAt: historyTimestamp(session.modified),
        ...(typeof session.messageCount === 'number' ? { messageCount: session.messageCount } : {}),
      }));
  }

  /** Reads the active branch and retains context compaction as status activity. */
  async readHistory(session: NativeHistorySession, cwd: string): Promise<NativeHistoryTranscript> {
    const sessionFile = session.locator;
    if (!sessionFile)
      throw new HearthRuntimeError(
        'PI_SESSION_NOT_PERSISTED',
        'Pi session path is unavailable.',
        false,
        'pi',
      );
    const sdk: any = await loadPiSdk();
    const manager = sdk.SessionManager.open(sessionFile, undefined, cwd);
    const messages: NativeHistoryTranscript['messages'] = [];
    const activities: NativeHistoryTranscript['activities'] = [];
    let sourceOrdinal = 0;
    for (const entryValue of manager.getBranch()) {
      const entry = asRecord(entryValue);
      if (!entry) continue;
      const key = readString(entry, 'id') ?? randomUUID();
      const timestamp = historyTimestamp(entry.timestamp, session.createdAt);
      if (entry.type === 'message') {
        const message = asRecord(entry.message);
        const normalized = normalizeHistoryMessage(
          key,
          message?.role,
          message,
          timestamp,
          sourceOrdinal,
        );
        for (const projected of normalized.messages)
          projected.providerRefs = {
            sessionId: session.nativeSessionId,
            entryId: key,
            itemId: projected.key,
          };
        for (const activity of normalized.activities)
          activity.providerRefs = {
            sessionId: session.nativeSessionId,
            entryId: key,
            itemId: activity.key,
          };
        messages.push(...normalized.messages);
        activities.push(...normalized.activities);
        sourceOrdinal = normalized.nextSourceOrdinal;
      } else if (entry.type === 'compaction' || entry.type === 'branch_summary') {
        const normalized = normalizeHistoryMessage(key, 'system', entry, timestamp, sourceOrdinal);
        for (const activity of normalized.activities)
          activity.providerRefs = {
            sessionId: session.nativeSessionId,
            entryId: key,
            itemId: activity.key,
          };
        activities.push(...normalized.activities);
        sourceOrdinal = normalized.nextSourceOrdinal;
      } else if (
        entry.type === 'model_change' &&
        typeof entry.provider === 'string' &&
        typeof entry.modelId === 'string'
      )
        session = { ...session, modelId: `${entry.provider}/${entry.modelId}` };
    }
    return {
      session: { ...session, messageCount: messages.length },
      resumeCursor: { provider: 'pi', sessionId: session.nativeSessionId, sessionFile },
      messages,
      activities,
    };
  }

  async probe(signal: AbortSignal): Promise<ProviderSnapshot> {
    const checkedAt = now();
    try {
      if (signal.aborted) throw signal.reason;
      const [models, version] = await Promise.all([
        this.discoverModels(signal),
        runCommand(this.config.binaryPath, ['--version'], this.config, signal)
          .then(({ stdout, stderr }) => stdout.trim() || stderr.trim() || null)
          .catch(() => null),
      ]);
      return {
        instanceId: this.config.instanceId,
        kind: 'pi',
        displayName: this.config.displayName,
        status: 'ready',
        installed: true,
        auth: { status: 'not_required' },
        version,
        models,
        capabilities: this.capabilities,
        supportsPlan: false,
        runtimeModes: ['provider-default'],
        defaultRuntimeMode: 'provider-default',
        checkedAt,
        ...(models.length === 0
          ? {
              message: 'Pi is available, but no models are configured.',
            }
          : {}),
      };
    } catch (error) {
      return {
        instanceId: this.config.instanceId,
        kind: 'pi',
        displayName: this.config.displayName,
        status: 'error',
        installed: true,
        auth: { status: 'not_required' },
        version: null,
        models: [],
        capabilities: this.capabilities,
        supportsPlan: false,
        runtimeModes: ['provider-default'],
        defaultRuntimeMode: 'provider-default',
        checkedAt,
        message: error instanceof Error ? error.message : String(error),
      };
    }
  }

  startSession(input: StartSessionInput & { threadId: ThreadId }): Promise<ProviderSession> {
    return this.openSession(input);
  }

  recoverSession({ session }: RecoverSessionInput): Promise<ProviderSession> {
    if (session.resumeCursor?.provider !== 'pi')
      throw new HearthRuntimeError(
        'RECOVERY_CURSOR_INVALID',
        'Pi recovery cursor is missing.',
        false,
        'pi',
      );
    return this.openSession(
      {
        threadId: session.threadId,
        providerInstanceId: session.providerInstanceId,
        cwd: session.cwd,
        runtimeMode: session.runtimeMode,
        modelSelection: session.modelSelection,
      },
      session.resumeCursor.sessionFile,
    );
  }

  private async openSession(
    input: StartSessionInput & { threadId: ThreadId },
    sessionFile?: string,
  ): Promise<ProviderSession> {
    if (input.runtimeMode !== 'provider-default')
      throw new HearthRuntimeError(
        'PROVIDER_MODE_UNSUPPORTED',
        'Pi does not expose a selectable session permission mode.',
        false,
        'pi',
      );
    await this.stopSession(input.threadId).catch(() => undefined);
    const sdk: any = await loadPiSdk();
    const agentDir = this.agentDir();
    const sessionManager = sessionFile
      ? sdk.SessionManager.open(sessionFile, undefined, input.cwd)
      : sdk.SessionManager.create(input.cwd, resolvePiSessionDirectory(input.cwd, agentDir));
    try {
      const sessionRuntime = await this.createSessionRuntime(sdk, input, sessionManager);
      return await this.attachRuntime(input, sessionRuntime);
    } catch (error) {
      this.sessionMcp?.release(input.threadId);
      throw error;
    }
  }

  async sendTurn(input: SendTurnInput): Promise<TurnStartResult> {
    const context = this.requireSession(input.threadId);
    const runtimeMode = input.runtimeMode ?? context.session.runtimeMode;
    if (runtimeMode !== 'provider-default')
      throw new HearthRuntimeError(
        'PROVIDER_MODE_UNSUPPORTED',
        'Pi does not expose a selectable session permission mode.',
        false,
        'pi',
      );
    if (input.interactionMode === 'plan')
      throw new HearthRuntimeError(
        'PROVIDER_MODE_UNSUPPORTED',
        'Pi does not provide a native Plan mode.',
        false,
        'pi',
      );
    if (input.modelSelection) {
      const model = this.findModel(context.sdkSession.modelRuntime, input.modelSelection.model);
      if (!model)
        throw new HearthRuntimeError(
          'MODEL_NOT_FOUND',
          `Pi model ${input.modelSelection.model} is unavailable.`,
          false,
          'pi',
        );
      await context.sdkSession.setModel(model);
    }
    const effort = getReasoningEffort(input.modelSelection);
    if (effort) context.sdkSession.setThinkingLevel(effort);
    const turnId = TurnIdSchema.parse(id());
    this.queue.push(
      runtimeEvent(
        this.config,
        'turn.started',
        {},
        {
          threadId: input.threadId,
          turnId,
          providerRefs: { sessionId: context.sdkSession.sessionId },
        },
      ),
    );
    context.session = {
      ...context.session,
      status: 'running',
      activeTurnId: turnId,
      runtimeMode,
      updatedAt: now(),
      ...(input.modelSelection ? { modelSelection: input.modelSelection } : {}),
    };
    context.lastUsage = undefined;
    context.submittedUserMessage = undefined;
    context.submittedUserEntryId = undefined;
    context.outcome = undefined;
    context.abortRequested = false;
    context.promptPending = true;
    context.settledWhilePrompting = false;
    this.startUsagePolling(context, turnId);
    void context.sdkSession
      .prompt(input.input, {
        images: input.images?.map((image) => ({
          type: 'image',
          data: image.data,
          mimeType: image.mimeType,
        })),
      })
      .then(
        () => {
          if (context.session.activeTurnId !== turnId) return;
          context.promptPending = false;
          if (context.settledWhilePrompting) this.handleEvent(context, { type: 'agent_settled' });
        },
        (error: unknown) => {
          if (context.session.activeTurnId !== turnId) return;
          context.promptPending = false;
          this.failTurn(context, error);
        },
      );
    return {
      threadId: input.threadId,
      turnId,
      resumeCursor: context.session.resumeCursor,
    };
  }

  async interruptTurn(input: InterruptTurnInput): Promise<void> {
    const context = this.requireSession(input.threadId);
    context.outcome = { status: 'interrupted' };
    context.abortRequested = true;
    this.stopUsagePolling(context);
    for (const resolve of context.extensionUi.values()) resolve(undefined);
    context.extensionUi.clear();
    await context.sdkSession.abort();
  }

  async steerTurn(input: { threadId: ThreadId; input: string }): Promise<void> {
    const context = this.requireSession(input.threadId);
    if (!context.session.activeTurnId)
      throw new HearthRuntimeError(
        'TURN_NOT_ACTIVE',
        'Pi has no active turn to steer.',
        false,
        'pi',
      );
    await context.sdkSession.steer(input.input);
    this.queue.push(
      runtimeEvent(
        this.config,
        'turn.steer.accepted',
        { input: input.input },
        { threadId: input.threadId, turnId: context.session.activeTurnId },
      ),
    );
  }

  async followUp(input: { threadId: ThreadId; input: string }): Promise<void> {
    const context = this.requireSession(input.threadId);
    if (!context.session.activeTurnId)
      throw new HearthRuntimeError(
        'TURN_NOT_ACTIVE',
        'Pi has no active turn for a follow-up.',
        false,
        'pi',
      );
    await context.sdkSession.followUp(input.input);
    this.queue.push(
      runtimeEvent(
        this.config,
        'pi.queue.updated',
        {
          operation: 'followUp',
          input: input.input,
          pending: context.sdkSession.pendingMessageCount,
        },
        { threadId: input.threadId, turnId: context.session.activeTurnId },
      ),
    );
  }

  clearQueue(threadId: ThreadId): unknown {
    const context = this.requireSession(threadId);
    const cleared = context.sdkSession.clearQueue();
    this.queue.push(
      runtimeEvent(this.config, 'pi.queue.updated', { operation: 'clear', cleared }, { threadId }),
    );
    return cleared;
  }

  /** Forks a resolved conversation prefix into a caller-owned Thread. */
  async forkContext(input: ForkContextInput): Promise<ProviderSession> {
    if (!input.entryId)
      throw new HearthRuntimeError(
        'CHAT_BRANCH_BOUNDARY',
        'The native message boundary is unavailable.',
      );
    return this.forkThread({ ...input, entryId: input.entryId });
  }

  async forkThread(input: {
    threadId: ThreadId;
    targetThreadId?: ThreadId;
    entryId: string;
    position?: 'before' | 'at';
  }): Promise<ProviderSession> {
    const source = this.requireSession(input.threadId);
    if (source.session.activeTurnId)
      throw new HearthRuntimeError(
        'TURN_ALREADY_ACTIVE',
        'Cannot fork a running Pi session.',
        false,
        'pi',
      );
    const sourceFile = source.sdkSession.sessionFile as string | undefined;
    if (!sourceFile)
      throw new HearthRuntimeError(
        'PI_SESSION_NOT_PERSISTED',
        'Pi source session has no session file.',
        false,
        'pi',
      );
    const sdk: any = await loadPiSdk();
    const manager = sdk.SessionManager.open(sourceFile, undefined, source.session.cwd);
    const position = input.position ?? 'at';
    const selected = manager.getEntry(input.entryId);
    if (
      !selected ||
      (position === 'before' && (selected.type !== 'message' || selected.message.role !== 'user'))
    )
      throw new HearthRuntimeError(
        'CHAT_BRANCH_BOUNDARY',
        'The native message boundary is unavailable.',
        false,
        'pi',
      );
    const runner = source.sdkSession.extensionRunner;
    if (runner?.hasHandlers('session_before_fork')) {
      const result = await runner.emit({
        type: 'session_before_fork',
        entryId: input.entryId,
        position,
      });
      if (result?.cancel === true)
        throw new HearthRuntimeError(
          'PI_FORK_CANCELLED',
          'Pi cancelled the session fork.',
          false,
          'pi',
        );
    }
    // Runtime initialization can persist settings. It must only touch an independent file.
    const leaf = position === 'before' ? selected.parentId : selected.id;
    if (leaf) manager.createBranchedSession(leaf);
    else manager.newSession({ parentSession: sourceFile });
    const inputBase = {
      threadId: input.targetThreadId ?? ThreadIdSchema.parse(randomUUID()),
      providerInstanceId: source.session.providerInstanceId,
      cwd: source.session.cwd,
      runtimeMode: source.session.runtimeMode,
      autoAcceptPermissions: source.session.autoAcceptPermissions,
      modelSelection: source.session.modelSelection,
    };
    const runtime = await this.createSessionRuntime(sdk, inputBase, manager, {
      type: 'session_start',
      reason: 'fork',
      previousSessionFile: sourceFile,
    }).catch((error) => {
      this.sessionMcp?.release(inputBase.threadId);
      throw error;
    });
    try {
      const child = await this.attachRuntime(inputBase, runtime);
      this.queue.push(
        runtimeEvent(
          this.config,
          'thread.forked',
          { sourceThreadId: input.threadId, forkPoint: input.entryId },
          { threadId: child.threadId },
        ),
      );
      return child;
    } catch (error) {
      await runtime.dispose().catch(() => undefined);
      this.sessionMcp?.release(inputBase.threadId);
      throw error;
    }
  }

  async compact(input: { threadId: ThreadId; instructions?: string }): Promise<void> {
    const context = this.requireSession(input.threadId);
    context.manualCompaction = true;
    try {
      await context.sdkSession.compact(input.instructions);
      this.publishContextUsage(context);
    } finally {
      context.manualCompaction = false;
    }
  }

  async cancelCompaction(threadId: ThreadId): Promise<void> {
    await this.interruptTurn({ threadId });
  }

  stats(threadId: ThreadId): unknown {
    return this.requireSession(threadId).sdkSession.getSessionStats();
  }

  async setModel(input: { threadId: ThreadId; model: string }): Promise<void> {
    const context = this.requireSession(input.threadId);
    const model = this.findModel(context.sdkSession.modelRuntime, input.model);
    if (!model)
      throw new HearthRuntimeError(
        'MODEL_NOT_FOUND',
        `Pi model ${input.model} is unavailable.`,
        false,
        'pi',
      );
    await context.sdkSession.setModel(model);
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
        'thread.metadata.updated',
        { modelId: input.model },
        { threadId: input.threadId },
      ),
    );
    this.queue.push(
      runtimeEvent(
        this.config,
        'pi.model.updated',
        { model: input.model },
        { threadId: input.threadId },
      ),
    );
    this.queue.push(
      runtimeEvent(
        this.config,
        'session.state.changed',
        { modelSelection: context.session.modelSelection },
        { threadId: input.threadId },
      ),
    );
  }

  setThinkingLevel(input: { threadId: ThreadId; level: string }): void {
    const context = this.requireSession(input.threadId);
    context.sdkSession.setThinkingLevel(input.level);
    this.queue.push(
      runtimeEvent(
        this.config,
        'pi.thinking.updated',
        { level: input.level },
        { threadId: input.threadId },
      ),
    );
  }

  listSkills(threadId: ThreadId): unknown {
    return this.requireSession(threadId).sdkSession.resourceLoader.getSkills();
  }
  async discoverSkills(
    signal: AbortSignal,
    input: ProviderSkillDiscoveryInput,
  ): Promise<ProviderDiscoveredSkill[]> {
    if (signal.aborted) throw signal.reason;
    const sdk: any = await loadPiSdk();
    const loader = new sdk.DefaultResourceLoader({
      cwd: input.cwd,
      agentDir: this.agentDir(),
      noExtensions: true,
      noPromptTemplates: true,
      noThemes: true,
      noContextFiles: true,
    });
    await loader.reload();
    if (signal.aborted) throw signal.reason;
    return loader
      .getSkills()
      .skills.filter((skill: any) => input.includeProject || skill.sourceInfo?.scope !== 'project')
      .map((skill: any) => ({
        name: skill.name,
        description: skill.description ?? '',
        scope:
          skill.sourceInfo?.scope === 'project'
            ? 'project'
            : skill.sourceInfo?.origin === 'package'
              ? 'plugin'
              : 'personal',
        path: skill.filePath,
        ...(skill.sourceInfo?.origin === 'package' && typeof skill.sourceInfo?.source === 'string'
          ? { sourceName: skill.sourceInfo.source }
          : {}),
        enabled: true,
        invocation: `skill:${skill.name}`,
        execution: 'native' as const,
      }));
  }
  listExtensions(threadId: ThreadId): unknown {
    return this.requireSession(threadId).sdkSession.resourceLoader.getExtensions();
  }
  listAgents(threadId: ThreadId): unknown {
    return this.requireSession(threadId).sdkSession.resourceLoader.getAgentsFiles();
  }
  listCommands(threadId: ThreadId): unknown {
    const session = this.requireSession(threadId).sdkSession;
    return {
      prompts: session.promptTemplates,
      skills: session.resourceLoader.getSkills().skills,
    };
  }
  async reloadResources(threadId: ThreadId): Promise<unknown> {
    const context = this.requireSession(threadId);
    await context.sdkSession.reload();
    const resources = {
      skills: context.sdkSession.resourceLoader.getSkills(),
      extensions: context.sdkSession.resourceLoader.getExtensions(),
      agents: context.sdkSession.resourceLoader.getAgentsFiles(),
    };
    this.queue.push(runtimeEvent(this.config, 'pi.resources.updated', { resources }, { threadId }));
    return resources;
  }
  async runCommand(input: {
    threadId: ThreadId;
    command: string;
    arguments?: string;
  }): Promise<void> {
    await this.requireSession(input.threadId).sdkSession.prompt(
      `/${input.command}${input.arguments ? ` ${input.arguments}` : ''}`,
    );
  }
  respondExtensionUi(input: {
    threadId: ThreadId;
    requestId: string;
    value?: unknown;
    cancelled?: boolean;
  }): void {
    const context = this.requireSession(input.threadId);
    const resolve = context.extensionUi.get(input.requestId);
    if (!resolve)
      throw new HearthRuntimeError(
        'EXTENSION_UI_NOT_FOUND',
        `Unknown Pi extension UI request ${input.requestId}.`,
        false,
        'pi',
      );
    context.extensionUi.delete(input.requestId);
    resolve(input.cancelled ? undefined : input.value);
  }

  async stopSession(threadId: ThreadId): Promise<void> {
    const context = this.sessions.get(threadId);
    if (!context) return;
    this.stopUsagePolling(context);
    for (const resolve of context.extensionUi.values()) resolve(undefined);
    context.extensionUi.clear();
    context.unsubscribe();
    await context.sessionRuntime.dispose().catch(() => undefined);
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

  private async discoverModels(signal: AbortSignal): Promise<ProviderModel[]> {
    const models = await this.discoverModelsWithRpc(signal);
    if (signal.aborted) throw signal.reason;
    const sdk: any = await loadPiSdk();
    const services = await sdk.createAgentSessionServices({
      cwd: process.cwd(),
      agentDir: this.agentDir(),
    });
    return filterPiModelsForRuntime(models, services.modelRuntime);
  }

  /** Discovers the installed CLI's account-specific models through its JSON-line RPC mode. */
  private async discoverModelsWithRpc(signal: AbortSignal): Promise<ProviderModel[]> {
    if (signal.aborted) throw signal.reason;
    const child = spawn(
      this.config.binaryPath,
      [
        '--mode',
        'rpc',
        '--no-session',
        '--no-skills',
        '--no-prompt-templates',
        '--no-context-files',
      ],
      {
        env: {
          ...providerEnvironment(this.config),
          PI_CODING_AGENT_DIR: this.agentDir(),
          PI_SKIP_VERSION_CHECK: '1',
        },
        stdio: ['pipe', 'pipe', 'ignore'],
      },
    );
    this.processRegistry?.track(child);
    const responses = new Map<
      string,
      { resolve(value: unknown): void; reject(error: Error): void }
    >();
    const rejectPending = (error: Error) => {
      for (const response of responses.values()) response.reject(error);
      responses.clear();
    };
    child.once('error', rejectPending);
    child.once('exit', () => rejectPending(new Error('Pi RPC process exited before responding.')));
    let stdoutBuffer = '';
    child.stdout.setEncoding('utf8');
    child.stdout.on('data', (chunk: string) => {
      stdoutBuffer += chunk;
      const lines = stdoutBuffer.split(/\r?\n/);
      stdoutBuffer = lines.pop() ?? '';
      for (const line of lines) {
        try {
          const value = JSON.parse(line) as unknown;
          const record = asRecord(value);
          const requestId = readString(record, 'id');
          if (requestId) responses.get(requestId)?.resolve(value);
        } catch {
          // Ignore non-protocol stdout emitted by older CLI builds.
        }
      }
    });
    const stop = () => child.kill('SIGTERM');
    signal.addEventListener('abort', stop, { once: true });
    const request = (requestId: string, type: string): Promise<unknown> =>
      new Promise((resolve, reject) => {
        const timeout = setTimeout(() => {
          responses.delete(requestId);
          reject(new Error(`Pi RPC ${type} timed out.`));
        }, 10_000);
        responses.set(requestId, {
          resolve: (value) => {
            clearTimeout(timeout);
            responses.delete(requestId);
            resolve(value);
          },
          reject: (error) => {
            clearTimeout(timeout);
            responses.delete(requestId);
            reject(error);
          },
        });
        child.stdin.write(`${JSON.stringify({ id: requestId, type })}\n`, (error) => {
          if (error) {
            clearTimeout(timeout);
            responses.delete(requestId);
            reject(error);
          }
        });
      });
    try {
      const available = await request('hearth-models', 'get_available_models');
      const state = await request('hearth-state', 'get_state').catch(() => undefined);
      return this.parseRpcModels(available, state);
    } finally {
      signal.removeEventListener('abort', stop);
      child.kill('SIGTERM');
      await new Promise<void>((resolve) => {
        if (child.exitCode !== null || child.signalCode !== null) resolve();
        else {
          let settled = false;
          const finish = (): void => {
            if (settled) return;
            settled = true;
            clearTimeout(force);
            resolve();
          };
          const force = setTimeout(() => {
            child.kill('SIGKILL');
            const fallback = setTimeout(finish, 2_000);
            fallback.unref();
          }, 2_000);
          force.unref();
          child.once('exit', finish);
          child.once('error', finish);
        }
      });
    }
  }

  /** Maps RPC responses to stable model metadata used by the shared catalog. */
  private parseRpcModels(availableValue: unknown, stateValue: unknown): ProviderModel[] {
    const available = asRecord(availableValue);
    const availableData = asRecord(available?.data);
    const values = Array.isArray(availableData?.models) ? availableData.models : [];
    const state = asRecord(asRecord(stateValue)?.data);
    const currentModel = asRecord(state?.model);
    const defaultId =
      readString(currentModel, 'provider') && readString(currentModel, 'id')
        ? `${readString(currentModel, 'provider')}/${readString(currentModel, 'id')}`
        : undefined;
    const currentThinking = readString(state, 'thinkingLevel');
    return values.flatMap((value) => {
      const model = asRecord(value);
      const provider = readString(model, 'provider');
      const modelId = readString(model, 'id');
      if (!provider || !modelId) return [];
      const idValue = `${provider}/${modelId}`;
      const levelMap = asRecord(model?.thinkingLevelMap);
      const contextWindowTokens = readPositiveNumber(model?.contextWindow);
      const reasoningEfforts =
        model?.reasoning === true
          ? [REASONING_EFFORT_OFF, 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'].filter(
              (level) => {
                if (levelMap?.[level] === null) return false;
                if (level === 'xhigh' || level === 'max') return levelMap?.[level] !== undefined;
                return true;
              },
            )
          : [];
      const isDefault = idValue === defaultId;
      return [
        {
          id: idValue,
          name: readString(model, 'name') ?? modelId,
          provider,
          reasoning: reasoningEfforts.length > 0,
          isDefault,
          reasoningEfforts,
          defaultReasoningEffort:
            isDefault && currentThinking && reasoningEfforts.includes(currentThinking)
              ? currentThinking
              : reasoningEfforts.includes('medium')
                ? 'medium'
                : reasoningEfforts[0],
          supportsAutoReasoning: false,
          serviceTiers: [],
          ...(contextWindowTokens ? { contextWindowTokens } : {}),
          availability: 'available' as const,
        },
      ];
    });
  }

  private async createSessionRuntime(
    sdk: any,
    input: StartSessionInput & { threadId: ThreadId },
    sessionManager: any,
    sessionStartEvent?: SessionStartEvent,
  ): Promise<any> {
    const agentDir = this.agentDir();
    const createRuntime = async (options: {
      cwd: string;
      agentDir: string;
      sessionManager: any;
      sessionStartEvent?: SessionStartEvent;
    }) => {
      const mcp = await loadPiMcpSupport();
      const bindings = (await this.sessionMcp?.prepare(this.config, input.threadId)) ?? [];
      const services = await sdk.createAgentSessionServices({
        cwd: options.cwd,
        agentDir: options.agentDir,
        resourceLoaderOptions: {
          extensionFactories: [
            {
              name: 'codemode',
              builtin: true,
              replaceable: true,
              factory: sdk.createCodemodeExtension(),
            },
            {
              name: 'tool-search',
              builtin: true,
              replaceable: true,
              factory: sdk.createToolSearchExtension(),
            },
            {
              name: 'mcp',
              builtin: true,
              replaceable: true,
              factory: sdk.createMcpExtension({
                loadConfig: (ctx: import('@earendil-works/pi-coding-agent').ExtensionContext) => {
                  const loaded = mcp.loadMcpConfig({
                    agentDir: options.agentDir,
                    cwd: ctx.cwd,
                    projectTrusted: ctx.isProjectTrusted(),
                  });
                  const aliases = allocateSessionMcpAliases(
                    bindings,
                    new Set(loaded.servers.map((server) => server.name)),
                  );
                  return {
                    ...loaded,
                    servers: [
                      ...loaded.servers.filter(
                        (server) => !bindings.some((binding) => binding.name === server.name),
                      ),
                      ...aliases.map((binding) => ({
                        name: binding.alias,
                        config: {
                          type: 'http' as const,
                          url: binding.url,
                          headers: binding.headers,
                          enabled: binding.enabled,
                        },
                        source: 'Hearth',
                        scope: 'extension' as const,
                      })),
                    ],
                  };
                },
                credentials: mcp.createCredentials(options.agentDir),
                logPath: join(options.agentDir, 'mcp.log'),
              }),
            },
          ],
        },
      });
      const model = input.modelSelection
        ? this.findModel(services.modelRuntime, input.modelSelection.model)
        : undefined;
      if (input.modelSelection && !model)
        throw new HearthRuntimeError(
          'MODEL_NOT_FOUND',
          `Pi model ${input.modelSelection.model} is unavailable.`,
          false,
          'pi',
        );
      const result = await sdk.createAgentSessionFromServices({
        services,
        sessionManager: options.sessionManager,
        sessionStartEvent: options.sessionStartEvent,
        ...(model ? { model } : {}),
        ...(this.chatAgentTools
          ? { customTools: await this.managedAgentTools(sdk, input.threadId) }
          : {}),
      });
      return { ...result, services, diagnostics: services.diagnostics };
    };
    return sdk.createAgentSessionRuntime(createRuntime, {
      cwd: input.cwd,
      agentDir,
      sessionManager,
      sessionStartEvent,
    });
  }

  private async managedAgentTools(sdk: any, threadId: ThreadId): Promise<any[]> {
    const { Type } = await loadPiAi();
    const execute = this.chatAgentTools!;
    const agentId = Type.String({ minLength: 1 });
    const parameters: Record<ChatAgentToolName, unknown> = {
      create_agent: Type.Object({
        title: Type.String({ minLength: 1 }),
        prompt: Type.String({ minLength: 1 }),
      }),
      send_agent_input: Type.Object({ agent_id: agentId, prompt: Type.String({ minLength: 1 }) }),
      list_agents: Type.Object({}),
      manage_agent: Type.Object({
        agent_id: agentId,
        action: Type.Union([
          Type.Literal('cancel'),
          Type.Literal('detach'),
          Type.Literal('archive'),
        ]),
      }),
    };
    return CHAT_AGENT_TOOLS.map((tool) =>
      sdk.defineTool({
        name: tool.name,
        label: tool.label,
        description: tool.description,
        parameters: parameters[tool.name],
        execute: async (_toolCallId: string, input: Record<string, unknown>) => {
          const { text, isError, result } = await runChatAgentTool(
            execute,
            threadId,
            tool.name,
            input,
          );
          if (isError) throw new Error(text);
          return { content: [{ type: 'text', text }], details: result };
        },
      }),
    );
  }

  private async attachRuntime(
    input: StartSessionInput & { threadId: ThreadId },
    sessionRuntime: any,
  ): Promise<ProviderSession> {
    const sdkSession = sessionRuntime.session;
    const effort = getReasoningEffort(input.modelSelection);
    if (effort) sdkSession.setThinkingLevel(effort);
    const actualFile = sdkSession.sessionFile as string | undefined;
    if (!actualFile)
      throw new HearthRuntimeError(
        'PI_SESSION_NOT_PERSISTED',
        'Pi did not create a persistent session file.',
        false,
        'pi',
      );
    const timestamp = now();
    const session: ProviderSession = {
      threadId: input.threadId,
      providerInstanceId: this.config.instanceId,
      provider: 'pi',
      status: 'ready',
      cwd: input.cwd,
      runtimeMode: input.runtimeMode,
      ...(input.modelSelection ? { modelSelection: input.modelSelection } : {}),
      resumeCursor: {
        provider: 'pi',
        sessionId: sdkSession.sessionId,
        sessionFile: actualFile,
      },
      createdAt: timestamp,
      updatedAt: timestamp,
    };
    const context: PiContext = {
      session,
      sdkSession,
      sessionRuntime,
      unsubscribe: () => undefined,
      extensionUi: new Map(),
      usagePollGeneration: 0,
      manualCompaction: false,
    };
    context.unsubscribe = sdkSession.subscribe((event: unknown) =>
      this.handleEvent(context, event),
    );
    this.sessions.set(input.threadId, context);
    await sdkSession.bindExtensions({
      uiContext: this.createExtensionUiContext(context),
    });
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

  private createExtensionUiContext(context: PiContext): any {
    const request = (
      operation: string,
      payload: Record<string, unknown>,
      transform: (value: unknown) => unknown = (value) => value,
    ) => {
      const requestId = id();
      this.queue.push(
        runtimeEvent(
          this.config,
          'pi.extensionUi.requested',
          { operation, ...payload },
          { threadId: context.session.threadId, requestId },
        ),
      );
      return new Promise((resolve) =>
        context.extensionUi.set(requestId, (value) => resolve(transform(value))),
      );
    };
    const update = (operation: string, payload: Record<string, unknown>) => {
      this.queue.push(
        runtimeEvent(
          this.config,
          'pi.extensionUi.updated',
          { operation, ...payload },
          { threadId: context.session.threadId },
        ),
      );
    };
    return {
      select: (title: string, options: string[], config?: unknown) =>
        request('select', { title, options, config }, (value) =>
          typeof value === 'string' ? value : undefined,
        ),
      confirm: (title: string, message: string, config?: unknown) =>
        request('confirm', { title, message, config }, Boolean),
      input: (title: string, placeholder?: string, config?: unknown) =>
        request('input', { title, placeholder, config }, (value) =>
          typeof value === 'string' ? value : undefined,
        ),
      editor: (title: string, prefill?: string) =>
        request('editor', { title, prefill }, (value) =>
          typeof value === 'string' ? value : undefined,
        ),
      custom: async () => {
        update('notify', { message: 'Custom extension UI is unavailable.', type: 'warning' });
        return undefined;
      },
      notify: (message: string, type?: string) => update('notify', { message, type }),
      setStatus: (key: string, value?: string) => update('setStatus', { key, value }),
      setWorkingMessage: (message?: string) => update('setWorkingMessage', { message }),
      setWorkingVisible: (visible: boolean) => update('setWorkingVisible', { visible }),
      setWorkingIndicator: (options?: unknown) => update('setWorkingIndicator', { options }),
      setHiddenThinkingLabel: (label?: string) => update('setHiddenThinkingLabel', { label }),
      setWidget: (key: string) => update('setWidget', { key }),
      setFooter: () => update('setFooter', {}),
      setHeader: () => update('setHeader', {}),
      setTitle: (title: string) => update('setTitle', { title }),
      pasteToEditor: (text: string) => update('pasteToEditor', { text }),
      setEditorText: (text: string) => update('setEditorText', { text }),
      getEditorText: () => '',
      onTerminalInput: () => () => undefined,
      addAutocompleteProvider: () => undefined,
      setEditorComponent: () => undefined,
      getEditorComponent: () => undefined,
      theme: {},
      getAllThemes: () => [],
      getTheme: () => undefined,
      setTheme: () => ({
        success: false,
        error: 'Themes are not available in the desktop runtime.',
      }),
      getToolsExpanded: () => false,
      setToolsExpanded: (expanded: boolean) => update('setToolsExpanded', { expanded }),
    };
  }

  private agentDir(): string {
    const value = this.config.agentDir || '~/.pi/agent';
    return value.startsWith('~/') ? join(homedir(), value.slice(2)) : value;
  }

  private findModel(modelRuntime: any, value: string): any {
    const separator = value.indexOf('/');
    return separator > 0
      ? modelRuntime.getModel(value.slice(0, separator), value.slice(separator + 1))
      : modelRuntime.getModels().find((model: any) => model.id === value);
  }

  private handleEvent(context: PiContext, value: unknown): void {
    const event = asRecord(value);
    const type = readString(event, 'type') ?? '';
    const turnId = context.session.activeTurnId;
    // Public message_end precedes SDK persistence; the next event can resolve the saved entry.
    if (turnId && context.submittedUserMessage && !context.submittedUserEntryId) {
      const userEntry = context.sdkSession.sessionManager
        ?.getBranch()
        .find(
          (entry: any) =>
            entry.type === 'message' && entry.message === context.submittedUserMessage,
        );
      if (userEntry?.id) {
        context.submittedUserEntryId = userEntry.id;
        this.queue.push(
          runtimeEvent(
            this.config,
            'message.user.bound',
            {},
            {
              threadId: context.session.threadId,
              turnId,
              providerRefs: { sessionId: context.sdkSession.sessionId, entryId: userEntry.id },
            },
          ),
        );
      }
    }
    const entryId = readString(event, 'entryId') ?? readString(event, 'messageId');
    const providerRefs = {
      sessionId: context.sdkSession.sessionId,
      ...(entryId ? { entryId } : {}),
    };
    if (type === 'message_start') {
      const message = asRecord(event?.message);
      if (message?.role === 'assistant')
        context.currentMessageId =
          entryId ?? (typeof message.timestamp === 'number' ? String(message.timestamp) : id());
    } else if (type === 'message_update') {
      const assistantEvent = asRecord(event?.assistantMessageEvent);
      const assistantEventType = readString(assistantEvent, 'type');
      const delta = readString(assistantEvent, 'delta');
      const contentIndex =
        typeof assistantEvent?.contentIndex === 'number'
          ? String(assistantEvent.contentIndex)
          : undefined;
      const blockId =
        [entryId ?? context.currentMessageId, contentIndex].filter(Boolean).join(':') || undefined;
      if (delta && (assistantEventType === 'text_delta' || assistantEventType === 'thinking_delta'))
        this.queue.push(
          contentDeltaEvent(
            this.config,
            {
              delta,
              stream: assistantEventType === 'thinking_delta' ? 'reasoning' : 'assistant',
              ...(blockId ? { blockId } : {}),
            },
            {
              threadId: context.session.threadId,
              turnId,
              ...(entryId ? { itemId: entryId } : {}),
              providerRefs,
            },
          ),
        );
    } else if (type === 'message_end') {
      const message = asRecord(event?.message);
      if (message?.role === 'user' && !context.submittedUserMessage)
        context.submittedUserMessage = message;
      if (message?.role === 'assistant')
        context.outcome = {
          status:
            message.stopReason === 'error'
              ? 'failed'
              : message.stopReason === 'aborted'
                ? 'interrupted'
                : 'completed',
          message: readString(message, 'errorMessage'),
        };
      if (message?.role === 'assistant' && Array.isArray(message.content)) {
        for (const [index, block] of message.content.entries()) {
          const item = asRecord(block);
          const text =
            item?.type === 'text'
              ? readString(item, 'text')
              : item?.type === 'thinking'
                ? readString(item, 'thinking')
                : undefined;
          if (text !== undefined)
            this.queue.push(
              runtimeEvent(
                this.config,
                'content.completed',
                {
                  delta: text,
                  stream: item?.type === 'thinking' ? 'reasoning' : 'assistant',
                  blockId: [entryId ?? context.currentMessageId, String(index)]
                    .filter(Boolean)
                    .join(':'),
                },
                { threadId: context.session.threadId, turnId, providerRefs },
              ),
            );
        }
      }
    } else if (
      type === 'tool_execution_start' ||
      type === 'tool_execution_update' ||
      type === 'tool_execution_end'
    ) {
      const eventType =
        type === 'tool_execution_start'
          ? 'item.started'
          : type === 'tool_execution_end'
            ? 'item.completed'
            : 'item.updated';
      const toolName = readString(event, 'toolName') ?? 'Tool';
      const input = event?.args;
      const result = event?.result ?? event?.partialResult;
      const presentation = toolPresentation(toolName, input);
      const detail = toolDetail(result);
      this.queue.push(
        toolActivityEvent(
          this.config,
          eventType,
          {
            toolName,
            ...(readString(event, 'toolCallId')
              ? { toolCallId: readString(event, 'toolCallId') }
              : {}),
            itemType: toolItemType(toolName),
            ...presentation,
            status:
              type === 'tool_execution_end'
                ? event?.isError === true
                  ? 'failed'
                  : 'completed'
                : 'inProgress',
            ...(detail ? { detail } : {}),
            data: { event },
          },
          {
            threadId: context.session.threadId,
            turnId,
            itemId: readString(event, 'toolCallId'),
            providerRefs,
          },
        ),
      );
    } else if (type === 'agent_settled' && turnId) {
      // The SDK emits settled from finally, before a rejected prompt reaches us.
      if (context.promptPending) {
        context.settledWhilePrompting = true;
        return;
      }
      if (context.abortRequested) context.outcome = { status: 'interrupted' };
      this.stopUsagePolling(context);
      this.publishContextUsage(context, turnId);
      this.queue.push(
        runtimeEvent(
          this.config,
          context.outcome?.status === 'failed'
            ? 'turn.failed'
            : context.outcome?.status === 'interrupted'
              ? 'turn.interrupted'
              : 'turn.completed',
          context.outcome?.message ? { message: context.outcome.message } : {},
          { threadId: context.session.threadId, turnId, providerRefs },
        ),
      );
      context.session = {
        ...context.session,
        status:
          context.outcome?.status === 'failed'
            ? 'error'
            : context.outcome?.status === 'interrupted'
              ? 'interrupted'
              : 'ready',
        activeTurnId: undefined,
        updatedAt: now(),
      };
    } else if (type.includes('queue')) {
      this.queue.push(
        runtimeEvent(
          this.config,
          'pi.queue.updated',
          { event },
          { threadId: context.session.threadId, turnId },
        ),
      );
    } else if (type.includes('compact') && !context.manualCompaction) {
      const trigger = readString(event, 'reason') === 'manual' ? 'manual' : 'auto';
      const errorMessage = readString(event, 'errorMessage');
      const eventType = type.includes('end')
        ? event?.result !== undefined
          ? 'context.compaction.completed'
          : event?.aborted === true
            ? 'context.compaction.resolved'
            : 'context.compaction.failed'
        : 'context.compaction.started';
      this.queue.push(
        runtimeEvent(
          this.config,
          eventType,
          { trigger, ...(errorMessage ? { message: errorMessage } : {}) },
          { threadId: context.session.threadId, turnId },
        ),
      );
    } else if (type.includes('retry')) {
      this.queue.push(
        runtimeEvent(
          this.config,
          'pi.retry.updated',
          { event },
          { threadId: context.session.threadId, turnId },
        ),
      );
    } else if (type === 'thinking_level_changed') {
      this.queue.push(
        runtimeEvent(
          this.config,
          'pi.thinking.updated',
          { level: readString(event, 'level') },
          { threadId: context.session.threadId, turnId },
        ),
      );
    } else if (type === 'extension_ui_request') {
      const requestId = readString(event, 'id') ?? id();
      const respond =
        typeof event?.respond === 'function'
          ? (event.respond as (value: unknown) => void)
          : undefined;
      if (respond) context.extensionUi.set(requestId, respond);
      this.queue.push(
        runtimeEvent(
          this.config,
          'pi.extensionUi.requested',
          { request: { ...event, respond: undefined } },
          { threadId: context.session.threadId, requestId },
        ),
      );
    }
  }

  private startUsagePolling(context: PiContext, turnId: TurnId): void {
    this.stopUsagePolling(context);
    const generation = context.usagePollGeneration;
    const poll = () => {
      if (
        context.usagePollGeneration !== generation ||
        context.session.activeTurnId !== turnId ||
        this.sessions.get(context.session.threadId) !== context
      )
        return;
      this.publishContextUsage(context, turnId);
      context.usagePollTimer = setTimeout(poll, PI_USAGE_POLL_INTERVAL_MS);
      context.usagePollTimer.unref?.();
    };
    context.usagePollTimer = setTimeout(poll, PI_USAGE_POLL_INTERVAL_MS);
    context.usagePollTimer.unref?.();
  }

  private stopUsagePolling(context: PiContext): void {
    context.usagePollGeneration += 1;
    if (context.usagePollTimer) clearTimeout(context.usagePollTimer);
    context.usagePollTimer = undefined;
  }

  private publishContextUsage(context: PiContext, turnId?: TurnId): void {
    try {
      const stats = asRecord(context.sdkSession.getSessionStats());
      const usage = asRecord(stats?.contextUsage);
      const usedTokens = readNonnegativeNumber(usage?.tokens);
      const maxTokens = readPositiveNumber(usage?.contextWindow);
      if (usedTokens === undefined) return;
      if (context.lastUsage?.usedTokens === usedTokens && context.lastUsage.maxTokens === maxTokens)
        return;
      context.lastUsage = { usedTokens, ...(maxTokens ? { maxTokens } : {}) };
      this.queue.push(
        contextUsageEvent(this.config, 'pi.usage.updated', context.lastUsage, {
          threadId: context.session.threadId,
          turnId,
        }),
      );
    } catch {
      // Usage reporting must not affect the active turn.
    }
  }

  private failTurn(context: PiContext, error: unknown): void {
    this.stopUsagePolling(context);
    const turnId = context.session.activeTurnId;
    if (!turnId) return;
    if (turnId)
      this.queue.push(
        runtimeEvent(
          this.config,
          context.abortRequested ? 'turn.interrupted' : 'turn.failed',
          { message: error instanceof Error ? error.message : String(error) },
          { threadId: context.session.threadId, turnId },
        ),
      );
    context.session = {
      ...context.session,
      status: context.abortRequested ? 'interrupted' : 'error',
      activeTurnId: undefined,
      updatedAt: now(),
      lastError: error instanceof Error ? error.message : String(error),
    };
  }

  private requireSession(threadId: ThreadId): PiContext {
    const context = this.sessions.get(threadId);
    if (!context)
      throw new HearthRuntimeError(
        'SESSION_NOT_FOUND',
        `No Pi session for ${threadId}.`,
        false,
        'pi',
      );
    return context;
  }
}

/** Resolves the SDK-compatible session directory without depending on an unexported runtime helper. */
export function resolvePiSessionDirectory(cwd: string, agentDir: string): string {
  const safePath = `--${cwd.replace(/^[/\\]/, '').replace(/[/\\:]/g, '-')}--`;
  return join(agentDir, 'sessions', safePath);
}

/** Keeps the CLI catalog limited to models executable by Hearth's bundled Pi runtime. */
export function filterPiModelsForRuntime(
  models: readonly ProviderModel[],
  modelRuntime: { getModels(): readonly { provider: string; id: string }[] },
): ProviderModel[] {
  const runtimeModelIds = new Set(
    modelRuntime.getModels().map((model) => `${model.provider}/${model.id}`),
  );
  return models.filter(({ id: modelId }) => runtimeModelIds.has(modelId));
}

/** Extracts bounded plain text from Pi's text-block or scalar tool results. */
function toolDetail(value: unknown): string | undefined {
  if (typeof value === 'string') return value.trim() || undefined;
  const record = asRecord(value);
  if (!record) return undefined;
  if (typeof record.text === 'string') return record.text.trim() || undefined;
  const content = Array.isArray(record.content) ? record.content : [];
  const text = content
    .flatMap((entry) => {
      const block = asRecord(entry);
      return typeof block?.text === 'string' ? [block.text] : [];
    })
    .join('\n')
    .trim();
  return text || undefined;
}
