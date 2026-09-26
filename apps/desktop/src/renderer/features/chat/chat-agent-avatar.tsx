import type { ChatAgentDescriptor } from '@hearth/contracts';
import { cn } from '@hearth/ui/lib/utils';
import Avatar from 'boring-avatars';

import { useTheme } from '../../theme/theme-provider';

const AGENT_AVATAR_COLORS = {
  light: ['#eee9df', '#d6c7b5', '#c98563', '#7d8d79', '#4d625e'],
  dark: ['#343330', '#585149', '#ad7458', '#758572', '#c8b9a6'],
} as const;

function statusTone(status: ChatAgentDescriptor['status']): string {
  if (status === 'running') return 'bg-primary';
  if (status === 'waiting') return 'bg-amber-500';
  if (status === 'failed') return 'bg-destructive';
  if (status === 'completed') return 'bg-emerald-500';
  return 'bg-muted-foreground/55';
}

/** Gives each child Agent a stable visual identity while following the active application theme. */
export function ChatAgentAvatar({
  agent,
  size = 22,
  className,
}: {
  agent: Pick<ChatAgentDescriptor, 'id' | 'parentThreadId'> &
    Partial<Pick<ChatAgentDescriptor, 'status'>>;
  size?: number;
  className?: string;
}) {
  const { resolvedTheme } = useTheme();
  return (
    <span
      className={cn('relative inline-flex shrink-0', className)}
      style={{ width: size, height: size }}
      aria-hidden="true"
    >
      <Avatar
        name={`${agent.parentThreadId}:${agent.id}`}
        variant="beam"
        colors={[...AGENT_AVATAR_COLORS[resolvedTheme]]}
        size={size}
      />
      {agent.status ? (
        <span
          className={cn(
            'absolute bottom-0 right-0 size-2 rounded-full ring-2 ring-background',
            statusTone(agent.status),
          )}
        />
      ) : null}
    </span>
  );
}
