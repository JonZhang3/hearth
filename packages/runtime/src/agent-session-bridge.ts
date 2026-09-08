import { createHash, randomBytes, randomUUID } from 'node:crypto';
import { execFile } from 'node:child_process';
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
import { promisify } from 'node:util';
import {
  TerminalAgentKindSchema,
  TerminalAgentProviderSessionSchema,
  type TerminalAgentActivity,
  type TerminalAgentChatTitleSource,
  type TerminalAgentKind,
} from '@hearth/contracts';
import type { RuntimeStorage, TerminalAgentRecoveryRecord } from './storage.ts';
import {
  readAgentSessionChatTitle,
  resolveAgentHookChatTitle,
  type AgentChatTitle,
} from './agent-session-title.ts';

const MAX_REQUEST_BYTES = 256 * 1024;
const MANAGED_MARKER = 'hearth-agent-session';
const MANAGED_HOOK_TIMEOUT_SECONDS = 10;
const CONFIG_ENV_KEYS = ['CODEX_HOME', 'CLAUDE_CONFIG_DIR', 'OPENCODE_CONFIG_DIR', 'PI_CODING_AGENT_DIR'] as const;
const AGENT_KINDS = TerminalAgentKindSchema.options;
const execFileAsync = promisify(execFile);
const ENDPOINT_FILE_NAME = 'endpoint.env';

export interface AgentHookUpdate {
  token: string;
  kind: TerminalAgentKind;
  activity: TerminalAgentActivity;
  providerSessionId?: string;
  chatTitle?: string;
  chatTitleSource?: TerminalAgentChatTitleSource;
  ended: boolean;
  replayed?: boolean;
}

export interface AgentRuntimeProbe {
  environment: Record<string, string>;
  executables: Partial<Record<TerminalAgentKind, string>>;
  path?: string;
}

interface BridgeBinding {
  workspaceId: string;
  tabId: string;
  paneId: string;
  cwd: string;
  config: Record<string, string>;
  preserveRecoveryOnEnd: boolean;
  sessionFile?: string;
}

/** Receives authenticated, non-secret session identity emitted by supported CLI hooks. */
export class AgentSessionBridge {
  private readonly bindings = new Map<string, BridgeBinding>();
  private server?: Server;
  private endpoint?: string;
  private probe: AgentRuntimeProbe = { environment: {}, executables: {} };
  private updateListener?: (update: AgentHookUpdate) => void;

  constructor(private readonly storage: RuntimeStorage, private readonly scriptsDirectory: string) {}

  async start(): Promise<void> {
    if (this.server) return;
    this.probe = await probeAgentRuntime();
    this.server = createServer((request, response) => void this.handle(request, response));
    await new Promise<void>((resolve, reject) => {
      this.server!.once('error', reject);
      this.server!.listen(0, '127.0.0.1', () => resolve());
    });
    const address = this.server.address();
    if (!address || typeof address === 'string') throw new Error('Agent session bridge did not bind a TCP port.');
    this.endpoint = `http://127.0.0.1:${address.port}`;
    writeEndpointFile(join(this.scriptsDirectory, ENDPOINT_FILE_NAME), this.endpoint);
    if (process.env.HEARTH_AGENT_HOOKS_ENABLED === '1') installManagedAgentHooks(this.scriptsDirectory, this.probe);
  }

