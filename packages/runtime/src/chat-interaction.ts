import type { ChatInteraction, ProviderRuntimeEvent } from '@hearth/contracts';

/** Reads one protocol object without traversing unrelated nested tool results. */
export function interactionRecord(value: unknown): Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

/** Converts supported native requests to the small presentation contract used by Chat. */
export function projectChatInteraction(event: ProviderRuntimeEvent): ChatInteraction | undefined {
  if (
    !['approval.requested', 'userInput.requested', 'pi.extensionUi.requested'].includes(event.type)
  )
    return undefined;
  const payload = event.payload;
  const params = interactionRecord(
    payload.params ?? payload.input ?? payload.properties ?? payload.request ?? payload,
  );
  if (event.type === 'approval.requested') {
    const supplied = Array.isArray(payload.options) ? payload.options : undefined;
    const native = Array.isArray(params.availableDecisions) ? params.availableDecisions : undefined;
    const choices =
      supplied ??
      native ??
      (event.provider === 'codex'
        ? ['accept', 'acceptForSession', 'decline', 'cancel']
        : ['accept', 'decline']);
    const options = choices.map((choice, index) => {
      if (typeof choice === 'string') return { id: choice, label: choice };
      const value = interactionRecord(choice);
      return {
        id: typeof value.id === 'string' ? value.id : `option:${index}`,
        label:
          typeof value.label === 'string'
            ? value.label
            : 'acceptWithExecpolicyAmendment' in value
              ? 'allowRule'
              : 'acceptWithNetworkPolicyAmendment' in value
                ? 'allowNetwork'
                : 'accept',
      };
    });
    const description = [params.command, params.path, params.reason, params.message]
      .filter((value): value is string => typeof value === 'string' && value.length > 0)
      .join('\n');
    return {
      options,
      ...(description ? { description } : {}),
      ...(typeof params.url === 'string' && /^https?:\/\//i.test(params.url)
        ? { url: params.url }
        : {}),
    };
  }
  const operation = typeof params.operation === 'string' ? params.operation : '';
  const records = Array.isArray(params.questions) ? params.questions : [params];
  const questions = records.map((value, index) => {
    const question = interactionRecord(value);
    const title = question.question ?? question.title ?? question.message ?? 'Response';
    const id =
      question.id ??
      question.questionId ??
      (event.provider === 'claude' ? question.question : undefined) ??
      `question-${index + 1}`;
    const options = Array.isArray(question.options)
      ? question.options.flatMap((value) => {
          if (typeof value === 'string') return [{ value, label: value }];
          const option = interactionRecord(value);
          const label = option.label ?? option.value;
          return typeof label === 'string'
            ? [
                {
                  value: typeof option.value === 'string' ? option.value : label,
                  label,
                  ...(typeof option.description === 'string'
                    ? { description: option.description }
                    : {}),
                },
              ]
            : [];
        })
      : operation === 'confirm'
        ? [
            { value: 'true', label: 'confirm' },
            { value: 'false', label: 'decline' },
          ]
        : [];
    return {
      id: String(id),
      title: String(title),
      ...(typeof question.header === 'string' ? { description: question.header } : {}),
      ...(options.length ? { options } : {}),
      required:
        typeof question.required === 'boolean' ? question.required : event.provider !== 'codex',
      multiple: question.multiSelect === true || question.multiple === true,
      allowCustom:
        question.allowCustom === false ||
        question.isOther === false ||
        operation === 'select' ||
        operation === 'confirm'
          ? false
          : true,
      secret: question.isSecret === true,
      ...(typeof question.prefill === 'string' ? { prefill: question.prefill } : {}),
      multiline: operation === 'editor',
    };
  });
  return { questions };
}

/** Extracts useful notification text instead of displaying a complete wire envelope. */
export function chatNotificationDetail(payload: Record<string, unknown>): string | undefined {
  const record = interactionRecord(
    payload.params ?? payload.message ?? payload.properties ?? payload,
  );
  for (const value of [
    record.message,
    record.summary,
    record.reason,
    record.detail,
    record.diff,
    payload.message,
  ]) {
    if (typeof value === 'string' && value.trim()) return value;
  }
  const error = interactionRecord(record.error);
  return typeof error.message === 'string' ? error.message : undefined;
}
