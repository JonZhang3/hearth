import { normalizeProviderWebSearch } from '@hearth/core';
import {
  ProviderToolActivityPayloadSchema,
  type ChatActivity,
  type ProviderToolActivityPayload,
} from '@hearth/contracts';

export interface ChatToolPathPresentation {
  displayPath: string;
  fullPath: string;
  relativePath?: string;
  directory: boolean;
}

function normalizeToolPath(value: string): string {
  const slashes = value.replaceAll('\\', '/');
  const prefix = slashes.startsWith('//')
    ? '//'
    : slashes.startsWith('/')
      ? '/'
      : /^[A-Za-z]:\//.test(slashes)
        ? slashes.slice(0, 3)
        : '';
  const parts: string[] = [];
  for (const part of slashes.slice(prefix.length).split('/')) {
    if (!part || part === '.') continue;
    if (part === '..') {
      if (parts.length > 0 && parts.at(-1) !== '..') parts.pop();
      else if (!prefix) parts.push(part);
    } else {
      parts.push(part);
    }
  }
  return `${prefix}${parts.join('/')}`;
}

function isAbsoluteToolPath(value: string): boolean {
  return /^(?:\/|[A-Za-z]:[\\/]|\\\\)/.test(value);
}

function isWindowsToolPath(value: string): boolean {
  return /^[A-Za-z]:\//.test(value) || value.startsWith('//');
}

/** Formats structured file targets without turning commands or search terms into paths. */
export function resolveChatToolPath(
  path: string | undefined,
  workspacePath: string | undefined,
  directory = false,
): ChatToolPathPresentation | undefined {
  const source = path?.trim();
  if (!source) return undefined;
  const root = workspacePath ? normalizeToolPath(workspacePath) : undefined;
  const fullPath = root
    ? normalizeToolPath(
        isAbsoluteToolPath(source) ? source : `${root}${root.endsWith('/') ? '' : '/'}${source}`,
      )
    : normalizeToolPath(source);
  const comparableRoot = root && isWindowsToolPath(root) ? root.toLowerCase() : root;
  const comparablePath = isWindowsToolPath(fullPath) ? fullPath.toLowerCase() : fullPath;
  const rootPrefix = comparableRoot
    ? `${comparableRoot}${comparableRoot.endsWith('/') ? '' : '/'}`
    : undefined;
  const relativePath =
    root &&
    rootPrefix &&
    (comparablePath === comparableRoot || comparablePath.startsWith(rootPrefix))
      ? fullPath.slice(rootPrefix.length)
      : undefined;
  return {
    displayPath: relativePath ?? (root && !isAbsoluteToolPath(source) ? fullPath : source),
    fullPath,
    ...(relativePath ? { relativePath } : {}),
    directory,
  };
}

/** Uses only explicit search fields; a pattern is never interpreted as a file. */
export function resolveChatToolSearch(
  tool: ProviderToolActivityPayload | undefined,
): { query: string; scope?: string } | undefined {
  if (!tool || (tool.itemType !== 'search' && tool.itemType !== 'web-search')) return undefined;
  const input = asRecord(tool.input);
  const query = [input?.query, input?.pattern, tool.target].find(
    (value): value is string => typeof value === 'string' && value.trim().length > 0,
  );
  if (!query) return undefined;
  const scope = [input?.path, input?.directory, input?.cwd].find(
    (value): value is string => typeof value === 'string' && value.trim().length > 0,
  );
  return { query: query.trim(), ...(scope ? { scope: scope.trim() } : {}) };
}

/** Counts actual retained output, never treating a command or input argument as output. */
export function chatToolOutputLines(
  activity: ChatActivity,
  tool: ProviderToolActivityPayload | undefined,
): { count: number; truncated: boolean } | undefined {
  const output = tool?.detail ?? activity.detail ?? tool?.outputDelta;
  if (!output) return undefined;
  return {
    count: output.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n').length,
    truncated: activity.payload.detailTruncated === true,
  };
}

/** Lifecycle labels preserve the action while exposing completion, failure, and waiting separately. */
export function chatToolActionLabel(
  action: ProviderToolActivityPayload['action'] | 'list-files',
  status: ChatActivity['status'],
) {
  const phase = status === 'running' ? 'active' : status === 'done' ? 'complete' : 'idle';
  return `chatResponse.actions.${action}.${phase}` as const;
}

/** Reads an object-shaped value without trusting historical Activity payloads. */
function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === 'object' ? (value as Record<string, unknown>) : undefined;
}

/** Extracts file paths and patch text from legacy file-change notifications. */
function legacyFileChangeDetails(
  payload: Record<string, unknown>,
): Pick<ProviderToolActivityPayload, 'changedFiles' | 'detail'> {
  const params = asRecord(payload.params);
  const changes = Array.isArray(params?.changes)
    ? params.changes.flatMap((value) => {
        const change = asRecord(value);
        return change ? [change] : [];
      })
    : [];
  const changedFiles = changes.flatMap((change) =>
    typeof change.path === 'string' && change.path ? [change.path] : [],
  );
  const patches = changes.flatMap((change) =>
    typeof change.diff === 'string' && change.diff ? [change.diff] : [],
  );
  const delta = typeof params?.delta === 'string' ? params.delta : undefined;
  return {
    ...(changedFiles.length > 0 ? { changedFiles: [...new Set(changedFiles)] } : {}),
    ...(patches.length > 0 || delta ? { detail: patches.join('\n') || delta } : {}),
  };
}

/** Resolves normalized tool presentation while retaining compatibility with stored file-change events. */
export function resolveChatToolPresentation(
  activity: ChatActivity,
): ProviderToolActivityPayload | undefined {
  const normalized = ProviderToolActivityPayloadSchema.safeParse(activity.payload);
  if (normalized.success) {
    const tool = normalized.data;
    if (tool.itemType !== 'web-search' || tool.webSearch) return tool;
    const params = asRecord(tool.data?.params);
    const webSearch = normalizeProviderWebSearch(params?.item ?? tool.data?.item);
    return webSearch ? { ...tool, webSearch } : tool;
  }
  const payload = asRecord(activity.payload);
  const fileChange =
    activity.eventType === 'codex.fileChange.updated' ||
    (activity.kind === 'diff' &&
      (activity.title === 'fileChange' || payload?.type === 'fileChange'));
  if (!fileChange) return undefined;
  const details = legacyFileChangeDetails(activity.payload);
  return ProviderToolActivityPayloadSchema.parse({
    toolName: 'fileChange',
    ...((activity.toolCallId ?? activity.itemId)
      ? { toolCallId: activity.toolCallId ?? activity.itemId }
      : {}),
    itemType: 'file-change',
    action: 'edit',
    title: activity.title,
    status:
      activity.status === 'failed'
        ? 'failed'
        : activity.status === 'resolved'
          ? 'stopped'
          : activity.status === 'done'
            ? 'completed'
            : 'inProgress',
    ...details,
  });
}

/** Treats only tool and compatible file-change Activities as tool rows. */
export function isChatToolActivity(activity: ChatActivity): boolean {
  if (activity.kind === 'tool') return true;
  return activity.kind === 'diff' && resolveChatToolPresentation(activity) !== undefined;
}
