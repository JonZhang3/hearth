import { useEffect, useState, type ReactNode } from 'react';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';

interface Props {
  content: ReactNode;
  children: ReactNode;
  disabled?: boolean;
  open?: boolean;
}

/** Keeps disabled controls hoverable without moving menu trigger events or refs off their buttons. */
export function SourceControlTooltip({ content, children, disabled, open }: Props) {
  const [tooltipOpen, setTooltipOpen] = useState(false);
  useEffect(() => {
    // Closing a menu must not restore the Tooltip that was visible before it opened.
    if (open === false) setTooltipOpen(false);
  }, [open]);
  return (
    <Tooltip open={open ?? tooltipOpen} onOpenChange={setTooltipOpen}>
      <TooltipTrigger asChild>
        <span
          className={cn(
            'inline-flex min-w-0 shrink-0 rounded-full',
            disabled && 'focus-ring-inset',
          )}
          tabIndex={disabled ? 0 : undefined}
        >
          {children}
        </span>
      </TooltipTrigger>
      <TooltipContent side="top" sideOffset={6}>
        {content}
      </TooltipContent>
    </Tooltip>
  );
}
