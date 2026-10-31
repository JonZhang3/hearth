import type { ComponentProps } from 'react';

import { Button } from '@hearth/ui/components/button';
import { ButtonGroup } from '@hearth/ui/components/button-group';
import { cn } from '@hearth/ui/lib/utils';

/** Joins related actions while painting each state layer once, without stacking backgrounds. */
function SplitButtonGroup({
  className,
  ...props
}: Omit<ComponentProps<typeof ButtonGroup>, 'orientation'>) {
  return (
    <ButtonGroup
      {...props}
      orientation="horizontal"
      className={cn(
        'rounded-lg',
        '[&:has(>button:is(:enabled:hover,:focus-visible,[aria-expanded=true]))>button:not(:hover):not(:focus-visible):not([aria-expanded=true])]:bg-state-hover/50',
        className,
      )}
    />
  );
}

/** Works as a standalone action or an asChild trigger for a menu or popover. */
function SplitButton({ className, ...props }: Omit<ComponentProps<typeof Button>, 'variant'>) {
  return (
    <Button
      {...props}
      variant="ghost"
      className={cn(
        'rounded-lg focus-ring-inset hover:bg-state-hover focus-visible:bg-state-hover aria-expanded:bg-state-hover',
        className,
      )}
    />
  );
}

export { SplitButtonGroup, SplitButton };
