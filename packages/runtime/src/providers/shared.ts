import { spawn } from 'cross-spawn';
import { randomUUID } from 'node:crypto';
import { existsSync, lstatSync, mkdirSync, readlinkSync, symlinkSync } from 'node:fs';
import { homedir } from 'node:os';
import { isAbsolute, join, resolve } from 'node:path';
import {
  ProviderContentDeltaPayloadSchema,
  ProviderContextUsagePayloadSchema,
  ProviderToolActivityPayloadSchema,
  type ProviderContentDeltaPayload,
  type ProviderContextUsagePayload,
  type ProviderInstanceConfig,
  type ProviderRuntimeEvent,
  type ProviderToolActivityPayload,
  type RuntimeEventType,
  type ThreadId,
  type TurnId,
} from '@hearth/contracts';
import { AsyncQueue } from '../async-queue.ts';
import { HearthRuntimeError } from '../errors.ts';
import { providerBaseEnvironment } from '../provider-base-environment.ts';

export function now(): string {
  return new Date().toISOString();
}
export function id(): string {
  return randomUUID();
}

export function runtimeEvent(
  config: ProviderInstanceConfig,
  type: RuntimeEventType,
  payload: Record<string, unknown>,
  refs?: {
    threadId?: ThreadId;
    turnId?: TurnId;
    agentId?: string;
    agentRunId?: string;
    parentAgentId?: string;
    itemId?: string;
    requestId?: string;
    providerRefs?: Record<string, string>;
  },
): ProviderRuntimeEvent {
  return {
    eventId: id(),
    type,
    createdAt: now(),
    provider: config.kind,
    providerInstanceId: config.instanceId,
    payload: cloneSafeRecord(payload),
    ...(refs?.threadId ? { threadId: refs.threadId } : {}),
    ...(refs?.turnId ? { turnId: refs.turnId } : {}),
    ...(refs?.agentId ? { agentId: refs.agentId } : {}),
    ...(refs?.agentRunId ? { agentRunId: refs.agentRunId } : {}),
    ...(refs?.parentAgentId ? { parentAgentId: refs.parentAgentId } : {}),
    ...(refs?.itemId ? { itemId: refs.itemId } : {}),
    ...(refs?.requestId ? { requestId: refs.requestId } : {}),
    ...(refs?.providerRefs ? { providerRefs: refs.providerRefs } : {}),
  };
}

type RuntimeEventRefs = Parameters<typeof runtimeEvent>[3];

/** Emits content only after the adapter has classified it as visible assistant or reasoning text. */
export function contentDeltaEvent(
  config: ProviderInstanceConfig,
  payload: ProviderContentDeltaPayload,
  refs?: RuntimeEventRefs,
): ProviderRuntimeEvent {
  return runtimeEvent(
    config,
    'content.delta',
    ProviderContentDeltaPayloadSchema.parse(payload),
    refs,
  );
}

/** Emits the common context-window counters consumed by Chat persistence. */
export function contextUsageEvent(
  config: ProviderInstanceConfig,
  type:
    'codex.usage.updated' | 'claude.usage.updated' | 'opencode.usage.updated' | 'pi.usage.updated',
  payload: ProviderContextUsagePayload,
  refs?: RuntimeEventRefs,
): ProviderRuntimeEvent {
  return runtimeEvent(config, type, ProviderContextUsagePayloadSchema.parse(payload), refs);
}

/** Emits one normalized lifecycle update for a logical Provider tool call. */
export function toolActivityEvent(
  config: ProviderInstanceConfig,
  type: 'item.started' | 'item.updated' | 'item.completed',
  payload: ProviderToolActivityPayload,
  refs?: RuntimeEventRefs,
): ProviderRuntimeEvent {
  return runtimeEvent(
    config,
    type,
    ProviderToolActivityPayloadSchema.parse({
      ...toolResultPresentation(payload),
      ...payload,
    }),
    refs,
  );
}

