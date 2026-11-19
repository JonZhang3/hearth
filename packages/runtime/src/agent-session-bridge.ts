import { OpenCodeAdapter } from './providers/opencode.ts';
import { createHash, randomBytes, randomUUID } from 'node:crypto';
import { stat as statAsync } from 'node:fs/promises';
import { spawn } from 'node:child_process';
import {
  copyFileSync,
  existsSync,
  lstatSync,
  mkdirSync,
  readFileSync,
  realpathSync,
  renameSync,
  statSync,
  unlinkSync,
  writeFileSync,
} from 'node:fs';
import { createServer, type IncomingMessage, type Server } from 'node:http';
import { homedir } from 'node:os';
import { dirname, isAbsolute, join } from 'node:path';
import {
  ProviderInstanceIdSchema,
  TerminalAgentKindSchema,
  TerminalAgentProviderSessionSchema,
  type TerminalAgentActivity,
  type TerminalAgentChatTitleSource,
  type TerminalAgentKind,
  type ProviderAccountId,
  type ProviderInstanceId,
} from '@hearth/contracts';
import type { RuntimeStorage, TerminalAgentRecoveryRecord } from './storage.ts';
import {
  readAgentSessionLastAssistantResponse,
  readAgentSessionMetadata,
  type AgentSessionMetadata,
  resolveAgentHookChatTitle,
  type AgentChatTitle,
} from './agent-session-title.ts';
import { WslAgentHookRelayManager } from './wsl-agent-hook-relay.ts';

const MAX_REQUEST_BYTES = 256 * 1024;
const MANAGED_MARKER = 'hearth-agent-session';
const MANAGED_HOOK_TIMEOUT_SECONDS = 10;
const CLAUDE_STATUSLINE_SCRIPT = `${MANAGED_MARKER}-claude-statusline`;
const CLAUDE_STATUSLINE_MARKER = `${CLAUDE_STATUSLINE_SCRIPT}.installed`;
const CONFIG_ENV_KEYS = [
  'CODEX_HOME',
  'CLAUDE_CONFIG_DIR',
  'OPENCODE_CONFIG_DIR',
  'PI_CODING_AGENT_DIR',
] as const;
const AGENT_KINDS = TerminalAgentKindSchema.options;
const CONFIG_ENV_BY_AGENT: Record<TerminalAgentKind, string> = {
  codex: 'CODEX_HOME',
  claude: 'CLAUDE_CONFIG_DIR',
  opencode: 'OPENCODE_CONFIG_DIR',
  pi: 'PI_CODING_AGENT_DIR',
};
const ENDPOINT_FILE_NAME = 'endpoint.env';

export interface AgentHookUpdate {
  token: string;
  kind: TerminalAgentKind;
  activity: TerminalAgentActivity;
  providerSessionId?: string;
  chatTitle?: string;
  chatTitleSource?: TerminalAgentChatTitleSource;
  lastAssistantMessage?: string;
  lastAssistantMessageAt?: string;
  modelId?: string;
  metadataOnly?: boolean;
  interactionMessage?: string;
  toolName?: string;
  toolInput?: string;
  resetTurn?: boolean;
  userSubmitted?: boolean;
  ended: boolean;
  replayed?: boolean;
}

export interface AgentRuntimeProbe {
  environment: Record<string, string>;
  executables: Partial<Record<TerminalAgentKind, string>>;
  path?: string;
}

export interface ClaudeStatusLineUpdate {
  providerInstanceId: ProviderInstanceId;
  accountId: ProviderAccountId | null;
  payload: Record<string, unknown>;
}

interface BridgeBinding {
  workspaceId: string;
  tabId: string;
  paneId: string;
  cwd: string;
  config: Record<string, string>;
  /** Config roots available after the Provider runner transitions to a login shell. */
  shellConfig?: Record<string, string>;
  preserveRecoveryOnEnd: boolean;
  turnSequence: number;
  providerSessionId?: string;
  turnTranscriptOffset?: number;
  sessionFile?: string;
  spoolFile?: string;
  providerInstanceId?: ProviderInstanceId;
  providerAccountId?: ProviderAccountId | null;
  providerKind?: TerminalAgentKind;
  hookActivity?: {
    kind: TerminalAgentKind;
    sessionId?: string;
    parent: TerminalAgentActivity;
    ended?: boolean;
    children: Map<string, TerminalAgentActivity>;
    childNotifications: Map<string, HookNotificationDetails>;
    parentNotification?: HookNotificationDetails;
  };
}

/** Receives authenticated, non-secret session identity emitted by supported CLI hooks. */
export class AgentSessionBridge {
  private readonly bindings = new Map<string, BridgeBinding>();
  private server?: Server;
  private starting?: Promise<void>;
  private closed = false;
  private endpoint?: string;
  private readonly providerHookTargets = new Map<
    string,
    {
      probe: AgentRuntimeProbe;
      owners: Map<
        string,
        { instanceId: ProviderInstanceId; accountId: ProviderAccountId | null } | undefined
      >;
    }
  >();
  private probe: AgentRuntimeProbe = { environment: {}, executables: {} };
  private updateListener?: (update: AgentHookUpdate) => void;
  private claudeStatusLineListener?: (update: ClaudeStatusLineUpdate) => void;
  private claudeTurnCompletedListener?: (
    account: Pick<ClaudeStatusLineUpdate, 'providerInstanceId' | 'accountId'>,
  ) => void;
  private readonly titleAdapters = new Map<string, OpenCodeAdapter>();
  private hooksEnabled = true;
  private reconciliationGeneration = 0;
  private reconciliationTail: Promise<void> = Promise.resolve();
  private readonly wslRelays: WslAgentHookRelayManager;

  constructor(
    private readonly storage: RuntimeStorage,
    private readonly scriptsDirectory: string,
    private readonly readOpenCodeTitle?: (
      instanceId: ProviderInstanceId,
      accountId: ProviderAccountId | null,
      sessionId: string,
      cwd: string,
    ) => Promise<string | undefined>,
    private readonly probeRuntime: () => Promise<AgentRuntimeProbe> = probeAgentRuntime,
  ) {
    this.wslRelays = new WslAgentHookRelayManager({
      scriptsDirectory,
      endpoint: () => this.endpoint,
      openCodePluginSource: buildOpenCodePluginSource(),
      piExtensionSource: buildPiExtensionSource(),
    });
  }

  start(hooksEnabled = true): Promise<void> {
    if (this.closed) return Promise.reject(new Error('Agent bridge is closed.'));
    if (this.starting) return this.starting;
    if (this.endpoint) return Promise.resolve();
    const operation = this.initialize(hooksEnabled)
      .catch(async (error) => {
        const server = this.server;
        this.server = undefined;
        this.endpoint = undefined;
        if (server?.listening) await new Promise<void>((resolve) => server.close(() => resolve()));
        throw error;
      })
      .finally(() => {
        this.starting = undefined;
      });
    this.starting = operation;
    return operation;
  }

  private async initialize(hooksEnabled: boolean): Promise<void> {
    this.hooksEnabled = hooksEnabled;
    this.probe = await this.probeRuntime();
    if (this.closed) throw new Error('Agent bridge is closed.');
    this.server = createServer((request, response) => void this.handle(request, response));
    await new Promise<void>((resolve, reject) => {
      this.server!.once('error', reject);
      this.server!.listen(0, '127.0.0.1', () => resolve());
    });
    const address = this.server.address();
    if (!address || typeof address === 'string')
      throw new Error('Agent session bridge did not bind a TCP port.');
    this.endpoint = `http://127.0.0.1:${address.port}`;
    writeEndpointFile(join(this.scriptsDirectory, ENDPOINT_FILE_NAME), this.endpoint);
    if (this.hooksEnabled) {
      installManagedAgentHooks(this.scriptsDirectory, this.probe);
    } else {
      removeManagedAgentHooks(this.scriptsDirectory, this.probe);
      await this.wslRelays.setEnabled(false);
    }
  }

  /** Reconciles the persisted preference while preventing stale installs from winning. */
  async setManagedHooksEnabled(enabled: boolean): Promise<void> {
    this.hooksEnabled = enabled;
    const generation = ++this.reconciliationGeneration;
    if (!enabled) {
      for (const binding of this.bindings.values()) {
        if (binding.spoolFile) clearSpoolFile(binding.spoolFile);
        binding.hookActivity = undefined;
      }
    }
    const wslReconciliation = this.wslRelays.setEnabled(enabled);
    const reconciliation = this.reconciliationTail.then(() => {
      if (generation !== this.reconciliationGeneration) return;
      if (enabled) installManagedAgentHooks(this.scriptsDirectory, this.probe);
      else removeManagedAgentHooks(this.scriptsDirectory, this.probe);
      for (const { probe } of this.providerHookTargets.values()) {
        const kinds = Object.keys(probe.executables) as TerminalAgentKind[];
        if (enabled) installManagedAgentHooks(this.scriptsDirectory, probe);
        else removeManagedAgentHooks(this.scriptsDirectory, probe, kinds);
      }
    });
    this.reconciliationTail = reconciliation.catch(() => undefined);
    await Promise.all([reconciliation, wslReconciliation]);
  }

  isManagedHooksEnabled(): boolean {
    return this.hooksEnabled;
  }

  register(binding: Omit<BridgeBinding, 'preserveRecoveryOnEnd' | 'turnSequence'>): {
    token: string;
    env: Record<string, string>;
    replay: () => void;
  } {
    if (!this.endpoint) throw new Error('Agent session bridge is not started.');
    const token = randomBytes(32).toString('hex');
    const spoolDirectory = join(this.scriptsDirectory, 'spool');
    const paneHash = createHash('sha256')
      .update(`${binding.workspaceId}\0${binding.tabId}\0${binding.paneId}`)
      .digest('hex');
    const spoolFile = join(spoolDirectory, `${paneHash}.jsonl`);
    this.bindings.set(token, {
      ...binding,
      config: binding.providerKind
        ? { ...binding.config }
        : { ...this.probe.environment, ...binding.config },
      // Provider runners inherit their launch environment, not the global shell probe.
      shellConfig: { ...(binding.shellConfig ?? this.probe.environment) },
      preserveRecoveryOnEnd: false,
      turnSequence: 0,
      spoolFile,
    });
    mkdirSync(spoolDirectory, { recursive: true, mode: 0o700 });
    if (!existsSync(spoolFile)) writeFileSync(spoolFile, '', { mode: 0o600 });
    return {
      token,
      replay: () => this.drainSpool(spoolFile, token),
      env: {
        HEARTH_AGENT_SESSION_ENDPOINT: this.endpoint,
        HEARTH_AGENT_SESSION_ENDPOINT_FILE: join(this.scriptsDirectory, ENDPOINT_FILE_NAME),
        HEARTH_AGENT_SESSION_TOKEN: token,
        HEARTH_AGENT_SESSION_SPOOL_FILE: spoolFile,
      },
    };
  }

  async registerWsl(
    distro: string,
    binding: Omit<BridgeBinding, 'preserveRecoveryOnEnd' | 'turnSequence'>,
  ): Promise<{ token: string; env: Record<string, string>; replay: () => void }> {
    const registration = this.register(binding);
    if (!this.hooksEnabled) {
      await this.wslRelays.prepareDisabled(distro);
      return {
        ...registration,
        env: {
          HEARTH_AGENT_SESSION_ENDPOINT: '',
          HEARTH_AGENT_SESSION_ENDPOINT_FILE: this.wslRelays.getGuestEndpointFilePath(),
          HEARTH_AGENT_SESSION_TOKEN: registration.token,
          HEARTH_AGENT_SESSION_SPOOL_FILE: '',
        },
      };
    }
    const endpointFile = await this.wslRelays.ensure(distro);
    if (!endpointFile) return { ...registration, env: disabledHookEnvironment() };
    return {
      ...registration,
      env: {
        HEARTH_AGENT_SESSION_ENDPOINT: '',
        HEARTH_AGENT_SESSION_ENDPOINT_FILE: endpointFile,
        HEARTH_AGENT_SESSION_TOKEN: registration.token,
        HEARTH_AGENT_SESSION_SPOOL_FILE: '',
      },
    };
  }

