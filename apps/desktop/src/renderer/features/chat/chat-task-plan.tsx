import { useTranslation } from 'react-i18next';
import type { ChatActivity } from '@hearth/contracts';
import { TodoList } from '@hearth/ui/components/agents/todo-list';
import { cn } from '@hearth/ui/lib/utils';

/** Displays the active Turn plan as a compact Composer status with expandable steps. */
export function ChatTaskPlan({ activity }: { activity: ChatActivity }) {
  const { t } = useTranslation();
  const steps = activity.steps ?? [];
  if (steps.length === 0) return null;
  const current = steps.find((step) => step.status === 'in-progress') ?? steps.find((step) => step.status === 'pending') ?? steps.at(-1);
  return <TodoList
    className="mb-2 bg-card shadow-sm"
    defaultOpen={false}
    collapseOnComplete
    maxHeight={248}
    items={steps}
    title={<span className="flex min-w-0 items-center gap-2">
      <span className="shrink-0 text-muted-foreground">{t('chatResponse.tasks')}</span>
      <span className="min-w-0 flex-1 truncate">{current?.title}</span>
      {steps.length > 1 && steps.length <= 10 ? <span className="hidden w-16 shrink-0 items-center gap-0.5 sm:flex" aria-hidden="true">{steps.map((step) => <span key={step.id} className={cn('h-[3px] min-w-0 flex-1 rounded-full', step.status === 'completed' ? 'bg-emerald-500' : step.status === 'in-progress' ? 'bg-primary' : 'bg-muted-foreground/25')} />)}</span> : null}
    </span>}
  />;
}
