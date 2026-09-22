import { useEffect, useMemo, useState } from 'react';
import { Button } from '@hearth/ui/components/button';

import { redactSensitiveText } from './provider-presentation';

/** Keeps account identifiers obscured until the user explicitly reveals them. */
export function RedactedSensitiveText({
  value,
  revealLabel,
  hideLabel,
}: {
  value: string;
  revealLabel: string;
  hideLabel: string;
}) {
  const [revealed, setRevealed] = useState(false);
  const redacted = useMemo(() => redactSensitiveText(value), [value]);

  useEffect(() => setRevealed(false), [value]);

  return (
    <Button
      type="button"
      variant="ghost"
      size="xs"
      className="h-auto min-w-0 max-w-full shrink rounded-sm p-0 font-normal text-muted-foreground/80 hover:bg-transparent hover:text-foreground"
      aria-label={revealed ? hideLabel : revealLabel}
      aria-pressed={revealed}
      title={revealed ? hideLabel : revealLabel}
      onClick={() => setRevealed((current) => !current)}
    >
      <span
        className={
          revealed ? 'whitespace-normal text-left wrap-anywhere' : 'select-none truncate blur-[2px]'
        }
      >
        {revealed ? value : redacted}
      </span>
    </Button>
  );
}