  /** Replays bounded, pane-owned hook events without generating historical notifications. */
  private drainSpool(path: string, token: string): void {
    if (!existsSync(path)) return;
    if (!this.hooksEnabled) {
      clearSpoolFile(path);
      return;
    }
    try {
      const binding = this.bindings.get(token);
      const lines = readFileSync(path, 'utf8').split('\n').filter(Boolean).slice(-1_024);
      writeFileSync(path, '', { mode: 0o600 });
      for (const line of lines) {
        const record = JSON.parse(line) as {
          source?: unknown;
          payload?: unknown;
          receivedAt?: unknown;
        };
        const source = TerminalAgentKindSchema.safeParse(record.source);
        if (
          !source.success ||
          !record.payload ||
          typeof record.payload !== 'object' ||
          Array.isArray(record.payload)
        )
          continue;
        if (
          typeof record.receivedAt === 'number' &&
          record.receivedAt < Date.now() - 7 * 24 * 60 * 60_000
        )
          continue;
        const normalized = normalizeHookPayload(
          source.data,
          record.payload as Record<string, unknown>,
        );
        if (!normalized) continue;
        if (binding && !reconcileHookActivity(binding, source.data, normalized)) continue;
        if (binding && normalized.sessionFileCandidate)
          binding.sessionFile = normalized.sessionFileCandidate;
        if (binding && normalized.resetTurn) binding.turnSequence += 1;
        this.updateListener?.({
          token,
          kind: source.data,
          activity: normalized.activity === 'working' ? 'unknown' : normalized.activity,
          ...(normalized.session ? { providerSessionId: normalized.session.id } : {}),
          ...(normalized.chatTitle
            ? {
                chatTitle: normalized.chatTitle.title,
                chatTitleSource: normalized.chatTitle.source,
              }
            : {}),
          ...normalized.notification,
          ...(normalized.modelId ? { modelId: normalized.modelId } : {}),
          ...(normalized.metadataOnly ? { metadataOnly: true } : {}),
          ...(normalized.notification.lastAssistantMessage
            ? {
                lastAssistantMessageAt:
                  normalized.eventAt ?? normalizeEventTimestamp(record.receivedAt),
              }
            : {}),
          ...(normalized.resetTurn ? { resetTurn: true } : {}),
          ended: normalized.ended,
          replayed: true,
        });
      }
    } catch {
      // Corrupt or inaccessible spool data must never affect terminal startup.
    }
  }

  /** Delivers normalized hook activity to the owning TerminalManager. */
  onUpdate(listener: (update: AgentHookUpdate) => void): () => void {
    this.updateListener = listener;
    return () => {
      if (this.updateListener === listener) this.updateListener = undefined;
    };
  }

  /** Delivers quota windows from an authenticated, account-bound Claude session. */
  onClaudeStatusLine(listener: (update: ClaudeStatusLineUpdate) => void): () => void {
    this.claudeStatusLineListener = listener;
    return () => {
      if (this.claudeStatusLineListener === listener) this.claudeStatusLineListener = undefined;
    };
  }

  /** Requests a quota read even when the user owns Claude's statusLine configuration. */
  onClaudeTurnCompleted(
    listener: (account: Pick<ClaudeStatusLineUpdate, 'providerInstanceId' | 'accountId'>) => void,
  ): () => void {
    this.claudeTurnCompletedListener = listener;
    return () => {
      if (this.claudeTurnCompletedListener === listener)
        this.claudeTurnCompletedListener = undefined;
    };
  }

  unregister(token: string | undefined): void {
    if (token) this.bindings.delete(token);
  }

  /** Prevents a fallback shell from reporting usage as the Provider launch that failed. */
  clearProviderIdentity(token: string | undefined): void {
    if (!token) return;
    const binding = this.bindings.get(token);
    if (!binding) return;
    delete binding.providerInstanceId;
    delete binding.providerAccountId;
    delete binding.providerKind;
    delete binding.sessionFile;
    binding.config = { ...this.probe.environment };
    binding.shellConfig = { ...this.probe.environment };
  }

  /** Keeps the last verified recovery point while application shutdown terminates the Agent. */
  preserveRecoveryOnEnd(token: string | undefined): void {
    if (!token) return;
    const binding = this.bindings.get(token);
    if (binding) binding.preserveRecoveryOnEnd = true;
  }

  resolveExecutable(agent: TerminalAgentKind): string | undefined {
    return this.probe.executables[agent];
  }

  getConfigurationEnvironment(): Record<string, string> {
    return { ...this.probe.environment };
  }

  getLaunchEnvironment(): Record<string, string> {
    return {
      ...(this.probe.path ? { PATH: this.probe.path } : {}),
      ...this.probe.environment,
      ...(!this.hooksEnabled ? disabledHookEnvironment() : {}),
    };
  }

  /** Installs hooks in the final CLI directory, including accounts absent from the shell probe. */
  prepareProviderHooks(
    agent: TerminalAgentKind,
    environment: NodeJS.ProcessEnv,
    executable: string,
    owner?: { instanceId: ProviderInstanceId; accountId: ProviderAccountId | null },
  ): void {
    const config = readAgentConfigEnvironment(environment, agent);
    const probe: AgentRuntimeProbe = { environment: config, executables: { [agent]: executable } };
    const key = JSON.stringify([agent, config]);
    const target = this.providerHookTargets.get(key) ?? {
      probe,
      owners: new Map<string, typeof owner>(),
    };
    target.probe = probe;
    target.owners.set(JSON.stringify(owner ? [owner.instanceId, owner.accountId] : null), owner);
    this.providerHookTargets.set(key, target);
    if (this.hooksEnabled) installManagedAgentHooks(this.scriptsDirectory, probe);
    else removeManagedAgentHooks(this.scriptsDirectory, probe, [agent]);
  }

  /** Deleted Providers and accounts must not be recreated by a later hooks preference change. */
  forgetProviderHooks(instanceId: ProviderInstanceId, accountId?: ProviderAccountId): void {
    for (const [key, target] of this.providerHookTargets) {
      for (const [ownerKey, owner] of target.owners) {
        if (
          owner?.instanceId === instanceId &&
          (accountId === undefined || owner.accountId === accountId)
        )
          target.owners.delete(ownerKey);
      }
      if (target.owners.size === 0) this.providerHookTargets.delete(key);
    }
  }

  /** Provider launches supply their own PATH and config directories; only hook control is shared. */
  getProviderLaunchEnvironment(): Record<string, string> {
    return !this.hooksEnabled ? disabledHookEnvironment() : {};
  }

  /** Resolves the current Provider-owned title for one authenticated Terminal binding. */
  async resolveSessionTitle(
    token: string,
    kind: TerminalAgentKind,
    providerSessionId: string,
  ): Promise<AgentSessionMetadata | undefined> {
    const binding = this.bindings.get(token);
    if (!binding || binding.providerSessionId !== providerSessionId) return undefined;
    if (kind === 'opencode') {
      let title: string | undefined;
      if (binding.providerKind === kind && binding.providerInstanceId && this.readOpenCodeTitle) {
        title = await this.readOpenCodeTitle(
          binding.providerInstanceId,
          binding.providerAccountId ?? null,
          providerSessionId,
          binding.cwd,
        );
      } else {
        const binaryPath = this.probe.executables.opencode;
        if (!binaryPath) return undefined;
        const environmentVariables = this.configurationForAgent(binding, kind);
        const key = JSON.stringify([binaryPath, environmentVariables]);
        let adapter = this.titleAdapters.get(key);
        if (!adapter) {
          adapter = new OpenCodeAdapter(
            {
              instanceId: ProviderInstanceIdSchema.parse('terminal-title-opencode'),
              kind,
              displayName: 'OpenCode',
              enabled: true,
              binaryPath,
              environmentVariables: {},
              launchArgs: [],
            },
            undefined,
            undefined,
            undefined,
            undefined,
            environmentVariables,
          );
          this.titleAdapters.set(key, adapter);
        }
        title = await adapter.readNativeTitle(providerSessionId, binding.cwd);
      }
      return title ? { title: { title, source: 'native' } } : undefined;
    }
    return readAgentSessionMetadata({
      kind,
      providerSessionId,
      sessionFile: binding.sessionFile,
      config: this.configurationForAgent(binding, kind),
    });
  }

  /** Keep the launched Provider isolated while resolving later shell-launched Agents independently. */
  private configurationForAgent(
    binding: BridgeBinding,
    kind: TerminalAgentKind,
  ): Record<string, string> {
    return readAgentConfigEnvironment(
      binding.providerKind && binding.providerKind !== kind
        ? (binding.shellConfig ?? this.probe.environment)
        : binding.config,
      kind,
    );
  }

  async close(): Promise<void> {
    this.closed = true;
    await this.starting?.catch(() => undefined);
    await Promise.allSettled([...this.titleAdapters.values()].map((adapter) => adapter.dispose()));
    this.titleAdapters.clear();
    this.wslRelays.close();
    this.bindings.clear();
    const server = this.server;
    this.server = undefined;
    this.endpoint = undefined;
    if (!server) return;
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }

