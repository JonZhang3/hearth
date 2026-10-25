import type { ChatMessage, ChatThreadSnapshot } from '@hearth/contracts';
import {
  buildChatTimeline,
  reconcileChatTimeline,
  type ChatTimelineOptions,
  type ChatTimelineRow,
} from './chat-timeline';

function sameTurn(a: ChatThreadSnapshot, b: ChatThreadSnapshot): boolean {
  const left = a.thread.latestTurn;
  const right = b.thread.latestTurn;
  return (
    a.thread.status === b.thread.status &&
    a.thread.activeTurnId === b.thread.activeTurnId &&
    a.thread.agentTurn?.logicalTurnId === b.thread.agentTurn?.logicalTurnId &&
    a.thread.agentTurn?.phase === b.thread.agentTurn?.phase &&
    (left === right ||
      Boolean(
        left &&
        right &&
        Object.keys({ ...left, ...right }).every(
          (key) => left[key as keyof typeof left] === right[key as keyof typeof right],
        ),
      ))
  );
}

/** Appends to a visible live response cannot change ordering, folding, or tool grouping. */
function isTextAppend(previous: ChatMessage, next: ChatMessage): boolean {
  return (
    previous.status === 'streaming' &&
    previous.content.trim().length > 0 &&
    next.content.startsWith(previous.content) &&
    !next.content.includes('<proposed_plan') &&
    !next.proposedPlan &&
    !next.blockId?.startsWith('msg_') &&
    Object.keys({ ...previous, ...next }).every(
      (key) =>
        ['content', 'updatedAt', 'lastContentAt'].includes(key) ||
        next[key as keyof ChatMessage] === previous[key as keyof ChatMessage],
    )
  );
}

/** Owns one view's projection; metadata updates and live text appends reuse its settled rows. */
export function createChatTimelineProjector() {
  let previous: ChatThreadSnapshot | undefined;
  let priorOptions: ChatTimelineOptions = {};
  let priorRevision = -1;
  let rows: ChatTimelineRow[] = [];
  return (
    snapshot: ChatThreadSnapshot,
    options: ChatTimelineOptions = {},
    revision = 0,
  ): ChatTimelineRow[] => {
    const compatible =
      previous &&
      sameTurn(previous, snapshot) &&
      previous.activities === snapshot.activities &&
      previous.pendingInteractions === snapshot.pendingInteractions &&
      priorRevision === revision &&
      Object.keys({ ...priorOptions, ...options }).every(
        (key) =>
          priorOptions[key as keyof ChatTimelineOptions] ===
          options[key as keyof ChatTimelineOptions],
      );
    let nextRows: ChatTimelineRow[] | undefined;
    if (compatible && previous) {
      if (previous.messages === snapshot.messages) nextRows = rows;
      else if (previous.messages.length === snapshot.messages.length) {
        const changed = new Map<string, ChatMessage>();
        const safe = snapshot.messages.every((message, index) => {
          const old = previous!.messages[index]!;
          if (old === message) return true;
          if (!isTextAppend(old, message)) return false;
          changed.set(message.id, message);
          return true;
        });
        if (
          safe &&
          [...changed.keys()].every((id) =>
            rows.some((row) => row.type === 'message' && row.value.id === id),
          )
        )
          nextRows = rows.map((row) =>
            row.type === 'message' && changed.has(row.value.id)
              ? { ...row, value: changed.get(row.value.id)! }
              : row,
          );
      }
    }
    rows = nextRows ?? reconcileChatTimeline(rows, buildChatTimeline(snapshot, options));
    previous = snapshot;
    priorOptions = options;
    priorRevision = revision;
    return rows;
  };
}
