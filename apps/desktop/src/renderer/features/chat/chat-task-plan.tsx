import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { Task01Icon } from '@hugeicons/core-free-icons';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import type { ChatActivity } from '@hearth/contracts';
import { EASE_OUT } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';
import { ChatComposerBanner } from './chat-composer-banner';

/** Displays the active Turn plan as an attached Composer task drawer. */
export function ChatTaskPlan({ activity }: { activity: ChatActivity }) {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState(false);
  const reducedMotion = useReducedMotion();
  const steps = activity.steps ?? [];
  if (steps.length === 0) return null;
  const current =
    steps.find((step) => step.status === 'in-progress') ??
    steps.find((step) => step.status === 'pending') ??
    steps.at(-1);
  const completed = steps.filter((step) => step.status === 'completed').length;
  return (
    <ChatComposerBanner.Root>
      <button
        type="button"
        className="w-full rounded-lg text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        aria-expanded={expanded}
        aria-label={`${t('chatResponse.tasks')}: ${completed}/${steps.length}. ${current?.title ?? ''}`}
        onPointerDown={(event) => event.preventDefault()}
        onClick={() => setExpanded((value) => !value)}
      >
        <ChatComposerBanner.Row>
          <ChatComposerBanner.Icon>
            <HugeiconsIcon icon={Task01Icon} />
          </ChatComposerBanner.Icon>
          <ChatComposerBanner.Content>
            <span className="shrink-0 text-muted-foreground">{t('chatResponse.tasks')}</span>
            <span className="min-w-0 flex-1 truncate font-medium text-foreground/80">
              {current?.title}
            </span>
          </ChatComposerBanner.Content>
          <ChatComposerBanner.Actions>
            <ChatComposerBanner.Count
              className={completed === steps.length ? 'text-emerald-500' : undefined}
            >
              {completed}/{steps.length}
            </ChatComposerBanner.Count>
            {steps.length > 1 && steps.length <= 10 ? (
              <span className="hidden w-20 items-center gap-0.5 sm:flex" aria-hidden="true">
                {steps.map((step) => (
                  <span
                    key={step.id}
                    className={cn(
                      'h-[3px] min-w-0 flex-1 rounded-full',
                      step.status === 'completed'
                        ? 'bg-emerald-500'
                        : step.status === 'in-progress'
                          ? 'bg-primary'
                          : step.status === 'cancelled'
                            ? 'bg-destructive/40'
                            : 'bg-muted-foreground/25',
                    )}
                  />
                ))}
              </span>
            ) : null}
            <ChatComposerBanner.Toggle expanded={expanded} />
          </ChatComposerBanner.Actions>
        </ChatComposerBanner.Row>
      </button>
      <AnimatePresence initial={false}>
        {expanded ? (
          <motion.div
            key="steps"
            initial={reducedMotion ? false : { opacity: 0, y: -4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{
              opacity: 0,
              transition: { duration: reducedMotion ? 0 : 0.09, ease: EASE_OUT },
            }}
            transition={{ duration: reducedMotion ? 0 : 0.15, ease: EASE_OUT }}
          >
            <ChatComposerBanner.Scroll className="pb-1">
              <ul role="list" className="grid gap-px">
                {steps.map((step) => (
                  <li
                    key={step.id}
                    className="grid min-h-6 grid-cols-[1.75rem_minmax(0,1fr)] items-center gap-x-1"
                  >
                    <span
                      aria-hidden="true"
                      className={cn(
                        'text-center font-mono text-[10px]',
                        step.status === 'completed'
                          ? 'text-emerald-500'
                          : step.status === 'in-progress'
                            ? 'text-primary'
                            : step.status === 'cancelled'
                              ? 'text-destructive'
                              : 'text-muted-foreground/40',
                      )}
                    >
                      {step.status === 'completed'
                        ? '✓'
                        : step.status === 'in-progress'
                          ? '●'
                          : step.status === 'cancelled'
                            ? '×'
                            : '○'}
                    </span>
                    <span
                      className={cn(
                        'min-w-0 text-xs',
                        step.status === 'completed'
                          ? 'text-muted-foreground/55'
                          : step.status === 'in-progress'
                            ? 'text-foreground/90'
                            : step.status === 'cancelled'
                              ? 'text-destructive/70 line-through'
                              : 'text-muted-foreground/70',
                      )}
                    >
                      {step.title}
                    </span>
                  </li>
                ))}
              </ul>
            </ChatComposerBanner.Scroll>
          </motion.div>
        ) : null}
      </AnimatePresence>
    </ChatComposerBanner.Root>
  );
}
