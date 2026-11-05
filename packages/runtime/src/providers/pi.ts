import { nativeSessionTitle, readAgentSessionChatTitle } from '../agent-session-title.ts';
import { PiSubagents } from './pi-subagents.ts';
import { providerEnvironment } from './shared.ts';
import type { ChatPlugins } from '../chat-plugins.ts';
import type { SessionMcpAccess } from '../managed-mcp.ts';
import { createPiCliSession } from './pi-cli-session.ts';
import type { ForkContextInput } from '../provider-adapter.ts';
import { homedir } from 'node:os';
import { join } from 'node:path';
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
  subagents?: PiSubagents;
  /** The first submitted user message is correlated with its persisted CLI entry. */
  submittedUserMessage?: Record<string, unknown>;
  submittedUserEntryId?: string;
  currentMessageId?: string;
  session: ProviderSession;
  cliSession: any;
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
  /** Invalidates sends waiting for startup or settings without blocking later turns. */
  sendGeneration: number;
}

const PI_USAGE_POLL_INTERVAL_MS = 3_000;

export class PiAdapter implements ProviderAdapter {
  chatPlugins?: ChatPlugins;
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

  async readSessionTitle(session: ProviderSession): Promise<string | undefined> {
    if (session.resumeCursor?.provider !== 'pi') return undefined;
    const active = this.sessions.get(session.threadId);
    if (active)
      return nativeSessionTitle((await active.cliSession.rpc.request('get_state')).sessionName);
    const title = await readAgentSessionChatTitle({
      kind: 'pi',
      providerSessionId: session.resumeCursor.sessionId,
      sessionFile: session.resumeCursor.sessionFile,
      config: {},
    });
    return title?.source === 'native' ? title.title : undefined;
  }

  async renameSession(session: ProviderSession, title: string): Promise<void> {
    if (session.resumeCursor?.provider !== 'pi') return;
    const active = this.sessions.get(session.threadId);
    if (active) {
      await active.cliSession.rpc.request('set_session_name', { name: title });
      return;
    }
    const access = await this.inspectSessionAccess(session);
    if (access.status === 'occupied') throw new Error('Pi session has an external writer.');
    await this.query(session.cwd, 'session-rename', {
      file: session.resumeCursor.sessionFile,
      sessionId: session.resumeCursor.sessionId,
      title,
    });
  }

