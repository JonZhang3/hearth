import type { ChildProcess } from 'node:child_process';
import { createServer } from 'node:net';
import { createOpencodeClient } from '@opencode-ai/sdk/v2/client';
import type { ApprovalResponseInput, ProviderCapabilities, ProviderInstanceConfig, ProviderModel, ProviderRuntimeEvent, ProviderSession, ProviderSnapshot, RuntimeMode, SendTurnInput, StartSessionInput, ThreadId, TurnId, TurnStartResult, UserInputResponse } from '@hearth/contracts';
import { TurnIdSchema } from '@hearth/contracts';
import { ThreadIdSchema } from '@hearth/contracts';
import { randomUUID } from 'node:crypto';
import type { InterruptTurnInput, ProviderAdapter, RecoverSessionInput } from '../provider-adapter';
import { HearthRuntimeError } from '../errors';
import { ProcessSupervisor } from '../process-supervisor';
import { asRecord, contentDeltaEvent, id, makeEventQueue, now, providerEnvironment, readString, runCommand, runtimeEvent, toolActivityEvent, toolItemType, toolPresentation } from './shared';

interface OpenCodeContext {
  session: ProviderSession;
  sessionId: string;
  client: any;
  abortEvents: AbortController;
  pendingPermissions: Set<string>;
  pendingQuestions: Set<string>;
}

const OPENCODE_AUTO_APPROVED_PERMISSIONS = new Set(['read', 'edit', 'glob', 'grep', 'list', 'todowrite', 'question', 'lsp', 'skill', 'repo_overview']);

export class OpenCodeAdapter implements ProviderAdapter {
  readonly kind = 'opencode' as const;
  readonly capabilities: ProviderCapabilities = {
    provider: 'opencode',
    resume: true,
    features: ['turn.steer', 'session.messages', 'session.fork', 'session.revert', 'session.unrevert', 'session.diff', 'commands.list', 'commands.run', 'agents.list', 'mcp.status', 'mcp.connect', 'mcp.disconnect', 'mcp.oauth', 'permission', 'question'],
  };
  private readonly queue = makeEventQueue();
  readonly events: AsyncIterable<ProviderRuntimeEvent> = this.queue;
  private readonly sessions = new Map<ThreadId, OpenCodeContext>();
  private readonly supervisor = new ProcessSupervisor();
  private server?: { url: string; child?: ChildProcess };

  constructor(readonly config: ProviderInstanceConfig) {}

  async probe(signal: AbortSignal): Promise<ProviderSnapshot> {
    const checkedAt = now();
    let installed = Boolean(this.config.serverUrl);
    try {
      let version: string | null = null;
      if (!this.config.serverUrl) {
        const output = await runCommand(this.config.binaryPath, ['--version'], this.config, signal);
        installed = true;
        version = output.stdout.trim() || output.stderr.trim() || null;
      }
      const server = await this.ensureServer();
      const client: any = this.createClient(server.url);
      const models = await this.readModels(client);
      return {
        instanceId: this.config.instanceId,
        kind: 'opencode',
        displayName: this.config.displayName,
        status: 'ready',
        installed: true,
        auth: { status: 'not_required' },
        version,
        models,
        capabilities: this.capabilities,
        checkedAt,
      };
    } catch (error) {
      return {
        instanceId: this.config.instanceId,
        kind: 'opencode',
        displayName: this.config.displayName,
        status: installed ? 'error' : 'unavailable',
        installed,
        auth: { status: 'unknown' },
        version: null,
        models: [],
        capabilities: this.capabilities,
        checkedAt,
        message: error instanceof Error ? error.message : String(error),
      };
    }
  }

  async listModels(signal: AbortSignal): Promise<ReadonlyArray<ProviderModel>> {
    if (signal.aborted) throw signal.reason;
    const server = await this.ensureServer();
    return this.readModels(this.createClient(server.url));
  }