/** Derives the compact action and target shared by Provider-specific tool payloads. */
export function toolPresentation(
  toolName: string,
  input: unknown,
): Pick<ProviderToolActivityPayload, 'action' | 'target'> {
  const normalizedName = toolName.toLowerCase();
  const action = /(?:edit|write|patch|apply|filechange)/.test(normalizedName)
    ? 'edit'
    : /(?:bash|shell|exec|command|run)/.test(normalizedName)
      ? 'run'
      : /(?:grep|find|search|glob)/.test(normalizedName)
        ? 'search'
        : /(?:read|view|list|ls)/.test(normalizedName)
          ? 'read'
          : 'tool';
  const record = asRecord(input);
  const target = firstDisplayValue(
    record,
    action === 'run'
      ? ['command', 'cmd', 'script']
      : ['path', 'filePath', 'file_path', 'target', 'directory', 'query', 'pattern'],
  );
  return { action, ...(target ? { target } : {}) };
}

/** Classifies a native tool name into the stable activity type consumed by Chat. */
export function toolItemType(toolName: string): ProviderToolActivityPayload['itemType'] {
  const name = toolName.toLowerCase();
  if (/(?:bash|shell|exec|command|run)/.test(name)) return 'command';
  if (/(?:edit|write|patch|apply|filechange)/.test(name)) return 'file-change';
  if (/(?:read|view)/.test(name)) return 'file-read';
  if (/(?:web[_-]?search)/.test(name)) return 'web-search';
  if (/(?:image)/.test(name)) return 'image-view';
  if (/(?:grep|find|search|glob)/.test(name)) return 'search';
  if (/(?:mcp)/.test(name)) return 'mcp';
  if (/(?:subagent|agent|task)/.test(name)) return 'subagent';
  if (/(?:plan|todo)/.test(name)) return 'plan';
  if (/(?:compact)/.test(name)) return 'compaction';
  return 'tool';
}

/** Selects one short human-readable value without serializing the full tool payload. */
function firstDisplayValue(
  record: Record<string, unknown> | undefined,
  keys: readonly string[],
): string | undefined {
  if (!record) return undefined;
  for (const key of keys) {
    const value = record[key];
    if (typeof value === 'string' && value.trim()) return value.trim();
    if (Array.isArray(value)) {
      const strings = value.filter(
        (entry): entry is string => typeof entry === 'string' && entry.trim().length > 0,
      );
      if (strings.length > 0)
        return strings.length === 1
          ? strings[0]!.trim()
          : `${strings[0]!.trim()} +${strings.length - 1}`;
    }
  }
  return undefined;
}

/** Converts SDK payloads to plain structured-clone and JSON-safe values. */
function cloneSafeRecord(value: Record<string, unknown>): Record<string, unknown> {
  return cloneSafeValue(value, new WeakSet<object>()) as Record<string, unknown>;
}

function cloneSafeValue(value: unknown, seen: WeakSet<object>): unknown {
  if (
    value === null ||
    typeof value === 'string' ||
    typeof value === 'number' ||
    typeof value === 'boolean'
  )
    return value;
  if (typeof value === 'bigint') return value.toString();
  if (value === undefined || typeof value === 'function' || typeof value === 'symbol') return null;
  if (value instanceof Error) return { name: value.name, message: value.message };
  if (Array.isArray(value)) return value.map((entry) => cloneSafeValue(entry, seen));
  if (typeof value === 'object') {
    if (seen.has(value)) return '[Circular]';
    seen.add(value);
    const result: Record<string, unknown> = {};
    for (const [key, entry] of Object.entries(value)) result[key] = cloneSafeValue(entry, seen);
    seen.delete(value);
    return result;
  }
  return String(value);
}

export function makeEventQueue(): AsyncQueue<ProviderRuntimeEvent> {
  return new AsyncQueue<ProviderRuntimeEvent>();
}