  private async handle(
    request: IncomingMessage,
    response: import('node:http').ServerResponse,
  ): Promise<void> {
    const token = request.headers['x-hearth-agent-session-token'];
    const binding = typeof token === 'string' ? this.bindings.get(token) : undefined;
    if (request.method !== 'POST' || !binding) {
      response.writeHead(404).end();
      return;
    }
    if (!this.hooksEnabled) {
      response.writeHead(204).end();
      return;
    }
    try {
      const payload = await readJsonBody(request);
      if (request.url === '/statusline/claude') {
        if (binding.providerKind !== 'claude' || !binding.providerInstanceId) {
          response.writeHead(202).end();
          return;
        }
        this.claudeStatusLineListener?.({
          providerInstanceId: binding.providerInstanceId,
          accountId: binding.providerAccountId ?? null,
          payload,
        });
        response.writeHead(204).end();
        return;
      }
      const source = readSource(request.url);
      if (!source) {
        response.writeHead(404).end();
        return;
      }
      const receivedAt = new Date().toISOString();
      const normalized = normalizeHookPayload(source, payload);
      if (!normalized || !reconcileHookActivity(binding, source, normalized)) {
        response.writeHead(202).end();
        return;
      }
      if (normalized.session && binding.providerSessionId !== normalized.session.id) {
        binding.providerSessionId = normalized.session.id;
        binding.sessionFile = undefined;
        binding.turnTranscriptOffset = undefined;
        binding.turnSequence += 1;
      }
      if (normalized.sessionFileCandidate) binding.sessionFile = normalized.sessionFileCandidate;
      if (normalized.resetTurn) {
        binding.turnSequence += 1;
        binding.turnTranscriptOffset = binding.sessionFile
          ? (readFileSize(binding.sessionFile) ?? 0)
          : undefined;
      }
      if (normalized.ended && !binding.preserveRecoveryOnEnd) {
        this.storage.deleteTerminalAgentRecovery(
          binding.workspaceId,
          binding.tabId,
          binding.paneId,
        );
      } else if (
        !normalized.ended &&
        normalized.session &&
        (source !== 'pi' || normalized.session.sessionFile)
      ) {
        const now = new Date().toISOString();
        const previous =
          binding.providerInstanceId && binding.providerKind === source
            ? this.storage.getTerminalAgentRecovery(
                binding.workspaceId,
                binding.tabId,
                binding.paneId,
              )
            : undefined;
        this.storage.saveTerminalAgentRecovery({
          workspaceId: binding.workspaceId,
          tabId: binding.tabId,
          paneId: binding.paneId,
          cwd: binding.cwd,
          config: this.configurationForAgent(binding, source),
          agentKind: source,
          ...(binding.providerInstanceId && binding.providerKind === source
            ? {
                metadata: {
                  ...(previous?.providerSessionId === normalized.session.id
                    ? previous.metadata
                    : {}),
                  providerInstanceId: binding.providerInstanceId,
                  providerAccountId: binding.providerAccountId ?? null,
                },
              }
            : {}),
          providerSessionId: normalized.session.id,
          ...(normalized.session.sessionFile
            ? { sessionFile: normalized.session.sessionFile }
            : {}),
          status: 'live',
          capturedAt: now,
          updatedAt: now,
        });
      }
      const turnSequence = binding.turnSequence;
      this.updateListener?.({
        token: token as string,
        kind: source,
        activity: normalized.activity,
        ...(normalized.session ? { providerSessionId: normalized.session.id } : {}),
        ...(normalized.chatTitle
          ? { chatTitle: normalized.chatTitle.title, chatTitleSource: normalized.chatTitle.source }
          : {}),
        ...normalized.notification,
        ...(normalized.modelId ? { modelId: normalized.modelId } : {}),
        ...(normalized.metadataOnly ? { metadataOnly: true } : {}),
        ...(normalized.notification.lastAssistantMessage
          ? { lastAssistantMessageAt: normalized.eventAt ?? receivedAt }
          : {}),
        ...(normalized.resetTurn ? { resetTurn: true } : {}),
        ...(normalized.userSubmitted ? { userSubmitted: true } : {}),
        ended: normalized.ended,
      });
      response.writeHead(204).end();
      if (
        source === 'claude' &&
        normalized.activity === 'done' &&
        binding.providerKind === 'claude' &&
        binding.providerInstanceId
      ) {
        this.claudeTurnCompletedListener?.({
          providerInstanceId: binding.providerInstanceId,
          accountId: binding.providerAccountId ?? null,
        });
      }
      if (
        normalized.activity === 'done' &&
        !normalized.notification.lastAssistantMessage &&
        binding.sessionFile &&
        binding.turnTranscriptOffset !== undefined
      ) {
        void this.enrichCompletion(
          token as string,
          source,
          normalized,
          binding.sessionFile,
          binding.turnTranscriptOffset,
          turnSequence,
          receivedAt,
        );
      }
    } catch {
      response.writeHead(400).end();
    }
  }

  /** Enriches a completed turn from a transcript without delaying the Provider hook response. */
  private async enrichCompletion(
    token: string,
    kind: TerminalAgentKind,
    normalized: NormalizedHookPayload,
    sessionFile: string,
    afterByteOffset: number,
    turnSequence: number,
    receivedAt: string,
  ): Promise<void> {
    for (const delay of [0, 200, 800]) {
      if (delay > 0) await new Promise((resolve) => setTimeout(resolve, delay));
      const binding = this.bindings.get(token);
      if (!binding || binding.turnSequence !== turnSequence) return;
      const providerSessionId = normalized.session?.id;
      if (!providerSessionId) return;
      const lastAssistantResponse = await readAgentSessionLastAssistantResponse({
        kind,
        providerSessionId,
        sessionFile,
        config: this.configurationForAgent(binding, kind),
        afterByteOffset,
      });
      const currentBinding = this.bindings.get(token);
      // Transcript I/O may overlap the next prompt or pane teardown.
      if (currentBinding !== binding || currentBinding.turnSequence !== turnSequence) return;
      if (!lastAssistantResponse) continue;
      this.updateListener?.({
        token,
        kind,
        activity: 'done',
        providerSessionId,
        lastAssistantMessage: lastAssistantResponse.message,
        lastAssistantMessageAt:
          lastAssistantResponse.respondedAt ?? normalized.eventAt ?? receivedAt,
        ended: normalized.ended,
      });
      return;
    }
  }
}

/** Reads a transcript boundary without allowing file failures to affect hook delivery. */
function readFileSize(path: string | undefined): number | undefined {
  if (!path) return undefined;
  try {
    return statSync(path).size;
  } catch {
    return undefined;
  }
}

function readSource(url: string | undefined): TerminalAgentKind | undefined {
  const match = /^\/hook\/(codex|claude|pi|opencode)$/.exec(url ?? '');
  return match ? TerminalAgentKindSchema.parse(match[1]) : undefined;
}

async function readJsonBody(request: IncomingMessage): Promise<Record<string, unknown>> {
  const chunks = await new Promise<Buffer[]>((resolve, reject) => {
    const collected: Buffer[] = [];
    let bytes = 0;
    request.on('data', (chunk: Buffer | string) => {
      const buffer = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
      bytes += buffer.length;
      if (bytes > MAX_REQUEST_BYTES) {
        request.destroy();
        reject(new Error('Agent hook payload is too large.'));
        return;
      }
      collected.push(buffer);
    });
    request.once('end', () => resolve(collected));
    request.once('error', reject);
  });
  const parsed = JSON.parse(Buffer.concat(chunks).toString('utf8')) as unknown;
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed))
    throw new Error('Agent hook payload is invalid.');
  return parsed as Record<string, unknown>;
}

interface HookNotificationDetails {
  lastAssistantMessage?: string;
  interactionMessage?: string;
  toolName?: string;
  toolInput?: string;
}

interface NormalizedHookPayload {
  eventName: string;
  agentId?: string;
  session?: { key: 'session_id'; id: string; sessionFile?: string };
  sessionFileCandidate?: string;
  activity: TerminalAgentActivity;
  chatTitle?: AgentChatTitle;
  notification: HookNotificationDetails;
  eventAt?: string;
  modelId?: string;
  metadataOnly?: boolean;
  resetTurn: boolean;
  userSubmitted: boolean;
  ended: boolean;
}

function normalizeHookPayload(
  source: TerminalAgentKind,
  payload: Record<string, unknown>,
): NormalizedHookPayload | undefined {
  const properties =
    payload.properties && typeof payload.properties === 'object'
      ? (payload.properties as Record<string, unknown>)
      : payload;
  const idValue =
    source === 'opencode'
      ? (properties.sessionID ?? properties.sessionId ?? payload.sessionID)
      : (properties.session_id ?? payload.session_id);
  const sessionFileValue =
    source === 'pi'
      ? (properties.session_file ?? payload.session_file)
      : source === 'claude' || source === 'codex'
        ? (properties.transcript_path ??
          properties.transcriptPath ??
          payload.transcript_path ??
          payload.transcriptPath)
        : undefined;
  const sessionFileCandidate =
    typeof sessionFileValue === 'string' &&
    sessionFileValue.length <= 4_096 &&
    isAbsolute(sessionFileValue) &&
    !/[\u0000-\u001f\u007f]/u.test(sessionFileValue)
      ? sessionFileValue
      : undefined;
  const safeSessionFile =
    sessionFileCandidate && existsSync(sessionFileCandidate) ? sessionFileCandidate : undefined;
  const parsed = TerminalAgentProviderSessionSchema.safeParse({
    key: 'session_id',
    id: idValue,
    ...(safeSessionFile ? { sessionFile: safeSessionFile } : {}),
  });
  if (idValue !== undefined && !parsed.success) return undefined;
  const session = parsed.success ? parsed.data : undefined;
  const eventName = String(payload.hook_event_name ?? payload.eventName ?? payload.type ?? '')
    .toLowerCase()
    .replaceAll(/[._-]/gu, '');
  const activity = resolveHookActivity(source, eventName, payload);
  const chatTitle = resolveAgentHookChatTitle(source, eventName, payload);
  const notification = resolveHookNotificationDetails(source, activity, payload, properties);
  const info =
    properties.info && typeof properties.info === 'object'
      ? (properties.info as Record<string, unknown>)
      : {};
  const model = properties.model ?? payload.model;
  const modelId = firstNotificationText(
    [
      properties.modelId,
      properties.modelID,
      info.modelID,
      typeof model === 'string'
        ? model
        : model && typeof model === 'object'
          ? (model as Record<string, unknown>).id
          : undefined,
    ],
    512,
  );
  const metadataOnly = !activity;
  const eventAt = normalizeEventTimestamp(
    properties.createdAt ??
      properties.created_at ??
      properties.timestamp ??
      payload.createdAt ??
      payload.created_at ??
      payload.timestamp,
  );
  // Identity alone is not a status event. Providers also emit bookkeeping messages.
  if (!activity && !chatTitle && !modelId) return undefined;
  return {
    eventName,
    ...((source === 'claude' || source === 'opencode') && typeof properties.agent_id === 'string'
      ? { agentId: properties.agent_id }
      : {}),
    ...(session ? { session } : {}),
    ...(sessionFileCandidate ? { sessionFileCandidate } : {}),
    activity: activity ?? 'unknown',
    ...(chatTitle ? { chatTitle } : {}),
    notification,
    ...(modelId ? { modelId } : {}),
    ...(metadataOnly ? { metadataOnly: true } : {}),
    ...(eventAt ? { eventAt } : {}),
    resetTurn: ['sessionstart', 'sessioncreated', 'userpromptsubmit', 'beforeagentstart'].includes(
      eventName,
    ),
    userSubmitted: ['userpromptsubmit', 'beforeagentstart'].includes(eventName),
    ended: ['sessionend', 'sessionshutdown', 'sessiondeleted'].includes(eventName),
  };
}

/** Keeps child lifetimes separate from the parent's turn and aggregates only live work. */
function reconcileHookActivity(
  binding: BridgeBinding,
  kind: TerminalAgentKind,
  update: NormalizedHookPayload,
): boolean {
  let state = binding.hookActivity;
  const sessionId = update.session?.id;
  const child = Boolean(update.agentId);
  if (['subagentstart', 'subagentstop'].includes(update.eventName) && !child) return false;
  const newSession = !state || state.kind !== kind || (sessionId && state.sessionId !== sessionId);
  // A late child report must not switch a pane back to a previous conversation.
  if (child && newSession && state) return false;
  if (newSession || (!child && update.eventName === 'sessionstart')) {
    state = { kind, sessionId, parent: 'idle', children: new Map(), childNotifications: new Map() };
    binding.hookActivity = state;
  }
  if (!state) return false;
  if (child) {
    if (update.metadataOnly || state.ended) return false;
    const previous = state.children.get(update.agentId!);
    if (
      ['subagentstop', 'stop', 'stopfailure', 'sessiondeleted', 'sessionend'].includes(
        update.eventName,
      )
    ) {
      if (!previous || previous === 'done') return false;
      state.children.set(update.agentId!, 'done');
    } else {
      // Claude stop hooks can be blocked; subsequent tool activity proves the child continued.
      const continued =
        kind === 'claude' &&
        ['pretooluse', 'posttooluse', 'posttoolusefailure', 'permissionrequest'].includes(
          update.eventName,
        );
      if (previous === 'done' && update.eventName !== 'subagentstart' && !continued) return false;
      state.children.set(update.agentId!, update.activity);
    }
    if (
      ['waiting-input', 'waiting-permission'].includes(update.activity) &&
      state.children.get(update.agentId!) !== 'done'
    ) {
      const { interactionMessage, toolName, toolInput } = update.notification;
      state.childNotifications.set(update.agentId!, { interactionMessage, toolName, toolInput });
    } else {
      state.childNotifications.delete(update.agentId!);
    }
    // Child replies, titles and transcript paths do not belong to the parent session.
    update.notification = {};
    update.chatTitle = undefined;
    update.modelId = undefined;
    update.sessionFileCandidate = undefined;
    update.resetTurn = false;
    update.userSubmitted = false;
    update.ended = false;
  } else if (!update.metadataOnly) {
    state.parent = update.activity;
    const { interactionMessage, toolName, toolInput } = update.notification;
    state.parentNotification = { interactionMessage, toolName, toolInput };
    state.ended = update.ended;
    if (update.ended) {
      state.children.clear();
      state.childNotifications.clear();
    }
  }
  if (update.metadataOnly) return true;
  const children = [...state.children.values()].filter((activity) => activity !== 'done');
  update.activity = state.parent;
  if (
    !update.ended &&
    !['failed', 'interrupted', 'waiting-input', 'waiting-permission'].includes(state.parent)
  ) {
    if (children.includes('waiting-permission')) update.activity = 'waiting-permission';
    else if (children.includes('waiting-input')) update.activity = 'waiting-input';
    else if (children.length) update.activity = 'working';
  }
  if (['waiting-input', 'waiting-permission'].includes(update.activity)) {
    const waitingChild = [...state.children].find(([, activity]) => activity === update.activity);
    const notification =
      state.parent === update.activity
        ? state.parentNotification
        : waitingChild
          ? state.childNotifications.get(waitingChild[0])
          : undefined;
    // Publish the context of the wait that wins aggregation, even when another agent reports work.
    update.notification = { ...update.notification, ...notification };
  }
  // Prevent delayed transcript enrichment from overwriting newer lifecycle reports.
  binding.turnSequence += 1;
  return true;
}