  async startSession(input: StartSessionInput & { threadId: ThreadId }): Promise<ProviderSession> {
    return this.openSession(input);
  }

  async recoverSession({ session }: RecoverSessionInput): Promise<ProviderSession> {
    if (session.resumeCursor?.provider !== 'opencode') throw new HearthRuntimeError('RECOVERY_CURSOR_INVALID', 'OpenCode recovery cursor is missing.', false, 'opencode');
    return this.openSession(
      {
        threadId: session.threadId,
        providerInstanceId: session.providerInstanceId,
        cwd: session.cwd,
        runtimeMode: session.runtimeMode,
        modelSelection: session.modelSelection,
      },
      session.resumeCursor.sessionId,
    );
  }

  private async openSession(input: StartSessionInput & { threadId: ThreadId }, resumeSessionId?: string): Promise<ProviderSession> {
    await this.stopSession(input.threadId).catch(() => undefined);
    const server = await this.ensureServer();
    const client: any = this.createClient(server.url, input.cwd);
    let providerSession: Record<string, unknown> | undefined;
    if (resumeSessionId) {
      const response = await client.session.get({
        sessionID: resumeSessionId,
        directory: input.cwd,
      });
      providerSession = asRecord(response.data);
      if (!providerSession) throw new HearthRuntimeError('RECOVERY_SESSION_MISSING', `OpenCode session ${resumeSessionId} no longer exists.`, false, 'opencode');
    } else {
      const response = await client.session.create({
        title: `Hearth ${input.threadId}`,
        directory: input.cwd,
        permission: this.basePermissionRules(),
      });
      providerSession = asRecord(response.data);
    }
    const sessionId = readString(providerSession, 'id');
    if (!sessionId) throw new HearthRuntimeError('OPENCODE_PROTOCOL_ERROR', 'OpenCode did not return a session id.', false, 'opencode');
    const timestamp = now();
    const session: ProviderSession = {
      threadId: input.threadId,
      providerInstanceId: this.config.instanceId,
      provider: 'opencode',
      status: 'ready',
      cwd: input.cwd,
      runtimeMode: input.runtimeMode,
      ...(input.modelSelection ? { modelSelection: input.modelSelection } : {}),
      resumeCursor: { provider: 'opencode', sessionId },
      createdAt: timestamp,
      updatedAt: timestamp,
    };
    const context: OpenCodeContext = {
      session,
      sessionId,
      client,
      abortEvents: new AbortController(),
      pendingPermissions: new Set(),
      pendingQuestions: new Set(),
    };
    this.sessions.set(input.threadId, context);
    void this.consumeEvents(context);
    this.queue.push(runtimeEvent(this.config, 'session.started', { resume: session.resumeCursor }, { threadId: input.threadId }));
    return session;
  }

