import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import * as TogglePrimitive from '@radix-ui/react-toggle';

import { cn } from '@hearth/ui/lib/utils';

// Tooltip triggers can replace data-state with open/closed; aria-pressed preserves Toggle selection.
const toggleVariants = cva(
  "group/toggle inline-flex items-center justify-center gap-1 rounded-full text-sm font-medium whitespace-nowrap transition-[color,background-color,border-color,box-shadow,outline-color] duration-150 ease-standard focus-ring hover:bg-state-hover hover:text-foreground disabled:pointer-events-none disabled:opacity-50 aria-invalid:border-destructive aria-invalid:outline-destructive/35 data-[state=on]:bg-toggle-selected data-[state=on]:text-toggle-foreground data-[state=on]:hover:bg-toggle-selected-hover aria-pressed:bg-toggle-selected aria-pressed:text-toggle-foreground aria-pressed:hover:bg-toggle-selected-hover [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        default: 'bg-transparent',
        outline:
          'border border-edge bg-raised shadow-whisper hover:border-edge-strong hover:bg-raised-hover',
      },
      size: {
        default:
          'h-8 min-w-8 px-3 has-data-[icon=inline-end]:pr-2.5 has-data-[icon=inline-start]:pl-2.5',
        sm: "ui-font-control h-7 min-w-7 px-2.5 has-data-[icon=inline-end]:pr-2 has-data-[icon=inline-start]:pl-2 [&_svg:not([class*='size-'])]:size-3.5",
        'icon-xs': "size-6 rounded-lg p-0 [&_svg:not([class*='size-'])]:size-3",
        'icon-sm': "size-7 rounded-lg p-0 [&_svg:not([class*='size-'])]:size-3.5",
        lg: 'h-9 min-w-9 px-3.5 has-data-[icon=inline-end]:pr-3 has-data-[icon=inline-start]:pl-3',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'default',
    },
  },
);

function Toggle({
  className,
  variant = 'default',
  size = 'default',
  ...props
}: React.ComponentProps<typeof TogglePrimitive.Root> & VariantProps<typeof toggleVariants>) {
  return (
    <TogglePrimitive.Root
      data-slot="toggle"
      className={cn(toggleVariants({ variant, size, className }))}
      {...props}
    />
  );
}

export { Toggle, toggleVariants };
