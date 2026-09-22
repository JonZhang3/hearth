import type { ChatActivity, ChatInteraction } from '@hearth/contracts';

/** Associates an outstanding approval only with explicit tool identifiers in its own turn. */
export function toolAwaitsApproval(tool: ChatActivity, requests: readonly ChatActivity[]): boolean {
  const ids = [tool.itemId, tool.toolCallId, tool.payload.toolCallId].filter(
    (id): id is string => typeof id === 'string',
  );
  return requests.some(
    (request) =>
      request.kind === 'approval' &&
      request.status === 'pending' &&
      request.threadId === tool.threadId &&
      request.turnId === tool.turnId &&
      [request.itemId, request.toolCallId].some((id) => id !== undefined && ids.includes(id)),
  );
}

/** Recovers old response display while preserving explicit custom answers in new records. */
export function questionAnswer(
  activity: ChatActivity,
  question: NonNullable<ChatInteraction['questions']>[number],
) {
  if (question.secret) return { selected: [], custom: undefined };
  const explicit = activity.answerDetails?.[question.id];
  if (explicit) return explicit;
  const values =
    activity.payload.answers && typeof activity.payload.answers === 'object'
      ? (activity.payload.answers as Record<string, unknown>)[question.id]
      : undefined;
  const legacy = Array.isArray(values)
    ? values.filter((value): value is string => typeof value === 'string')
    : [];
  return {
    selected: legacy.filter((value) => question.options?.some((option) => option.value === value)),
    custom:
      legacy
        .filter((value) => !question.options?.some((option) => option.value === value))
        .join('\n') || undefined,
  };
}