/** Normalizes Provider timestamps while leaving missing timestamps absent. */
function normalizeEventTimestamp(value: unknown): string | undefined {
  const milliseconds =
    typeof value === 'number'
      ? value < 10_000_000_000
        ? value * 1_000
        : value
      : typeof value === 'string'
        ? Date.parse(value)
        : Number.NaN;
  if (!Number.isFinite(milliseconds)) return undefined;
  const date = new Date(milliseconds);
  return Number.isNaN(date.getTime()) ? undefined : date.toISOString();
}

/** Extracts bounded, user-visible notification details from known Provider hook fields. */
function resolveHookNotificationDetails(
  source: TerminalAgentKind,
  activity: TerminalAgentActivity | undefined,
  payload: Record<string, unknown>,
  properties: Record<string, unknown>,
): HookNotificationDetails {
  const openCodePermission = source === 'opencode' && activity === 'waiting-permission';
  const openCodeQuestion = source === 'opencode' && activity === 'waiting-input';
  const toolInputValue =
    properties.tool_input ??
    properties.toolInput ??
    properties.input ??
    payload.tool_input ??
    payload.toolInput ??
    payload.input;
  const toolName = firstNotificationText(
    [
      properties.tool_name,
      properties.toolName,
      properties.name,
      payload.tool_name,
      payload.toolName,
      openCodePermission ? properties.permission : undefined,
      openCodeQuestion ? 'question' : undefined,
    ],
    128,
  );
  const patterns =
    openCodePermission && Array.isArray(properties.patterns)
      ? properties.patterns
          .filter((pattern): pattern is string => typeof pattern === 'string')
          .join(', ')
      : undefined;
  // Only preview known input fields; arbitrary metadata may contain internal or sensitive values.
  const toolInput =
    resolveToolInputPreview(toolInputValue) ??
    (openCodePermission
      ? (resolveToolInputPreview(properties.metadata) ?? firstNotificationText([patterns]))
      : undefined);
  const lastAssistantMessage = firstNotificationText([
    properties.last_assistant_message,
    properties.lastAssistantMessage,
    properties.prompt_response,
    payload.last_assistant_message,
    payload.lastAssistantMessage,
    payload.prompt_response,
    properties.role === 'assistant' ? properties.text : undefined,
    payload.role === 'assistant' ? payload.text : undefined,
    readAssistantMessage(properties.message),
    readAssistantMessage(payload.message),
  ]);
  const interactionMessage =
    activity === 'waiting-input' || activity === 'waiting-permission'
      ? firstNotificationText([
          properties.question,
          payload.question,
          readQuestionText(toolInputValue),
          openCodeQuestion ? readQuestionText(properties) : undefined,
          openCodePermission ? [toolName, toolInput].filter(Boolean).join(': ') : undefined,
          activity === 'waiting-input' ? lastAssistantMessage : undefined,
        ])
      : undefined;
  return {
    ...(lastAssistantMessage ? { lastAssistantMessage } : {}),
    ...(interactionMessage ? { interactionMessage } : {}),
    ...(toolName ? { toolName } : {}),
    ...(toolInput ? { toolInput } : {}),
  };
}

/** Returns the first normalized string without serializing arbitrary Provider objects. */
function firstNotificationText(
  values: readonly unknown[],
  maxCharacters = 4_096,
): string | undefined {
  for (const value of values) {
    if (typeof value !== 'string') continue;
    const normalized = value
      .replace(/\u001b\[[0-?]*[ -/]*[@-~]/gu, '')
      .replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/gu, ' ')
      .replace(/\s+/gu, ' ')
      .trim();
    if (normalized) return Array.from(normalized).slice(0, maxCharacters).join('');
  }
  return undefined;
}

/** Reads assistant text from the Provider's structured message shape. */
function readAssistantMessage(value: unknown): string | undefined {
  if (!isRecord(value) || value.role !== 'assistant') return undefined;
  if (typeof value.content === 'string') return value.content;
  if (!Array.isArray(value.content)) return undefined;
  return value.content
    .flatMap((part) => {
      if (typeof part === 'string') return [part];
      if (!isRecord(part) || !['text', 'output_text'].includes(String(part.type ?? ''))) return [];
      return typeof part.text === 'string' ? [part.text] : [];
    })
    .join(' ');
}

/** Reads concrete questions from AskUserQuestion-compatible tool input. */
function readQuestionText(value: unknown): string | undefined {
  if (!isRecord(value)) return undefined;
  const questions = Array.isArray(value.questions) ? value.questions : [];
  return questions
    .flatMap((question) => {
      if (!isRecord(question)) return [];
      return typeof question.question === 'string' ? [question.question] : [];
    })
    .join(' ');
}

/** Builds a safe preview from common tool input fields. */
function resolveToolInputPreview(value: unknown): string | undefined {
  if (typeof value === 'string') return firstNotificationText([value]);
  if (!isRecord(value)) return undefined;
  return firstNotificationText([
    value.command,
    value.file_path,
    value.path,
    value.query,
    value.description,
    value.prompt,
    readQuestionText(value),
  ]);
}

/** Maps only provider events with stable lifecycle meaning. */
function resolveHookActivity(
  source: TerminalAgentKind,
  eventName: string,
  payload: Record<string, unknown>,
): TerminalAgentActivity | undefined {
  if (['sessionstart', 'sessioncreated'].includes(eventName)) return 'idle';
  if (['sessionend', 'sessionshutdown', 'sessiondeleted'].includes(eventName)) return 'unknown';
  const properties = isRecord(payload.properties) ? payload.properties : payload;
  const toolName = String(
    properties.tool_name ?? properties.toolName ?? payload.tool_name ?? payload.toolName ?? '',
  )
    .toLowerCase()
    .replaceAll(/[._-]/gu, '');
  if (source === 'pi') {
    if (eventName === 'uipromptstart')
      return String(properties.promptKind ?? '').toLowerCase() === 'confirm'
        ? 'waiting-permission'
        : 'waiting-input';
    if (eventName === 'uipromptend') return 'working';
    if (
      [
        'beforeagentstart',
        'agentstart',
        'messageend',
        'toolcall',
        'toolexecutionstart',
        'toolexecutionend',
      ].includes(eventName)
    )
      return 'working';
    if (['agentend', 'agentsettled'].includes(eventName)) return 'done';
  }
  if (source === 'opencode') {
    const statusValue = (payload.properties as Record<string, unknown> | undefined)?.status;
    const status = String(
      isRecord(statusValue) ? (statusValue.type ?? '') : (statusValue ?? ''),
    ).toLowerCase();
    if (
      eventName === 'assistantmessage' ||
      eventName === 'permissionreplied' ||
      eventName === 'questionreplied' ||
      eventName === 'questionrejected' ||
      (eventName === 'sessionstatus' && status === 'retry') ||
      (eventName === 'sessionstatus' && status.includes('busy'))
    )
      return 'working';
    if (eventName === 'sessionidle' || (eventName === 'sessionstatus' && status.includes('idle')))
      return 'done';
    if (['permissionupdated', 'permissionasked'].includes(eventName)) return 'waiting-permission';
    if (eventName === 'questionasked') return 'waiting-input';
    if (eventName === 'sessionerror') return 'failed';
  }
  if (['userpromptsubmit', 'beforeagentstart'].includes(eventName)) return 'working';
  if (['permissionrequest', 'permissionrequested'].includes(eventName)) return 'waiting-permission';
  if (['askuserquestion', 'question'].includes(eventName)) return 'waiting-input';
  if (eventName === 'stopfailure') return 'failed';
  if (eventName === 'subagentstop') return 'done';
  if (['stop', 'agentend'].includes(eventName)) return 'done';
  if (['posttooluse', 'posttoolusefailure'].includes(eventName)) return 'working';
  if (toolName.includes('askuserquestion') || toolName.includes('requestuserinput'))
    return 'waiting-input';
  if (['pretooluse', 'subagentstart'].includes(eventName)) return 'working';
  return undefined;
}

/** Replaces the endpoint atomically so long-lived managed hooks never cache a dead port. */
function writeEndpointFile(path: string, endpoint: string): void {
  mkdirSync(dirname(path), { recursive: true, mode: 0o700 });
  const temporary = `${path}.${process.pid}.${randomUUID()}.tmp`;
  writeFileSync(temporary, `HEARTH_AGENT_SESSION_ENDPOINT=${endpoint}\n`, { mode: 0o600 });
  renameSync(temporary, path);
}

function disabledHookEnvironment(): Record<string, string> {
  return {
    HEARTH_AGENT_SESSION_ENDPOINT: '',
    HEARTH_AGENT_SESSION_ENDPOINT_FILE: '',
    HEARTH_AGENT_SESSION_TOKEN: '',
    HEARTH_AGENT_SESSION_SPOOL_FILE: '',
  };
}

function clearSpoolFile(path: string): void {
  try {
    writeFileSync(path, '', { mode: 0o600 });
  } catch {
    // Generated delivery state is best-effort and must not block preference changes.
  }
}

/** Returns only configuration locations required to reopen provider-owned state. */
export function readAgentConfigEnvironment(
  env: NodeJS.ProcessEnv = process.env,
  kind?: TerminalAgentKind,
): Record<string, string> {
  const result: Record<string, string> = {};
  for (const key of CONFIG_ENV_KEYS) {
    if (kind && key !== CONFIG_ENV_BY_AGENT[kind]) continue;
    const home = env.HOME || env.USERPROFILE;
    const defaults: Record<string, string | undefined> = home
      ? {
          CODEX_HOME: join(home, '.codex'),
          CLAUDE_CONFIG_DIR: join(home, '.claude'),
          OPENCODE_CONFIG_DIR: join(env.XDG_CONFIG_HOME || join(home, '.config'), 'opencode'),
          PI_CODING_AGENT_DIR: join(home, '.pi', 'agent'),
        }
      : {};
    const value = (env[key] ?? (kind ? defaults[key] : undefined))?.trim();
    if (value && isAbsolute(value)) result[key] = value;
  }
  return result;
}

