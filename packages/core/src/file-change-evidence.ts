import type { ChatActivity } from '@hearth/contracts';

/** A notification is not proof of a change; retain only explicit content or metadata changes. */
export function meaningfulFileDiffs(value: unknown): Record<string, unknown>[] {
  if (!Array.isArray(value)) return [];
  return value.filter((item): item is Record<string, unknown> => {
    if (!item || typeof item !== 'object') return false;
    const file = item as Record<string, unknown>;
    if (typeof file.file !== 'string' || !file.file.trim()) return false;
    if (file.status === 'added' || file.status === 'deleted') return true;
    if (typeof file.before === 'string' && typeof file.after === 'string')
      return file.before !== file.after;
    if (
      typeof file.patch === 'string' &&
      /^(?:[+-](?![+-])|old mode |new mode |rename from |rename to |new file mode |deleted file mode |Binary files )/m.test(
        file.patch,
      )
    )
      return true;
    return (
      (typeof file.additions === 'number' && file.additions > 0) ||
      (typeof file.deletions === 'number' && file.deletions > 0)
    );
  });
}

/** Canonicalizes legacy session summaries at read time without rewriting historical tool records. */
export function visibleFileChangeActivities(activities: readonly ChatActivity[]): ChatActivity[] {
  const latest = new Map<string, ChatActivity>();
  const scope = (activity: ChatActivity): string | undefined => {
    if (activity.eventType !== 'opencode.diff.updated') return undefined;
    const properties = activity.payload?.properties as Record<string, unknown> | undefined;
    if (!properties || !Array.isArray(properties.diff)) return undefined;
    const session = properties.sessionID;
    return typeof session === 'string' ? `${activity.threadId}:${session}` : undefined;
  };
  for (const activity of activities) {
    const key = scope(activity);
    if (key && (!latest.has(key) || latest.get(key)!.updatedAt <= activity.updatedAt))
      latest.set(key, activity);
  }
  return activities
    .filter((activity) => {
      if (activity.eventType !== 'opencode.diff.updated') return true;
      const key = scope(activity);
      const properties = activity.payload.properties as Record<string, unknown> | undefined;
      return (
        (!key || latest.get(key) === activity) && meaningfulFileDiffs(properties?.diff).length > 0
      );
    })
    .map((activity) =>
      scope(activity) ? { ...activity, turnId: undefined, logicalTurnId: undefined } : activity,
    );
}
