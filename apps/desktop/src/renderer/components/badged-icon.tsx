import type { CSSProperties, ReactNode } from 'react';
import { cn } from '@hearth/ui/lib/utils';

export type IconBadgeKind = 'remote' | 'chat' | 'terminal';
export type IconBadgeTone = 'neutral' | 'connected' | 'connecting' | 'disconnected' | 'error';
export type SshBadgeStatus = 'connecting' | 'connected' | 'disconnected' | 'error' | undefined;

/** Solid badge silhouettes drawn natively on an 8px grid so they stay crisp at 1x and 2x. */
const BADGE_PATHS: Record<IconBadgeKind, ReactNode> = {
  remote: (
    <path d="M2.25 7.25A1.85 1.85 0 0 1 1.9 3.6 2.45 2.45 0 0 1 6.5 3.25 2 2 0 0 1 6.1 7.25z" />
  ),
  chat: (
    <path d="M2.75.75h2.5A2.25 2.25 0 0 1 7.5 3v.5a2.25 2.25 0 0 1-2.25 2.25H3.6L1.95 7.25a.3.3 0 0 1-.5-.22V5.6A2.25 2.25 0 0 1 .5 3.5V3A2.25 2.25 0 0 1 2.75.75" />
  ),
  terminal: (
    <path
      fillRule="evenodd"
      d="M2.5.5h3a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2h-3a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2M1.85 2.95l1.1 1.05-1.1 1.05.7.7L4.35 4 2.55 2.25zM4.5 5h1.6v.9H4.5z"
    />
  ),
};

// Matches the Agent activity colors so the sidebar keeps one status language.
const TONE_CLASSES: Record<IconBadgeTone, string> = {
  // Source badges follow the row text color but stay quieter than the Provider logo.
  neutral: 'text-current opacity-70',
  connected: 'text-emerald-600 dark:text-emerald-300/90',
  connecting: 'text-amber-600 dark:text-amber-300/90 animate-pulse motion-reduce:animate-none',
  disconnected: 'text-muted-foreground opacity-70',
  error: 'text-destructive',
};

// Cuts a circular gap behind the badge so any background (idle, hover, active) shows through.
// The 8px badge sits 2px outside the icon's bottom-right corner with a 1px gap, at any icon size.
const CUTOUT_MASK =
  'radial-gradient(circle at calc(100% - 2px) calc(100% - 2px), transparent 5px, #000 5.5px)';
const CUTOUT_STYLE: CSSProperties = { maskImage: CUTOUT_MASK, WebkitMaskImage: CUTOUT_MASK };

/** Maps an SSH connection state to the remote badge tone; unknown state reads as disconnected. */
export function sshBadgeTone(status: SshBadgeStatus): IconBadgeTone {
  return status ?? 'disconnected';
}

/** Overlays a solid 8px bottom-right badge on a 14px or 16px icon; pass `size-4` for 16px. */
export function BadgedIcon({
  badge,
  tone = 'neutral',
  className,
  children,
}: {
  badge?: IconBadgeKind;
  tone?: IconBadgeTone;
  className?: string;
  children: ReactNode;
}) {
  if (!badge)
    return (
      <span className={cn('inline-flex size-3.5 shrink-0 items-center justify-center', className)}>
        {children}
      </span>
    );
  return (
    <span
      className={cn('relative inline-flex size-3.5 shrink-0', className)}
      data-icon-badge={badge}
      data-icon-badge-tone={tone}
    >
      <span className="flex size-full items-center justify-center" style={CUTOUT_STYLE}>
        {children}
      </span>
      <svg
        aria-hidden="true"
        viewBox="0 0 8 8"
        fill="currentColor"
        className={cn(
          'pointer-events-none absolute -right-0.5 -bottom-0.5 size-2',
          TONE_CLASSES[tone],
        )}
      >
        {BADGE_PATHS[badge]}
      </svg>
    </span>
  );
}