/** Captures explicit and home-derived roots for every Agent the Provider's continuation shell can launch. */
export function readAgentShellConfigEnvironment(env: NodeJS.ProcessEnv): Record<string, string> {
  return Object.assign({}, ...AGENT_KINDS.map((kind) => readAgentConfigEnvironment(env, kind)));
}

export function buildAgentResumeArgv(record: TerminalAgentRecoveryRecord): string[] | undefined {
  switch (record.agentKind) {
    case 'codex':
      return ['resume', record.providerSessionId];
    case 'claude':
      return ['--resume', record.providerSessionId];
    case 'opencode':
      return ['--session', record.providerSessionId];
    case 'pi':
      return record.sessionFile && isAbsolute(record.sessionFile) && existsSync(record.sessionFile)
        ? ['--session', record.sessionFile]
        : undefined;
  }
}

/** Isolates interactive shell job control from the terminal that launched Hearth. */
function runAgentProbeShell(
  shell: string,
  args: string[],
  environment: NodeJS.ProcessEnv,
): Promise<string> {
  return new Promise((resolve, reject) => {
    // execFile does not forward detached; spawn must create the separate POSIX session.
    const child = spawn(shell, args, { env: environment, detached: true, stdio: 'pipe' });
    const output: Buffer[] = [];
    let stdoutBytes = 0;
    let stderrBytes = 0;
    let settled = false;
    const stop = (error: Error): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timeout);
      // Kill the isolated group so startup-file descendants cannot keep pipes or timers alive.
      if (child.pid) {
        try {
          process.kill(-child.pid, 'SIGKILL');
        } catch {
          child.kill('SIGKILL');
        }
      }
      reject(error);
    };
    const timeout = setTimeout(() => stop(new Error('Agent shell probe timed out.')), 5_000);
    child.once('error', (error) => {
      settled = true;
      clearTimeout(timeout);
      reject(error);
    });
    child.stdin.end();
    child.stdin.on('error', () => undefined);
    child.stdout.on('data', (chunk: Buffer) => {
      if (settled) return;
      stdoutBytes += chunk.length;
      if (stdoutBytes > 64 * 1024) stop(new Error('Agent shell probe stdout limit exceeded.'));
      else output.push(chunk);
    });
    child.stderr.on('data', (chunk: Buffer) => {
      if (settled) return;
      stderrBytes += chunk.length;
      if (stderrBytes > 64 * 1024) stop(new Error('Agent shell probe stderr limit exceeded.'));
    });
    child.once('close', (code) => {
      clearTimeout(timeout);
      if (settled) return;
      settled = true;
      if (code === 0) resolve(Buffer.concat(output).toString('utf8'));
      else reject(new Error('Agent shell probe failed.'));
    });
  });
}

export async function probeAgentRuntime(
  options: {
    platform?: NodeJS.Platform;
    environment?: NodeJS.ProcessEnv;
    runShell?: (shell: string, args: string[], environment: NodeJS.ProcessEnv) => Promise<string>;
  } = {},
): Promise<AgentRuntimeProbe> {
  const environmentInput = options.environment ?? process.env;
  const platform = options.platform ?? process.platform;
  const fallback = () => probeFromEnvironment(environmentInput);
  if (platform === 'win32') return fallback();
  const configuredShell = environmentInput.SHELL?.trim();
  const shell =
    configuredShell && isAbsolute(configuredShell)
      ? configuredShell
      : platform === 'darwin'
        ? '/bin/zsh'
        : '/bin/sh';
  const values = ['PATH', ...CONFIG_ENV_KEYS, ...AGENT_KINDS];
  const marker = '__HEARTH_AGENT_ENV__';
  const script = [
    `printf '${marker}'`,
    'printf "%s\\0" "$PATH" "${CODEX_HOME-}" "${CLAUDE_CONFIG_DIR-}" "${OPENCODE_CONFIG_DIR-}" "${PI_CODING_AGENT_DIR-}"',
    ...AGENT_KINDS.map((agent) => `printf "%s\\0" "$(command -v ${agent} 2>/dev/null)"`),
  ].join('; ');
  // The login shell supplies its exported environment; only sh interprets POSIX expansions.
  // In particular, fish cannot parse ${VAR-} even though it can launch this quoted command.
  const command = `/bin/sh -c ${quotePosix(script)}`;
  try {
    const stdout = await (options.runShell ?? runAgentProbeShell)(
      shell,
      ['-l', '-i', '-c', command],
      environmentInput,
    );
    const markerIndex = stdout.lastIndexOf(marker);
    if (markerIndex < 0) return fallback();
    const parts = stdout.slice(markerIndex + marker.length).split('\0');
    if (parts.length < values.length) return fallback();
    const environment = readAgentConfigEnvironment(
      Object.fromEntries(CONFIG_ENV_KEYS.map((key, index) => [key, parts[index + 1] ?? ''])),
    );
    const executables: Partial<Record<TerminalAgentKind, string>> = {};
    for (const [index, agent] of AGENT_KINDS.entries()) {
      const executable = parts[CONFIG_ENV_KEYS.length + 1 + index]?.trim();
      if (executable && isAbsolute(executable) && (await isExecutable(executable)))
        executables[agent] = executable;
    }
    const path = parts[0] && !/[\u0000-\u001f\u007f]/u.test(parts[0]) ? parts[0] : undefined;
    return { environment, executables, ...(path ? { path } : {}) };
  } catch {
    return fallback();
  }
}

async function probeFromEnvironment(env: NodeJS.ProcessEnv): Promise<AgentRuntimeProbe> {
  const executables: Partial<Record<TerminalAgentKind, string>> = {};
  for (const agent of AGENT_KINDS) {
    const executable = await resolveExecutableInPath(agent, env.PATH);
    if (executable) executables[agent] = executable;
  }
  return {
    environment: readAgentConfigEnvironment(env),
    executables,
    ...(env.PATH ? { path: env.PATH } : {}),
  };
}

async function resolveExecutableInPath(
  name: string,
  pathValue: string | undefined,
): Promise<string | undefined> {
  const extensions =
    process.platform === 'win32'
      ? [
          '',
          ...(process.env.PATHEXT ?? '.COM;.EXE;.BAT;.CMD')
            .split(';')
            .map((extension) => extension.toLowerCase()),
        ]
      : [''];
  for (const directory of (pathValue ?? '').split(process.platform === 'win32' ? ';' : ':')) {
    if (!directory) continue;
    for (const extension of extensions) {
      const candidate = join(directory, `${name}${extension}`);
      if (await isExecutable(candidate)) return candidate;
    }
  }
  return undefined;
}

async function isExecutable(path: string): Promise<boolean> {
  try {
    const stat = await statAsync(path);
    return stat.isFile() && (process.platform === 'win32' || (stat.mode & 0o111) !== 0);
  } catch {
    return false;
  }
}

export function installManagedAgentHooks(scriptsDirectory: string, probe: AgentRuntimeProbe): void {
  mkdirSync(scriptsDirectory, { recursive: true });
  const scripts = new Map<TerminalAgentKind, string>();
  for (const agent of AGENT_KINDS) {
    if (!probe.executables[agent]) continue;
    const extension = process.platform === 'win32' ? 'ps1' : 'sh';
    const path = join(scriptsDirectory, `${MANAGED_MARKER}-${agent}.${extension}`);
    // This dedicated application directory also contains older generated scripts
    // without an ownership marker; refresh them without touching user hook files.
    writeManagedFile(
      path,
      process.platform === 'win32' ? buildWindowsAgentHookScript(agent) : posixHookScript(agent),
      false,
    );
    scripts.set(agent, path);
  }
  const statusLineExtension = process.platform === 'win32' ? 'ps1' : 'sh';
  const claudeStatusLinePath = join(
    scriptsDirectory,
    `${CLAUDE_STATUSLINE_SCRIPT}.${statusLineExtension}`,
  );
  if (scripts.has('claude')) {
    writeManagedFile(
      claudeStatusLinePath,
      process.platform === 'win32'
        ? buildWindowsClaudeStatusLineScript()
        : buildPosixClaudeStatusLineScript(),
      false,
    );
  }
  const installs = [
    scripts.has('claude')
      ? () =>
          installClaudeHook(
            scripts.get('claude')!,
            claudeStatusLinePath,
            scriptsDirectory,
            probe.environment.CLAUDE_CONFIG_DIR,
          )
      : undefined,
    scripts.has('codex')
      ? () => installCodexHook(scripts.get('codex')!, probe.environment.CODEX_HOME)
      : undefined,
    scripts.has('opencode')
      ? () => installOpenCodePlugin(probe.environment.OPENCODE_CONFIG_DIR)
      : undefined,
    scripts.has('pi') ? () => installPiExtension(probe.environment.PI_CODING_AGENT_DIR) : undefined,
  ];
  for (const install of installs) {
    if (!install) continue;
    try {
      install();
    } catch {
      /* A malformed or read-only CLI config disables only that integration. */
    }
  }
}

/** Removes only entries and files carrying this Runtime's marker. */
export function removeManagedAgentHooks(
  scriptsDirectory: string,
  probe: AgentRuntimeProbe,
  kinds: readonly TerminalAgentKind[] = AGENT_KINDS,
): void {
  const removals: Record<TerminalAgentKind, () => void> = {
    claude: () => removeClaudeHook(probe.environment.CLAUDE_CONFIG_DIR),
    codex: () => removeCodexHook(probe.environment.CODEX_HOME),
    opencode: () =>
      removeManagedFile(
        join(
          probe.environment.OPENCODE_CONFIG_DIR || join(homedir(), '.config', 'opencode'),
          'plugins',
          `${MANAGED_MARKER}.js`,
        ),
      ),
    pi: () =>
      removeManagedFile(
        join(
          probe.environment.PI_CODING_AGENT_DIR || join(homedir(), '.pi', 'agent'),
          'extensions',
          `${MANAGED_MARKER}.ts`,
        ),
      ),
  };
  for (const kind of kinds) {
    try {
      removals[kind]();
    } catch {
      /* One inaccessible integration must not block the others. */
    }
  }
  for (const agent of kinds) {
    removeManagedFile(join(scriptsDirectory, `${MANAGED_MARKER}-${agent}.sh`));
    removeManagedFile(join(scriptsDirectory, `${MANAGED_MARKER}-${agent}.ps1`));
  }
  if (!kinds.includes('claude')) return;
  removeManagedFile(join(scriptsDirectory, `${CLAUDE_STATUSLINE_SCRIPT}.sh`));
  removeManagedFile(join(scriptsDirectory, `${CLAUDE_STATUSLINE_SCRIPT}.ps1`));
  try {
    unlinkSync(claudeStatusLineMarkerPath(scriptsDirectory, probe.environment.CLAUDE_CONFIG_DIR));
  } catch {
    /* A missing marker needs no cleanup. */
  }
}

/** Builds a silent POSIX statusLine that forwards Claude's piggybacked quota windows. */
export function buildPosixClaudeStatusLineScript(): string {
  // Runtime dedupes quota values; dropping script invocations can lose a turn's final update.
  return (
    `#!/bin/sh\n# ${MANAGED_MARKER}\n` +
    'payload=\n' +
    'while IFS= read -r line || [ -n "$line" ]; do payload="${payload}${line}"; done\n' +
    'case "$payload" in *\'"rate_limits"\'*) ;; *) exit 0 ;; esac\n' +
    '[ -n "$HEARTH_AGENT_SESSION_TOKEN" ] || exit 0\n' +
    'if [ -n "$HEARTH_AGENT_SESSION_ENDPOINT_FILE" ] && [ -r "$HEARTH_AGENT_SESSION_ENDPOINT_FILE" ]; then\n' +
    '  endpoint=$(sed -n "s/^HEARTH_AGENT_SESSION_ENDPOINT=//p" "$HEARTH_AGENT_SESSION_ENDPOINT_FILE" 2>/dev/null | tail -n 1)\n' +
    'else endpoint=${HEARTH_AGENT_SESSION_ENDPOINT:-}; fi\n' +
    '[ -n "$endpoint" ] || exit 0\n' +
    'curl -fsS --connect-timeout 0.25 --max-time 1 -X POST "$endpoint/statusline/claude" ' +
    '-H "Content-Type: application/json" -H "X-Hearth-Agent-Session-Token: $HEARTH_AGENT_SESSION_TOKEN" --data-binary "$payload" >/dev/null 2>&1 || true\n' +
    'exit 0\n'
  );
}

