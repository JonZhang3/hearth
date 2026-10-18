import * as React from 'react';

import { cn } from '@hearth/ui/lib/utils';

function Input({ className, type, ...props }: React.ComponentProps<'input'>) {
  return (
    <input
      type={type}
      data-slot="input"
      className={cn(
        'h-8 w-full min-w-0 rounded-full border border-edge bg-raised px-3 py-1 text-base shadow-whisper transition-[color,background-color,border-color,box-shadow,outline-color] duration-150 ease-out outline-(length:--focus-ring-width) outline-offset-2 outline-transparent focus-visible:outline-ring/70 file:inline-flex file:h-6 file:border-0 file:bg-transparent file:text-sm file:font-medium file:text-foreground placeholder:text-muted-foreground hover:border-edge-strong focus-visible:border-edge-strong disabled:pointer-events-none disabled:cursor-not-allowed disabled:bg-sunken disabled:opacity-50 disabled:shadow-none aria-invalid:border-destructive aria-invalid:outline-destructive/35 md:text-sm dark:aria-invalid:border-destructive/50',
        className,
      )}
      {...props}
    />
  );
}

export { Input };
