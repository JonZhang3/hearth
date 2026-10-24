import { useEffect, useRef } from 'react';
import type { TFunction } from 'i18next';
import type { AgentActivity } from '@hearth/contracts';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  AlertCircleIcon,
  BubbleChatQuestionIcon,
  CheckmarkCircle01Icon,
  NoteDoneIcon,
  PauseCircleIcon,
} from '@hugeicons/core-free-icons';
import {
  ActivityIcon as AnimatedActivityIcon,
  Loading02Icon as AnimatedLoadingIcon,
} from '@animateicons/react/huge';
import type { IconHandle } from '@animateicons/react';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import { agentActivityColor } from './agent-activity-presentation';

/** Starts native icon motion unless the user requests reduced motion. */
function RoutineStatusIcon({ activity }: { activity: 'working' | 'connecting' }) {
  const ref = useRef<IconHandle>(null);
  useEffect(() => {
    const preference = window.matchMedia('(prefers-reduced-motion: reduce)');
    const update = () => {
      if (preference.matches) ref.current?.stopAnimation();
      else ref.current?.startAnimation();
    };
    update();
    preference.addEventListener('change', update);
    return () => preference.removeEventListener('change', update);
  }, [activity]);
  const Icon = activity === 'working' ? AnimatedActivityIcon : AnimatedLoadingIcon;
  return <Icon ref={ref} size={14} isAnimated={false} aria-hidden />;
}

/** Renders one accessible activity indicator with shared semantic color and motion. */
export function AgentActivityIndicator({
  activity,
  compact,
  showLabel: showLabelOverride,
  tooltip = true,
  t,
}: {
  activity: AgentActivity;
  compact?: boolean;
  showLabel?: boolean;
  tooltip?: boolean;
  t: TFunction;
}) {
  if (activity === 'idle') return null;
  const label = agentActivityLabel(activity, t);
  const color = agentActivityColor[activity];
  const icon =
    activity === 'waiting-permission' || activity === 'waiting-input'
      ? BubbleChatQuestionIcon
      : activity === 'plan-ready'
        ? NoteDoneIcon
        : activity === 'done'
          ? CheckmarkCircle01Icon
          : activity === 'failed'
            ? AlertCircleIcon
            : activity === 'interrupted'
              ? PauseCircleIcon
              : Activity01Icon;
  const showLabel =
    showLabelOverride ??
    (!compact && ['waiting-permission', 'waiting-input', 'plan-ready'].includes(activity));

  const content = (
    <span
      role="img"
      aria-label={label}
      className={cn(
        'inline-flex shrink-0 items-center justify-center gap-1 text-[calc(var(--ui-font-size)-2px)]',
        color,
      )}
    >
      {activity === 'working' || activity === 'connecting' ? (
        <RoutineStatusIcon activity={activity} />
      ) : (
        <HugeiconsIcon icon={icon} className="size-3.5" aria-hidden strokeWidth={2} />
      )}
      {showLabel ? <span className="whitespace-nowrap">{label}</span> : null}
    </span>
  );
  if (!tooltip) return content;
  return (
    <Tooltip>
      <TooltipTrigger asChild>{content}</TooltipTrigger>
      <TooltipContent side="right" sideOffset={6}>
        {label}
      </TooltipContent>
    </Tooltip>
  );
}

/** Resolves the localized label shared by activity icons and assistive text. */
export function agentActivityLabel(activity: AgentActivity, t: TFunction): string {
  const keys = {
    idle: 'navigation.agentActivity.idle',
    connecting: 'navigation.agentActivity.connecting',
    working: 'navigation.agentActivity.working',
    'waiting-permission': 'navigation.agentActivity.waiting-permission',
    'waiting-input': 'navigation.agentActivity.waiting-input',
    'plan-ready': 'navigation.agentActivity.plan-ready',
    done: 'navigation.agentActivity.done',
    interrupted: 'navigation.agentActivity.interrupted',
    failed: 'navigation.agentActivity.failed',
    unknown: 'navigation.agentActivity.unknown',
  } as const;
  return t(keys[activity]);
}
