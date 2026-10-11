import type { ComponentProps } from 'react';
import { cn } from '@hearth/ui/lib/utils';

/** Aligns the Composer and its attached panels without painting behind their side insets. */
function Shell({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      data-slot="chat-composer-shell"
      className={cn(
        'group/chat-composer relative isolate mx-auto w-full max-w-3xl [--chat-composer-inset:1.375rem]',
        className,
      )}
      {...props}
    />
  );
}

/** Owns the Composer outline so attached panels can overlap without a double border. */
function Host({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      data-slot="chat-composer-host"
      className={cn(
        'relative z-10 w-full rounded-[22px] border border-border/80 bg-card/96 shadow-xs dark:bg-card/92 dark:shadow-none',
        className,
      )}
      {...props}
    />
  );
}

export const ChatComposerSurface = { Shell, Host };
