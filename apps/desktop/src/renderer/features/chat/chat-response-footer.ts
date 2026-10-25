import type { ChatMessage, ChatThreadSnapshot } from '@hearth/contracts';
import type { ChatTimelineRow } from './chat-timeline';

export interface ChatResponseFooter {
  message: ChatMessage;
  completedAt: string;
}

// Immutable message identity lets metadata stay stable without retaining discarded histories.
const responseFooterCache = new WeakMap<ChatMessage, ChatResponseFooter>();

/** Places settled response metadata after its last visible row without changing content order. */
export function chatResponseFooterHosts(
  rows: readonly ChatTimelineRow[],
  snapshot: Pick<ChatThreadSnapshot, 'thread'>,
): Map<string, ChatResponseFooter> {
  const responses = new Map<string, { rowId: string; segment: number; message?: ChatMessage }>();
  let segment = 0;
  for (const row of rows) {
    if (row.type === 'message' && row.value.role === 'user') {
      segment++;
      continue;
    }
    if (row.type === 'working' || row.type === 'worked' || row.type === 'thinking') continue;
    if (row.type === 'activity' && row.value.eventType === 'chat.turn.stopped') continue;
    const value =
      row.type === 'tool-group'
        ? row.members[0]?.value
        : row.type === 'turn-fold' || row.type === 'turn-progress'
          ? null
          : row.value;
    const turnId =
      row.type === 'turn-fold' || row.type === 'turn-progress'
        ? row.turnId
        : (value?.logicalTurnId ?? value?.turnId);
    const key = turnId ? `turn:${turnId}` : `segment:${segment}`;
    const response = responses.get(key) ?? { rowId: row.id, segment };
    response.rowId = row.id;
    if (
      row.type === 'message' &&
      row.terminal &&
      row.value.status === 'done' &&
      row.value.content.trim()
    )
      response.message = row.value;
    responses.set(key, response);
  }
  const { thread } = snapshot;
  const running =
    thread.status === 'running' ||
    thread.latestTurn?.state === 'running' ||
    Boolean(thread.agentTurn);
  const activeTurnId =
    thread.agentTurn?.logicalTurnId ??
    (thread.latestTurn?.state === 'running' ? thread.latestTurn.turnId : thread.activeTurnId);
  const hosts = new Map<string, ChatResponseFooter>();
  for (const [key, response] of responses) {
    const message = response.message;
    if (!message) continue;
    if (
      running &&
      (key === `turn:${activeTurnId}` ||
        ((!activeTurnId || key.startsWith('segment:')) && response.segment === segment))
    )
      continue;
    // Use durable message metadata; latestTurn is replaced when another response starts.
    const completedAt = message.turnTiming?.completedAt ?? message.updatedAt;
    let footer = responseFooterCache.get(message);
    if (!footer || footer.completedAt !== completedAt) {
      footer = { message, completedAt };
      responseFooterCache.set(message, footer);
    }
    hosts.set(response.rowId, footer);
  }
  return hosts;
}
