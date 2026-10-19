import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { ChatThread, ThreadId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Popover, PopoverContent, PopoverTrigger } from '@hearth/ui/components/popover';
import { useAppStore } from '../../store/app-store';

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
    <div className="space-y-3">
      <div className="flex items-baseline justify-between gap-4">
        <span className="font-medium text-muted-foreground">{t('chatResponse.contextWindow')}</span>
        <span className="whitespace-nowrap tabular-nums">
          <span className="font-semibold text-foreground tabular-nums">
            {formatTokenCount(usage.usedTokens)}
          </span>
          {percentage !== undefined ? (
            <span className="text-muted-foreground tabular-nums">
              {' '}
              / {formatTokenCount(usage.maxTokens!)} · {Math.round(percentage)}%
            </span>
          ) : null}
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
        <div className="flex justify-between gap-4 text-muted-foreground">
          <span>{t('chatResponse.totalProcessed')}</span>
          <span className="tabular-nums">{formatTokenCount(usage.totalProcessedTokens)}</span>
        </div>
      ) : null}
    </div>
  );
}

/** Displays context occupancy separately from cumulative processing counters. */
export function ChatContextMeter({
  threadId,
  usage,
  canCompact,
  compactDisabled,
}: {
  threadId: ThreadId;
  usage: NonNullable<ChatThread['usage']>;
  canCompact: boolean;
  compactDisabled: boolean;
}) {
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
              className="text-edge-strong"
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
        className="w-80 rounded-2xl p-4 text-[length:var(--ui-font-size)]"
      >
        <ChatUsageDetails usage={usage} />
        {canCompact ? (
          <Button
            type="button"
            variant="secondary"
            className="mt-4 h-9 w-full rounded-xl bg-[color-mix(in_oklch,var(--popover),var(--foreground)_6%)] hover:bg-[color-mix(in_oklch,var(--popover),var(--foreground)_10%)]"
            disabled={compactDisabled}
            onClick={() => {
              setOpen(false);
              void useAppStore.getState().compactChatThread(threadId);
            }}
          >
            {t('chatComposer.compactContext')}
          </Button>
        ) : null}
      </PopoverContent>
    </Popover>
  );
}
