import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowDown01Icon, Cancel01Icon } from '@hugeicons/core-free-icons';
import type { ComponentProps, ReactNode } from 'react';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { Button } from '@hearth/ui/components/button';
import { EASE_OUT } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';

export type ChatComposerBannerVariant = 'default' | 'error' | 'warning';

/** Attaches one status surface to the Composer without duplicating its outer card. */
function Root({
  variant = 'default',
  className,
  ...props
}: ComponentProps<'div'> & { variant?: ChatComposerBannerVariant }) {
  return (
    <div
      data-slot="chat-composer-banner"
      data-variant={variant}
      className={cn(
        'relative mx-auto -mb-[17px] w-[calc(100%-2*var(--chat-composer-inset,1.375rem))] rounded-t-2xl border border-b-0 border-edge bg-raised/96 px-1 pb-5 pt-1 text-xs shadow-raised',
        variant === 'error' && 'border-destructive/30 bg-destructive/5',
        variant === 'warning' && 'border-orange-500/25 bg-orange-500/5',
        className,
      )}
      {...props}
    />
  );
}

/** Adds restrained enter and exit feedback without delaying Composer interaction. */
function Presence({ present, children }: { present: boolean; children: ReactNode }) {
  const reducedMotion = useReducedMotion();
  return (
    <AnimatePresence initial={false}>
      {present ? (
        <motion.div
          key="banner"
          initial={reducedMotion ? false : { opacity: 0, y: 4 }}
          animate={{ opacity: 1, y: 0 }}
          exit={{
            opacity: 0,
            transition: { duration: reducedMotion ? 0 : 0.09, ease: EASE_OUT },
          }}
          transition={{ duration: reducedMotion ? 0 : 0.15, ease: EASE_OUT }}
        >
          {children}
        </motion.div>
      ) : null}
    </AnimatePresence>
  );
}

/** Aligns icon, content, and actions across every Composer banner row. */
function Row({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      className={cn(
        'grid min-h-7 w-full min-w-0 grid-cols-[1.75rem_minmax(0,1fr)_auto] items-center gap-x-1 rounded-lg',
        className,
      )}
      {...props}
    />
  );
}

/** Reserves a stable leading column for status icons and task markers. */
function Icon({
  children,
  className,
  ...props
}: ComponentProps<'span'> & { children?: ReactNode }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        'flex w-7 items-center justify-center text-muted-foreground [&_svg]:size-3.5',
        className,
      )}
      {...props}
    >
      {children}
    </span>
  );
}

/** Keeps long status text truncatable while actions retain their natural width. */
function Content({ className, ...props }: ComponentProps<'span'>) {
  return <span className={cn('flex min-w-0 items-center gap-1', className)} {...props} />;
}

/** Aligns compact controls at the trailing edge of a banner row. */
function Actions({ className, ...props }: ComponentProps<'span'>) {
  return <span className={cn('flex items-center justify-end gap-1', className)} {...props} />;
}

/** Displays expanded banner content in a bounded scroll region. */
function Scroll({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      className={cn('app-scrollbar max-h-[min(24rem,40vh)] overflow-y-auto', className)}
      {...props}
    />
  );
}

/** Displays a stable tabular count in a banner action column. */
function Count({ className, ...props }: ComponentProps<'span'>) {
  return (
    <span
      className={cn(
        'inline-flex min-w-7 justify-center font-medium text-muted-foreground tabular-nums',
        className,
      )}
      {...props}
    />
  );
}

/** Indicates whether a disclosure banner is expanded. */
function Toggle({ expanded }: { expanded: boolean }) {
  return (
    <span aria-hidden="true" className="grid size-7 place-items-center">
      <HugeiconsIcon
        icon={ArrowDown01Icon}
        className={cn('size-3.5 transition-transform duration-150', !expanded && 'rotate-180')}
      />
    </span>
  );
}

/** Provides a consistent dismissal target for transient Composer banners. */
function Dismiss(props: Omit<ComponentProps<typeof Button>, 'children'>) {
  return (
    <Button type="button" size="icon-xs" variant="ghost" {...props}>
      <HugeiconsIcon icon={Cancel01Icon} className="size-3.5" />
    </Button>
  );
}

export const ChatComposerBanner = {
  Root,
  Presence,
  Row,
  Icon,
  Content,
  Actions,
  Scroll,
  Count,
  Toggle,
  Dismiss,
};
