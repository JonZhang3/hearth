import { type ReactElement, type ReactNode, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { ApprovalDecision, ChatActivity, UserInputAnswerDetails } from '@hearth/contracts';
import {
  ArrowLeft01Icon,
  ArrowRight01Icon,
  Cancel01Icon,
  Edit02Icon,
  Tick02Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { AnimatePresence, motion, useIsPresent, useReducedMotion } from 'motion/react';
import { ApprovalCard } from '@hearth/ui/components/agents/approval-card/index';
import { Button } from '@hearth/ui/components/button';
import { Checkbox } from '@hearth/ui/components/checkbox';
import { Textarea } from '@hearth/ui/components/textarea';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { EASE_OUT } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';
import { useAppStore } from '../../store/app-store';
import {
  chatQuestionAdvance,
  chatQuestionAnswerIsValid,
  chatQuestionSelectOption,
} from './chat-interaction-state';

type QuestionDirection = -1 | 1;

/** Keeps compact icon controls discoverable without repeating visible labels. */
function InteractionControlTooltip({
  children,
  label,
  showOnFocus = true,
}: {
  children: ReactElement;
  label: string;
  showOnFocus?: boolean;
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        asChild
        onFocus={(event) => {
          // Suppress Radix's focus-triggered tooltip without moving keyboard focus.
          if (!showOnFocus) event.preventDefault();
        }}
      >
        {children}
      </TooltipTrigger>
      <TooltipContent className="pointer-events-none" side="top" sideOffset={6}>
        {label}
      </TooltipContent>
    </Tooltip>
  );
}

/** Removes the outgoing question from interaction while its directional exit finishes. */
function QuestionMotionPage({
  children,
  direction,
  reducedMotion,
  onEntered,
}: {
  children: ReactNode;
  direction: QuestionDirection;
  reducedMotion: boolean;
  onEntered(): void;
}) {
  const present = useIsPresent();
  return (
    <motion.div
      inert={!present}
      aria-hidden={!present || undefined}
      initial={reducedMotion ? false : { opacity: 0, x: direction * 4 }}
      animate={{ opacity: 1, x: 0 }}
      exit={
        reducedMotion
          ? { opacity: 0 }
          : {
              opacity: 0,
              x: direction * -4,
              transition: { duration: 0.09, ease: EASE_OUT },
            }
      }
      transition={{ duration: reducedMotion ? 0 : 0.15, ease: EASE_OUT }}
      onAnimationComplete={() => {
        if (present) onEntered();
      }}
      data-question-content
      className="min-w-0"
    >
      {children}
    </motion.div>
  );
}

/** Owns the only actionable request surface while keeping the conversation draft untouched. */
export function ChatInteractionPanel({
  activity,
  count,
  busy,
  onApproval,
  onAnswer,
  onStop,
}: {
  activity: ChatActivity;
  count: number;
  busy: boolean;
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
  const [direction, setDirection] = useState<QuestionDirection>(1);
  const reducedMotion = useReducedMotion();
  const focusQuestionAfterTransition = useRef(false);
  const allAnswers = { ...saved?.answers, ...secretAnswers };
  const questions = activity.interaction?.questions ?? [];
  const step = Math.min(saved?.step ?? 0, Math.max(0, questions.length - 1));
  const question = questions[step];
  const answer = question
    ? (allAnswers[question.id] ?? { selected: [], custom: question.prefill ?? '' })
    : undefined;
  const valid = question ? chatQuestionAnswerIsValid(question, answer) : false;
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

  const submit = (answers: UserInputAnswerDetails) => {
    if (!activity.requestId) return;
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
  };

  /** Navigates after retaining the complete answer set, or submits once every required answer exists. */
  const advanceOrSubmit = (answers: UserInputAnswerDetails) => {
    const action = chatQuestionAdvance(questions, answers, step);
    if (action.kind === 'submit') {
      save({ answers });
      submit(answers);
      return;
    }
    setDirection(action.step < step ? -1 : 1);
    focusQuestionAfterTransition.current = true;
    save({ step: action.step, answers });
  };

  const navigate = (nextStep: number) => {
    if (nextStep < 0 || nextStep >= questions.length || nextStep === step) return;
    setDirection(nextStep < step ? -1 : 1);
    focusQuestionAfterTransition.current = false;
    save({ step: nextStep });
  };

  const focusQuestionControl = () => {
    if (!focusQuestionAfterTransition.current) return;
    focusQuestionAfterTransition.current = false;
    root.current
      ?.querySelector<HTMLElement>('[data-question-content] [data-question-control]')
      ?.focus({ preventScroll: true });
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
      </ApprovalCard>
    );

  const canSkip = question?.required === false;
  const needsExplicitConfirmation = Boolean(
    question && (question.multiple || !question.options?.length || answer?.custom?.trim()),
  );
  const currentAnswers = () => ({
    ...allAnswers,
    ...(question && answer ? { [question.id]: answer } : {}),
  });
  const confirmCurrentAnswer = () => advanceOrSubmit(currentAnswers());
  const skipCurrentQuestion = () => {
    if (!question || !canSkip) return;
    advanceOrSubmit({
      ...allAnswers,
      [question.id]: { selected: [], custom: '' },
    });
  };
  const answerActions = question ? (
    <div className="flex shrink-0 items-center justify-end gap-1.5">
      {canSkip ? (
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={busy}
          onClick={skipCurrentQuestion}
        >
          {t('chatResponse.skip')}
        </Button>
      ) : null}
      {needsExplicitConfirmation ? (
        <Button
          type="button"
          size="sm"
          data-confirm-answer
          disabled={!valid || busy}
          onClick={confirmCurrentAnswer}
        >
          {t(step < questions.length - 1 ? 'chatResponse.confirm' : 'chatResponse.submit')}
        </Button>
      ) : null}
    </div>
  ) : null;
  return (
    <fieldset
      ref={root}
      aria-busy={busy}
      onKeyDown={(event) => {
        if (event.nativeEvent.isComposing || event.key !== 'Enter' || busy) return;
        if (
          event.target instanceof HTMLInputElement ||
          (event.target instanceof HTMLTextAreaElement && !event.shiftKey)
        ) {
          event.preventDefault();
          root.current?.querySelector<HTMLButtonElement>('[data-confirm-answer]')?.click();
        }
      }}
      data-chat-interaction
      className="min-w-0 overflow-hidden rounded-[22px] border border-border/80 bg-card p-3 text-[length:var(--ui-font-size)] shadow-sm dark:shadow-none"
    >
      <legend className="sr-only">{t('chatComposer.pending')}</legend>
      <div className="mb-2 grid min-h-6 grid-cols-[minmax(0,1fr)_auto] items-start gap-2">
        <div className="min-w-0 pt-0.5">
          <AnimatePresence initial={false} mode="wait" custom={direction}>
            <motion.p
              key={question?.id ?? 'unavailable'}
              id={question ? `question-${activity.id}-${question.id}` : undefined}
              custom={direction}
              initial={reducedMotion ? false : { opacity: 0, x: direction * 4 }}
              animate={{ opacity: 1, x: 0 }}
              exit={
                reducedMotion
                  ? { opacity: 0 }
                  : {
                      opacity: 0,
                      x: direction * -4,
                      transition: { duration: 0.09, ease: EASE_OUT },
                    }
              }
              transition={{ duration: reducedMotion ? 0 : 0.15, ease: EASE_OUT }}
              className="break-words font-medium leading-5 text-foreground"
            >
              {question?.title ?? t('chatResponse.question')}
            </motion.p>
          </AnimatePresence>
        </div>
        <div className="flex shrink-0 items-center gap-0.5 text-muted-foreground">
          <InteractionControlTooltip label={t('chatResponse.previous')}>
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              disabled={busy || step === 0}
              aria-label={t('chatResponse.previous')}
              onClick={() => navigate(step - 1)}
            >
              <HugeiconsIcon icon={ArrowLeft01Icon} />
            </Button>
          </InteractionControlTooltip>
          <span
            aria-live="polite"
            aria-atomic="true"
            className="min-w-10 px-1 text-center text-xs tabular-nums"
          >
            {questions.length ? `${step + 1} / ${questions.length}` : '0 / 0'}
          </span>
          <InteractionControlTooltip label={t('chatResponse.next')}>
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              disabled={busy || step >= questions.length - 1}
              aria-label={t('chatResponse.next')}
              onClick={() => navigate(step + 1)}
            >
              <HugeiconsIcon icon={ArrowRight01Icon} />
            </Button>
          </InteractionControlTooltip>
          <InteractionControlTooltip label={t('chat.stop')} showOnFocus={false}>
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              className="ml-1"
              aria-label={t('chat.stop')}
              onClick={onStop}
            >
              <HugeiconsIcon icon={Cancel01Icon} />
            </Button>
          </InteractionControlTooltip>
        </div>
      </div>
      {question ? (
        <motion.div
          layout={reducedMotion ? false : 'size'}
          transition={{ duration: reducedMotion ? 0 : 0.18, ease: EASE_OUT }}
          className="min-w-0"
        >
          <AnimatePresence initial={false} mode="wait" custom={direction}>
            <QuestionMotionPage
              key={question.id}
              direction={direction}
              reducedMotion={Boolean(reducedMotion)}
              onEntered={focusQuestionControl}
            >
              <div className="space-y-2">
                {question.description ? (
                  <p className="leading-5 text-muted-foreground">{question.description}</p>
                ) : null}
                <div
                  role={question.multiple ? 'group' : 'radiogroup'}
                  aria-labelledby={`question-${activity.id}-${question.id}`}
                  className="app-scrollbar max-h-48 space-y-0.5 overflow-auto"
                >
                  {question.options?.map((option, index) => {
                    const selected = answer?.selected.includes(option.value) ?? false;
                    const optionId = `${activity.id}-${question.id}-option-${index}`;
                    if (question.multiple)
                      return (
                        <label
                          key={option.value}
                          htmlFor={optionId}
                          data-selected={selected || undefined}
                          className={cn(
                            'flex cursor-pointer items-start gap-2 rounded-xl px-2.5 py-1.5 transition-colors hover:bg-muted/70',
                            selected && 'bg-muted/70',
                            busy && 'pointer-events-none opacity-50',
                          )}
                        >
                          <Checkbox
                            id={optionId}
                            data-question-control
                            disabled={busy}
                            checked={selected}
                            className="mt-0.5"
                            onCheckedChange={() => {
                              save({
                                answers: {
                                  ...allAnswers,
                                  [question.id]: chatQuestionSelectOption(
                                    question,
                                    answer,
                                    option.value,
                                  ),
                                },
                              });
                            }}
                          />
                          <span className="min-w-0">
                            <span className="font-medium text-foreground">
                              {t(`chatResponse.${option.label}`, {
                                defaultValue: option.label,
                              })}
                            </span>
                            {option.description ? (
                              <span className="block text-muted-foreground">
                                {option.description}
                              </span>
                            ) : null}
                          </span>
                        </label>
                      );
                    return (
                      <button
                        key={option.value}
                        type="button"
                        role="radio"
                        data-question-control
                        aria-checked={selected}
                        tabIndex={selected || (!answer?.selected.length && index === 0) ? 0 : -1}
                        disabled={busy}
                        className={cn(
                          'group flex w-full items-start gap-2 rounded-xl px-2.5 py-1.5 text-left transition-colors hover:bg-muted/70 focus-visible:bg-muted/70 focus-visible:outline-none',
                          selected && 'bg-muted/70',
                        )}
                        onClick={() => {
                          const answers = {
                            ...allAnswers,
                            [question.id]: chatQuestionSelectOption(question, answer, option.value),
                          };
                          advanceOrSubmit(answers);
                        }}
                        onKeyDown={(event) => {
                          if (
                            event.shiftKey ||
                            event.metaKey ||
                            event.ctrlKey ||
                            event.altKey ||
                            !['ArrowDown', 'ArrowRight', 'ArrowUp', 'ArrowLeft'].includes(event.key)
                          )
                            return;
                          event.preventDefault();
                          const options = Array.from(
                            event.currentTarget
                              .closest('[role="radiogroup"]')
                              ?.querySelectorAll<HTMLButtonElement>('[role="radio"]') ?? [],
                          );
                          const current = options.indexOf(event.currentTarget);
                          const delta =
                            event.key === 'ArrowDown' || event.key === 'ArrowRight' ? 1 : -1;
                          const next = options[(current + delta + options.length) % options.length];
                          next?.focus();
                        }}
                      >
                        <span
                          aria-hidden="true"
                          className={cn(
                            'flex size-6 shrink-0 items-center justify-center rounded-full border border-border bg-background text-xs text-muted-foreground tabular-nums transition-colors',
                            selected && 'border-primary bg-primary text-primary-foreground',
                          )}
                        >
                          {selected ? (
                            <HugeiconsIcon icon={Tick02Icon} className="size-3.5" strokeWidth={2} />
                          ) : (
                            index + 1
                          )}
                        </span>
                        <span className="min-w-0 flex-1">
                          <span className="font-medium text-foreground">
                            {t(`chatResponse.${option.label}`, { defaultValue: option.label })}
                          </span>
                          {option.description ? (
                            <span className="block text-muted-foreground">
                              {option.description}
                            </span>
                          ) : null}
                        </span>
                        {selected ? (
                          <HugeiconsIcon
                            icon={ArrowRight01Icon}
                            className="mt-1 size-4 shrink-0 text-muted-foreground"
                            aria-hidden="true"
                          />
                        ) : null}
                      </button>
                    );
                  })}
                </div>
                {question.allowCustom !== false ? (
                  !question.secret ? (
                    <div className="flex min-w-0 items-start gap-2 px-2.5">
                      <span
                        aria-hidden="true"
                        className="flex size-6 shrink-0 items-center justify-center rounded-full border border-border bg-background text-muted-foreground"
                      >
                        <HugeiconsIcon icon={Edit02Icon} className="size-3.5" />
                      </span>
                      <div className="min-w-0 flex-1 space-y-2">
                        <Textarea
                          data-question-control
                          rows={question.multiline ? 3 : 1}
                          disabled={busy}
                          aria-labelledby={`question-${activity.id}-${question.id}`}
                          value={answer?.custom ?? ''}
                          placeholder={t('chatResponse.customAnswer')}
                          className="app-scrollbar min-h-8 max-h-48 w-full min-w-0 resize-none overflow-y-auto rounded-xl border bg-transparent p-2.5 text-[length:var(--ui-font-size)] outline-none focus-visible:ring-2 focus-visible:ring-ring md:text-[length:var(--ui-font-size)]"
                          onChange={(event) =>
                            save({
                              answers: {
                                ...allAnswers,
                                [question.id]: { selected: [], custom: event.target.value },
                              },
                            })
                          }
                        />
                        {answerActions}
                      </div>
                    </div>
                  ) : (
                    <div className="flex min-w-0 items-center gap-2 px-2.5">
                      <span
                        aria-hidden="true"
                        className="flex size-6 shrink-0 items-center justify-center rounded-full border border-border bg-background text-muted-foreground"
                      >
                        <HugeiconsIcon icon={Edit02Icon} className="size-3.5" />
                      </span>
                      <input
                        data-question-control
                        disabled={busy}
                        aria-labelledby={`question-${activity.id}-${question.id}`}
                        type={question.secret ? 'password' : 'text'}
                        autoComplete="off"
                        placeholder={t('chatResponse.customAnswer')}
                        value={answer?.custom ?? ''}
                        className="h-8 min-w-0 flex-1 rounded-xl border bg-transparent px-2.5 outline-none focus-visible:ring-2 focus-visible:ring-ring"
                        onChange={(event) =>
                          save({
                            answers: {
                              ...allAnswers,
                              [question.id]: { selected: [], custom: event.target.value },
                            },
                          })
                        }
                      />
                      {answerActions}
                    </div>
                  )
                ) : needsExplicitConfirmation || canSkip ? (
                  <div className="flex justify-end">{answerActions}</div>
                ) : null}
              </div>
            </QuestionMotionPage>
          </AnimatePresence>
        </motion.div>
      ) : (
        <p>{t('chatResponse.unavailable')}</p>
      )}
    </fieldset>
  );
}
