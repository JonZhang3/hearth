import type { ChatMessage, ProviderKind } from '@hearth/contracts';
import type { NativeHistoryMessage, NativeHistoryTranscript } from './provider-adapter.ts';
import { HearthRuntimeError } from './errors.ts';
import { createHash } from 'node:crypto';

/** Compares image bytes rather than provider-generated attachment names. */
export function branchImageDigest(base64: string): string {
  return createHash('sha256').update(Buffer.from(base64, 'base64')).digest('hex');
}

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

/** Matches surviving messages without treating compacted history as a positional offset. */
export function chatUserGroups(
  messages: ChatMessage[],
  native: NativeHistoryMessage[][],
  imageDigests: ReadonlyMap<string, readonly string[]> = new Map(),
): ChatMessage[][] {
  const byText = new Map<string, number[]>();
  const byIdentity = new Map<string, number[]>();
  const identity = (sessionId: string | undefined, field: string, value: string | undefined) =>
    JSON.stringify([sessionId, field, value]);
  const add = (map: Map<string, number[]>, key: string, index: number) => {
    const indices = map.get(key);
    if (indices) indices.push(index);
    else map.set(key, [index]);
  };
  for (const [index, message] of messages.entries()) {
    add(byText, message.content.trim(), index);
    const saved = message.nativeRefs;
    if (saved) {
      const field = saved.messageId
        ? 'messageId'
        : saved.entryId
          ? 'entryId'
          : saved.itemId
            ? 'itemId'
            : 'turnId';
      if (saved[field]) add(byIdentity, identity(saved.sessionId, field, saved[field]), index);
    } else if (message.itemId)
      add(byIdentity, identity(undefined, 'itemId', message.itemId), index);
  }
  const turnCounts = new Map<string, number>();
  for (const group of native)
    if (group[0]?.nativeTurnId)
      turnCounts.set(group[0].nativeTurnId, (turnCounts.get(group[0].nativeTurnId) ?? 0) + 1);
  const candidates = native.map((group) => {
    const refs = group[0]!.providerRefs;
    const sessionId = refs?.sessionId ?? refs?.threadId;
    const keys = new Set(group.flatMap((message) => [message.key, message.providerRefs?.itemId]));
    const lookups = [
      identity(sessionId, 'messageId', refs?.messageId),
      identity(sessionId, 'entryId', refs?.entryId),
      ...[...keys].flatMap((key) => [
        identity(sessionId, 'itemId', key),
        identity(undefined, 'itemId', key),
      ]),
    ];
    if (turnCounts.get(group[0]!.nativeTurnId ?? '') === 1)
      lookups.push(identity(sessionId, 'turnId', group[0]!.nativeTurnId));
    const identified = [...new Set(lookups.flatMap((key) => byIdentity.get(key) ?? []))].sort(
      (a, b) => a - b,
    );
    if (identified.length) {
      if (identified.every((value, index) => index === 0 || value === identified[index - 1]! + 1))
        return [{ start: identified[0]!, end: identified.at(-1)! + 1 }];
      return [];
    }
    const options: Array<{ start: number; end: number }> = [];
    const nativeImages = group
      .flatMap((message) => message.images ?? [])
      .map((image) => branchImageDigest(image.data));
    const safeText = (message: ChatMessage, expectedImages = nativeImages) => {
      if (message.nativeRefs || message.document?.files?.length) return false;
      const localImages = message.document?.images.length ? imageDigests.get(message.id) : [];
      return (
        localImages !== undefined &&
        localImages.length === expectedImages.length &&
        localImages.every((digest, index) => digest === expectedImages[index])
      );
    };
    const joined = group
      .map((message) => message.content)
      .join('\n')
      .trim();
    // Unknown local image paths are never read just to guess a legacy boundary.
    if ((!joined && !nativeImages.length) || group.some((message) => message.localImages?.length))
      return [];
    for (const start of byText.get(joined) ?? [])
      if (safeText(messages[start]!)) options.push({ start, end: start + 1 });
    if (group.length > 1)
      for (const start of byText.get(group[0]!.content.trim()) ?? []) {
        if (
          group.every((block, index) => {
            const message = messages[start + index];
            return (
              message &&
              safeText(
                message,
                (block.images ?? []).map((image) => branchImageDigest(image.data)),
              ) &&
              message.content.trim() === block.content.trim()
            );
          })
        )
          options.push({ start, end: start + group.length });
      }
    return options;
  });
  // Unique neighboring matches constrain repeated prompts; unresolved matches stay unavailable.
  let changed = true;
  while (changed) {
    changed = false;
    for (let index = 0; index < candidates.length; index++) {
      if (candidates[index]!.length <= 1) continue;
      const before = candidates.slice(0, index).findLast((items) => items.length === 1)?.[0];
      const after = candidates.slice(index + 1).find((items) => items.length === 1)?.[0];
      const filtered = candidates[index]!.filter(
        (span) => (!before || span.start >= before.end) && (!after || span.end <= after.start),
      );
      if (filtered.length !== candidates[index]!.length) {
        candidates[index] = filtered;
        changed = true;
      }
    }
  }
  const unique = candidates.map((items) => (items.length === 1 ? items[0] : undefined));
  const maxBefore: number[] = [],
    minAfter: number[] = [];
  let maximum = -1,
    minimum = messages.length;
  for (let index = 0; index < unique.length; index++) {
    maxBefore[index] = maximum;
    maximum = Math.max(maximum, unique[index]?.end ?? -1);
  }
  for (let index = unique.length - 1; index >= 0; index--) {
    minAfter[index] = minimum;
    minimum = Math.min(minimum, unique[index]?.start ?? messages.length);
  }
  return unique.map((span, index) => {
    if (!span) return [];
    if (maxBefore[index]! > span.start || minAfter[index]! < span.end) return [];
    return messages.slice(span.start, span.end);
  });
}