  async sendTurn(input: SendTurnInput): Promise<TurnStartResult> {
    const context = this.requireSession(input.threadId);
    const runtimeMode = input.runtimeMode ?? context.session.runtimeMode;
    const turnId = context.session.activeTurnId ?? TurnIdSchema.parse(id());
    if (!context.session.activeTurnId)
      this.queue.push(
        runtimeEvent(
          this.config,
          'turn.started',
          {},
          {
            threadId: input.threadId,
            turnId,
            providerRefs: { sessionId: context.sessionId },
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
    const model = input.modelSelection ? this.parseModel(input.modelSelection.model) : undefined;
    await context.client.session.promptAsync({
      sessionID: context.sessionId,
      directory: context.session.cwd,
      ...(model ? { model } : {}),
      parts: [{ type: 'text', text: input.input }],
    });
    return {
      threadId: input.threadId,
      turnId,
      resumeCursor: context.session.resumeCursor,
    };
  }

  async interruptTurn(input: InterruptTurnInput): Promise<void> {
    const context = this.requireSession(input.threadId);
    await context.client.session.abort({
      sessionID: context.sessionId,
      directory: context.session.cwd,
    });
  }

  async steerTurn(input: { threadId: ThreadId; input: string }): Promise<void> {
    const context = this.requireSession(input.threadId);
    const turnId = context.session.activeTurnId;
    if (!turnId) throw new HearthRuntimeError('TURN_NOT_ACTIVE', 'OpenCode has no active turn to steer.', false, 'opencode');
    try {
      await context.client.session.promptAsync({
        sessionID: context.sessionId,
        directory: context.session.cwd,
        parts: [{ type: 'text', text: input.input }],
      });
      this.queue.push(runtimeEvent(this.config, 'turn.steer.accepted', { input: input.input }, { threadId: input.threadId, turnId }));
    } catch (error) {
      this.queue.push(
        runtimeEvent(
          this.config,
          'turn.steer.rejected',
          {
            input: input.input,
            message: error instanceof Error ? error.message : String(error),
          },
          { threadId: input.threadId, turnId },
        ),
      );
      throw error;
    }
  }

  async messages(threadId: ThreadId): Promise<unknown> {
    const context = this.requireSession(threadId);
    return this.data(
      await context.client.session.messages({
        sessionID: context.sessionId,
        directory: context.session.cwd,
      }),
    );
  }

  async forkThread(input: { threadId: ThreadId; messageId?: string }): Promise<ProviderSession> {
    const source = this.requireSession(input.threadId);
    if (source.session.activeTurnId) throw new HearthRuntimeError('TURN_ALREADY_ACTIVE', 'Cannot fork a running OpenCode session.', false, 'opencode');
    const response = await source.client.session.fork({
      sessionID: source.sessionId,
      directory: source.session.cwd,
      ...(input.messageId ? { messageID: input.messageId } : {}),
    });
    const forked = asRecord(this.data(response));
    const nativeId = readString(forked, 'id');
    if (!nativeId) throw new HearthRuntimeError('OPENCODE_PROTOCOL_ERROR', 'OpenCode fork returned no session id.', false, 'opencode');
    const childThreadId = ThreadIdSchema.parse(randomUUID());
    const child = await this.openSession(
      {
        threadId: childThreadId,
        providerInstanceId: source.session.providerInstanceId,
        cwd: source.session.cwd,
        runtimeMode: source.session.runtimeMode,
        modelSelection: source.session.modelSelection,
      },
      nativeId,
    );
    this.queue.push(runtimeEvent(this.config, 'thread.forked', { sourceThreadId: input.threadId, forkPoint: input.messageId }, { threadId: childThreadId }));
    return child;
  }

  async revert(input: { threadId: ThreadId; messageId: string; partId?: string }): Promise<unknown> {
    const context = this.requireSession(input.threadId);
    const result = this.data(
      await context.client.session.revert({
        sessionID: context.sessionId,
        directory: context.session.cwd,
        messageID: input.messageId,
        ...(input.partId ? { partID: input.partId } : {}),
      }),
    );
    this.queue.push(
      runtimeEvent(
        this.config,
        'thread.history.changed',
        {
          operation: 'revert',
          messageId: input.messageId,
          partId: input.partId,
        },
        { threadId: input.threadId },
      ),
    );
    return result;
  }

  async unrevert(threadId: ThreadId): Promise<unknown> {
    const context = this.requireSession(threadId);
    const result = this.data(
      await context.client.session.unrevert({
        sessionID: context.sessionId,
        directory: context.session.cwd,
      }),
    );
    this.queue.push(runtimeEvent(this.config, 'thread.history.changed', { operation: 'unrevert' }, { threadId }));
    return result;
  }

  async diff(input: { threadId: ThreadId; messageId?: string }): Promise<unknown> {
    const context = this.requireSession(input.threadId);
    return this.data(
      await context.client.session.diff({
        sessionID: context.sessionId,
        directory: context.session.cwd,
        ...(input.messageId ? { messageID: input.messageId } : {}),
      }),
    );
  }

  async listCommands(threadId: ThreadId): Promise<unknown> {
    const context = this.requireSession(threadId);
    return this.data(await context.client.command.list({ directory: context.session.cwd }));
  }

  async runCommand(input: { threadId: ThreadId; command: string; arguments?: string; agent?: string; model?: string }): Promise<unknown> {
    const context = this.requireSession(input.threadId);
    return this.data(
      await context.client.session.command({
        sessionID: context.sessionId,
        directory: context.session.cwd,
        command: input.command,
        ...(input.arguments ? { arguments: input.arguments } : {}),
        ...(input.agent ? { agent: input.agent } : {}),
        ...(input.model ? { model: input.model } : {}),
      }),
    );
  }

  async listAgents(threadId: ThreadId): Promise<unknown> {
    const context = this.requireSession(threadId);
    return this.data(await context.client.app.agents({ directory: context.session.cwd }));
  }

  async mcpStatus(threadId: ThreadId): Promise<unknown> {
    const context = this.requireSession(threadId);
    return this.data(await context.client.mcp.status({ directory: context.session.cwd }));
  }

  async mcpConnect(input: { threadId: ThreadId; name: string }): Promise<unknown> {
    const context = this.requireSession(input.threadId);
    return this.data(
      await context.client.mcp.connect({
        name: input.name,
        directory: context.session.cwd,
      }),
    );
  }

  async mcpDisconnect(input: { threadId: ThreadId; name: string }): Promise<unknown> {
    const context = this.requireSession(input.threadId);
    return this.data(
      await context.client.mcp.disconnect({
        name: input.name,
        directory: context.session.cwd,
      }),
    );
  }

  async mcpStartOAuth(input: { threadId: ThreadId; name: string }): Promise<unknown> {
    const context = this.requireSession(input.threadId);
    return this.data(
      await context.client.mcp.auth.start({
        name: input.name,
        directory: context.session.cwd,
      }),
    );
  }

  async mcpCompleteOAuth(input: { threadId: ThreadId; name: string; code: string }): Promise<unknown> {
    const context = this.requireSession(input.threadId);
    return this.data(
      await context.client.mcp.auth.callback({
        name: input.name,
        code: input.code,
        directory: context.session.cwd,
      }),
    );
  }

  async respondPermission(input: ApprovalResponseInput): Promise<void> {
    const context = this.requireSession(input.threadId);
    if (!context.pendingPermissions.has(input.requestId)) throw new HearthRuntimeError('APPROVAL_NOT_FOUND', `Unknown OpenCode approval ${input.requestId}.`, false, 'opencode');
    context.pendingPermissions.delete(input.requestId);
    await context.client.permission.reply({
      requestID: input.requestId,
      directory: context.session.cwd,
      reply: input.decision === 'acceptForSession' ? 'always' : input.decision === 'accept' ? 'once' : 'reject',
    });
    this.queue.push(runtimeEvent(this.config, 'approval.resolved', { decision: input.decision }, { threadId: input.threadId, requestId: input.requestId }));
  }

  async respondQuestion(input: UserInputResponse): Promise<void> {
    const context = this.requireSession(input.threadId);
    if (!context.pendingQuestions.has(input.requestId)) throw new HearthRuntimeError('USER_INPUT_NOT_FOUND', `Unknown OpenCode question ${input.requestId}.`, false, 'opencode');
    context.pendingQuestions.delete(input.requestId);
    await context.client.question.reply({
      requestID: input.requestId,
      directory: context.session.cwd,
      answers: Object.values(input.answers),
    });
    this.queue.push(runtimeEvent(this.config, 'userInput.resolved', { answers: input.answers }, { threadId: input.threadId, requestId: input.requestId }));
  }

  async stopSession(threadId: ThreadId): Promise<void> {
    const context = this.sessions.get(threadId);
    if (!context) return;
    context.abortEvents.abort();
    await context.client.session.abort({ sessionID: context.sessionId, directory: context.session.cwd }).catch(() => undefined);
    this.sessions.delete(threadId);
    this.queue.push(runtimeEvent(this.config, 'session.exited', { reason: 'stopped' }, { threadId }));
  }

  async dispose(): Promise<void> {
    await Promise.all([...this.sessions.keys()].map((threadId) => this.stopSession(threadId)));
    await this.supervisor.dispose();
    this.server = undefined;
    this.queue.close();
  }

  private async ensureServer(): Promise<{ url: string; child?: ChildProcess }> {
    if (this.server) return this.server;
    if (this.config.serverUrl) return (this.server = { url: this.config.serverUrl });
    const port = await this.reservePort();
    const child = this.supervisor.spawn(this.config.binaryPath, ['serve', '--hostname=127.0.0.1', `--port=${port}`], {
      env: providerEnvironment(this.config),
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    const url = await new Promise<string>((resolve, reject) => {
      const timeout = setTimeout(() => reject(new Error('Timed out waiting for OpenCode server.')), 10_000);
      let output = '';
      child.stdout?.setEncoding('utf8').on('data', (chunk: string) => {
        output += chunk;
        const match = output.match(/opencode server listening.*?(https?:\/\/[^\s]+)/i);
        if (match?.[1]) {
          clearTimeout(timeout);
          resolve(match[1]);
        }
      });
      child.stderr?.setEncoding('utf8').on('data', () => undefined);
      child.once('error', (error) => {
        clearTimeout(timeout);
        reject(error);
      });
      child.once('exit', (code) => {
        clearTimeout(timeout);
        if (!output.match(/opencode server listening.*?(https?:\/\/[^\s]+)/i)) reject(new Error(`OpenCode server exited with ${code}.`));
        this.handleServerExit(code);
      });
    });
    return (this.server = { url, child });
  }

  /** Creates an authenticated client for external servers without persisting the password value. */
  private createClient(baseUrl: string, directory?: string): any {
    const password = providerEnvironment(this.config).OPENCODE_SERVER_PASSWORD;
    return createOpencodeClient({
      baseUrl,
      ...(directory ? { directory } : {}),
      ...(password
        ? {
            headers: {
              Authorization: `Basic ${Buffer.from(`opencode:${password}`, 'utf8').toString('base64')}`,
            },
          }
        : {}),
    });
  }

  private reservePort(): Promise<number> {
    return new Promise((resolve, reject) => {
      const server = createServer();
      server.once('error', reject);
      server.listen(0, '127.0.0.1', () => {
        const address = server.address();
        const port = typeof address === 'object' && address ? address.port : 0;
        server.close(() => resolve(port));
      });
    });
  }

  /** Returns only models from Providers that OpenCode reports as connected. */
  private async readModels(client: any): Promise<ProviderModel[]> {
    const response = await client.provider.list();
    const data = asRecord(response.data);
    const providers = Array.isArray(data?.all) ? data.all : Array.isArray(response.data) ? response.data : [];
    const connectedProviderIds = Array.isArray(data?.connected)
      ? new Set(data.connected.filter((value: unknown): value is string => typeof value === 'string'))
      : new Set(providers.flatMap((value: unknown) => {
        const providerId = readString(value, 'id');
        return providerId ? [providerId] : [];
      }));
    const models: ProviderModel[] = [];
    for (const providerValue of providers) {
      const provider = asRecord(providerValue);
      const providerId = readString(provider, 'id');
      const providerModels = asRecord(provider?.models);
      if (!providerId || !providerModels || !connectedProviderIds.has(providerId)) continue;
      for (const [modelId, modelValue] of Object.entries(providerModels)) {
        const model = asRecord(modelValue);
        models.push({
          id: `${providerId}/${modelId}`,
          name: readString(model, 'name') ?? modelId,
          provider: providerId,
          reasoning: false,
          isDefault: false,
          reasoningEfforts: [],
          serviceTiers: [],
          availability: 'available',
        });
      }
    }
    return models;
  }

  private parseModel(value: string): { providerID: string; modelID: string } | undefined {
    const separator = value.indexOf('/');
    return separator > 0
      ? {
          providerID: value.slice(0, separator),
          modelID: value.slice(separator + 1),
        }
      : undefined;
  }

  /** Keeps native permissions conservative so a later mode change can always restore approval prompts. */
  private basePermissionRules(): Array<{ permission: string; pattern: string; action: string }> {
    return [
      { permission: '*', pattern: '*', action: 'ask' },
      { permission: 'question', pattern: '*', action: 'allow' },
    ];
  }

  /** Returns whether the current access mode can resolve an OpenCode permission without user input. */
  private shouldAutoApprovePermission(mode: RuntimeMode, properties: Record<string, unknown> | undefined): boolean {
    if (mode === 'full-access') return true;
    if (mode === 'approval-required') return false;
    const permission = readString(properties, 'permission') ?? readString(properties, 'type');
    return permission !== undefined && OPENCODE_AUTO_APPROVED_PERMISSIONS.has(permission);
  }

  /** Resolves one permission request without granting a durable exception that could outlive the selected mode. */
  private async autoApprovePermission(context: OpenCodeContext, requestId: string, turnId: TurnId | undefined, properties: Record<string, unknown> | undefined): Promise<void> {
    try {
      await context.client.permission.reply({
        requestID: requestId,
        directory: context.session.cwd,
        reply: 'once',
      });
      this.queue.push(runtimeEvent(this.config, 'approval.resolved', { decision: 'accept', automatic: true }, { threadId: context.session.threadId, turnId, requestId }));
    } catch (error) {
      context.pendingPermissions.add(requestId);
      this.queue.push(runtimeEvent(this.config, 'approval.requested', {
        properties,
        automaticApprovalError: error instanceof Error ? error.message : String(error),
      }, { threadId: context.session.threadId, turnId, requestId }));
    }
  }

  private async consumeEvents(context: OpenCodeContext): Promise<void> {
    try {
      const subscription = await context.client.event.subscribe({ directory: context.session.cwd }, { signal: context.abortEvents.signal });
      for await (const event of subscription.stream as AsyncIterable<unknown>) this.handleEvent(context, event);
    } catch (error) {
      if (!context.abortEvents.signal.aborted) this.queue.push(runtimeEvent(this.config, 'runtime.error', { message: error instanceof Error ? error.message : String(error) }, { threadId: context.session.threadId }));
    }
  }

  private handleEvent(context: OpenCodeContext, value: unknown): void {
    const event = asRecord(value);
    const properties = asRecord(event?.properties);
    const sessionId = readString(properties, 'sessionID') ?? readString(asRecord(properties?.info), 'sessionID');
    if (sessionId && sessionId !== context.sessionId) return;
    const type = readString(event, 'type') ?? '';
    const turnId = context.session.activeTurnId;
    const messageId = readString(properties, 'messageID') ?? readString(properties, 'messageId') ?? readString(asRecord(properties?.info), 'id');
    const providerRefs = {
      sessionId: context.sessionId,
      ...(messageId ? { messageId } : {}),
    };
    if (type === 'message.part.updated') {
      const part = asRecord(properties?.part);
      const delta = readString(properties, 'delta');
      const partType = readString(part, 'type');
      if (delta && (partType === 'text' || partType === 'reasoning'))
        this.queue.push(
          contentDeltaEvent(
            this.config,
            {
              delta,
              stream: partType === 'reasoning' ? 'reasoning' : 'assistant',
              ...(readString(part, 'id') ? { blockId: readString(part, 'id') } : {}),
            },
            {
              threadId: context.session.threadId,
              turnId,
              itemId: readString(part, 'id'),
              providerRefs,
            },
          ),
        );
      this.queue.push(
        runtimeEvent(
          this.config,
          'opencode.message.updated',
          { event },
          {
            threadId: context.session.threadId,
            turnId,
            itemId: readString(asRecord(properties?.part), 'id'),
            providerRefs,
          },
        ),
      );
      if (partType === 'tool') {
        const state = asRecord(part?.state);
        const status = readString(state, 'status');
        const itemType = status === 'completed' || status === 'error' ? 'item.completed' : status === 'running' ? 'item.updated' : 'item.started';
        const toolName = readString(part, 'tool') ?? 'Tool';
        const toolCallId = readString(part, 'callID') ?? readString(part, 'id');
        const input = state?.input;
        const presentation = toolPresentation(toolName, input);
        const detail = readString(state, 'output') ?? readString(state, 'error') ?? readString(state, 'title');
        this.queue.push(
          toolActivityEvent(
            this.config,
            itemType,
            {
              toolName,
              ...(toolCallId ? { toolCallId } : {}),
              itemType: toolItemType(toolName),
              ...presentation,
              ...(detail ? { detail } : {}),
              status: status === 'error' ? 'failed' : status === 'completed' ? 'completed' : 'inProgress',
              data: { part },
            },
            {
              threadId: context.session.threadId,
              turnId,
              itemId: toolCallId,
              providerRefs,
            },
          ),
        );
      }
    } else if (type === 'message.updated') {
      const info = asRecord(properties?.info);
      this.queue.push(runtimeEvent(this.config, 'opencode.message.updated', { event }, { threadId: context.session.threadId, turnId, providerRefs }));
      if (info?.tokens || info?.cost !== undefined) this.queue.push(runtimeEvent(this.config, 'opencode.usage.updated', { info }, { threadId: context.session.threadId, turnId, providerRefs }));
    } else if (type === 'session.idle' || (type === 'session.status' && asRecord(properties?.status)?.type === 'idle')) {
      if (turnId) this.queue.push(runtimeEvent(this.config, 'turn.completed', {}, { threadId: context.session.threadId, turnId, providerRefs }));
      context.session = {
        ...context.session,
        status: 'ready',
        activeTurnId: undefined,
        updatedAt: now(),
      };
      this.queue.push(runtimeEvent(this.config, 'opencode.session.status', { properties }, { threadId: context.session.threadId, turnId }));
    } else if (type === 'permission.asked') {
      const requestId = readString(properties, 'id') ?? readString(properties, 'requestID');
      this.queue.push(
        runtimeEvent(
          this.config,
          'opencode.permission.updated',
          { type, properties },
          {
            threadId: context.session.threadId,
            turnId,
            requestId,
            providerRefs,
          },
        ),
      );
      if (requestId) {
        if (this.shouldAutoApprovePermission(context.session.runtimeMode, properties)) {
          void this.autoApprovePermission(context, requestId, turnId, properties);
        } else {
          context.pendingPermissions.add(requestId);
          this.queue.push(runtimeEvent(this.config, 'approval.requested', { properties }, { threadId: context.session.threadId, turnId, requestId }));
        }
      }
    } else if (type === 'permission.replied') {
      const requestId = readString(properties, 'requestID');
      if (requestId) context.pendingPermissions.delete(requestId);
      this.queue.push(
        runtimeEvent(
          this.config,
          'opencode.permission.updated',
          { type, properties },
          {
            threadId: context.session.threadId,
            turnId,
            requestId,
            providerRefs,
          },
        ),
      );
    } else if (type === 'question.asked') {
      const requestId = readString(properties, 'id') ?? readString(properties, 'requestID');
      this.queue.push(
        runtimeEvent(
          this.config,
          'opencode.question.updated',
          { type, properties },
          {
            threadId: context.session.threadId,
            turnId,
            requestId,
            providerRefs,
          },
        ),
      );
      if (requestId) {
        context.pendingQuestions.add(requestId);
        this.queue.push(runtimeEvent(this.config, 'userInput.requested', { properties }, { threadId: context.session.threadId, turnId, requestId }));
      }
    } else if (type === 'question.replied' || type === 'question.rejected') {
      const requestId = readString(properties, 'requestID');
      if (requestId) context.pendingQuestions.delete(requestId);
      this.queue.push(
        runtimeEvent(
          this.config,
          'opencode.question.updated',
          { type, properties },
          {
            threadId: context.session.threadId,
            turnId,
            requestId,
            providerRefs,
          },
        ),
      );
    } else if (type.includes('todo')) {
      this.queue.push(runtimeEvent(this.config, 'opencode.todo.updated', { properties }, { threadId: context.session.threadId, turnId }));
    } else if (type.includes('diff') || type.includes('file.')) {
      this.queue.push(runtimeEvent(this.config, 'opencode.diff.updated', { properties }, { threadId: context.session.threadId, turnId }));
    } else if (type.includes('usage')) {
      this.queue.push(runtimeEvent(this.config, 'opencode.usage.updated', { properties }, { threadId: context.session.threadId, turnId }));
    } else if (type === 'session.status') {
      this.queue.push(runtimeEvent(this.config, 'opencode.session.status', { properties }, { threadId: context.session.threadId, turnId }));
    } else if (type === 'session.error') {
      this.queue.push(runtimeEvent(this.config, 'turn.failed', { message: JSON.stringify(properties?.error ?? properties) }, { threadId: context.session.threadId, turnId }));
    }
  }

  private data(response: unknown): unknown {
    const record = asRecord(response);
    return record && 'data' in record ? record.data : response;
  }

  private handleServerExit(code: number | null): void {
    if (!this.server?.child) return;
    this.server = undefined;
    const interrupted = [...this.sessions.values()].map((context) => context.session);
    for (const context of this.sessions.values()) {
      const turnId = context.session.activeTurnId;
      if (turnId)
        this.queue.push(
          runtimeEvent(
            this.config,
            'turn.interrupted',
            {
              message: `OpenCode server exited with ${code}.`,
              unexpectedExit: true,
            },
            { threadId: context.session.threadId, turnId },
          ),
        );
      this.queue.push(runtimeEvent(this.config, 'session.exited', { reason: 'crashed', code }, { threadId: context.session.threadId }));
      context.abortEvents.abort();
    }
    this.sessions.clear();
    void this.recoverAfterServerExit(interrupted);
  }

  private async recoverAfterServerExit(sessions: ProviderSession[]): Promise<void> {
    for (const session of sessions) {
      const cursor = session.resumeCursor;
      if (cursor?.provider !== 'opencode') continue;
      try {
        await this.openSession(
          {
            threadId: session.threadId,
            providerInstanceId: session.providerInstanceId,
            cwd: session.cwd,
            runtimeMode: session.runtimeMode,
            modelSelection: session.modelSelection,
          },
          cursor.sessionId,
        );
        this.queue.push(runtimeEvent(this.config, 'session.state.changed', { status: 'ready', recoveredAfterExit: true }, { threadId: session.threadId }));
      } catch (error) {
        this.queue.push(
          runtimeEvent(
            this.config,
            'thread.recovery.failed',
            {
              message: error instanceof Error ? error.message : String(error),
              unexpectedExit: true,
            },
            { threadId: session.threadId },
          ),
        );
      }
    }
  }

  private requireSession(threadId: ThreadId): OpenCodeContext {
    const context = this.sessions.get(threadId);
    if (!context) throw new HearthRuntimeError('SESSION_NOT_FOUND', `No OpenCode session for ${threadId}.`, false, 'opencode');
    return context;
  }
}
