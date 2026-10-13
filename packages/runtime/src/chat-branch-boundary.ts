import type { ChatMessage, ProviderKind } from '@hearth/contracts';
import type { NativeHistoryMessage } from './provider-adapter.ts';
import { HearthRuntimeError } from './errors.ts';

/** Native APIs truncate whole messages, even when history projects their text blocks separately. */
export function nativeUserGroups(messages: NativeHistoryMessage[], provider: ProviderKind) {
  const groups: NativeHistoryMessage[][] = [];
  let previous: string | undefined;
  for (const message of messages) {
    if (message.role !== 'user' || message.source === 'agent-notification') continue;
    const identity =
      provider === 'codex'
        ? (message.providerRefs?.itemId ?? message.key)
        : (message.providerRefs?.messageId ?? message.providerRefs?.entryId ?? message.key);
    if (identity === previous) groups.at(-1)!.push(message);
    else groups.push([message]);
    previous = identity;
  }
  return groups;
}

/** Matches both live single-message projections and imported block-based projections. */
export function chatUserGroups(
  messages: ChatMessage[],
  native: NativeHistoryMessage[][],
): ChatMessage[][] {
  const count = native.reduce((total, group) => total + group.length, 0);
  if (messages.length === count) {
    let offset = 0;
    return native.map((group) => {
      const local = messages.slice(offset, offset + group.length);
      offset += group.length;
      return local;
    });
  }
  if (messages.length === native.length) return messages.map((message) => [message]);
  // A conversation can contain imported blocks followed by live user messages.
  let offset = 0;
  const groups = native.map((group) => {
    const keys = new Set(group.flatMap((message) => [message.key, message.providerRefs?.itemId]));
    const local: ChatMessage[] = [];
    while (messages[offset]?.itemId && keys.has(messages[offset]!.itemId))
      local.push(messages[offset++]!);
    if (!local.length && messages[offset] && !messages[offset]!.itemId)
      local.push(messages[offset++]!);
    return local;
  });
  if (offset !== messages.length || groups.some((group) => !group.length))
    throw new HearthRuntimeError(
      'CHAT_BRANCH_BOUNDARY',
      'The native conversation boundary could not be verified.',
    );
  return groups;
}
