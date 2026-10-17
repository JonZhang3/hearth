import { existsSync, readdirSync } from 'node:fs';
import type { DatabaseSync as NativeDatabase } from 'node:sqlite';
import { open, stat } from 'node:fs/promises';
import { homedir } from 'node:os';
import { join } from 'node:path';
import type { TerminalAgentChatTitleSource, TerminalAgentKind } from '@hearth/contracts';

export interface AgentChatTitle {
  title: string;
  source: TerminalAgentChatTitleSource;
}

/** Keeps the first prompt stable while allowing a Provider-native title to replace it. */
export function mergeAgentChatTitle(
  existing: AgentChatTitle | undefined,
  incoming: AgentChatTitle | undefined,
  sessionChanged: boolean,
): AgentChatTitle | undefined {
  const current = sessionChanged ? undefined : existing;
  if (!incoming) return current;
  return incoming.source === 'native' || !current ? incoming : current;
}

export interface AgentSessionTitleInput {
  kind: TerminalAgentKind;
  providerSessionId: string;
  sessionFile?: string;
  config: Readonly<Record<string, string>>;
  afterByteOffset?: number;
}

const MAX_TITLE_CHARACTERS = 80;
const MAX_NOTIFICATION_CHARACTERS = 4_096;
const MAX_SESSION_FILE_BYTES = 4 * 1024 * 1024;
const MAX_CODEX_INDEX_BYTES = 8 * 1024 * 1024;
const TITLE_FILE_CACHE_LIMIT = 128;
const titleFileCache = new Map<
  string,
  { signature: string; pending: Promise<AgentChatTitle | undefined> }
>();

/** Normalizes untrusted Provider text into a compact product-facing title. */
export function normalizeAgentChatTitle(value: unknown): string | undefined {
  if (typeof value !== 'string') return undefined;
  const normalized = value
    .replace(/[\u0000-\u001f\u007f]/gu, ' ')
    .replace(/\s+/gu, ' ')
    .trim();
  if (!normalized) return undefined;
  return Array.from(normalized).slice(0, MAX_TITLE_CHARACTERS).join('');
}

/** Normalizes Provider-authored text for transport to product notifications. */
export function normalizeAgentNotificationText(value: unknown): string | undefined {
  if (typeof value !== 'string') return undefined;
  const normalized = value
    .replace(/\u001b\[[0-?]*[ -/]*[@-~]/gu, '')
    .replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/gu, ' ')
    .replace(/\s+/gu, ' ')
    .trim();
  if (!normalized) return undefined;
  return Array.from(normalized).slice(0, MAX_NOTIFICATION_CHARACTERS).join('');
}

/** Extracts a native title or first user prompt carried by an authenticated hook. */
export function resolveAgentHookChatTitle(
  source: TerminalAgentKind,
  eventName: string,
  payload: Record<string, unknown>,
): AgentChatTitle | undefined {
  const properties = asRecord(payload.properties) ?? payload;
  const info = asRecord(properties.info);
  const explicitNativeTitle = firstTitle([
    payload.customTitle,
    payload.aiTitle,
    payload.session_title,
    payload.thread_name,
    payload.threadName,
    properties.customTitle,
    properties.aiTitle,
    properties.session_title,
    properties.thread_name,
    properties.threadName,
  ]);
  const sessionNativeTitle =
    source === 'opencode' && (eventName === 'sessioncreated' || eventName === 'sessionupdated')
      ? nativeSessionTitle(info?.title ?? properties.title)
      : undefined;
  const nativeTitle = explicitNativeTitle ?? sessionNativeTitle;
  if (nativeTitle) return { title: nativeTitle, source: 'native' };
  if (!isPromptEvent(eventName)) return undefined;
  const prompt = firstTitle([payload.prompt, properties.prompt]);
  return prompt ? { title: prompt, source: 'prompt' } : undefined;
}

