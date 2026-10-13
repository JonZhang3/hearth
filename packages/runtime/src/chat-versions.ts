import type { ChatMessage, ChatThread, ChatThreadSnapshot, ThreadId } from '@hearth/contracts';

/** Resolves sibling choices from durable paths; descendants retain their ancestor choice. */
export function chatVersions(
  thread: ChatThread,
  messages: ChatMessage[],
  threads: ChatThread[],
): NonNullable<ChatThreadSnapshot['versions']> {
  if (!thread.branch) return [];
  const group = threads.filter(
    (candidate) => candidate.branch?.rootThreadId === thread.branch!.rootThreadId,
  );
  return messages
    .filter((message) => message.role === 'user' && message.source !== 'agent-notification')
    .flatMap((message) => {
      const key = message.versionKey ?? message.id;
      const selected = thread.branch!.path[key];
      const choices = [
        ...new Set(
          group.flatMap((candidate) =>
            candidate.branch?.path[key] ? [candidate.branch.path[key]!] : [],
          ),
        ),
      ];
      return selected && choices.length > 1
        ? [{ messageKey: key, currentThreadId: selected, choices }]
        : [];
    });
}

/** Returns the last selected continuation under a particular message version. */
export function resolveChatVersion(
  threads: ChatThread[],
  root: ThreadId,
  messageKey: string,
  variant: ThreadId,
): ChatThread | undefined {
  return threads
    .filter(
      (thread) =>
        thread.branch?.rootThreadId === root && thread.branch.path[messageKey] === variant,
    )
    .sort((a, b) => b.branch!.selectedAt.localeCompare(a.branch!.selectedAt))[0];
}