  /** Lists sessions from the configured Pi data directory for the selected Workspace. */
  async listHistory(cwd: string): Promise<NativeHistorySession[]> {
    const sessions = await this.query(cwd, 'history-list', {
      cwd,
      sessionDir: resolvePiSessionDirectory(cwd, this.agentDir()),
    });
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
    const entries = await this.query(cwd, 'history-read', { file: sessionFile });
    const messages: NativeHistoryTranscript['messages'] = [];
    const activities: NativeHistoryTranscript['activities'] = [];
    let sourceOrdinal = 0;
    for (const entryValue of entries) {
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
    let installed = false;
    let version: string | null = null;
    try {
      if (signal.aborted) throw signal.reason;
      const output = await runCommand(this.config.binaryPath, ['--version'], this.config, signal);
      installed = true;
      version = output.stdout.trim() || output.stderr.trim() || null;
      const models = await this.discoverModels(signal);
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
        status: installed ? 'error' : 'unavailable',
        installed,
        auth: { status: 'not_required' },
        version,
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
    let sessionRuntime: Awaited<ReturnType<typeof createPiCliSession>> | undefined;
    try {
      sessionRuntime = await this.createSessionRuntime(input, sessionFile);
      return await this.attachRuntime(input, sessionRuntime);
    } catch (error) {
      await sessionRuntime?.dispose();
      this.sessionMcp?.release(input.threadId);
      throw error;
    }
  }

  async sendTurn(input: SendTurnInput): Promise<TurnStartResult> {
    const pluginCalls = this.chatPlugins?.calls(input) ?? input.pluginCalls;
    if (pluginCalls?.length) input = { ...input, pluginCalls };
    const context = this.requireSession(input.threadId);
    const generation = context.sendGeneration ?? 0;
    const assertNotCancelled = () => {
      if (
        this.sessions.get(input.threadId) !== context ||
        (context.sendGeneration ?? 0) !== generation
      )
        throw new HearthRuntimeError(
          'TURN_CANCELLED',
          'Pi turn was cancelled before it started.',
          false,
          'pi',
        );
    };
    if (this.chatPlugins && pluginCalls?.length) {
      input =
        (
          await this.chatPlugins?.resolve(input, async (call) => {
            const resources = await context.cliSession.resources();
            return resources.skills.skills.some(
              (skill: any) => skill.name === call.name && skill.filePath === call.path,
            );
          })
        )?.input ?? input;
    }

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
    await context.cliSession.ready?.();
    assertNotCancelled();
    if (input.modelSelection) {
      const model = this.findModel(context.cliSession.modelRuntime, input.modelSelection.model);
      if (!model)
        throw new HearthRuntimeError(
          'MODEL_NOT_FOUND',
          `Pi model ${input.modelSelection.model} is unavailable.`,
          false,
          'pi',
        );
      await context.cliSession.setModel(model);
      assertNotCancelled();
    }
    const effort = getReasoningEffort(input.modelSelection);
    if (effort) await context.cliSession.setThinkingLevel(effort);
    assertNotCancelled();
    this.chatPlugins?.assertEnabled(pluginCalls);
    const turnId = TurnIdSchema.parse(id());
    this.queue.push(
      runtimeEvent(
        this.config,
        'turn.started',
        {},
        {
          threadId: input.threadId,
          turnId,
          providerRefs: { sessionId: context.cliSession.sessionId },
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
    void context.cliSession
      .prompt(input.input, {
        images: input.images?.map((image) => ({
          type: 'image',
          data: image.data,
          mimeType: image.mimeType,
        })),
      })
      .then(
        (response: { disposition?: string }) => {
          if (context.session.activeTurnId !== turnId) return;
          context.promptPending = false;
          if (!['started', 'queued', 'handled'].includes(response?.disposition ?? '')) {
            this.failTurn(context, new Error('Pi CLI lacks prompt dispositions. Upgrade Pi.'));
            return;
          }
          // A handled extension command may have started a model run.
          if (response.disposition === 'handled' && !context.settledWhilePrompting) {
            void context.cliSession
              .runState()
              .then((state: { busy: boolean }) => {
                if (context.session.activeTurnId === turnId && !state.busy)
                  this.handleEvent(context, { type: 'agent_settled' });
              })
              .catch((error: unknown) => this.failTurn(context, error));
          }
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
    context.sendGeneration = (context.sendGeneration ?? 0) + 1;
    context.outcome = { status: 'interrupted' };
    context.abortRequested = true;
    context.subagents?.close();
    context.subagents = undefined;
    this.stopUsagePolling(context);
    for (const resolve of context.extensionUi.values()) resolve(undefined);
    context.extensionUi.clear();
    await context.cliSession.abort();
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
    await context.cliSession.steer(input.input);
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
    await context.cliSession.followUp(input.input);
    this.queue.push(
      runtimeEvent(
        this.config,
        'pi.queue.updated',
        {
          operation: 'followUp',
          input: input.input,
          pending: (await context.cliSession.rpc.request('get_state')).pendingMessageCount,
        },
        { threadId: input.threadId, turnId: context.session.activeTurnId },
      ),
    );
  }

  async clearQueue(threadId: ThreadId): Promise<unknown> {
    const context = this.requireSession(threadId);
    const cleared = await context.cliSession.clearQueue();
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
    const sourceFile = source.cliSession.sessionFile as string | undefined;
    if (!sourceFile)
      throw new HearthRuntimeError(
        'PI_SESSION_NOT_PERSISTED',
        'Pi source session has no session file.',
        false,
        'pi',
      );
    const inputBase = {
      threadId: input.targetThreadId ?? ThreadIdSchema.parse(randomUUID()),
      providerInstanceId: source.session.providerInstanceId,
      cwd: source.session.cwd,
      runtimeMode: source.session.runtimeMode,
      modelSelection: source.session.modelSelection,
    };
    const runtime = await this.createSessionRuntime(inputBase, sourceFile, true).catch((error) => {
      this.sessionMcp?.release(inputBase.threadId);
      throw error;
    });
    // The child Thread is committed only after the fork succeeds. Route dialogs
    // through the live source Chat while replies still go to the target process.
    const forkRequests = new Set<string>();
    const unsubscribe = runtime.session.subscribe((event) => {
      if (event.type !== 'extension_ui_request') return;
      if (typeof event.id === 'string') forkRequests.add(event.id);
      this.handleEvent({ ...source, cliSession: runtime.session }, event);
    });
    try {
      await runtime.session.ready();
      const result = await runtime.session.bridge.request(runtime.session.rpc, 'fork', {
        entryId: input.entryId,
        position: input.position ?? 'at',
      });
      if (result.cancelled)
        throw new HearthRuntimeError(
          'PI_FORK_CANCELLED',
          'Pi cancelled the session fork.',
          false,
          'pi',
        );
      await runtime.session.refresh();
    } catch (error) {
      await runtime.dispose();
      this.sessionMcp?.release(inputBase.threadId);
      throw error;
    } finally {
      unsubscribe();
      for (const requestId of forkRequests) {
        const cancel = source.extensionUi.get(requestId);
        if (!cancel) continue;
        source.extensionUi.delete(requestId);
        cancel(undefined);
        this.queue.push(
          runtimeEvent(
            this.config,
            'userInput.resolved',
            { cancelled: true },
            {
              threadId: input.threadId,
              requestId,
            },
          ),
        );
      }
    }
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
      await context.cliSession.compact(input.instructions);
      this.publishContextUsage(context);
    } finally {
      context.manualCompaction = false;
    }
  }

  async cancelCompaction(threadId: ThreadId): Promise<void> {
    await this.interruptTurn({ threadId });
  }

  stats(threadId: ThreadId): unknown {
    return this.requireSession(threadId).cliSession.getSessionStats();
  }

  async setModel(input: { threadId: ThreadId; model: string }): Promise<void> {
    const context = this.requireSession(input.threadId);
    await context.cliSession.ready();
    const model = this.findModel(context.cliSession.modelRuntime, input.model);
    if (!model)
      throw new HearthRuntimeError(
        'MODEL_NOT_FOUND',
        `Pi model ${input.model} is unavailable.`,
        false,
        'pi',
      );
    await context.cliSession.setModel(model);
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

  async setThinkingLevel(input: { threadId: ThreadId; level: string }): Promise<void> {
    const context = this.requireSession(input.threadId);
    await context.cliSession.setThinkingLevel(input.level);
    this.queue.push(
      runtimeEvent(
        this.config,
        'pi.thinking.updated',
        { level: input.level },
        { threadId: input.threadId },
      ),
    );
  }

  async listSkills(threadId: ThreadId): Promise<unknown> {
    return (await this.requireSession(threadId).cliSession.resources()).skills;
  }
  async discoverSkills(
    signal: AbortSignal,
    input: ProviderSkillDiscoveryInput,
  ): Promise<ProviderDiscoveredSkill[]> {
    if (signal.aborted) throw signal.reason;
    const resources = await this.query(input.cwd, 'resources', {}, signal);
    return resources.skills.skills
      .filter((skill: any) => input.includeProject || skill.sourceInfo?.scope !== 'project')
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
  async listExtensions(threadId: ThreadId): Promise<unknown> {
    return (await this.requireSession(threadId).cliSession.resources()).extensions;
  }
  async listAgents(threadId: ThreadId): Promise<unknown> {
    return (await this.requireSession(threadId).cliSession.resources()).agents;
  }
  async listCommands(threadId: ThreadId): Promise<unknown> {
    const resources = await this.requireSession(threadId).cliSession.resources();
    return { prompts: resources.prompts, skills: resources.skills.skills };
  }
  async reloadResources(threadId: ThreadId): Promise<unknown> {
    const context = this.requireSession(threadId);
    await context.cliSession.reload();
    const resources = await context.cliSession.resources();
    this.queue.push(runtimeEvent(this.config, 'pi.resources.updated', { resources }, { threadId }));
    return resources;
  }
  async runCommand(input: {
    threadId: ThreadId;
    command: string;
    arguments?: string;
  }): Promise<void> {
    await this.requireSession(input.threadId).cliSession.prompt(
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
    this.chatPlugins?.forget(threadId);
    const context = this.sessions.get(threadId);
    if (!context) return;
    context.sendGeneration = (context.sendGeneration ?? 0) + 1;
    this.stopUsagePolling(context);
    for (const resolve of context.extensionUi.values()) resolve(undefined);
    context.extensionUi.clear();
    context.subagents?.close();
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

  private async query(
    cwd: string,
    operation: string,
    input: unknown = {},
    signal?: AbortSignal,
  ): Promise<any> {
    if (signal?.aborted) throw signal.reason;
    const runtime = await createPiCliSession({
      config: this.config,
      cwd,
      agentDir: this.agentDir(),
      query: operation.startsWith('history-') ? 'history' : 'resources',
      registry: this.processRegistry,
      signal,
    });
    const abort = () => {
      void runtime.dispose();
    };
    signal?.addEventListener('abort', abort, { once: true });
    try {
      if (signal?.aborted) throw signal.reason;
      return await runtime.session.bridge.request(runtime.session.rpc, operation, input);
    } finally {
      signal?.removeEventListener('abort', abort);
      await runtime.dispose();
    }
  }

  private async discoverModels(signal: AbortSignal): Promise<ProviderModel[]> {
    const runtime = await createPiCliSession({
      config: this.config,
      cwd: process.cwd(),
      agentDir: this.agentDir(),
      query: 'models',
      registry: this.processRegistry,
      signal,
    });
    try {
      const available = await runtime.session.rpc.request('get_available_models', {}, { signal });
      const state = await runtime.session.rpc.request('get_state', {}, { signal });
      return this.parseRpcModels({ data: available }, { data: state });
    } finally {
      await runtime.dispose();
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
    input: StartSessionInput & { threadId: ThreadId },
    sessionFile?: string,
    fork = false,
  ) {
    const pluginLaunch = await this.chatPlugins?.prepare(
      input.threadId,
      {
        agent: 'pi',
        accountId: null,
        executable: this.config.binaryPath,
        args: [],
        environment: { ...providerEnvironment(this.config), PI_CODING_AGENT_DIR: this.agentDir() },
      },
      input.cwd,
    );
    const bindings = (await this.sessionMcp?.prepare(this.config, input.threadId)) ?? [];
    const runtime = await createPiCliSession({
      config: this.config,
      cwd: input.cwd,
      agentDir: this.agentDir(),
      sessionFile,
      pluginArgs: pluginLaunch?.args,
      fork,
      threadId: input.threadId,
      registry: this.processRegistry,
      bindings,
      ...(this.chatAgentTools
        ? {
            executeTool: async (name: string, args: Record<string, unknown>) => {
              const { text, isError, result } = await runChatAgentTool(
                this.chatAgentTools!,
                input.threadId,
                name as ChatAgentToolName,
                args,
              );
              if (isError) throw new Error(text);
              return { content: [{ type: 'text', text }], details: result };
            },
          }
        : {}),
    });
    try {
      if (input.modelSelection && !fork) {
        const model = this.findModel(runtime.session.modelRuntime, input.modelSelection.model);
        if (!model) throw new Error(`Pi model ${input.modelSelection.model} is unavailable.`);
        await runtime.session.setModel(model);
      }
      return runtime;
    } catch (error) {
      await runtime.dispose();
      throw error;
    }
  }

  private async attachRuntime(
    input: StartSessionInput & { threadId: ThreadId },
    sessionRuntime: any,
  ): Promise<ProviderSession> {
    const cliSession = sessionRuntime.session;
    const effort = getReasoningEffort(input.modelSelection);
    if (effort) await cliSession.setThinkingLevel(effort);
    const actualFile = cliSession.sessionFile as string | undefined;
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
        sessionId: cliSession.sessionId,
        sessionFile: actualFile,
      },
      createdAt: timestamp,
      updatedAt: timestamp,
    };
    const context: PiContext = {
      session,
      cliSession,
      sessionRuntime,
      unsubscribe: () => undefined,
      extensionUi: new Map(),
      usagePollGeneration: 0,
      manualCompaction: false,
      sendGeneration: 0,
    };
    this.sessions.set(input.threadId, context);
    if (nativeSessionTitle(cliSession.sessionName))
      this.queue.push(
        runtimeEvent(
          this.config,
          'thread.metadata.updated',
          { title: cliSession.sessionName },
          { threadId: input.threadId },
        ),
      );
    context.unsubscribe = cliSession.subscribe((event: unknown) =>
      this.handleEvent(context, event),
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
    context.subagents ??= new PiSubagents(this.config, context.session.threadId, (event) =>
      this.queue.push(event),
    );
    context.subagents.handle(value, turnId);
    if (
      type === 'extension_ui_request' &&
      typeof event?.message === 'string' &&
      event.message.startsWith('HEARTH_CHILD_SESSION ')
    )
      return;
    if (type === 'hearth_process_exit') {
      this.failTurn(context, new Error(readString(event, 'error') ?? 'Pi CLI exited.'));
      context.subagents?.close();
      context.unsubscribe();
      void context.sessionRuntime.dispose();
      this.sessions.delete(context.session.threadId);
      this.sessionMcp?.release(context.session.threadId);
      this.queue.push(
        runtimeEvent(
          this.config,
          'session.exited',
          { reason: 'process-exited' },
          { threadId: context.session.threadId },
        ),
      );
      return;
    }
    const entryId = readString(event, 'entryId') ?? readString(event, 'messageId');
    const providerRefs = {
      sessionId: context.cliSession.sessionId,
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
      if (message?.role === 'user' && !context.submittedUserMessage) {
        context.submittedUserMessage = message;
        void context.cliSession
          .userEntry(message.timestamp)
          .then((result: any) => {
            if (result.entryId)
              this.queue.push(
                runtimeEvent(
                  this.config,
                  'message.user.bound',
                  {},
                  {
                    threadId: context.session.threadId,
                    turnId,
                    providerRefs: {
                      sessionId: context.cliSession.sessionId,
                      entryId: result.entryId,
                    },
                  },
                ),
              );
          })
          .catch((error: unknown) => this.failTurn(context, error));
      }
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
      // Settlement can arrive before the correlated prompt preflight response.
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
      const respond = (value: unknown) => {
        void context.cliSession.rpc
          .send({
            type: 'extension_ui_response',
            id: requestId,
            ...(value === undefined
              ? { cancelled: true }
              : event?.method === 'confirm'
                ? { confirmed: Boolean(value) }
                : { value }),
          })
          .catch((error: unknown) => this.failTurn(context, error));
      };
      const interactive = ['select', 'confirm', 'input', 'editor'].includes(String(event?.method));
      if (interactive) context.extensionUi.set(requestId, respond);
      this.queue.push(
        runtimeEvent(
          this.config,
          interactive ? 'pi.extensionUi.requested' : 'pi.extensionUi.updated',
          { operation: event?.method, ...event },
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

  private async publishContextUsage(context: PiContext, turnId?: TurnId): Promise<void> {
    try {
      const stats = asRecord(await context.cliSession.getSessionStats());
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

/** Resolves the CLI-compatible session directory without depending on an unexported runtime helper. */
export function resolvePiSessionDirectory(cwd: string, agentDir: string): string {
  const safePath = `--${cwd.replace(/^[/\\]/, '').replace(/[/\\:]/g, '-')}--`;
  return join(agentDir, 'sessions', safePath);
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