/** Builds an instance-owned environment without inheriting unrelated startup configuration or secrets. */
export function providerEnvironment(
  config: ProviderInstanceConfig,
  overrides: NodeJS.ProcessEnv = {},
): NodeJS.ProcessEnv {
  const environment = providerBaseEnvironment();
  if (config.kind === 'codex') {
    const codexHome = prepareCodexHome(config);
    if (codexHome) environment.CODEX_HOME = codexHome;
  } else if (config.kind === 'claude' && config.homePath) {
    environment.HOME = expandHome(config.homePath);
  }
  for (const [targetName, sourceName] of Object.entries(config.environmentVariables ?? {})) {
    const value = process.env[sourceName];
    if (value !== undefined) environment[targetName] = value;
    else delete environment[targetName];
  }
  for (const [name, value] of Object.entries(overrides)) {
    if (value === undefined) delete environment[name];
    else environment[name] = value;
  }
  return environment;
}

/** Builds the concrete non-optional environment used by an interactive Provider CLI. */
export function providerTerminalEnvironment(
  config: ProviderInstanceConfig,
  overrides: NodeJS.ProcessEnv = {},
): Record<string, string> {
  const environment = providerEnvironment(config, overrides);
  if (config.kind === 'pi') {
    environment.PI_CODING_AGENT_DIR = expandHome(config.agentDir || '~/.pi/agent');
  }
  return Object.fromEntries(
    Object.entries(environment).filter(
      (entry): entry is [string, string] => entry[1] !== undefined,
    ),
  );
}

const CODEX_SHARED_DIRECTORIES = [
  'sessions',
  'archived_sessions',
  'sqlite',
  'shell_snapshots',
  'worktrees',
  'skills',
  'plugins',
  'cache',
  'logs',
] as const;

/** Creates the account-isolated Codex home layout before launching a Provider process. */
function prepareCodexHome(config: ProviderInstanceConfig): string | undefined {
  const sharedHome = resolve(expandHome(config.homePath || '~/.codex'));
  if (!config.shadowHomePath) return config.homePath ? sharedHome : undefined;
  const shadowHome = resolve(expandHome(config.shadowHomePath));
  if (shadowHome === sharedHome)
    throw new HearthRuntimeError(
      'INVALID_PROVIDER_CONFIG',
      'Codex shadow home must differ from CODEX_HOME.',
      false,
      'codex',
    );
  mkdirSync(sharedHome, { recursive: true });
  mkdirSync(shadowHome, { recursive: true });
  for (const name of CODEX_SHARED_DIRECTORIES) {
    const target = join(sharedHome, name);
    const link = join(shadowHome, name);
    mkdirSync(target, { recursive: true });
    if (!existsSync(link)) {
      symlinkSync(target, link, process.platform === 'win32' ? 'junction' : 'dir');
      continue;
    }
    const state = lstatSync(link);
    const linkedTarget = state.isSymbolicLink()
      ? resolve(shadowHome, readlinkSync(link))
      : undefined;
    if (!state.isSymbolicLink() || linkedTarget !== target) {
      throw new HearthRuntimeError(
        'INVALID_PROVIDER_CONFIG',
        `Codex shadow home entry ${name} conflicts with shared state.`,
        false,
        'codex',
      );
    }
  }
  return shadowHome;
}

export function expandHome(value: string): string {
  if (value === '~') return homedir();
  if (value.startsWith('~/')) return join(homedir(), value.slice(2));
  return isAbsolute(value) ? value : resolve(value);
}

export interface CommandResult {
  stdout: string;
  stderr: string;
  exitCode: number;
}

