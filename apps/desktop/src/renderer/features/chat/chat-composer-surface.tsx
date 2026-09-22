import type { ComponentProps } from 'react';
import { cn } from '@hearth/ui/lib/utils';

/** Provides the shared elevated surface behind the Composer and its attached panels. */
function Shell({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      data-slot="chat-composer-shell"
      className={cn(
        'group/chat-composer relative isolate mx-auto w-full max-w-3xl [--chat-composer-inset:1.375rem]',
        'before:pointer-events-none before:absolute before:inset-0 before:-z-10 before:rounded-[22px] before:bg-card/96',
        'dark:before:bg-card/92',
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
