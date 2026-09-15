import type { ComponentProps } from 'react';
import { cn } from '@hearth/ui/lib/utils';

/** Provides the shared elevated surface behind the Composer and its attached panels. */
function Shell({ className, ...props }: ComponentProps<'div'>) {
  return <div
    data-slot="chat-composer-shell"
    className={cn(
      'group/chat-composer relative isolate mx-auto w-full max-w-3xl [--chat-composer-inset:1.375rem]',
      'before:pointer-events-none before:absolute before:inset-0 before:-z-10 before:rounded-[22px] before:bg-card/96 before:shadow-[0_12px_30px_-20px_rgb(0_0_0/45%)]',
      'dark:before:bg-card/92 dark:before:shadow-none',
      className,
    )}
    {...props}
  />;
}

/** Owns the Composer outline so attached panels can overlap without a double border. */
function Host({ className, ...props }: ComponentProps<'div'>) {
  return <div
    data-slot="chat-composer-host"
    className={cn('relative z-10 w-full rounded-[22px] border border-border/80 shadow-sm dark:shadow-none', className)}
    {...props}
  />;
}

export const ChatComposerSurface = { Shell, Host };
