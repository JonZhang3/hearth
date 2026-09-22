import type { ChatActivity, ProviderToolActivityPayload } from '@hearth/contracts';
import { parseUnifiedDiffLines, type UnifiedDiffLine } from '../files/unified-diff';

export { parseUnifiedDiffLines as parseChatDiffLines };
export type ChatDiffLine = UnifiedDiffLine;

export interface ChatToolFileChange {
  path: string;
  diff: string;
}

/** Reads an object-shaped value without trusting historical Provider payloads. */
function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === 'object' ? (value as Record<string, unknown>) : undefined;
}

/** Returns path-aware file changes from live, imported, and legacy tool payloads. */
export function resolveChatToolFileChanges(
  activity: ChatActivity,
  tool: ProviderToolActivityPayload,
): ChatToolFileChange[] {
  const data = asRecord(tool.data);
  const params = asRecord(data?.params);
  const rawItem = asRecord(data?.item) ?? asRecord(params?.item) ?? params;
  const legacyParams = asRecord(activity.payload.params);
  const values = Array.isArray(rawItem?.changes)
    ? rawItem.changes
    : Array.isArray(legacyParams?.changes)
      ? legacyParams.changes
      : [];
  const changes = values.flatMap((value) => {
    const change = asRecord(value);
    const path = typeof change?.path === 'string' ? change.path : undefined;
    if (!path) return [];
    return [{ path, diff: typeof change?.diff === 'string' ? change.diff : '' }];
  });
  if (changes.length > 0) return changes;
  const files = tool.changedFiles ?? [];
  if (files.length === 1) return [{ path: files[0]!, diff: tool.detail ?? activity.detail ?? '' }];
  return files.map((path) => ({ path, diff: '' }));
}

/** Counts changed source lines while excluding unified-diff file headers. */
export function summarizeChatDiff(diff: string): { additions: number; deletions: number } {
  let additions = 0;
  let deletions = 0;
  for (const line of diff.split('\n')) {
    if (line.startsWith('+') && !line.startsWith('+++')) additions += 1;
    if (line.startsWith('-') && !line.startsWith('---')) deletions += 1;
  }
  return { additions, deletions };
}
