import type { ChatMessage } from '@hearth/contracts';

/** Hides empty reasoning and the precise legacy Claude stream/snapshot duplicate pair. */
export function visibleChatMessages(messages: readonly ChatMessage[]): ChatMessage[] {
  const result: ChatMessage[] = [];
  const streamed = new Map<string, number>();
  for (const message of [...messages].sort((a, b) => a.ordinal - b.ordinal)) {
    if (message.stream === 'reasoning' && !message.content.trim()) continue;
    const match = message.blockId?.match(/^(msg_[^:]+):(\d+)$/);
    if (
      match &&
      message.turnId &&
      message.role === 'assistant' &&
      message.stream === 'assistant' &&
      message.content.trim() &&
      !message.proposedPlan
    ) {
      const nativeId = match[1]!;
      const key = JSON.stringify([message.turnId, nativeId, message.content]);
      const previousIndex = streamed.get(key);
      const previous = previousIndex === undefined ? undefined : result[previousIndex];
      // The old adapter assigned itemId only to deltas, then wrote a second, adjacent
      // final row using a smaller snapshot-local index. Do not dedupe arbitrary text.
      if (
        !message.itemId &&
        previous &&
        previous.itemId === nativeId &&
        previous.ordinal + 1 === message.ordinal &&
        Number(previous.blockId?.slice(nativeId.length + 1)) > Number(match[2])
      ) {
        result[previousIndex!] = {
          ...previous,
          status: message.status,
          updatedAt: message.updatedAt,
          lastContentAt: message.lastContentAt ?? previous.lastContentAt,
        };
        streamed.delete(key);
        continue;
      }
      if (message.itemId === nativeId) streamed.set(key, result.length);
    }
    result.push(message);
  }
  return result;
}