/** Reads a Provider-owned title without exposing transcript paths outside Runtime. */
export async function readAgentSessionChatTitle(
  input: AgentSessionTitleInput,
): Promise<AgentChatTitle | undefined> {
  if (input.kind === 'codex') {
    const codexHome = input.config.CODEX_HOME || join(homedir(), '.codex');
    // SQLite names need not be mirrored to session_index.jsonl; WAL writes also
    // make the index's mtime an invalid cache key for this lookup.
    const name = await readCodexDatabaseTitle(codexHome, input.providerSessionId);
    return name ? { title: name, source: 'native' } : readCodexTitle(input);
  }
  if (
    (input.kind === 'claude' || input.kind === 'pi') &&
    input.sessionFile &&
    existsSync(input.sessionFile)
  ) {
    return readCachedTitle(
      `${input.kind}:${input.sessionFile}:${input.providerSessionId}`,
      input.sessionFile,
      () =>
        readJsonLinesTitle(
          input.kind as 'claude' | 'pi',
          input.sessionFile!,
          input.providerSessionId,
        ),
    );
  }
  return undefined;
}

/** Reuses title reads until the underlying Provider file changes. */
async function readCachedTitle(
  key: string,
  path: string,
  reader: () => Promise<AgentChatTitle | undefined>,
): Promise<AgentChatTitle | undefined> {
  let signature: string;
  try {
    const metadata = await stat(path);
    signature = `${metadata.size}:${metadata.mtimeMs}`;
  } catch {
    return undefined;
  }
  const cached = titleFileCache.get(key);
  if (cached?.signature === signature) return cached.pending;
  const pending = reader();
  titleFileCache.delete(key);
  titleFileCache.set(key, { signature, pending });
  while (titleFileCache.size > TITLE_FILE_CACHE_LIMIT) {
    const oldest = titleFileCache.keys().next().value;
    if (oldest) titleFileCache.delete(oldest);
    else break;
  }
  return pending;
}

function isPromptEvent(eventName: string): boolean {
  return eventName === 'userpromptsubmit' || eventName === 'beforeagentstart';
}

function firstTitle(values: readonly unknown[]): string | undefined {
  for (const value of values) {
    const title = normalizeAgentChatTitle(value);
    if (title) return title;
  }
  return undefined;
}

function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined;
}

/** Reads Codex's append-only title index and keeps the newest matching entry. */
async function readCodexTitle(input: AgentSessionTitleInput): Promise<AgentChatTitle | undefined> {
  const codexHome = input.config.CODEX_HOME || join(homedir(), '.codex');
  const path = join(codexHome, 'session_index.jsonl');
  if (!existsSync(path)) return undefined;
  let contents: string;
  try {
    contents = await readBoundedTail(path, MAX_CODEX_INDEX_BYTES);
  } catch {
    return undefined;
  }
  let title: string | undefined;
  for (const line of contents.split('\n')) {
    const record = parseRecord(line);
    if (record?.id !== input.providerSessionId) continue;
    title = firstTitle([record.thread_name, record.title]) ?? title;
  }
  return title ? { title, source: 'native' } : undefined;
}

