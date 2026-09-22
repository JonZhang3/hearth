import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { ChatThread } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Popover, PopoverContent, PopoverTrigger } from '@hearth/ui/components/popover';

/** Formats a token count using the same k/m rounding across every usage surface. */
function formatTokenCount(value: number): string {
  return value < 1000
    ? String(Math.round(value))
    : value < 1000000
      ? `${Number((value / 1000).toFixed(value < 10000 ? 1 : 0))}k`
      : `${Number((value / 1000000).toFixed(1))}m`;
}

/** The usage figures shared by the inline context meter and the `/status` popover. */
export function ChatUsageDetails({ usage }: { usage: NonNullable<ChatThread['usage']> }) {
  const { t } = useTranslation();
  const percentage = usage.maxTokens ? (usage.usedTokens / usage.maxTokens) * 100 : undefined;
  const bounded = Math.min(100, Math.max(0, percentage ?? 0));
  return (
    <div className="space-y-2">
      <div className="flex justify-between gap-3">
        <span>{t('chatResponse.contextWindow')}</span>
        <span className="text-muted-foreground tabular-nums">
          {percentage !== undefined
            ? `${Math.round(percentage)}% · ${formatTokenCount(usage.usedTokens)}/${formatTokenCount(usage.maxTokens!)}`
            : formatTokenCount(usage.usedTokens)}
        </span>
      </div>
      {percentage !== undefined ? (
        <div
          role="progressbar"
          aria-label={t('chatComposer.context')}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.round(bounded)}
          className="h-1.5 overflow-hidden rounded-full bg-muted"
        >
          <div
            className="h-full rounded-full bg-muted-foreground"
            style={{ width: `${bounded}%` }}
          />
        </div>
      ) : null}
      {usage.totalProcessedTokens !== undefined ? (
        <div className="flex justify-between text-muted-foreground">
          <span>{t('chatResponse.totalProcessed')}</span>
          <span>{formatTokenCount(usage.totalProcessedTokens)}</span>
        </div>
      ) : null}
      {usage.compactsAutomatically ? (
        <p className="text-muted-foreground">{t('chatResponse.autoCompact')}</p>
      ) : null}
    </div>
  );
}

/** Displays context occupancy separately from cumulative processing counters. */
export function ChatContextMeter({ usage }: { usage: NonNullable<ChatThread['usage']> }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const show = () => {
    clearTimeout(timer.current);
    setOpen(true);
  };
  const hide = () => {
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setOpen(false), 150);
  };
  const percentage = usage.maxTokens ? (usage.usedTokens / usage.maxTokens) * 100 : undefined;
  const bounded = Math.min(100, Math.max(0, percentage ?? 0));
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          onPointerEnter={show}
          onPointerLeave={hide}
          onFocus={show}
          aria-label={`${t('chatComposer.context')}: ${usage.usedTokens.toLocaleString()}`}
        >
          <svg viewBox="0 0 24 24" className="size-5 -rotate-90" aria-hidden="true">
            <circle
              cx="12"
              cy="12"
              r="9"
              fill="none"
              stroke="currentColor"
              strokeWidth="3"
              className="text-muted-foreground/20"
            />
            <circle
              cx="12"
              cy="12"
              r="9"
              fill="none"
              stroke="currentColor"
              strokeWidth="3"
              pathLength="100"
              strokeDasharray={`${bounded} 100`}
              strokeLinecap="round"
              className={bounded > 90 ? 'text-destructive' : 'text-muted-foreground'}
            />
          </svg>
        </Button>
      </PopoverTrigger>
      <PopoverContent
        side="top"
        align="end"
        onOpenAutoFocus={(event) => event.preventDefault()}
        onCloseAutoFocus={(event) => event.preventDefault()}
        onPointerEnter={show}
        onPointerLeave={hide}
        className="w-64 space-y-2 p-3 text-[length:var(--ui-font-size)]"
      >
        <ChatUsageDetails usage={usage} />
      </PopoverContent>
    </Popover>
  );
}