/** Builds the Windows equivalent without writing to Claude's visible status line. */
export function buildWindowsClaudeStatusLineScript(): string {
  return (
    `# ${MANAGED_MARKER}\n` +
    "$ErrorActionPreference = 'SilentlyContinue'\n" +
    '$payload = [Console]::In.ReadToEnd()\n' +
    'if ($payload -notmatch \'"rate_limits"\') { exit 0 }\n' +
    '$token = $env:HEARTH_AGENT_SESSION_TOKEN\n' +
    'if ([string]::IsNullOrWhiteSpace($token)) { exit 0 }\n' +
    '$endpoint = $env:HEARTH_AGENT_SESSION_ENDPOINT\n' +
    '$endpointFile = $env:HEARTH_AGENT_SESSION_ENDPOINT_FILE\n' +
    'if (-not [string]::IsNullOrWhiteSpace($endpointFile) -and (Test-Path -LiteralPath $endpointFile)) {\n' +
    "  $line = Get-Content -LiteralPath $endpointFile | Where-Object { $_ -like 'HEARTH_AGENT_SESSION_ENDPOINT=*' } | Select-Object -Last 1\n" +
    "  if ($line) { $endpoint = $line.Substring('HEARTH_AGENT_SESSION_ENDPOINT='.Length).Trim() }\n" +
    '}\n' +
    'if ([string]::IsNullOrWhiteSpace($endpoint)) { exit 0 }\n' +
    "Invoke-WebRequest -UseBasicParsing -Method Post -Uri ($endpoint + '/statusline/claude') -Headers @{ 'X-Hearth-Agent-Session-Token' = $token } -ContentType 'application/json' -Body $payload -TimeoutSec 1 | Out-Null\n" +
    'exit 0\n'
  );
}

function posixHookScript(agent: TerminalAgentKind): string {
  return (
    `#!/bin/sh\n# ${MANAGED_MARKER}\n${agent === 'claude' ? "printf '{}\\n'\n" : ''}` +
    'payload=$(command -p cat 2>/dev/null || cat)\n' +
    '[ -n "$HEARTH_AGENT_SESSION_TOKEN" ] || exit 0\n' +
    'if [ -n "$HEARTH_AGENT_SESSION_ENDPOINT_FILE" ] && [ -r "$HEARTH_AGENT_SESSION_ENDPOINT_FILE" ]; then\n' +
    '  endpoint=$(sed -n "s/^HEARTH_AGENT_SESSION_ENDPOINT=//p" "$HEARTH_AGENT_SESSION_ENDPOINT_FILE" 2>/dev/null | tail -n 1)\n' +
    'else endpoint=${HEARTH_AGENT_SESSION_ENDPOINT:-}; fi\n' +
    '[ -n "$endpoint" ] || exit 0\n' +
    `if ! curl -fsS --connect-timeout 0.25 --max-time 1 -X POST "$endpoint/hook/${agent}" ` +
    '-H "Content-Type: application/json" -H "X-Hearth-Agent-Session-Token: $HEARTH_AGENT_SESSION_TOKEN" --data-binary "$payload" >/dev/null 2>&1; then\n' +
    '  if [ -n "$HEARTH_AGENT_SESSION_SPOOL_FILE" ]; then\n' +
    '    if [ -f "$HEARTH_AGENT_SESSION_SPOOL_FILE" ]; then size=$(wc -c < "$HEARTH_AGENT_SESSION_SPOOL_FILE" 2>/dev/null || printf 0); else size=0; fi\n' +
    `    [ "$size" -ge 5242880 ] || printf '{"source":"${agent}","receivedAt":%s,"payload":%s}\\n' "$(($(date +%s 2>/dev/null || printf 0) * 1000))" "$payload" >> "$HEARTH_AGENT_SESSION_SPOOL_FILE" 2>/dev/null || true\n` +
    '  fi\n' +
    'fi\nexit 0\n'
  );
}

export function buildWindowsAgentHookScript(agent: TerminalAgentKind): string {
  const response = agent === 'claude' ? "[Console]::Out.WriteLine('{}')\n" : '';
  return (
    `# ${MANAGED_MARKER}\n` +
    "$ErrorActionPreference = 'Stop'\n" +
    response +
    '$token = $env:HEARTH_AGENT_SESSION_TOKEN\n' +
    'if ([string]::IsNullOrWhiteSpace($token)) { exit 0 }\n' +
    '$endpoint = $env:HEARTH_AGENT_SESSION_ENDPOINT\n' +
    '$endpointFile = $env:HEARTH_AGENT_SESSION_ENDPOINT_FILE\n' +
    'if (-not [string]::IsNullOrWhiteSpace($endpointFile) -and (Test-Path -LiteralPath $endpointFile)) {\n' +
    "  $line = Get-Content -LiteralPath $endpointFile -ErrorAction SilentlyContinue | Where-Object { $_ -like 'HEARTH_AGENT_SESSION_ENDPOINT=*' } | Select-Object -Last 1\n" +
    "  if ($line) { $endpoint = $line.Substring('HEARTH_AGENT_SESSION_ENDPOINT='.Length).Trim() }\n" +
    '}\n' +
    'if ([string]::IsNullOrWhiteSpace($endpoint)) { exit 0 }\n' +
    '$payload = [Console]::In.ReadToEnd()\n' +
    'try {\n' +
    `  Invoke-WebRequest -UseBasicParsing -Method Post -Uri ($endpoint + '/hook/${agent}') -Headers @{ 'X-Hearth-Agent-Session-Token' = $token } -ContentType 'application/json' -Body $payload -TimeoutSec 1 | Out-Null\n` +
    '} catch {\n' +
    '  $spool = $env:HEARTH_AGENT_SESSION_SPOOL_FILE\n' +
    '  if (-not [string]::IsNullOrWhiteSpace($spool)) {\n' +
    '    $spoolSize = if (Test-Path -LiteralPath $spool) { (Get-Item -LiteralPath $spool -ErrorAction SilentlyContinue).Length } else { 0 }\n' +
    '    if ($spoolSize -lt 5242880) {\n' +
    `      $record = @{ source = '${agent}'; receivedAt = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds(); payload = ($payload | ConvertFrom-Json) } | ConvertTo-Json -Compress -Depth 32\n` +
    '      try { Add-Content -LiteralPath $spool -Value $record -Encoding UTF8 } catch {}\n' +
    '    }\n' +
    '  }\n' +
    '}\n' +
    'exit 0\n'
  );
}

function managedCommandMatches(value: unknown, agent: TerminalAgentKind): boolean {
  if (typeof value !== 'string') return false;
  // Native uses the same script basenames and marks its command separately.
  if (value.endsWith(' # hearth-native-agent-session')) return false;
  const normalized = value.replaceAll('\\', '/');
  return normalized.includes(`${MANAGED_MARKER}-${agent}.`);
}

function managedClaudeStatusLineMatches(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    value.replaceAll('\\', '/').includes(`${CLAUDE_STATUSLINE_SCRIPT}.`)
  );
}

/** Removes only this application's command from a definition and retains adjacent user hooks. */
function removeManagedHookDefinitions(entries: unknown[], agent: TerminalAgentKind): unknown[] {
  return entries.flatMap((entry) => {
    if (!isRecord(entry)) return [entry];
    const next = { ...entry };
    let changed = false;
    for (const key of ['command', 'bash', 'powershell'] as const) {
      if (managedCommandMatches(next[key], agent)) {
        delete next[key];
        changed = true;
      }
    }
    if (Array.isArray(entry.hooks)) {
      const hooks = entry.hooks.filter((hook) => {
        if (!isRecord(hook)) return true;
        const args = Array.isArray(hook.args) ? hook.args : [];
        return (
          !managedCommandMatches(hook.command, agent) &&
          !args.some((arg) => managedCommandMatches(arg, agent))
        );
      });
      if (hooks.length !== entry.hooks.length) {
        changed = true;
        if (hooks.length > 0) next.hooks = hooks;
        else delete next.hooks;
      }
    }
    if (!changed) return [entry];
    const retainsCommand =
      ['command', 'bash', 'powershell'].some((key) => typeof next[key] === 'string') ||
      (Array.isArray(next.hooks) && next.hooks.length > 0);
    return retainsCommand ? [next] : [];
  });
}

function readHooksMap(config: Record<string, unknown>): Record<string, unknown> | undefined {
  if (config.hooks === undefined) return {};
  return isRecord(config.hooks) ? { ...config.hooks } : undefined;
}

/** Keep the user's statusLine deletion scoped to the config file that was installed. */
function claudeStatusLineMarkerPath(scriptsDirectory: string, configDirectory?: string): string {
  const configPath = join(configDirectory || join(homedir(), '.claude'), 'settings.json');
  const ownedPath = resolveManagedWritePath(configPath);
  if (ownedPath === join(homedir(), '.claude', 'settings.json'))
    return join(scriptsDirectory, CLAUDE_STATUSLINE_MARKER);
  const key = createHash('sha256').update(ownedPath).digest('hex');
  return join(scriptsDirectory, `${CLAUDE_STATUSLINE_MARKER}-${key}`);
}

function installClaudeHook(
  scriptPath: string,
  statusLineScriptPath: string,
  scriptsDirectory: string,
  configDirectory?: string,
): void {
  const configPath = join(configDirectory || join(homedir(), '.claude'), 'settings.json');
  const config = readJsonConfig(configPath);
  if (!config) return;
  const hooks = readHooksMap(config);
  if (!hooks) return;
  const command = managedHookCommand(scriptPath);
  for (const event of [
    'SessionStart',
    'UserPromptSubmit',
    'PermissionRequest',
    'PreToolUse',
    'PostToolUse',
    'PostToolUseFailure',
    'SubagentStart',
    'SubagentStop',
    'Stop',
    'StopFailure',
    'SessionEnd',
  ]) {
    if (hooks[event] !== undefined && !Array.isArray(hooks[event])) return;
    const current = Array.isArray(hooks[event]) ? (hooks[event] as unknown[]) : [];
    hooks[event] = [
      ...removeManagedHookDefinitions(current, 'claude'),
      {
        hooks: [{ type: 'command', command, timeout: MANAGED_HOOK_TIMEOUT_SECONDS }],
      },
    ];
  }
  const statusLine = isRecord(config.statusLine) ? config.statusLine : undefined;
  const statusLineCommand = statusLine?.command;
  const markerPath = claudeStatusLineMarkerPath(scriptsDirectory, configDirectory);
  const mayInstallStatusLine =
    managedClaudeStatusLineMatches(statusLineCommand) ||
    (statusLineCommand === undefined && !existsSync(markerPath));
  const next = {
    ...config,
    hooks,
    ...(mayInstallStatusLine
      ? {
          statusLine: {
            type: 'command',
            command: managedHookCommand(statusLineScriptPath),
          },
        }
      : {}),
  };
  writeJsonConfig(configPath, next);
  if (mayInstallStatusLine) {
    try {
      writeFileSync(markerPath, '', { mode: 0o600 });
    } catch {
      /* A missing marker only means one future user deletion may be re-installed once. */
    }
  }
}

