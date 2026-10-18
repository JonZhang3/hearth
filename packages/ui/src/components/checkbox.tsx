'use client';

import * as React from 'react';
import { Checkbox as CheckboxPrimitive } from 'radix-ui';

import { cn } from '@hearth/ui/lib/utils';
import { HugeiconsIcon } from '@hugeicons/react';
import { Tick02Icon } from '@hugeicons/core-free-icons';

function Checkbox({ className, ...props }: React.ComponentProps<typeof CheckboxPrimitive.Root>) {
  return (
    <CheckboxPrimitive.Root
      data-slot="checkbox"
      className={cn(
        'peer relative flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-foreground/20 bg-raised shadow-whisper transition-[color,background-color,border-color,box-shadow,outline-color] duration-150 ease-out outline-(length:--focus-ring-width) outline-offset-2 outline-transparent focus-visible:outline-ring/70 group-has-disabled/field:opacity-50 group-has-[:focus-visible]/field-label:outline-transparent after:absolute after:-inset-x-3 after:-inset-y-2 hover:border-foreground/30 disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:outline-destructive/35 aria-invalid:aria-checked:border-primary dark:aria-invalid:border-destructive/50 data-[state=checked]:border-primary data-[state=checked]:bg-primary data-[state=checked]:text-primary-foreground data-[state=checked]:shadow-[inset_0_1px_0_rgb(255_255_255/0.16)]',
        className,
      )}
      {...props}
    >
      <CheckboxPrimitive.Indicator
        data-slot="checkbox-indicator"
        className="grid place-content-center text-current transition-none [&>svg]:size-3.5"
      >
        <HugeiconsIcon icon={Tick02Icon} strokeWidth={2} />
      </CheckboxPrimitive.Indicator>
    </CheckboxPrimitive.Root>
  );
}

export { Checkbox };
