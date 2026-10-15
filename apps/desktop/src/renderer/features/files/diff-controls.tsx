import type { ComponentProps, ReactElement } from 'react';
import { Button } from '@hearth/ui/components/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';

export interface DiffDisplayOptions {
  layout: 'unified' | 'split';
  wrap: boolean;
  fullFile: boolean;
  wordDiff: boolean;
  ignoreWhitespace: boolean;
}

/** A wrapper keeps explanations available even when the underlying action is disabled. */
export function DiffTooltip({
  label,
  disabled,
  children,
}: {
  label: string;
  disabled?: boolean;
  children: ReactElement;
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        {disabled ? (
          <span className="inline-flex shrink-0" tabIndex={0}>
            {children}
          </span>
        ) : (
          children
        )}
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
}

export function DiffButton({ label, ...props }: ComponentProps<typeof Button> & { label: string }) {
  return (
    <DiffTooltip label={label} disabled={props.disabled}>
      <Button variant="ghost" size="icon-sm" aria-label={label} {...props} />
    </DiffTooltip>
  );
}
