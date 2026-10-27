import * as React from 'react';

import { cn } from '@hearth/ui/lib/utils';

/** Strips the field chrome from a textarea hosted inside another surface (InputGroup, chat cards). */
const textareaBareClassName =
  'rounded-none border-0 bg-transparent shadow-none hover:border-transparent focus-visible:border-transparent focus-visible:outline-transparent disabled:bg-transparent aria-invalid:outline-transparent';

function Textarea({ className, ...props }: React.ComponentProps<'textarea'>) {
  return (
    <textarea
      data-slot="textarea"
      className={cn(
        'flex field-sizing-content min-h-16 w-full rounded-card border border-edge bg-raised text-foreground px-3 py-2 text-base shadow-whisper transition-[color,background-color,border-color,box-shadow,outline-color] duration-150 ease-standard focus-ring placeholder:text-muted-foreground hover:border-edge-strong focus-visible:border-edge-strong disabled:cursor-not-allowed disabled:bg-sunken disabled:opacity-50 disabled:shadow-none aria-invalid:border-destructive aria-invalid:outline-destructive/35 md:text-sm dark:aria-invalid:border-destructive/50',
        className,
      )}
      {...props}
    />
  );
}

export { Textarea, textareaBareClassName };