function removeClaudeHook(configDirectory?: string): void {
  const configPath = join(configDirectory || join(homedir(), '.claude'), 'settings.json');
  const config = readJsonConfig(configPath);
  if (!config) return;
  const hooks = isRecord(config.hooks) ? { ...config.hooks } : undefined;
  if (hooks) {
    for (const [event, entries] of Object.entries(hooks)) {
      if (Array.isArray(entries)) hooks[event] = removeManagedHookDefinitions(entries, 'claude');
    }
  }
  const next: Record<string, unknown> = { ...config, ...(hooks ? { hooks } : {}) };
  const statusLine = isRecord(config.statusLine) ? config.statusLine : undefined;
  if (managedClaudeStatusLineMatches(statusLine?.command)) delete next.statusLine;
  writeJsonConfig(configPath, next);
}

function installCodexHook(scriptPath: string, configDirectory?: string): void {
  const home = configDirectory || join(homedir(), '.codex');
  const hooksPath = join(home, 'hooks.json');
  const config = readJsonConfig(hooksPath);
  if (!config) return;
  const hooks = readHooksMap(config);
  if (!hooks) return;
  const command = managedHookCommand(scriptPath);
  const trustEntries: Array<{ key: string; hash: string }> = [];
  const recognizedHashes = new Map<string, Set<string>>();
  const events = [
    ['SessionStart', 'session_start'],
    ['UserPromptSubmit', 'user_prompt_submit'],
    ['PermissionRequest', 'permission_request'],
    ['PreToolUse', 'pre_tool_use'],
    ['Stop', 'stop'],
  ] as const;
  for (const [event, label] of events) {
    if (hooks[event] !== undefined && !Array.isArray(hooks[event])) return;
    const current = Array.isArray(hooks[event]) ? (hooks[event] as unknown[]) : [];
    const hashes = recognizedHashes.get(label) ?? new Set<string>();
    for (const definition of current) {
      if (!isRecord(definition) || !Array.isArray(definition.hooks)) continue;
      for (const hook of definition.hooks) {
        if (isRecord(hook) && managedCommandMatches(hook.command, 'codex'))
          hashes.add(codexHookHash(label, hook));
      }
    }
    const cleaned = removeManagedHookDefinitions(current, 'codex');
    const handler = { type: 'command', command, timeout: MANAGED_HOOK_TIMEOUT_SECONDS };
    const existingIndex = current.findIndex(
      (entry) =>
        isRecord(entry) &&
        Object.keys(entry).length === 1 &&
        Array.isArray(entry.hooks) &&
        entry.hooks.length === 1 &&
        isRecord(entry.hooks[0]) &&
        entry.hooks[0].command === command,
    );
    // Codex trust is keyed by index. Keep the position of an existing
    // registration when the only removed definition was its standalone row.
    const index =
      existingIndex >= 0 && cleaned.length === current.length - 1 ? existingIndex : cleaned.length;
    hooks[event] = [...cleaned.slice(0, index), { hooks: [handler] }, ...cleaned.slice(index)];
    hashes.add(codexHookHash(label, handler));
    recognizedHashes.set(label, hashes);
    trustEntries.push({
      key: `${hooksPath}:${label}:${index}:0`,
      hash: codexHookHash(label, handler),
    });
  }
  writeJsonConfig(hooksPath, { ...config, hooks });
  reconcileCodexTrust(join(home, 'config.toml'), hooksPath, recognizedHashes, trustEntries);
}

function removeCodexHook(configDirectory?: string): void {
  const home = configDirectory || join(homedir(), '.codex');
  const hooksPath = join(home, 'hooks.json');
  const config = readJsonConfig(hooksPath);
  if (!config || !isRecord(config.hooks)) return;
  const hooks = { ...config.hooks };
  const recognizedHashes = new Map<string, Set<string>>();
  const labels: Record<string, string> = {
    SessionStart: 'session_start',
    UserPromptSubmit: 'user_prompt_submit',
    PermissionRequest: 'permission_request',
    PreToolUse: 'pre_tool_use',
    Stop: 'stop',
  };
  for (const [event, entries] of Object.entries(hooks)) {
    if (!Array.isArray(entries)) continue;
    for (const entry of entries) {
      if (!isRecord(entry) || !Array.isArray(entry.hooks) || !labels[event]) continue;
      for (const hook of entry.hooks) {
        if (!isRecord(hook) || !managedCommandMatches(hook.command, 'codex')) continue;
        const hashes = recognizedHashes.get(labels[event]) ?? new Set<string>();
        hashes.add(codexHookHash(labels[event], hook));
        recognizedHashes.set(labels[event], hashes);
      }
    }
    hooks[event] = removeManagedHookDefinitions(entries, 'codex');
  }
  writeJsonConfig(hooksPath, { ...config, hooks });
  reconcileCodexTrust(join(home, 'config.toml'), hooksPath, recognizedHashes, []);
}

function installOpenCodePlugin(configDirectory?: string): void {
  const root = configDirectory || join(homedir(), '.config', 'opencode');
  const path = join(root, 'plugins', `${MANAGED_MARKER}.js`);
  writeManagedFile(path, buildOpenCodePluginSource());
}

/** Builds the managed OpenCode plugin with exact session ownership and turn-local reply state. */
export function buildOpenCodePluginSource(): string {
  return `// ${MANAGED_MARKER}
const messageRoles = new Map();
const assistantBySession = new Map();
const childSessions = new Map();
const remember = (map, key, value, limit = 256) => { if (!key) return; map.set(key, value); if (map.size > limit) map.delete(map.keys().next().value); };
const rootSession = (id) => { const seen = new Set(); while (childSessions.has(id) && !seen.has(id)) { seen.add(id); id = childSessions.get(id); } return id; };
const post = async (event) => {
  let endpoint = process.env.HEARTH_AGENT_SESSION_ENDPOINT;
  const token = process.env.HEARTH_AGENT_SESSION_TOKEN;
  try { const fs = await import("node:fs"); const file = process.env.HEARTH_AGENT_SESSION_ENDPOINT_FILE; const match = file ? fs.readFileSync(file, "utf8").match(/^HEARTH_AGENT_SESSION_ENDPOINT=(.+)$/m) : null; if (match?.[1]) endpoint = match[1].trim(); } catch {}
  if (!endpoint || !token) return;
  let properties = event?.properties || {};
  const part = properties.part;
  let sessionID = properties.sessionID || properties.sessionId || part?.sessionID || properties.info?.sessionID || (["session.created", "session.updated", "session.deleted"].includes(event?.type) ? properties.info?.id : undefined);
  if (["session.created", "session.updated"].includes(event?.type) && properties.info?.parentID && sessionID) childSessions.set(sessionID, properties.info.parentID);
  if (sessionID && childSessions.has(sessionID)) {
    const childID = sessionID;
    sessionID = rootSession(childID);
    const status = typeof properties.status === "string" ? properties.status : properties.status?.type;
    const type = event?.type;
    const stopped = type === "session.idle" || type === "session.deleted" || type === "session.error" || (type === "session.status" && status === "idle");
    const started = type === "session.created" || (type === "session.status" && ["busy", "retry"].includes(status));
    const waiting = ["permission.asked", "permission.updated", "permission.replied", "question.asked", "question.replied", "question.rejected"].includes(type);
    if (!stopped && !started && !waiting) return;
    event = { type: stopped ? "SubagentStop" : started ? "SubagentStart" : type };
    properties = { ...(waiting ? properties : {}), sessionID, agent_id: childID };
  }
  if (event?.type === "message.updated" && properties.info?.id) remember(messageRoles, properties.info.id, properties.info.role);
  const role = part?.messageID ? messageRoles.get(part.messageID) : undefined;
  const isText = event?.type === "message.part.updated" && part?.type === "text" && part.synthetic !== true && typeof part.text === "string";
  const isUserText = isText && role === "user";
  const isAssistantText = isText && role === "assistant";
  if (isUserText && sessionID) assistantBySession.delete(sessionID);
  if (isAssistantText && sessionID) remember(assistantBySession, sessionID, part.text.slice(0, 4096));
  const status = typeof properties.status === "string" ? properties.status : properties.status?.type;
  const isDone = event?.type === "session.idle" || (event?.type === "session.status" && status === "idle");
  const lastAssistantMessage = isDone && sessionID ? assistantBySession.get(sessionID) : undefined;
  const payload = isUserText
    ? { type: "UserPromptSubmit", properties: { sessionID }, prompt: part.text.slice(0, 4096) }
    : isAssistantText
      ? { type: "AssistantMessage", properties: { sessionID }, role: "assistant", text: part.text.slice(0, 4096) }
      : { type: event?.type, properties: { ...properties, ...(sessionID ? { sessionID } : {}), ...(lastAssistantMessage ? { lastAssistantMessage } : {}) } };
  await fetch(endpoint + "/hook/opencode", { method: "POST", headers: { "content-type": "application/json", "x-hearth-agent-session-token": token }, body: JSON.stringify(payload), signal: AbortSignal.timeout(1000) }).catch(async () => { const path = process.env.HEARTH_AGENT_SESSION_SPOOL_FILE; if (!path) return; try { const fs = await import("node:fs"); if (!fs.existsSync(path) || fs.statSync(path).size < 5242880) fs.appendFileSync(path, JSON.stringify({ source: "opencode", receivedAt: Date.now(), payload }) + "\\n"); } catch {} });
};
export const HearthAgentSession = async () => ({ event: async ({ event }) => post(event) });
export default HearthAgentSession;
`;
}

function installPiExtension(configDirectory?: string): void {
  const root = configDirectory || join(homedir(), '.pi', 'agent');
  const path = join(root, 'extensions', `${MANAGED_MARKER}.ts`);
  writeManagedFile(path, buildPiExtensionSource());
}