  register(binding: Omit<BridgeBinding, 'preserveRecoveryOnEnd'>): { token: string; env: Record<string, string>; replay: () => void } {
    if (!this.endpoint) throw new Error('Agent session bridge is not started.');
    const token = randomBytes(32).toString('hex');
    this.bindings.set(token, {
      ...binding,
      config: { ...this.probe.environment, ...binding.config },
      preserveRecoveryOnEnd: false,
    });
    const spoolDirectory = join(this.scriptsDirectory, 'spool');
    mkdirSync(spoolDirectory, { recursive: true, mode: 0o700 });
    const paneHash = createHash('sha256').update(`${binding.workspaceId}\0${binding.tabId}\0${binding.paneId}`).digest('hex');
    const spoolFile = join(spoolDirectory, `${paneHash}.jsonl`);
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

  /** Replays bounded, pane-owned hook events without generating historical notifications. */
  private drainSpool(path: string, token: string): void {
    if (!existsSync(path)) return;
    try {
      const binding = this.bindings.get(token);
      const lines = readFileSync(path, 'utf8').split('\n').filter(Boolean).slice(-1_024);
      writeFileSync(path, '', { mode: 0o600 });
      for (const line of lines) {
        const record = JSON.parse(line) as { source?: unknown; payload?: unknown; receivedAt?: unknown };
        const source = TerminalAgentKindSchema.safeParse(record.source);
        if (!source.success || !record.payload || typeof record.payload !== 'object' || Array.isArray(record.payload)) continue;
        if (typeof record.receivedAt === 'number' && record.receivedAt < Date.now() - 7 * 24 * 60 * 60_000) continue;
        const normalized = normalizeHookPayload(source.data, record.payload as Record<string, unknown>);
        if (!normalized) continue;
        if (binding && normalized.session?.sessionFile) binding.sessionFile = normalized.session.sessionFile;
        this.updateListener?.({
          token,
          kind: source.data,
          activity: normalized.activity === 'working' ? 'unknown' : normalized.activity,
          ...(normalized.session ? { providerSessionId: normalized.session.id } : {}),
          ...(normalized.chatTitle ? { chatTitle: normalized.chatTitle.title, chatTitleSource: normalized.chatTitle.source } : {}),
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

  unregister(token: string | undefined): void {
    if (token) this.bindings.delete(token);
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
    return { ...(this.probe.path ? { PATH: this.probe.path } : {}), ...this.probe.environment };
  }

  /** Resolves the current Provider-owned title for one authenticated Terminal binding. */
  async resolveSessionTitle(token: string, kind: TerminalAgentKind, providerSessionId: string): Promise<AgentChatTitle | undefined> {
    const binding = this.bindings.get(token);
    if (!binding) return undefined;
    return readAgentSessionChatTitle({
      kind,
      providerSessionId,
      sessionFile: binding.sessionFile,
      config: binding.config,
    });
  }

  async close(): Promise<void> {
    this.bindings.clear();
    const server = this.server;
    this.server = undefined;
    this.endpoint = undefined;
    if (!server) return;
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }

  private async handle(request: IncomingMessage, response: import('node:http').ServerResponse): Promise<void> {
    const source = readSource(request.url);
    const token = request.headers['x-hearth-agent-session-token'];
    const binding = typeof token === 'string' ? this.bindings.get(token) : undefined;
    if (request.method !== 'POST' || !source || !binding) {
      response.writeHead(404).end();
      return;
    }
    try {
      const payload = await readJsonBody(request);
      const normalized = normalizeHookPayload(source, payload);
      if (!normalized) {
        response.writeHead(202).end();
        return;
      }
      if (normalized.session?.sessionFile) binding.sessionFile = normalized.session.sessionFile;
      this.updateListener?.({
        token: token as string,
        kind: source,
        activity: normalized.activity,
        ...(normalized.session ? { providerSessionId: normalized.session.id } : {}),
        ...(normalized.chatTitle ? { chatTitle: normalized.chatTitle.title, chatTitleSource: normalized.chatTitle.source } : {}),
        ended: normalized.ended,
      });
      if (normalized.ended && !binding.preserveRecoveryOnEnd) {
        this.storage.deleteTerminalAgentRecovery(binding.workspaceId, binding.tabId, binding.paneId);
      } else if (!normalized.ended && normalized.session) {
        const now = new Date().toISOString();
        this.storage.saveTerminalAgentRecovery({
          ...binding,
          agentKind: source,
          providerSessionId: normalized.session.id,
          ...(normalized.session.sessionFile ? { sessionFile: normalized.session.sessionFile } : {}),
          status: 'live',
          capturedAt: now,
          updatedAt: now,
        });
      }
      response.writeHead(204).end();
    } catch {
      response.writeHead(400).end();
    }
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
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) throw new Error('Agent hook payload is invalid.');
  return parsed as Record<string, unknown>;
}

function normalizeHookPayload(
  source: TerminalAgentKind,
  payload: Record<string, unknown>,
): { session?: { key: 'session_id'; id: string; sessionFile?: string }; activity: TerminalAgentActivity; chatTitle?: AgentChatTitle; ended: boolean } | undefined {
  const properties = payload.properties && typeof payload.properties === 'object'
    ? payload.properties as Record<string, unknown>
    : payload;
  const idValue = source === 'opencode'
    ? properties.sessionID ?? properties.sessionId ?? payload.sessionID
    : properties.session_id ?? payload.session_id;
  const sessionFileValue = source === 'pi'
    ? properties.session_file ?? payload.session_file
    : source === 'claude'
      ? properties.transcript_path ?? properties.transcriptPath ?? payload.transcript_path ?? payload.transcriptPath
      : undefined;
  const safeSessionFile = typeof sessionFileValue === 'string'
    && isAbsolute(sessionFileValue)
    && existsSync(sessionFileValue)
    ? sessionFileValue
    : undefined;
  const parsed = TerminalAgentProviderSessionSchema.safeParse({
    key: 'session_id',
    id: idValue,
    ...(safeSessionFile ? { sessionFile: safeSessionFile } : {}),
  });
  if (idValue !== undefined && !parsed.success) return undefined;
  const session = parsed.success && (source !== 'pi' || safeSessionFile) ? parsed.data : undefined;
  const eventName = String(payload.hook_event_name ?? payload.eventName ?? payload.type ?? '').toLowerCase().replaceAll(/[._-]/gu, '');
  const activity = resolveHookActivity(source, eventName, payload);
  const chatTitle = resolveAgentHookChatTitle(source, eventName, payload);
  if (!session && !activity && !chatTitle) return undefined;
  return {
    ...(session ? { session } : {}),
    activity: activity ?? 'unknown',
    ...(chatTitle ? { chatTitle } : {}),
    ended: ['sessionend', 'sessionshutdown', 'sessiondeleted'].includes(eventName),
  };
}

/** Maps only provider events with stable lifecycle meaning. */
function resolveHookActivity(source: TerminalAgentKind, eventName: string, payload: Record<string, unknown>): TerminalAgentActivity | undefined {
  if (['sessionstart', 'sessioncreated'].includes(eventName)) return 'idle';
  if (['sessionend', 'sessionshutdown', 'sessiondeleted'].includes(eventName)) return 'done';
  if (source === 'pi') {
    if (['beforeagentstart', 'agentstart'].includes(eventName)) return 'working';
    if (eventName === 'agentend') return 'done';
  }
  if (source === 'opencode') {
    const status = String((payload.properties as Record<string, unknown> | undefined)?.status ?? '').toLowerCase();
    if (['sessionbusy', 'messagepart'].includes(eventName) || (eventName === 'sessionstatus' && status.includes('busy'))) return 'working';
    if (eventName === 'sessionidle' || (eventName === 'sessionstatus' && status.includes('idle'))) return 'done';
    if (['permissionrequest', 'permissionasked'].includes(eventName)) return 'waiting-permission';
    if (['askuserquestion', 'questionasked'].includes(eventName)) return 'waiting-input';
  }
  if (['userpromptsubmit', 'beforeagentstart'].includes(eventName)) return 'working';
  if (['permissionrequest', 'permissionrequested'].includes(eventName)) return 'waiting-permission';
  if (['askuserquestion', 'question'].includes(eventName)) return 'waiting-input';
  if (['stop', 'stopfailure', 'agentend'].includes(eventName)) return 'done';
  const toolName = String(payload.tool_name ?? payload.toolName ?? '').toLowerCase();
  if (toolName.includes('askuserquestion')) return 'waiting-input';
  return undefined;
}

/** Replaces the endpoint atomically so long-lived managed hooks never cache a dead port. */
function writeEndpointFile(path: string, endpoint: string): void {
  mkdirSync(dirname(path), { recursive: true, mode: 0o700 });
  const temporary = `${path}.${process.pid}.${randomUUID()}.tmp`;
  writeFileSync(temporary, `HEARTH_AGENT_SESSION_ENDPOINT=${endpoint}\n`, { mode: 0o600 });
  renameSync(temporary, path);
}

/** Returns only configuration locations required to reopen provider-owned state. */
export function readAgentConfigEnvironment(env: NodeJS.ProcessEnv = process.env): Record<string, string> {
  const result: Record<string, string> = {};
  for (const key of CONFIG_ENV_KEYS) {
    const value = env[key]?.trim();
    if (value && isAbsolute(value)) result[key] = value;
  }
  return result;
}

export function buildAgentResumeArgv(record: TerminalAgentRecoveryRecord): string[] | undefined {
  switch (record.agentKind) {
    case 'codex': return ['resume', record.providerSessionId];
    case 'claude': return ['--resume', record.providerSessionId];
    case 'opencode': return ['--session', record.providerSessionId];
    case 'pi': return record.sessionFile && isAbsolute(record.sessionFile) && existsSync(record.sessionFile)
      ? ['--session', record.sessionFile]
      : undefined;
  }
}

async function probeAgentRuntime(): Promise<AgentRuntimeProbe> {
  const fallback = probeFromEnvironment(process.env);
  if (process.platform === 'win32') return fallback;
  const shell = process.env.SHELL && isAbsolute(process.env.SHELL) ? process.env.SHELL : '/bin/zsh';
  const values = ['PATH', ...CONFIG_ENV_KEYS, ...AGENT_KINDS];
  const script = [
    'printf "%s\\0" "$PATH" "${CODEX_HOME-}" "${CLAUDE_CONFIG_DIR-}" "${OPENCODE_CONFIG_DIR-}" "${PI_CODING_AGENT_DIR-}"',
    ...AGENT_KINDS.map((agent) => `printf "%s\\0" "$(command -v ${agent} 2>/dev/null)"`),
  ].join('; ');
  try {
    const { stdout } = await execFileAsync(shell, ['-lic', script], { timeout: 5_000, maxBuffer: 64 * 1024 });
    const parts = stdout.split('\0');
    if (parts.length < values.length) return fallback;
    const environment = readAgentConfigEnvironment(Object.fromEntries(
      CONFIG_ENV_KEYS.map((key, index) => [key, parts[index + 1] ?? '']),
    ));
    const executables: Partial<Record<TerminalAgentKind, string>> = {};
    for (const [index, agent] of AGENT_KINDS.entries()) {
      const executable = parts[CONFIG_ENV_KEYS.length + 1 + index]?.trim();
      if (executable && isAbsolute(executable) && isExecutable(executable)) executables[agent] = executable;
    }
    const path = parts[0] && !/[\u0000-\u001f\u007f]/u.test(parts[0]) ? parts[0] : undefined;
    return { environment, executables, ...(path ? { path } : {}) };
  } catch {
    return fallback;
  }
}

function probeFromEnvironment(env: NodeJS.ProcessEnv): AgentRuntimeProbe {
  const executables: Partial<Record<TerminalAgentKind, string>> = {};
  for (const agent of AGENT_KINDS) {
    const executable = resolveExecutableInPath(agent, env.PATH);
    if (executable) executables[agent] = executable;
  }
  return {
    environment: readAgentConfigEnvironment(env),
    executables,
    ...(env.PATH ? { path: env.PATH } : {}),
  };
}

function resolveExecutableInPath(name: string, pathValue: string | undefined): string | undefined {
  for (const directory of (pathValue ?? '').split(process.platform === 'win32' ? ';' : ':')) {
    if (!directory) continue;
    const candidate = join(directory, name);
    if (isExecutable(candidate)) return candidate;
  }
  return undefined;
}

function isExecutable(path: string): boolean {
  try {
    const stat = statSync(path);
    return stat.isFile() && (process.platform === 'win32' || (stat.mode & 0o111) !== 0);
  } catch {
    return false;
  }
}

export function installManagedAgentHooks(scriptsDirectory: string, probe: AgentRuntimeProbe): void {
  if (process.platform === 'win32') return;
  mkdirSync(scriptsDirectory, { recursive: true });
  const scripts = new Map<TerminalAgentKind, string>();
  for (const agent of AGENT_KINDS) {
    if (!probe.executables[agent]) continue;
    const path = join(scriptsDirectory, `${MANAGED_MARKER}-${agent}.sh`);
    writeManagedFile(path, posixHookScript(agent));
    scripts.set(agent, path);
  }
  const installs = [
    scripts.has('claude') ? () => installClaudeHook(scripts.get('claude')!, probe.environment.CLAUDE_CONFIG_DIR) : undefined,
    scripts.has('codex') ? () => installCodexHook(scripts.get('codex')!, probe.environment.CODEX_HOME) : undefined,
    scripts.has('opencode') ? () => installOpenCodePlugin(probe.environment.OPENCODE_CONFIG_DIR) : undefined,
    scripts.has('pi') ? () => installPiExtension(probe.environment.PI_CODING_AGENT_DIR) : undefined,
  ];
  for (const install of installs) {
    if (!install) continue;
    try { install(); } catch { /* A malformed or read-only CLI config disables only that integration. */ }
  }
}

/** Removes only entries and files carrying this Runtime's marker. */
export function removeManagedAgentHooks(scriptsDirectory: string, probe: AgentRuntimeProbe): void {
  removeClaudeHook(probe.environment.CLAUDE_CONFIG_DIR);
  removeCodexHook(probe.environment.CODEX_HOME);
  removeManagedFile(join(probe.environment.OPENCODE_CONFIG_DIR || join(homedir(), '.config', 'opencode'), 'plugins', `${MANAGED_MARKER}.js`));
  removeManagedFile(join(probe.environment.PI_CODING_AGENT_DIR || join(homedir(), '.pi', 'agent'), 'extensions', `${MANAGED_MARKER}.ts`));
  for (const agent of AGENT_KINDS) removeManagedFile(join(scriptsDirectory, `${MANAGED_MARKER}-${agent}.sh`));
}

function posixHookScript(agent: TerminalAgentKind): string {
  return `#!/bin/sh\n${agent === 'claude' ? "printf '{}\\n'\n" : ''}` +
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
    'fi\nexit 0\n';
}

function managedCommandMatches(value: unknown, agent: TerminalAgentKind): boolean {
  if (typeof value !== 'string') return false;
  const normalized = value.replaceAll('\\', '/');
  return normalized.includes(`${MANAGED_MARKER}-${agent}.`);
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
        return !managedCommandMatches(hook.command, agent) && !args.some((arg) => managedCommandMatches(arg, agent));
      });
      if (hooks.length !== entry.hooks.length) {
        changed = true;
        if (hooks.length > 0) next.hooks = hooks;
        else delete next.hooks;
      }
    }
    if (!changed) return [entry];
    const retainsCommand = ['command', 'bash', 'powershell'].some((key) => typeof next[key] === 'string')
      || (Array.isArray(next.hooks) && next.hooks.length > 0);
    return retainsCommand ? [next] : [];
  });
}

function readHooksMap(config: Record<string, unknown>): Record<string, unknown> | undefined {
  if (config.hooks === undefined) return {};
  return isRecord(config.hooks) ? { ...config.hooks } : undefined;
}

function installClaudeHook(scriptPath: string, configDirectory?: string): void {
  const configPath = join(configDirectory || join(homedir(), '.claude'), 'settings.json');
  const config = readJsonConfig(configPath);
  if (!config) return;
  const hooks = readHooksMap(config);
  if (!hooks) return;
  const command = `/bin/sh ${quotePosix(scriptPath)}`;
  for (const event of ['SessionStart', 'UserPromptSubmit', 'PermissionRequest', 'PreToolUse', 'Stop', 'SessionEnd']) {
    if (hooks[event] !== undefined && !Array.isArray(hooks[event])) return;
    const current = Array.isArray(hooks[event]) ? hooks[event] as unknown[] : [];
    hooks[event] = [...removeManagedHookDefinitions(current, 'claude'), {
      hooks: [{ type: 'command', command, timeout: MANAGED_HOOK_TIMEOUT_SECONDS }],
    }];
  }
  writeJsonConfig(configPath, { ...config, hooks });
}

function removeClaudeHook(configDirectory?: string): void {
  const configPath = join(configDirectory || join(homedir(), '.claude'), 'settings.json');
  const config = readJsonConfig(configPath);
  if (!config || !isRecord(config.hooks)) return;
  const hooks = { ...config.hooks };
  for (const [event, entries] of Object.entries(hooks)) {
    if (Array.isArray(entries)) hooks[event] = removeManagedHookDefinitions(entries, 'claude');
  }
  writeJsonConfig(configPath, { ...config, hooks });
}

function installCodexHook(scriptPath: string, configDirectory?: string): void {
  const home = configDirectory || join(homedir(), '.codex');
  const hooksPath = join(home, 'hooks.json');
  const config = readJsonConfig(hooksPath);
  if (!config) return;
  const hooks = readHooksMap(config);
  if (!hooks) return;
  const command = `/bin/sh ${quotePosix(scriptPath)}`;
  const trustEntries: Array<{ key: string; hash: string }> = [];
  const recognizedHashes = new Map<string, Set<string>>();
  const events = [
    ['SessionStart', 'session_start'],
    ['UserPromptSubmit', 'user_prompt_submit'],
    ['Stop', 'stop'],
  ] as const;
  for (const [event, label] of events) {
    if (hooks[event] !== undefined && !Array.isArray(hooks[event])) return;
    const current = Array.isArray(hooks[event]) ? hooks[event] as unknown[] : [];
    const hashes = recognizedHashes.get(label) ?? new Set<string>();
    for (const definition of current) {
      if (!isRecord(definition) || !Array.isArray(definition.hooks)) continue;
      for (const hook of definition.hooks) {
        if (isRecord(hook) && managedCommandMatches(hook.command, 'codex')) hashes.add(codexHookHash(label, hook));
      }
    }
    const cleaned = removeManagedHookDefinitions(current, 'codex');
    const handler = { type: 'command', command, timeout: MANAGED_HOOK_TIMEOUT_SECONDS };
    hooks[event] = [...cleaned, { hooks: [handler] }];
    hashes.add(codexHookHash(label, handler));
    recognizedHashes.set(label, hashes);
    trustEntries.push({
      key: `${hooksPath}:${label}:${cleaned.length}:0`,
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
  writeManagedFile(path, `// ${MANAGED_MARKER}\nconst messageRoles = new Map();\nconst childSessions = new Set();\nconst post = async (event) => {\n` +
    '  let endpoint = process.env.HEARTH_AGENT_SESSION_ENDPOINT; const token = process.env.HEARTH_AGENT_SESSION_TOKEN; try { const fs = await import("node:fs"); const file = process.env.HEARTH_AGENT_SESSION_ENDPOINT_FILE; const match = file ? fs.readFileSync(file, "utf8").match(/^HEARTH_AGENT_SESSION_ENDPOINT=(.+)$/m) : null; if (match?.[1]) endpoint = match[1].trim(); } catch {}\n' +
    '  if (!endpoint || !token) return; const properties = event?.properties || {};\n' +
    '  const sessionID = properties.sessionID || properties.sessionId || properties.info?.id; if (properties.info?.parentID) { if (sessionID) { childSessions.add(sessionID); if (childSessions.size > 256) childSessions.delete(childSessions.values().next().value); } return; } if (sessionID && childSessions.has(sessionID)) return;\n' +
    '  if (event?.type === "message.updated" && properties.info?.id) { messageRoles.set(properties.info.id, properties.info.role); if (messageRoles.size > 256) messageRoles.delete(messageRoles.keys().next().value); }\n' +
    '  const part = properties.part; const isUserText = event?.type === "message.part.updated" && part?.type === "text" && part.synthetic !== true && messageRoles.get(part.messageID) === "user";\n' +
    '  const payload = isUserText ? { type: "UserPromptSubmit", properties: { sessionID }, prompt: part.text.slice(0, 4096) } : { type: event?.type, properties: { ...properties, ...(sessionID ? { sessionID } : {}) } }; await fetch(endpoint + "/hook/opencode", { method: "POST", headers: { "content-type": "application/json", "x-hearth-agent-session-token": token }, body: JSON.stringify(payload), signal: AbortSignal.timeout(1000) }).catch(async () => { const path = process.env.HEARTH_AGENT_SESSION_SPOOL_FILE; if (!path) return; try { const fs = await import("node:fs"); if (!fs.existsSync(path) || fs.statSync(path).size < 5242880) fs.appendFileSync(path, JSON.stringify({ source: "opencode", receivedAt: Date.now(), payload }) + "\\n"); } catch {} });\n' +
    '};\nexport const HearthAgentSession = async () => ({ event: async ({ event }) => post(event) });\nexport default HearthAgentSession;\n');
}

function installPiExtension(configDirectory?: string): void {
  const root = configDirectory || join(homedir(), '.pi', 'agent');
  const path = join(root, 'extensions', `${MANAGED_MARKER}.ts`);
  writeManagedFile(path, `// ${MANAGED_MARKER}\nexport default function (pi) {\n` +
    '  let session = {};\n' +
    '  const update = (ctx) => { const manager = ctx?.sessionManager; const session_id = manager?.getSessionId?.(); const session_file = manager?.getSessionFile?.(); if (typeof session_id === "string" && session_id && typeof session_file === "string" && session_file) session = { session_id, session_file }; };\n' +
    '  const post = async (eventName, ctx, event) => { update(ctx); let endpoint = process.env.HEARTH_AGENT_SESSION_ENDPOINT; const token = process.env.HEARTH_AGENT_SESSION_TOKEN; const session_id = session.session_id; const session_file = session.session_file; try { const file = process.env.HEARTH_AGENT_SESSION_ENDPOINT_FILE; const match = file ? require("fs").readFileSync(file, "utf8").match(/^HEARTH_AGENT_SESSION_ENDPOINT=(.+)$/m) : null; if (match?.[1]) endpoint = match[1].trim(); } catch {} if (!endpoint || !token || !session_id || !session_file) return; let persisted = false; try { persisted = require("fs").existsSync(session_file); } catch {} if (!persisted) return; const payload = { eventName, session_id, session_file, ...(typeof event?.prompt === "string" ? { prompt: event.prompt.slice(0, 4096) } : {}) }; await fetch(endpoint + "/hook/pi", { method: "POST", headers: { "content-type": "application/json", "x-hearth-agent-session-token": token }, body: JSON.stringify(payload), signal: AbortSignal.timeout(1000) }).catch(() => { const path = process.env.HEARTH_AGENT_SESSION_SPOOL_FILE; if (!path) return; try { const fs = require("fs"); if (!fs.existsSync(path) || fs.statSync(path).size < 5242880) fs.appendFileSync(path, JSON.stringify({ source: "pi", receivedAt: Date.now(), payload }) + "\\n"); } catch {} }); };\n' +
    '  pi.on("session_start", (_event, ctx) => void post("session_start", ctx));\n' +
    '  pi.on("before_agent_start", (event, ctx) => void post("before_agent_start", ctx, event));\n' +
    '  pi.on("agent_end", (_event, ctx) => void post("agent_end", ctx));\n' +
    '}\n');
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

function writeManagedFile(path: string, contents: string, requireMarker = true, backup = false): void {
  if (existsSync(path) && requireMarker) {
    try { if (!readFileSync(path, 'utf8').includes(MANAGED_MARKER)) return; } catch { return; }
  }
  const writePath = resolveManagedWritePath(path);
  mkdirSync(dirname(writePath), { recursive: true });
  if (existsSync(writePath)) {
    try { if (readFileSync(writePath, 'utf8') === contents) return; } catch { /* Continue to the atomic repair path. */ }
  }
  const temporary = join(dirname(writePath), `.${randomUUID()}.tmp`);
  try {
    writeFileSync(temporary, contents, { mode: existsSync(writePath) ? statSync(writePath).mode : 0o600 });
    if (backup && existsSync(writePath)) copyFileSync(writePath, `${writePath}.bak`);
    renameSync(temporary, writePath);
  } finally {
    try { if (existsSync(temporary)) unlinkSync(temporary); } catch { /* Best-effort cleanup after a failed atomic write. */ }
  }
}

function resolveManagedWritePath(path: string): string {
  try { return lstatSync(path).isSymbolicLink() ? realpathSync(path) : path; } catch { return path; }
}

function codexHookHash(eventName: string, handler: Record<string, unknown>): string {
  const normalizedHandler = { async: false, command: handler.command, timeout: handler.timeout, type: 'command' };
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
    while (end < lines.length && !/^\s*\[/.test(lines[end] ?? '')) end += 1;
    const block = lines.slice(index, end);
    const trustedHash = block.map((line) => /^\s*trusted_hash\s*=\s*"([^"]+)"\s*$/.exec(line)?.[1]).find(Boolean);
    const managedLabel = [...recognizedHashes.keys()].find((label) => key.startsWith(`${hooksPath}:${label}:`));
    const owned = desiredKeys.has(key)
      || Boolean(managedLabel && trustedHash && recognizedHashes.get(managedLabel)?.has(trustedHash));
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
        if (currentTable === 'features' && featuresEndIndex === lines.length) featuresEndIndex = index;
        currentTable = header;
        if (header === 'features' && featuresHeaderIndex < 0) featuresHeaderIndex = index;
      } else {
        const booleanSetting = /^\s*hooks\s*=\s*(?:true|false)\s*(?:#.*)?$/.test(line);
        if (booleanSetting && currentTable === 'features' && featureValueIndex < 0) featureValueIndex = index;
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
      else if (line.startsWith('"""', index)) { mode = undefined; index += 3; }
      else index += 1;
      continue;
    }
    if (mode === 'literal') {
      if (line.startsWith("'''", index)) { mode = undefined; index += 3; }
      else index += 1;
      continue;
    }
    if (line[index] === '#') break;
    if (line.startsWith('"""', index)) { mode = 'basic'; index += 3; continue; }
    if (line.startsWith("'''", index)) { mode = 'literal'; index += 3; continue; }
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
  try { return JSON.parse(`"${match[1]}"`) as string; } catch { return undefined; }
}

function removeManagedFile(path: string): void {
  if (!existsSync(path)) return;
  try {
    if (!readFileSync(path, 'utf8').includes(MANAGED_MARKER)) return;
    unlinkSync(path);
  } catch { /* User-owned or unreadable files are preserved. */ }
}

function quotePosix(value: string): string {
  return `'${value.replaceAll("'", "'\\''")}'`;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value);
}