/** Parses bounded local Claude and Pi JSONL transcripts for title metadata and the first user turn. */
async function readJsonLinesTitle(
  kind: 'claude' | 'pi',
  path: string,
  providerSessionId: string,
): Promise<AgentChatTitle | undefined> {
  let contents: string;
  try {
    contents = await readBoundedTail(path, MAX_SESSION_FILE_BYTES);
  } catch {
    return undefined;
  }
  let nativeTitle: string | undefined;
  let generatedTitle: string | undefined;
  let customTitle: string | undefined;
  let promptTitle: string | undefined;
  for (const line of contents.split('\n')) {
    const record = parseRecord(line);
    if (!record) continue;
    const sessionId = normalizeAgentChatTitle(
      record.sessionId ?? (record.type === 'session' ? record.id : undefined),
    );
    if (sessionId && sessionId !== providerSessionId) {
      if (kind === 'pi' && record.type === 'session') return undefined;
      continue;
    }
    if (kind === 'claude') {
      if (record.type === 'custom-title')
        customTitle = firstTitle([record.customTitle]) ?? customTitle;
      else if (record.type === 'ai-title')
        generatedTitle = firstTitle([record.aiTitle]) ?? generatedTitle;
      else if (!nativeTitle && record.type === 'agent-name')
        nativeTitle = firstTitle([record.agentName]);
    } else if (record.type === 'session' || record.type === 'session_info') {
      nativeTitle = firstTitle([record.name, record.title]) ?? nativeTitle;
    }
    if (!promptTitle && (record.type === 'message' || record.type === 'user')) {
      const message = asRecord(record.message);
      if (message?.role === 'user') promptTitle = extractMessageText(message.content);
    }
  }
  const resolvedNativeTitle = customTitle ?? generatedTitle ?? nativeTitle;
  return resolvedNativeTitle
    ? { title: resolvedNativeTitle, source: 'native' }
    : promptTitle
      ? { title: promptTitle, source: 'prompt' }
      : undefined;
}

function extractMessageText(content: unknown): string | undefined {
  if (typeof content === 'string') return normalizeAgentChatTitle(content);
  if (!Array.isArray(content)) return undefined;
  return normalizeAgentChatTitle(
    content
      .flatMap((part) => {
        const record = asRecord(part);
        return record?.type === 'text' && typeof record.text === 'string' ? [record.text] : [];
      })
      .join(' '),
  );
}

export interface AgentAssistantResponse {
  message: string;
  respondedAt?: string;
}

/** Reads the newest assistant-authored text and timestamp from a bounded Provider transcript tail. */
export async function readAgentSessionLastAssistantResponse(
  input: AgentSessionTitleInput,
): Promise<AgentAssistantResponse | undefined> {
  if (!input.sessionFile || !existsSync(input.sessionFile)) return undefined;
  let contents: string;
  try {
    contents = await readBoundedTail(
      input.sessionFile,
      MAX_SESSION_FILE_BYTES,
      input.afterByteOffset,
    );
  } catch {
    return undefined;
  }
  let latest: AgentAssistantResponse | undefined;
  for (const line of contents.split('\n')) {
    const record = parseRecord(line);
    if (!record) continue;
    const message = asRecord(record.message);
    const payload = asRecord(record.payload);
    const payloadMessage = asRecord(payload?.message);
    for (const candidate of [message, payloadMessage, payload]) {
      if (candidate?.role !== 'assistant') continue;
      const assistantMessage = extractNotificationContent(
        candidate.content ?? candidate.text ?? candidate.message,
      );
      if (!assistantMessage) continue;
      const respondedAt = normalizeEventTimestamp(
        candidate.createdAt ??
          candidate.created_at ??
          candidate.timestamp ??
          payload?.createdAt ??
          payload?.created_at ??
          payload?.timestamp ??
          record.createdAt ??
          record.created_at ??
          record.timestamp,
      );
      latest = { message: assistantMessage, ...(respondedAt ? { respondedAt } : {}) };
    }
  }
  return latest;
}

/** Preserves the text-only transcript reader used by title and notification callers. */
export async function readAgentSessionLastAssistantMessage(
  input: AgentSessionTitleInput,
): Promise<string | undefined> {
  return (await readAgentSessionLastAssistantResponse(input))?.message;
}

/** Normalizes common transcript timestamp shapes without inventing a current time. */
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

/** Extracts text only from known message content shapes and ignores tool payload objects. */
function extractNotificationContent(content: unknown): string | undefined {
  if (typeof content === 'string') return normalizeAgentNotificationText(content);
  if (!Array.isArray(content)) return undefined;
  const text = content
    .flatMap((part) => {
      if (typeof part === 'string') return [part];
      const record = asRecord(part);
      if (!record || !['text', 'output_text'].includes(String(record.type ?? ''))) return [];
      return typeof record.text === 'string' ? [record.text] : [];
    })
    .join(' ');
  return normalizeAgentNotificationText(text);
}