/** Builds the managed Pi extension with bounded delivery and a turn-local assistant reply. */
export function buildPiExtensionSource(): string {
  return `// ${MANAGED_MARKER}
export default function (pi) {
  let session = {};
  let lastAssistantMessage;
  let deliveryActive = false;
  let pendingPayload;
  const update = (ctx) => { const manager = ctx?.sessionManager; const session_id = manager?.getSessionId?.(); const session_file = manager?.getSessionFile?.(); if (typeof session_id === "string" && session_id) session = { session_id, ...(typeof session_file === "string" && session_file ? { session_file } : {}) }; };
  const extractAssistantText = (message) => message?.role === "assistant" ? (typeof message.content === "string" ? message.content : Array.isArray(message.content) ? message.content.filter((part) => part?.type === "text" && typeof part.text === "string").map((part) => part.text).join(" ") : "") : "";
  const send = async (payload) => { let endpoint = process.env.HEARTH_AGENT_SESSION_ENDPOINT; const token = process.env.HEARTH_AGENT_SESSION_TOKEN; try { const file = process.env.HEARTH_AGENT_SESSION_ENDPOINT_FILE; const match = file ? require("fs").readFileSync(file, "utf8").match(/^HEARTH_AGENT_SESSION_ENDPOINT=(.+)$/m) : null; if (match?.[1]) endpoint = match[1].trim(); } catch {} if (!endpoint || !token || !payload.session_id) return; await fetch(endpoint + "/hook/pi", { method: "POST", headers: { "content-type": "application/json", "x-hearth-agent-session-token": token }, body: JSON.stringify(payload), signal: AbortSignal.timeout(1000) }).catch(() => { const path = process.env.HEARTH_AGENT_SESSION_SPOOL_FILE; if (!path) return; try { const fs = require("fs"); if (!fs.existsSync(path) || fs.statSync(path).size < 5242880) fs.appendFileSync(path, JSON.stringify({ source: "pi", receivedAt: Date.now(), payload }) + "\\n"); } catch {} }); };
  const drain = () => { if (deliveryActive || !pendingPayload) return; const payload = pendingPayload; pendingPayload = undefined; deliveryActive = true; void send(payload).finally(() => { deliveryActive = false; drain(); }); };
  const post = (eventName, ctx, event, extra = {}) => { update(ctx); pendingPayload = { eventName, ...session, ...(ctx?.model?.id ? { modelId: ctx.model.id } : {}), ...(typeof event?.prompt === "string" ? { prompt: event.prompt.slice(0, 4096) } : {}), ...(typeof event?.toolName === "string" ? { tool_name: event.toolName.slice(0, 128) } : {}), ...(event?.args ?? event?.input ? { tool_input: event?.args ?? event?.input } : {}), ...extra }; drain(); };
  pi.on("session_start", (_event, ctx) => { lastAssistantMessage = undefined; post("session_start", ctx); });
  pi.on("model_select", (_event, ctx) => post("model_select", ctx));
  pi.on("before_agent_start", (event, ctx) => { lastAssistantMessage = undefined; post("before_agent_start", ctx, event); });
  pi.on("message_end", (event, ctx) => { const text = extractAssistantText(event?.message); if (!text) return; lastAssistantMessage = text.slice(0, 4096); post("message_end", ctx, event, { role: "assistant", text: lastAssistantMessage }); });
  pi.on("tool_call", (event, ctx) => post("tool_call", ctx, event));
  pi.on("ui_prompt_start", (event, ctx) => post("ui_prompt_start", ctx, undefined, { promptKind: typeof event?.kind === "string" ? event.kind : undefined }));
  pi.on("ui_prompt_end", (_event, ctx) => post("ui_prompt_end", ctx));
  pi.on("tool_execution_start", (event, ctx) => post("tool_execution_start", ctx, event));
  pi.on("tool_execution_end", (event, ctx) => post("tool_execution_end", ctx, event));
  pi.on("agent_settled", (_event, ctx) => post("agent_settled", ctx, undefined, lastAssistantMessage ? { lastAssistantMessage } : {}));
}
`;
}

function readJsonConfig(path: string): Record<string, unknown> | undefined {
  if (!existsSync(path)) return {};
  try {
    const value = JSON.parse(readFileSync(path, 'utf8')) as unknown;
    return isRecord(value) ? value : undefined;
  } catch {
    return undefined;
  }
}

function writeJsonConfig(path: string, value: Record<string, unknown>): void {
  writeManagedFile(path, `${JSON.stringify(value, null, 2)}\n`, false, true);
}

function writeManagedFile(
  path: string,
  contents: string,
  requireMarker = true,
  backup = false,
): void {
  if (existsSync(path) && requireMarker) {
    try {
      if (!readFileSync(path, 'utf8').includes(MANAGED_MARKER)) return;
    } catch {
      return;
    }
  }
  const writePath = resolveManagedWritePath(path);
  mkdirSync(dirname(writePath), { recursive: true });
  if (existsSync(writePath)) {
    try {
      if (readFileSync(writePath, 'utf8') === contents) return;
    } catch {
      /* Continue to the atomic repair path. */
    }
  }
  const temporary = join(dirname(writePath), `.${randomUUID()}.tmp`);
  try {
    writeFileSync(temporary, contents, {
      mode: existsSync(writePath) ? statSync(writePath).mode : 0o600,
    });
    if (backup && existsSync(writePath)) copyFileSync(writePath, `${writePath}.bak`);
    renameSync(temporary, writePath);
  } finally {
    try {
      if (existsSync(temporary)) unlinkSync(temporary);
    } catch {
      /* Best-effort cleanup after a failed atomic write. */
    }
  }
}

function resolveManagedWritePath(path: string): string {
  try {
    return lstatSync(path).isSymbolicLink() ? realpathSync(path) : path;
  } catch {
    return path;
  }
}

function codexHookHash(eventName: string, handler: Record<string, unknown>): string {
  const normalizedHandler = {
    async: false,
    command: handler.command,
    timeout: handler.timeout,
    type: 'command',
  };
  const identity = { event_name: eventName, hooks: [normalizedHandler] };
  return `sha256:${createHash('sha256').update(JSON.stringify(identity)).digest('hex')}`;
}

function reconcileCodexTrust(
  path: string,
  hooksPath: string,
  recognizedHashes: Map<string, Set<string>>,
  entries: Array<{ key: string; hash: string }>,
): void {
  if (!existsSync(path) && entries.length === 0) return;
  let content = existsSync(path) ? readFileSync(path, 'utf8') : '';
  if (entries.length > 0) content = enableCodexHooksFeature(content);
  const eol = content.includes('\r\n') ? '\r\n' : '\n';
  const desiredKeys = new Set(entries.map(({ key }) => key));
  const lines = content.split(/\r?\n/);
  const retained: string[] = [];
  for (let index = 0; index < lines.length;) {
    const key = parseCodexTrustHeader(lines[index] ?? '');
    if (!key) {
      retained.push(lines[index] ?? '');
      index += 1;
      continue;
    }
    let end = index + 1;
    while (
      end < lines.length &&
      !/^\s*\[/.test(lines[end] ?? '') &&
      !/^# (?:BEGIN|END) hearth-native-agent-session$/.test(lines[end] ?? '')
    )
      end += 1;
    const block = lines.slice(index, end);
    const trustedHash = block
      .map((line) => /^\s*trusted_hash\s*=\s*"([^"]+)"\s*$/.exec(line)?.[1])
      .find(Boolean);
    const managedLabel = [...recognizedHashes.keys()].find((label) =>
      key.startsWith(`${hooksPath}:${label}:`),
    );
    const owned =
      desiredKeys.has(key) ||
      Boolean(managedLabel && trustedHash && recognizedHashes.get(managedLabel)?.has(trustedHash));
    if (!owned) retained.push(...block);
    index = end;
  }
  content = retained.join(eol).trimEnd();
  for (const entry of entries) {
    const escapedKey = entry.key.replaceAll('\\', '\\\\').replaceAll('"', '\\"');
    content = `${content}${eol}${eol}[hooks.state."${escapedKey}"]${eol}trusted_hash = "${entry.hash}"`;
  }
  writeManagedFile(path, `${content}${eol}`, false, true);
}

interface TomlScanState {
  basicMultiline: boolean;
  literalMultiline: boolean;
  arrayDepth: number;
}

/** Enables the Codex hooks feature without confusing nested keys or multiline values with TOML structure. */
function enableCodexHooksFeature(content: string): string {
  const eol = content.includes('\r\n') ? '\r\n' : '\n';
  const lines = content.split(/\r?\n/);
  let state: TomlScanState = { basicMultiline: false, literalMultiline: false, arrayDepth: 0 };
  let currentTable = '';
  let featuresHeaderIndex = -1;
  let featuresEndIndex = lines.length;
  let featureValueIndex = -1;
  const obsoleteRootIndexes: number[] = [];

  for (let index = 0; index < lines.length; index += 1) {
    const line = lines[index] ?? '';
    if (isTomlStructuralLine(state)) {
      const header = /^\s*\[([^\]]+)\]\s*(?:#.*)?$/.exec(line)?.[1]?.trim();
      if (header) {
        if (currentTable === 'features' && featuresEndIndex === lines.length)
          featuresEndIndex = index;
        currentTable = header;
        if (header === 'features' && featuresHeaderIndex < 0) featuresHeaderIndex = index;
      } else {
        const booleanSetting = /^\s*hooks\s*=\s*(?:true|false)\s*(?:#.*)?$/.test(line);
        if (booleanSetting && currentTable === 'features' && featureValueIndex < 0)
          featureValueIndex = index;
        if (booleanSetting && currentTable === '') obsoleteRootIndexes.push(index);
      }
    }
    state = scanTomlLine(state, line);
  }

  for (const index of obsoleteRootIndexes) lines[index] = '';
  if (featureValueIndex >= 0) {
    lines[featureValueIndex] = (lines[featureValueIndex] ?? '').replace(
      /^(\s*hooks\s*=\s*)(?:true|false)(\s*(?:#.*)?)$/,
      '$1true$2',
    );
  } else if (featuresHeaderIndex >= 0) {
    lines.splice(featuresEndIndex, 0, 'hooks = true');
  } else {
    while (lines.at(-1) === '') lines.pop();
    if (lines.length > 0) lines.push('');
    lines.push('[features]', 'hooks = true');
  }
  return `${lines.join(eol).trimEnd()}${eol}`;
}

function isTomlStructuralLine(state: TomlScanState): boolean {
  return !state.basicMultiline && !state.literalMultiline && state.arrayDepth === 0;
}

/** Tracks only TOML constructs that can make a header-looking line non-structural. */
function scanTomlLine(previous: TomlScanState, line: string): TomlScanState {
  let mode: 'basic' | 'literal' | undefined = previous.basicMultiline
    ? 'basic'
    : previous.literalMultiline
      ? 'literal'
      : undefined;
  let arrayDepth = previous.arrayDepth;
  for (let index = 0; index < line.length;) {
    if (mode === 'basic') {
      if (line[index] === '\\') index += 2;
      else if (line.startsWith('"""', index)) {
        mode = undefined;
        index += 3;
      } else index += 1;
      continue;
    }
    if (mode === 'literal') {
      if (line.startsWith("'''", index)) {
        mode = undefined;
        index += 3;
      } else index += 1;
      continue;
    }
    if (line[index] === '#') break;
    if (line.startsWith('"""', index)) {
      mode = 'basic';
      index += 3;
      continue;
    }
    if (line.startsWith("'''", index)) {
      mode = 'literal';
      index += 3;
      continue;
    }
    if (line[index] === '"' || line[index] === "'") {
      const quote = line[index]!;
      index += 1;
      while (index < line.length && line[index] !== quote) {
        index += quote === '"' && line[index] === '\\' ? 2 : 1;
      }
      index += 1;
      continue;
    }
    if (line[index] === '[') arrayDepth += 1;
    else if (line[index] === ']') arrayDepth = Math.max(0, arrayDepth - 1);
    index += 1;
  }
  return {
    basicMultiline: mode === 'basic',
    literalMultiline: mode === 'literal',
    arrayDepth,
  };
}

function parseCodexTrustHeader(line: string): string | undefined {
  const match = /^\s*\[hooks\.state\."((?:\\.|[^"])*)"\]\s*$/.exec(line);
  if (!match) return undefined;
  try {
    return JSON.parse(`"${match[1]}"`) as string;
  } catch {
    return undefined;
  }
}

function removeManagedFile(path: string): void {
  if (!existsSync(path)) return;
  try {
    if (!readFileSync(path, 'utf8').includes(MANAGED_MARKER)) return;
    unlinkSync(path);
  } catch {
    /* User-owned or unreadable files are preserved. */
  }
}

function quotePosix(value: string): string {
  return `'${value.replaceAll("'", "'\\''")}'`;
}

export function buildWindowsManagedHookCommand(
  scriptPath: string,
  systemRoot = process.env.SystemRoot ?? process.env.WINDIR ?? 'C:\\Windows',
): string {
  const executable = join(systemRoot, 'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe');
  return `"${executable.replaceAll('"', '""')}" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "${scriptPath.replaceAll('"', '""')}"`;
}

function managedHookCommand(scriptPath: string): string {
  if (process.platform !== 'win32') return `/bin/sh ${quotePosix(scriptPath)}`;
  return buildWindowsManagedHookCommand(scriptPath);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value);
}