/** Runs a short CLI probe with platform shim support and preserves structured output from non-zero exits. */
export function runCommandResult(
  command: string,
  args: ReadonlyArray<string>,
  config: ProviderInstanceConfig,
  signal: AbortSignal,
  cwd?: string,
  environmentOverrides: NodeJS.ProcessEnv = {},
): Promise<CommandResult> {
  return new Promise((resolve, reject) => {
    const child = spawn(command, [...args], {
      cwd,
      env: providerEnvironment(config, environmentOverrides),
      stdio: ['ignore', 'pipe', 'pipe'],
      windowsHide: true,
      signal,
    });
    let stdout = '';
    let stderr = '';
    child.stdout.setEncoding('utf8').on('data', (chunk: string) => {
      stdout += chunk;
    });
    child.stderr.setEncoding('utf8').on('data', (chunk: string) => {
      stderr += chunk;
    });
    child.once('error', (error) =>
      reject(new HearthRuntimeError('PROVIDER_NOT_INSTALLED', error.message, false, config.kind)),
    );
    child.once('exit', (code) => resolve({ stdout, stderr, exitCode: code ?? -1 }));
  });
}

/** Runs a short CLI probe and rejects unsuccessful exit codes. */
export async function runCommand(
  command: string,
  args: ReadonlyArray<string>,
  config: ProviderInstanceConfig,
  signal: AbortSignal,
  cwd?: string,
  environmentOverrides: NodeJS.ProcessEnv = {},
): Promise<{ stdout: string; stderr: string }> {
  const result = await runCommandResult(command, args, config, signal, cwd, environmentOverrides);
  if (result.exitCode !== 0)
    throw new HearthRuntimeError(
      'PROVIDER_PROBE_FAILED',
      result.stderr.trim() || `${command} exited with ${result.exitCode}`,
      true,
      config.kind,
    );
  return { stdout: result.stdout, stderr: result.stderr };
}

export function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined;
}

export function readString(value: unknown, key: string): string | undefined {
  const record = asRecord(value);
  return typeof record?.[key] === 'string' ? record[key] : undefined;
}

export function readNonnegativeNumber(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : undefined;
}

export function readPositiveNumber(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : undefined;
}

/** Extracts displayable result blocks while retaining only known-safe raster image formats. */
function toolResultPresentation(
  payload: ProviderToolActivityPayload,
): Partial<ProviderToolActivityPayload> {
  const data = payload.data;
  const item = asRecord(data?.item) ?? asRecord(asRecord(data?.params)?.item);
  const event = asRecord(data?.event);
  const part = asRecord(data?.part);
  const native =
    item?.result ?? event?.result ?? event?.partialResult ?? asRecord(part?.state)?.output ?? item;
  const result = asRecord(native);
  const blocks = Array.isArray(result?.content) ? result.content : [];
  const images: NonNullable<NonNullable<ProviderToolActivityPayload['result']>['images']> = [];
  const links: Array<{ url: string; label: string }> = [];
  const text: string[] = [];
  for (const value of blocks) {
    const block = asRecord(value);
    if (typeof block?.text === 'string') text.push(block.text);
    const source = asRecord(block?.source) ?? block;
    const mimeType = source?.mimeType ?? source?.media_type;
    if (
      block?.type === 'image' &&
      ['image/png', 'image/jpeg', 'image/gif', 'image/webp'].includes(String(mimeType)) &&
      typeof source?.data === 'string' &&
      source.data.length <= 14 * 1024 * 1024 &&
      /^[A-Za-z0-9+/=\s]+$/.test(source.data)
    )
      images.push({ mimeType: mimeType as 'image/png', data: source.data });
    const url = block?.uri ?? block?.url;
    if (typeof url === 'string' && /^https?:\/\//i.test(url))
      links.push({ url, label: typeof block?.name === 'string' ? block.name : url });
  }
  const input = item?.arguments ?? item?.input ?? event?.args ?? asRecord(part?.state)?.input;
  const structured = result?.structuredContent;
  return {
    ...(input !== undefined ? { input } : {}),
    ...(text.length ? { detail: text.join('\n') } : {}),
    ...(structured !== undefined || images.length || links.length
      ? {
          result: {
            ...(structured !== undefined ? { structured } : {}),
            ...(images.length ? { images: images.slice(0, 8) } : {}),
            ...(links.length ? { links } : {}),
          },
        }
      : {}),
  };
}