function parseRecord(line: string): Record<string, unknown> | undefined {
  try {
    return asRecord(JSON.parse(line) as unknown);
  } catch {
    return undefined;
  }
}

/** Reads only the newest bounded bytes from an append-oriented Provider file. */
async function readBoundedTail(
  path: string,
  maxBytes: number,
  afterByteOffset?: number,
): Promise<string> {
  const file = await open(path, 'r');
  try {
    const metadata = await file.stat();
    const start = Math.max(afterByteOffset ?? 0, metadata.size - maxBytes);
    const length = Math.max(0, metadata.size - start);
    const buffer = Buffer.allocUnsafe(length);
    let offset = 0;
    while (offset < length) {
      const { bytesRead } = await file.read(buffer, offset, length - offset, start + offset);
      if (bytesRead === 0) break;
      offset += bytesRead;
    }
    return buffer.subarray(0, offset).toString('utf8');
  } finally {
    await file.close();
  }
}

export interface AgentSessionMetadata {
  title?: AgentChatTitle;
  modelId?: string;
  lastResponseAt?: string;
}

/** Reads only bounded Provider metadata and assistant response timestamps. */
export async function readAgentSessionMetadata(
  input: AgentSessionTitleInput,
): Promise<AgentSessionMetadata> {
  const title = await readAgentSessionChatTitle(input);
  const response = await readAgentSessionLastAssistantResponse(input);
  const result: AgentSessionMetadata = { title, lastResponseAt: response?.respondedAt };
  if (!input.sessionFile) return result;
  try {
    const tail = await readBoundedTail(input.sessionFile, MAX_SESSION_FILE_BYTES);
    for (const line of tail.split('\n')) {
      const record = parseRecord(line);
      if (!record) continue;
      const payload = asRecord(record.payload);
      const message = asRecord(record.message);
      const model = message?.model ?? payload?.model ?? record.model ?? record.modelId;
      if (typeof model === 'string' && model.trim()) result.modelId = model.slice(0, 512);
    }
  } catch {
    // A temporarily missing transcript does not erase known metadata.
  }
  return result;
}

/** Selects a compatible native state database without creating or migrating it. */
async function readCodexDatabaseTitle(
  home: string,
  sessionId: string,
): Promise<string | undefined> {
  // Node/Electron owns native SQLite; lightweight Bun tests retain the index fallback.
  const sqlite = await import('node:sqlite').catch(() => undefined);
  if (!sqlite) return undefined;
  let files: string[];
  try {
    files = readdirSync(home)
      .filter((name) => /^state_\d+\.sqlite$/.test(name))
      .sort((a, b) => Number(b.match(/\d+/)![0]) - Number(a.match(/\d+/)![0]));
  } catch {
    return undefined;
  }
  for (const file of files) {
    let database: NativeDatabase | undefined;
    try {
      database = new sqlite.DatabaseSync(join(home, file), { readOnly: true });
      const columns = database.prepare('PRAGMA table_info(threads)').all();
      if (!columns.some((column) => column.name === 'name')) continue;
      const row = database.prepare('SELECT name FROM threads WHERE id = ?').get(sessionId);
      const title = normalizeAgentChatTitle(row?.name);
      if (title) return title;
    } catch {
      /* Older schemas or temporarily unavailable databases use the index fallback. */
    } finally {
      database?.close();
    }
  }
  return undefined;
}

/** Default Provider labels are placeholders, not generated conversation names. */
export function nativeSessionTitle(value: unknown): string | undefined {
  const title = normalizeAgentChatTitle(value);
  return title && !/^(?:New session|Child session) - \d{4}-/.test(title) ? title : undefined;
}
