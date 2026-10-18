import type { ChatActivity } from '@hearth/contracts';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  HelpCircleIcon,
  Task01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { useChatDisclosureIds } from './chat-disclosure';
import { ChatDisclosureMotion } from './chat-disclosure-motion';
import { questionAnswer } from './chat-interaction-state';

/** Keeps pending questions compact and submitted answers in a durable disclosure. */
export function ChatQuestionHistory({ activity }: { activity: ChatActivity }) {
  const { t } = useTranslation();
  const detailsId = useId();
  const [expandedItems, setExpandedItems] = useChatDisclosureIds(activity.threadId);
  const disclosureId = `questions:${activity.id}`;
  const expanded = expandedItems.has(disclosureId);
  const answered = activity.status === 'done' && activity.payload.answers !== undefined;
  const questions = activity.interaction?.questions;
  const waiting = activity.status === 'pending' || activity.status === 'running';
  if (!answered)
    return (
      <section
        role={waiting ? 'status' : undefined}
        className="min-w-0 space-y-2 py-2 text-[length:var(--ui-font-size)] text-muted-foreground"
        aria-label={t('chatResponse.question')}
      >
        <p className="flex min-h-6 items-center gap-1.5 px-0.5">
          <span className="flex size-6 shrink-0 items-center justify-center">
            <HugeiconsIcon icon={HelpCircleIcon} className="size-4" aria-hidden="true" />
          </span>
          <span>
            {t(waiting ? 'chatResponse.askingQuestionsWaiting' : 'chatResponse.askingQuestions', {
              count: questions?.length ?? 0,
            })}
          </span>
        </p>
        {!waiting ? (
          <p className="flex min-h-6 items-center gap-1.5 px-0.5">
            <span className="flex size-6 shrink-0 items-center justify-center">
              <HugeiconsIcon icon={Task01Icon} className="size-4" aria-hidden="true" />
            </span>
            <span>{t('chatResponse.interrupted')}</span>
          </p>
        ) : null}
      </section>
    );
  return (
    <section
      className="min-w-0 py-2 text-[length:var(--ui-font-size)]"
      aria-label={t('chatResponse.question')}
    >
      <button
        type="button"
        className="flex min-h-6 items-center gap-1.5 rounded-sm px-0.5 py-1 text-left text-muted-foreground outline-none hover:text-foreground focus-visible:ring-(length:--focus-ring-width) focus-visible:ring-ring/70"
        aria-expanded={expanded}
        aria-controls={detailsId}
        onClick={() =>
          setExpandedItems((items) => {
            const next = new Set(items);
            if (expanded) next.delete(disclosureId);
            else next.add(disclosureId);
            return next;
          })
        }
      >
        <span className="flex size-6 shrink-0 items-center justify-center">
          <HugeiconsIcon icon={HelpCircleIcon} className="size-4" aria-hidden="true" />
        </span>
        <span>{t('chatResponse.askedQuestions', { count: questions?.length ?? 0 })}</span>
        <HugeiconsIcon
          icon={expanded ? ArrowDown01Icon : ArrowRight01Icon}
          className="size-3.5 shrink-0"
          aria-hidden="true"
        />
      </button>
      <ChatDisclosureMotion open={expanded}>
        <div id={detailsId} className="flex min-w-0 flex-col gap-4 pt-3">
          {questions?.map((question) => {
            const answer = questionAnswer(activity, question);
            const selectedOptions = question.options?.filter((option) =>
              answer.selected.includes(option.value),
            );
            return (
              <div key={question.id} className="flex flex-col gap-1.5">
                <p className="flex items-start gap-2 font-medium">
                  <HugeiconsIcon
                    icon={HelpCircleIcon}
                    className="mt-0.5 size-4 shrink-0 text-muted-foreground"
                    aria-hidden="true"
                  />
                  <span className="min-w-0 whitespace-pre-wrap break-words">{question.title}</span>
                </p>
                {question.secret ? (
                  <p className="pl-6 text-muted-foreground">{t('chatResponse.privateAnswer')}</p>
                ) : (
                  <>
                    {selectedOptions?.length ? (
                      <ul className="flex flex-col gap-2 pl-6 text-muted-foreground">
                        {selectedOptions.map((option) => (
                          <li key={option.value} data-answer-selected>
                            <p className="text-foreground">
                              {t(`chatResponse.${option.label}`, { defaultValue: option.label })}
                            </p>
                            {option.description ? <p>{option.description}</p> : null}
                          </li>
                        ))}
                      </ul>
                    ) : null}
                    {answer.custom ? (
                      <p data-custom-answer className="whitespace-pre-wrap break-words pl-6">
                        {answer.custom}
                      </p>
                    ) : null}
                    {!answer.selected.length && !answer.custom ? (
                      <p className="pl-6 text-muted-foreground">
                        {t('chatResponse.noAnswerProvided')}
                      </p>
                    ) : null}
                  </>
                )}
              </div>
            );
          }) ?? (
            <p className="whitespace-pre-wrap text-muted-foreground">
              {activity.detail ?? t('chatResponse.unavailable')}
            </p>
          )}
        </div>
      </ChatDisclosureMotion>
    </section>
  );
}
