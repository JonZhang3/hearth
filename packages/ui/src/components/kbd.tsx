import * as React from 'react';
import {
  ArrowDown01Icon,
  ArrowLeft01Icon,
  ArrowUp01Icon,
  ArrowRight01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';

import { cn } from '@hearth/ui/lib/utils';

const ARROW_KEY_ICONS: Record<string, typeof ArrowUp01Icon> = {
  ArrowUp: ArrowUp01Icon,
  ArrowDown: ArrowDown01Icon,
  ArrowLeft: ArrowLeft01Icon,
  ArrowRight: ArrowRight01Icon,
  '↑': ArrowUp01Icon,
  '↓': ArrowDown01Icon,
  '←': ArrowLeft01Icon,
  '→': ArrowRight01Icon,
};

function Kbd({ className, children, ...props }: React.ComponentProps<'kbd'>) {
  // Centralize direction-key rendering for literal hints and formatted shortcuts alike.
  const parts =
    typeof children === 'string'
      ? children.split(/(ArrowUp|ArrowDown|ArrowLeft|ArrowRight|[↑↓←→])/)
      : null;
  const hasArrow = parts?.some((part) => ARROW_KEY_ICONS[part]);
  return (
    <kbd
      data-slot="kbd"
      aria-label={hasArrow && typeof children === 'string' ? children : undefined}
      className={cn(
        "pointer-events-none inline-flex h-5 w-fit min-w-5 items-center justify-center gap-1 rounded-md border border-edge bg-raised px-1 font-sans text-xs font-medium text-muted-foreground shadow-whisper select-none in-data-[slot=tooltip-content]:border-transparent in-data-[slot=tooltip-content]:shadow-none in-data-[slot=tooltip-content]:bg-background/20 in-data-[slot=tooltip-content]:text-background dark:in-data-[slot=tooltip-content]:bg-background/10 [&_svg:not([class*='size-'])]:size-3",
        className,
      )}
      {...props}
    >
      {hasArrow
        ? parts!.filter(Boolean).map((part, index) => {
            const icon = ARROW_KEY_ICONS[part];
            return icon ? (
              <HugeiconsIcon key={index} icon={icon} aria-hidden="true" />
            ) : (
              <React.Fragment key={index}>{part}</React.Fragment>
            );
          })
        : children}
    </kbd>
  );
}

function KbdGroup({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="kbd-group"
      className={cn('inline-flex items-center gap-1', className)}
      {...props}
    />
  );
}

export { Kbd, KbdGroup };
