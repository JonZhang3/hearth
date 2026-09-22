import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { ApprovalDecision, ChatActivity, UserInputAnswerDetails } from '@hearth/contracts';
import { ApprovalCard } from '@hearth/ui/components/agents/approval-card/index';
import { Button } from '@hearth/ui/components/button';
import { useAppStore } from '../../store/app-store';

/** Owns the only actionable request surface while keeping the conversation draft untouched. */
export function ChatInteractionPanel({
  activity,
  count,
  busy,
  error,
  onApproval,
  onAnswer,
  onStop,
}: {
  activity: ChatActivity;
  count: number;
  busy: boolean;
  error?: string;
  onApproval(requestId: string, decision: ApprovalDecision): void;
  onAnswer(
    requestId: string,
    answers: Record<string, string[]>,
    answerDetails: UserInputAnswerDetails,
  ): void;
  onStop(): void;
}) {
  const { t } = useTranslation();
  const root = useRef<HTMLFieldSetElement>(null);
  const state = useAppStore((store) => store.chatThreads[activity.threadId]);
  const saved = state?.draftDocument?.interactions?.[activity.id];
  const [secretAnswers, setSecretAnswers] = useState<
    Record<string, { selected: string[]; custom?: string }>
  >({});
  const allAnswers = { ...saved?.answers, ...secretAnswers };
  const questions = activity.interaction?.questions ?? [];
  const step = Math.min(saved?.step ?? 0, Math.max(0, questions.length - 1));
  const previousStep = useRef(step);
  useEffect(() => {
    if (previousStep.current !== step)
      root.current
        ?.querySelector<HTMLElement>('input, textarea, button')
        ?.focus({ preventScroll: true });
    previousStep.current = step;
  }, [step]);
  const question = questions[step];
  const answer = question
    ? (allAnswers[question.id] ?? { selected: [], custom: question.prefill ?? '' })
    : undefined;
  const valid =
    question?.required === false ||
    Boolean(answer && (answer.custom?.trim() || answer.selected.length));
  /** Persists only request-local progress, preserving attachments and ordinary input. */
  const save = (patch: Partial<NonNullable<typeof saved>>) => {
    const store = useAppStore.getState();
    const current = store.chatThreads[activity.threadId];
    const document = current?.draftDocument ?? { version: 1 as const, contexts: [], images: [] };
    if (patch.answers) {
      const privateIds = new Set(
        questions.filter((question) => question.secret).map((question) => question.id),
      );
      setSecretAnswers(
        Object.fromEntries(Object.entries(patch.answers).filter(([id]) => privateIds.has(id))),
      );
      patch = {
        ...patch,
        answers: Object.fromEntries(
          Object.entries(patch.answers).filter(([id]) => !privateIds.has(id)),
        ),
      };
    }
    store.setChatDraft(activity.threadId, current?.draft ?? '', {
      ...document,
      interactions: {
        ...document.interactions,
        [activity.id]: { answers: {}, step: 0, ...saved, ...patch },
      },
    });
  };

  if (activity.kind === 'approval')
    return (
      <ApprovalCard
        title={t('chatResponse.approval')}
        status={busy ? 'submitting' : 'pending'}
        statusLabel={
          <>
            {t(busy ? 'chatResponse.submitting' : 'chatResponse.pending')}
            {count > 1 ? ` · 1 / ${count}` : ''}
          </>
        }
        className="rounded-[22px] border border-border/80 bg-card shadow-sm dark:shadow-none"
        actions={
          <div className="flex flex-wrap gap-2">
            {activity.interaction?.options?.map((option) => (
              <Button
                key={option.id}
                type="button"
                size="sm"
                disabled={busy}
                variant={option.id === 'accept' ? 'default' : 'outline'}
                className="rounded-full"
                onClick={() => activity.requestId && onApproval(activity.requestId, option.id)}
              >
                {t(`chatResponse.${option.label}`, { defaultValue: option.label })}
              </Button>
            ))}
          </div>
        }
      >
        <pre className="app-scrollbar code-font-size max-h-48 overflow-auto whitespace-pre-wrap break-words font-mono">
          {activity.interaction?.description ??
            activity.detail ??
            (activity.payload.method === 'item/fileChange/requestApproval'
              ? `${t('chatResponse.edit')} · ${t('chatResponse.approval')}`
              : activity.title)}
        </pre>
        {activity.interaction?.url ? (
          <Button
            type="button"
            size="sm"
            variant="link"
            onClick={() => void window.hearth.openExternal(activity.interaction!.url!)}
          >
            {activity.interaction.url}
          </Button>
        ) : null}
        {error ? (
          <p role="alert" className="mt-2 text-destructive">
            {error}
          </p>
        ) : null}
      </ApprovalCard>
    );
  return (
    <fieldset
      ref={root}
      aria-busy={busy}
      onKeyDown={(event) => {
        if (event.nativeEvent.isComposing || event.key !== 'Enter' || busy) return;
        if (
          (event.target instanceof HTMLInputElement && event.target.type === 'text') ||
          (event.target instanceof HTMLTextAreaElement && (event.metaKey || event.ctrlKey))
        ) {
          event.preventDefault();
          root.current?.querySelector<HTMLButtonElement>('[data-next-question]')?.click();
        }
      }}
      data-chat-interaction
      className="min-w-0 rounded-[22px] border border-border/80 bg-card p-3 text-[length:var(--ui-font-size)] shadow-sm dark:shadow-none"
    >
      <legend className="sr-only">{t('chatComposer.pending')}</legend>
      <div className="mb-2 flex items-center justify-between gap-3 text-muted-foreground">
        <span>{t('chatResponse.question')}</span>
        <span className="tabular-nums">{count > 1 ? `1 / ${count}` : null}</span>
      </div>
      {question ? (
        <div className="space-y-2">
          <div className="flex items-start justify-between gap-2">
            <p id={`question-${activity.id}`} className="font-medium">
              {question.title}
            </p>
            {questions.length > 1 ? (
              <span className="shrink-0 text-muted-foreground">
                {step + 1}/{questions.length}
              </span>
            ) : null}
          </div>
          {question.description ? (
            <p className="text-muted-foreground">{question.description}</p>
          ) : null}
          <div
            role="group"
            aria-labelledby={`question-${activity.id}`}
            className="app-scrollbar max-h-56 space-y-1 overflow-auto"
          >
            {question.options?.map((option) => (
              <label
                key={option.value}
                className="flex items-start gap-2 rounded-md px-2 py-1.5 hover:bg-muted"
              >
                <input
                  disabled={busy}
                  type={question.multiple ? 'checkbox' : 'radio'}
                  name={activity.id}
                  value={option.value}
                  checked={answer?.selected.includes(option.value) ?? false}
                  onChange={() => {
                    const selected = question.multiple
                      ? answer?.selected.includes(option.value)
                        ? answer.selected.filter((value) => value !== option.value)
                        : [...(answer?.selected ?? []), option.value]
                      : [option.value];
                    save({ answers: { ...allAnswers, [question.id]: { selected, custom: '' } } });
                  }}
                  className="mt-1"
                />
                <span>
                  <span>{t(`chatResponse.${option.label}`, { defaultValue: option.label })}</span>
                  {option.description ? (
                    <span className="block text-muted-foreground">{option.description}</span>
                  ) : null}
                </span>
              </label>
            ))}
          </div>
          {question.allowCustom !== false ? (
            question.multiline ? (
              <textarea
                disabled={busy}
                aria-labelledby={`question-${activity.id}`}
                value={answer?.custom ?? ''}
                className="app-scrollbar min-h-28 max-h-56 w-full rounded-md border bg-transparent p-2 outline-none focus-visible:ring-2 focus-visible:ring-ring"
                onChange={(event) =>
                  save({
                    answers: {
                      ...allAnswers,
                      [question.id]: { selected: [], custom: event.target.value },
                    },
                  })
                }
              />
            ) : (
              <input
                disabled={busy}
                aria-labelledby={`question-${activity.id}`}
                type={question.secret ? 'password' : 'text'}
                autoComplete="off"
                placeholder={t('chatResponse.customAnswer')}
                value={answer?.custom ?? ''}
                className="w-full rounded-md border bg-transparent px-2 py-1.5 outline-none focus-visible:ring-2 focus-visible:ring-ring"
                onChange={(event) =>
                  save({
                    answers: {
                      ...allAnswers,
                      [question.id]: { selected: [], custom: event.target.value },
                    },
                  })
                }
              />
            )
          ) : null}
          <div className="flex gap-2">
            {step > 0 ? (
              <Button
                type="button"
                size="sm"
                disabled={busy}
                variant="outline"
                onClick={() => save({ step: step - 1 })}
              >
                {t('chatResponse.previous')}
              </Button>
            ) : null}
            <Button
              type="button"
              size="sm"
              data-next-question
              disabled={!valid || busy}
              onClick={() => {
                const answers = {
                  ...allAnswers,
                  ...(question && answer ? { [question.id]: answer } : {}),
                };
                if (step < questions.length - 1) {
                  save({ step: step + 1, answers });
                  return;
                }
                const missing = questions.findIndex((question) => {
                  const value = answers[question.id];
                  return (
                    question.required !== false && !value?.custom?.trim() && !value?.selected.length
                  );
                });
                if (missing >= 0) {
                  save({ step: missing, answers });
                  return;
                }
                if (activity.requestId)
                  onAnswer(
                    activity.requestId,
                    Object.fromEntries(
                      Object.entries(answers).map(([id, value]) => [
                        id,
                        value.custom?.trim() ? [value.custom.trim()] : value.selected,
                      ]),
                    ),
                    answers,
                  );
              }}
            >
              {t(step < questions.length - 1 ? 'chatResponse.next' : 'chatResponse.submit')}
            </Button>
          </div>
        </div>
      ) : (
        <p>{t('chatResponse.unavailable')}</p>
      )}
      {error ? (
        <p role="alert" className="text-destructive">
          {error}
        </p>
      ) : null}
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="mt-2 text-muted-foreground"
        onClick={onStop}
      >
        {t('chat.stop')}
      </Button>
    </fieldset>
  );
}