/** Fork IDs may change, but the selected native message prefix must remain identical. */
export function assertNativePrefix(
  expected: NativeHistoryMessage[],
  actual: NativeHistoryMessage[],
) {
  const signature = (message: NativeHistoryMessage) =>
    JSON.stringify([
      message.role,
      message.stream ?? 'assistant',
      message.content,
      message.images ?? [],
      message.localImages ?? [],
    ]);
  if (
    expected.length !== actual.length ||
    expected.some((message, index) => signature(message) !== signature(actual[index]!))
  )
    throw new HearthRuntimeError(
      'CHAT_BRANCH_BOUNDARY',
      'The Provider returned an unexpected conversation prefix.',
    );
}

/** Rebinds inherited identities only after verifying the unchanged native message prefix. */
export function remapInheritedUserRefs(
  messages: ChatMessage[],
  source: NativeHistoryTranscript,
  target: NativeHistoryTranscript,
): ChatMessage[] {
  const groups = nativeUserGroups(source.messages, source.resumeCursor.provider);
  const matched = chatUserGroups(messages, groups);
  const last = matched.findLastIndex((group) => group.length > 0);
  if (last < 0) return messages;
  const prefixLength = source.messages.indexOf(groups[last]!.at(-1)!) + 1;
  assertNativePrefix(
    source.messages.slice(0, prefixLength),
    target.messages.slice(0, prefixLength),
  );
  const cursor = target.resumeCursor;
  const sessionId = cursor.provider === 'codex' ? cursor.threadId : cursor.sessionId;
  const refs = new Map<string, ChatMessage['nativeRefs']>();
  for (const [index, group] of matched.entries()) {
    if (!group.length) continue;
    const row = target.messages[source.messages.indexOf(groups[index]![0]!)]!;
    for (const message of group)
      refs.set(message.id, {
        ...row.providerRefs,
        provider: cursor.provider,
        sessionId,
        ...(row.nativeTurnId ? { turnId: row.nativeTurnId } : {}),
      });
  }
  return messages.map((message) =>
    refs.has(message.id) ? { ...message, nativeRefs: refs.get(message.id) } : message,
  );
}
