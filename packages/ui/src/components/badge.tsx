import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import * as Slot from '@radix-ui/react-slot';

import { cn } from '@hearth/ui/lib/utils';

const badgeVariants = cva(
  'group/badge inline-flex h-5 w-fit shrink-0 items-center justify-center gap-1 overflow-hidden rounded-full border border-transparent px-2 py-0.5 text-xs font-medium whitespace-nowrap transition-[color,background-color,border-color,outline-color] duration-150 ease-out outline-(length:--focus-ring-width) outline-offset-2 outline-transparent focus-visible:outline-ring/70 has-data-[icon=inline-end]:pr-1.5 has-data-[icon=inline-start]:pl-1.5 aria-invalid:border-destructive aria-invalid:outline-destructive/35 [&>svg]:pointer-events-none [&>svg]:size-3!',
  {
    variants: {
      variant: {
        default:
          'bg-primary text-primary-foreground [a]:hover:bg-primary-emphasis',
        secondary: 'bg-secondary text-secondary-foreground [a]:hover:bg-secondary-hover',
        destructive:
          'bg-destructive/10 text-destructive focus-visible:outline-destructive/45 dark:bg-destructive/18 [a]:hover:bg-destructive/15',
        outline: 'border-edge bg-raised text-foreground [a]:hover:border-edge-strong [a]:hover:bg-raised-hover',
        ghost: 'hover:bg-state-hover hover:text-foreground',
        link: 'text-primary underline-offset-4 hover:underline',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  },
);

function Badge({
  className,
  variant = 'default',
  asChild = false,
  ...props
}: React.ComponentProps<'span'> & VariantProps<typeof badgeVariants> & { asChild?: boolean }) {
  const Comp = asChild ? Slot.Root : 'span';

  return (
    <Comp
      data-slot="badge"
      data-variant={variant}
      className={cn(badgeVariants({ variant }), className)}
      {...props}
    />
  );
}

export { Badge, badgeVariants };
