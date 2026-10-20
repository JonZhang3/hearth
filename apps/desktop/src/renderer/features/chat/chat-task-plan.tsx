import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  CancelCircleIcon,
  Tick02Icon,
  CircleIcon,
} from '@hugeicons/core-free-icons';
import type { ChatActivity } from '@hearth/contracts';
import { cn } from '@hearth/ui/lib/utils';
import { useChatDisclosureIds } from './chat-disclosure';
import './chat-task-plan.css';

/** Read-only native task progress. Disclosure choices survive virtual-row unmounts. */
export function ChatTaskPlan({
  activity,
  onExpandedChange,
  presentation = 'card',
  settled = false,
}: {
  activity: ChatActivity;
  presentation?: 'card' | 'docked';
  settled?: boolean;
  onExpandedChange(expanded: boolean, anchor: HTMLElement): void;
}) {
  const { t } = useTranslation();
  const regionId = useId();
  const [disclosures, setDisclosures] = useChatDisclosureIds(activity.threadId);
  const collapsedId = `task-list-collapsed:${activity.id}`;
  const steps = activity.steps ?? [];
  const expanded =
    !disclosures.has(collapsedId) &&
    (!settled ||
      steps.some((step) => step.status !== 'completed') ||
      disclosures.has(`task-list-opened:${activity.id}`));
  if (!steps.length) return null;
  const completed = steps.filter((step) => step.status === 'completed').length;
  const labels = {
    pending: t('chatResponse.taskPending'),
    'in-progress': t('chatResponse.taskInProgress'),
    completed: t('chatResponse.done'),
    cancelled: t('chatResponse.taskCancelled'),
  };
  return (
    <section
      data-expanded={expanded}
      aria-label={t('chatResponse.tasks')}
      className={cn(
        'overflow-hidden text-[length:var(--ui-font-size)]',
        presentation === 'docked'
          ? 'rounded-t-2xl border border-b-0 border-edge bg-popover pb-4 shadow-overlay'
          : 'rounded-xl border border-edge',
      )}
    >
      <button
        type="button"
        aria-expanded={expanded}
        aria-controls={regionId}
        className="group/task-header focus-ring-inset flex min-h-10 w-full items-center gap-3 rounded-full px-4 py-2 text-left text-muted-foreground transition-colors duration-150 hover:text-foreground"
        onClick={(event) => {
          onExpandedChange(!expanded, event.currentTarget);
          setDisclosures((current) => {
            const next = new Set(current);
            if (expanded) {
              next.add(collapsedId);
              next.delete(`task-list-opened:${activity.id}`);
            } else {
              next.delete(collapsedId);
              next.add(`task-list-opened:${activity.id}`);
            }
            return next;
          });
        }}
      >
        <span className="flex-1 font-medium">{t('chatResponse.tasks')}</span>
        <span className="tabular-nums text-muted-foreground" aria-live="polite" aria-atomic="true">
          <span className="sr-only">{t('chatResponse.done')}: </span>
          {completed}/{steps.length}
        </span>
        <HugeiconsIcon
          icon={ArrowDown01Icon}
          aria-hidden="true"
          className="chat-task-chevron size-4 text-muted-foreground group-hover/task-header:text-foreground"
        />
      </button>
      <div id={regionId} aria-hidden={!expanded} inert={!expanded} className="chat-task-panel">
        <div className="min-h-0 overflow-hidden">
          <div className="px-2 pb-2">
            <ul className="space-y-0.5">
              {steps.map((step) => (
                <li
                  key={step.id}
                  data-status={step.status}
                  data-running={!settled && step.status === 'in-progress'}
                  className={cn(
                    'chat-task-row flex items-start gap-2.5 rounded-xl px-2 py-1.5 leading-relaxed',
                    !settled && step.status === 'in-progress' && 'bg-state-selected',
                  )}
                >
                  {step.status === 'in-progress' ? (
                    <svg
                      viewBox="0 0 24 24"
                      aria-hidden="true"
                      className={cn(
                        'mt-[0.2em] size-[1.2em] shrink-0 text-foreground',
                        !settled && 'chat-task-dots',
                      )}
                    >
                      {Array.from({ length: 8 }, (_, index) => (
                        <circle
                          key={index}
                          cx="12"
                          cy="3"
                          r="2"
                          fill="currentColor"
                          transform={`rotate(${index * 45} 12 12)`}
                          style={{ animationDelay: `${index * 0.1 - 0.8}s` }}
                        />
                      ))}
                    </svg>
                  ) : (
                    <HugeiconsIcon
                      icon={
                        step.status === 'completed'
                          ? Tick02Icon
                          : step.status === 'cancelled'
                            ? CancelCircleIcon
                            : CircleIcon
                      }
                      aria-hidden="true"
                      className={cn(
                        'mt-[0.2em] size-[1.2em] shrink-0',
                        step.status === 'completed' &&
                          'rounded-full bg-muted-foreground p-[0.15em] text-background',
                        step.status === 'pending' &&
                          'text-muted-foreground [&_path]:[stroke-dasharray:3_3] [&_circle]:[stroke-dasharray:3_3]',
                        step.status === 'cancelled' && 'text-muted-foreground',
                      )}
                    />
                  )}
                  <span className="sr-only">{labels[step.status]}: </span>
                  <span
                    className={cn(
                      'min-w-0 whitespace-pre-wrap break-words [overflow-wrap:anywhere]',
                      step.status === 'completed' && 'text-muted-foreground',
                      step.status === 'cancelled' && 'text-muted-foreground line-through',
                    )}
                  >
                    {step.title}
                  </span>
                </li>
              ))}
            </ul>
          </div>
        </div>
      </div>
    </section>
  );
}
