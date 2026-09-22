import type { ChatActivity } from '@hearth/contracts';
import { useTranslation } from 'react-i18next';
import { cn } from '@hearth/ui/lib/utils';
import { questionAnswer } from './chat-interaction-state';

/** Displays every question and option as an immutable record of submitted answers. */
export function ChatQuestionHistory({ activity }: { activity: ChatActivity }) {
  const { t } = useTranslation();
  const answered = activity.status === 'done' && activity.payload.answers !== undefined;
  const highlight = 'border-primary/30 bg-primary/10 text-foreground';
  return (
    <section
      className="min-w-0 space-y-3 py-2 text-[length:var(--ui-font-size)]"
      aria-label={t('chatResponse.question')}
    >
      <p className="text-muted-foreground">
        {t(
          answered
            ? 'chatResponse.answered'
            : activity.status === 'pending'
              ? 'chatResponse.pending'
              : 'chatResponse.interrupted',
        )}
      </p>
      {activity.interaction?.questions?.map((question) => {
        const answer = questionAnswer(activity, question);
        return (
          <div key={question.id} className="space-y-1.5">
            <p className="font-medium">{question.title}</p>
            {question.description ? (
              <p className="text-muted-foreground">{question.description}</p>
            ) : null}
            {question.secret ? (
              <p className="text-muted-foreground">
                {t(answered ? 'chatResponse.privateAnswer' : 'chatResponse.pending')}
              </p>
            ) : (
              <>
                <ul className="space-y-1">
                  {question.options?.map((option) => {
                    const selected = answered && answer.selected.includes(option.value);
                    return (
                      <li
                        key={option.value}
                        data-answer-selected={selected || undefined}
                        className={cn(
                          'rounded-lg border border-transparent px-3 py-2',
                          selected ? highlight : 'text-muted-foreground',
                        )}
                      >
                        <span>
                          {selected ? (
                            <span aria-label={t('chatResponse.selected')} className="mr-2">
                              ✓
                            </span>
                          ) : null}
                          {t(`chatResponse.${option.label}`, { defaultValue: option.label })}
                        </span>
                        {option.description ? (
                          <p className="text-muted-foreground">{option.description}</p>
                        ) : null}
                      </li>
                    );
                  })}
                </ul>
                {answered && answer.custom ? (
                  <div data-custom-answer className={cn('rounded-lg border px-3 py-2', highlight)}>
                    <p className="text-muted-foreground">{t('chatResponse.customResponse')}</p>
                    <p className="whitespace-pre-wrap break-words">{answer.custom}</p>
                  </div>
                ) : null}
                {answered && !answer.selected.length && !answer.custom ? (
                  <p className="text-muted-foreground">{t('chatResponse.skipped')}</p>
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
    </section>
  );
}
