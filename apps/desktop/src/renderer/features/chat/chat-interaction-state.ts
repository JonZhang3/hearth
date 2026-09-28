import type { ChatActivity, ChatInteraction, UserInputAnswerDetails } from '@hearth/contracts';

type ChatQuestion = NonNullable<ChatInteraction['questions']>[number];

export type ChatQuestionAdvance = { kind: 'navigate'; step: number } | { kind: 'submit' };

/** Treats custom text and selected values as the two mutually exclusive answer sources. */
export function chatQuestionAnswerIsValid(
  question: ChatQuestion,
  answer: UserInputAnswerDetails[string] | undefined,
): boolean {
  return (
    question.required === false ||
    Boolean(answer ? answer.custom?.trim() || answer.selected.length : question.prefill?.trim())
  );
}

/** Applies one option without allowing stale custom text to coexist with explicit choices. */
export function chatQuestionSelectOption(
  question: ChatQuestion,
  answer: UserInputAnswerDetails[string] | undefined,
  value: string,
): UserInputAnswerDetails[string] {
  if (!question.multiple) return { selected: [value], custom: '' };
  const selected = answer?.selected ?? [];
  return {
    selected: selected.includes(value)
      ? selected.filter((candidate) => candidate !== value)
      : [...selected, value],
    custom: '',
  };
}

/** Moves through the request in order and revisits the first unanswered required question. */
export function chatQuestionAdvance(
  questions: readonly ChatQuestion[],
  answers: UserInputAnswerDetails,
  step: number,
): ChatQuestionAdvance {
  if (step < questions.length - 1) return { kind: 'navigate', step: step + 1 };
  const missing = questions.findIndex(
    (question) => !chatQuestionAnswerIsValid(question, answers[question.id]),
  );
  return missing >= 0 ? { kind: 'navigate', step: missing } : { kind: 'submit' };
}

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
