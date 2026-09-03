import type { ChatActivity, ChatMessage, ChatThreadSnapshot } from '@hearth/contracts';

export type ChatTimelineRow =
  | { id: string; type: 'message'; createdAt: string; value: ChatMessage }
  | { id: string; type: 'activity'; createdAt: string; value: ChatActivity }
  | { id: string; type: 'tool-group'; createdAt: string; values: ChatActivity[] };

/** Groups adjacent tool Activities from the same Turn while preserving Timeline order. */
export function buildChatTimeline(snapshot: ChatThreadSnapshot): ChatTimelineRow[] {
  const ordered: Array<Exclude<ChatTimelineRow, { type: 'tool-group' }>> = [
    ...snapshot.messages.map((value) => ({ id: `message:${value.id}`, type: 'message' as const, createdAt: value.createdAt, value })),
    ...snapshot.activities.map((value) => ({ id: `activity:${value.id}`, type: 'activity' as const, createdAt: value.createdAt, value })),
  ].sort((left, right) => left.createdAt.localeCompare(right.createdAt) || left.id.localeCompare(right.id));
  const rows: ChatTimelineRow[] = [];
  for (const row of ordered) {
    const previous = rows.at(-1);
    if (row.type === 'activity' && row.value.kind === 'tool') {
      if (previous?.type === 'tool-group' && previous.values.at(-1)?.turnId === row.value.turnId) {
        previous.values.push(row.value);
      } else {
        rows.push({ id: `tool-group:${row.value.id}`, type: 'tool-group', createdAt: row.createdAt, values: [row.value] });
      }
    } else {
      rows.push(row);
    }
  }
  return rows;
}
