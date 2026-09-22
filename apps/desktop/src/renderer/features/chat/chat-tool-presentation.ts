import {
  ProviderToolActivityPayloadSchema,
  type ChatActivity,
  type ProviderToolActivityPayload,
} from '@hearth/contracts';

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
  if (normalized.success) return normalized.data;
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
