import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { Slot } from '@radix-ui/react-slot';

import { cn } from '@hearth/ui/lib/utils';

// Material comes from the shared Tailwind tokens in `globals.css` (raised, edge, state layers,
// elevation). Joined ButtonGroup members press in place and cast only a flat shadow so seams stay closed.
const GROUPED = '[[data-slot=button-group]_&]';

const buttonVariants = cva(
  [
    'group/button inline-flex shrink-0 items-center justify-center rounded-full border border-transparent text-sm font-medium tracking-[-0.006em] whitespace-nowrap select-none',
    'focus-ring',
    'transition-press',
    '[--btn-press:0.98] active:not-aria-[haspopup]:scale-(--btn-press) motion-reduce:[--btn-press:1]',
    `${GROUPED}:[--btn-press:1]`,
    'disabled:pointer-events-none disabled:opacity-50',
    'aria-invalid:border-destructive aria-invalid:outline-destructive/35 dark:aria-invalid:border-destructive/50',
    "[&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  ],
  {
    variants: {
      variant: {
        default: [
          'bg-primary text-primary-foreground shadow-primary',
          'hover:bg-primary-emphasis hover:shadow-primary-hover',
          'active:not-aria-[haspopup]:bg-primary-press active:not-aria-[haspopup]:shadow-primary-press',
          'disabled:bg-state-selected disabled:text-muted-foreground disabled:shadow-none disabled:opacity-70',
          `${GROUPED}:shadow-primary-flat!`,
        ],
        outline: [
          'border-edge bg-raised shadow-whisper',
          'hover:border-edge-strong hover:bg-raised-hover hover:text-foreground hover:shadow-raised',
          'aria-expanded:bg-sunken aria-expanded:text-foreground aria-expanded:shadow-none',
          'active:not-aria-[haspopup]:bg-sunken active:not-aria-[haspopup]:shadow-none',
          'disabled:shadow-none',
          `${GROUPED}:shadow-whisper!`,
        ],
        secondary: [
          'bg-secondary text-secondary-foreground hover:bg-secondary-hover',
          'aria-expanded:bg-secondary-press active:not-aria-[haspopup]:bg-secondary-press',
        ],
        ghost: [
          'hover:bg-state-hover hover:text-foreground',
          'aria-expanded:bg-state-selected aria-expanded:text-foreground',
          'active:not-aria-[haspopup]:bg-state-active',
        ],
        toggle: [
          'rounded-lg hover:bg-state-hover hover:text-foreground',
          'aria-pressed:bg-toggle-selected aria-pressed:text-toggle-foreground aria-pressed:hover:bg-toggle-selected-hover',
          'aria-expanded:bg-toggle-selected aria-expanded:text-toggle-foreground aria-expanded:hover:bg-toggle-selected-hover',
        ],
        'destructive-ghost': [
          'text-muted-foreground hover:bg-destructive/10 hover:text-destructive',
          'active:not-aria-[haspopup]:bg-destructive/15',
          'focus-visible:text-destructive focus-visible:outline-destructive/45',
        ],
        destructive: [
          'bg-destructive/10 text-destructive hover:bg-destructive/15 dark:bg-destructive/18 dark:hover:bg-destructive/25',
          'active:not-aria-[haspopup]:bg-destructive/20 focus-visible:outline-destructive/45',
        ],
        link: 'text-primary underline-offset-4 [--btn-press:1] hover:underline',
      },
      size: {
        default:
          'h-8 gap-1.5 px-3.5 has-data-[icon=inline-end]:pr-2.5 has-data-[icon=inline-start]:pl-2.5',
        xs: "h-6 gap-1 px-2.5 text-xs has-data-[icon=inline-end]:pr-2 has-data-[icon=inline-start]:pl-2 [&_svg:not([class*='size-'])]:size-3",
        sm: "ui-font-control h-7 gap-1 px-3 has-data-[icon=inline-end]:pr-2.5 has-data-[icon=inline-start]:pl-2.5 [&_svg:not([class*='size-'])]:size-3.5",
        lg: 'h-9 gap-1.5 px-4 has-data-[icon=inline-end]:pr-3 has-data-[icon=inline-start]:pl-3',
        icon: 'size-8 [--btn-press:0.94]',
        'icon-xs': "size-6 [--btn-press:0.94] [&_svg:not([class*='size-'])]:size-3",
        'icon-sm': 'size-7 [--btn-press:0.94]',
        'icon-lg': 'size-9 [--btn-press:0.94]',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'default',
    },
  },
);

function Button({
  className,
  variant = 'default',
  size = 'default',
  asChild = false,
  ...props
}: React.ComponentProps<'button'> &
  VariantProps<typeof buttonVariants> & {
    asChild?: boolean;
  }) {
  const Comp = asChild ? Slot : 'button';

  return (
    <Comp
      data-slot="button"
      data-variant={variant}
      data-size={size}
      className={cn(buttonVariants({ variant, size, className }))}
      {...props}
    />
  );
}

export { Button, buttonVariants };
