import { userErrorMessage } from '../../user-error-message';
import { ArrowDown01Icon, Loading03Icon, Refresh01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type {
  ProviderAccountId,
  ProviderAccountState,
  ProviderAccountUsageSnapshot,
  ProviderSettingsEntry,
  ProviderUsageWindow,
} from '@hearth/contracts';
import { Badge } from '@hearth/ui/components/badge';
import { Button } from '@hearth/ui/components/button';
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@hearth/ui/components/alert-dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@hearth/ui/components/dropdown-menu';
import { Popover, PopoverContent, PopoverTrigger } from '@hearth/ui/components/popover';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { toast } from '@hearth/ui/components/sonner';
import { cn } from '@hearth/ui/lib/utils';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { useAppStore } from '../../store/app-store';
import { ProviderIcon } from '../providers/provider-icons';

const SYSTEM_ACCOUNT = 'system-default';
const ALL_USAGE_CACHE_MS = 15 * 60_000;

// Keep the healthy quota color quiet, with sufficient contrast in either app theme.
const AVAILABLE_QUOTA_COLOR = 'light-dark(oklch(0.5 0.1 165), oklch(0.74 0.1 165))';

function visibleUsage(snapshot: ProviderAccountUsageSnapshot | undefined) {
  return snapshot?.status === 'ok' || snapshot?.status === 'fetching' ? snapshot : undefined;
}

function remainingPercent(window: ProviderUsageWindow): number {
  return Math.round(Math.min(100, Math.max(0, 100 - window.usedPercent)));
}

function tightestWindow(snapshot: ProviderAccountUsageSnapshot | undefined) {
  const usage = visibleUsage(snapshot);
  return [usage?.session, usage?.weekly]
    .filter((window): window is ProviderUsageWindow => Boolean(window))
    .toSorted((left, right) => remainingPercent(left) - remainingPercent(right))[0];
}

function quotaTone(remaining: number): string {
  if (remaining < 10) return 'text-destructive';
  if (remaining < 20) return 'text-warning-foreground';
  return 'text-muted-foreground';
}

function maskEmail(email: string): string {
  const [local = '', domain = ''] = email.split('@');
  return `${local.slice(0, 2)}•••@${domain}`;
}

function formatCountdown(resetsAt: string | null, now: number, t?: TFunction): string | null {
  if (!resetsAt) return null;
  const remaining = Math.max(0, Date.parse(resetsAt) - now);
  const minutes = Math.ceil(remaining / 60_000);
  if (minutes <= 0) return null;
  const days = Math.floor(minutes / 1_440);
  const hours = Math.floor((minutes % 1_440) / 60);
  const rest = minutes % 60;
  if (days > 0)
    return t ? t('providerUsage.resetsInDaysHours', { days, hours }) : `${days}d ${hours}h`;
  if (hours > 0)
    return t
      ? t('providerUsage.resetsInHoursMinutes', { hours, minutes: rest })
      : `${hours}h ${rest}m`;
  return t ? t('providerUsage.resetsInMinutes', { minutes: rest }) : `${rest}m`;
}

function elapsedPercent(window: ProviderUsageWindow, now: number): number | null {
  if (!window.resetsAt) return null;
  const resetsAt = Date.parse(window.resetsAt);
  if (!Number.isFinite(resetsAt)) return null;
  const duration = window.windowMinutes * 60_000;
  return Math.min(100, Math.max(0, 100 - ((resetsAt - now) / duration) * 100));
}

function formatCreditDate(value: string | null, locale: string): string | null {
  if (!value) return null;
  return new Intl.DateTimeFormat(locale, {
    month: 'short',
    day: 'numeric',
  }).format(new Date(value));
}

function CircularQuota({
  entry,
  window,
}: {
  entry: ProviderSettingsEntry;
  window?: ProviderUsageWindow;
}) {
  const remaining = window ? remainingPercent(window) : 0;
  const circumference = 2 * Math.PI * 10;
  return (
    <span
      className={cn(
        'relative inline-flex size-6 items-center justify-center',
        quotaTone(remaining),
      )}
    >
      <svg className="absolute inset-0 size-6 -rotate-90" viewBox="0 0 24 24" aria-hidden="true">
        <circle
          cx="12"
          cy="12"
          r="10"
          fill="none"
          stroke="currentColor"
          strokeOpacity="0.18"
          strokeWidth="2"
        />
        {window ? (
          <circle
            cx="12"
            cy="12"
            r="10"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            strokeDasharray={circumference}
            strokeDashoffset={circumference * (1 - remaining / 100)}
          />
        ) : null}
      </svg>
      <ProviderIcon
        kind={entry.config.kind}
        displayName={entry.config.displayName}
        showTitle={false}
        className="size-3.5"
      />
    </span>
  );
}

function QuotaBar({ remaining, className }: { remaining: number; className?: string }) {
  return (
    <div className={cn('h-1.5 overflow-hidden rounded-full bg-state-selected', className)}>
      <div
        className={cn('h-full rounded-full bg-current', quotaTone(remaining))}
        style={{
          width: `${remaining}%`,
          color: remaining >= 20 ? AVAILABLE_QUOTA_COLOR : undefined,
        }}
      />
    </div>
  );
}

function UsageWindowRow({
  label,
  window,
  now,
}: {
  label: string;
  window: ProviderUsageWindow;
  now: number;
}) {
  const { t } = useTranslation();
  const remaining = remainingPercent(window);
  const countdown = formatCountdown(window.resetsAt, now, t);
  const elapsed = elapsedPercent(window, now);
  return (
    <div className="col-span-2 grid min-h-11 grid-cols-subgrid items-center gap-y-1 text-[length:var(--ui-font-size)] tabular-nums">
      <div className="col-span-2 flex flex-wrap items-baseline gap-x-2 gap-y-1">
        <span className="font-normal text-muted-foreground">{label}</span>
        {countdown ? (
          <span className="text-[length:calc(var(--ui-font-size)-2px)] text-muted-foreground">
            {countdown}
          </span>
        ) : null}
      </div>
      <div className="flex min-w-0 flex-col gap-1.5">
        <div
          role="meter"
          aria-label={label}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={remaining}
          aria-valuetext={t('providerUsage.remainingPercent', { percent: remaining })}
        >
          <QuotaBar remaining={remaining} />
        </div>
        {elapsed !== null ? (
          <div
            className="h-[3px] overflow-hidden rounded-full bg-state-selected"
            aria-hidden="true"
          >
            <div
              className="h-full rounded-full bg-muted-foreground/65"
              style={{ width: `${elapsed}%` }}
            />
          </div>
        ) : null}
      </div>
      <span className={cn('text-right font-normal whitespace-nowrap', quotaTone(remaining))}>
        {remaining}%
      </span>
    </div>
  );
}

function accountLabel(
  state: ProviderAccountState,
  accountId: ProviderAccountId | null,
  systemDefaultLabel: string,
  unavailableLabel: string,
): string {
  if (accountId === null)
    return state.systemDefault.email ? maskEmail(state.systemDefault.email) : systemDefaultLabel;
  const account = state.accounts.find((candidate) => candidate.accountId === accountId);
  return account ? maskEmail(account.email) : unavailableLabel;
}

function CodexResetCredits({
  snapshot,
  busy,
  now,
  onConsume,
}: {
  snapshot: ProviderAccountUsageSnapshot;
  busy: boolean;
  now: number;
  onConsume: () => Promise<void>;
}) {
  const { t, i18n } = useTranslation();
  const [confirmOpen, setConfirmOpen] = useState(false);
  const credits = snapshot.resetCredits;
  if (!credits || credits.availableCount <= 0) return null;
  const nextExpiry = formatCountdown(credits.nextExpiresAt, now);
  return (
    <div className="mt-3 border-t pt-3">
      <div className="rounded-md bg-sunken px-3 py-1">
        {credits.availableCredits.length > 0 ? (
          <div className="flex flex-col">
            {credits.availableCredits.map((credit, index) => {
              const expiresAt = formatCreditDate(credit.expiresAt, i18n.language);
              return (
                <div
                  key={`${credit.grantedAt ?? 'unknown'}:${credit.expiresAt ?? 'unknown'}:${index}`}
                  className="flex min-h-9 items-center justify-between gap-4 py-1.5"
                >
                  <span className="min-w-0 text-[length:var(--ui-font-size)] text-muted-foreground">
                    {t('providerUsage.resetCreditItem')}
                  </span>
                  <span className="shrink-0 text-right text-[length:var(--ui-font-size)] tabular-nums text-muted-foreground">
                    {expiresAt
                      ? t('providerUsage.resetCreditExpiresAt', { date: expiresAt })
                      : t('providerUsage.resetCreditDateUnavailable')}
                  </span>
                </div>
              );
            })}
          </div>
        ) : (
          <div className="flex min-h-9 items-center justify-between gap-4 py-1.5">
            <span className="min-w-0 text-[length:var(--ui-font-size)] text-muted-foreground tabular-nums">
              {t('providerUsage.resetCreditsAvailable', { count: credits.availableCount })}
            </span>
            <span className="shrink-0 text-right text-[length:var(--ui-font-size)] text-muted-foreground tabular-nums">
              {nextExpiry
                ? t('providerUsage.resetCreditNextExpiry', { duration: nextExpiry })
                : t('providerUsage.resetCreditDetailsUnavailable')}
            </span>
          </div>
        )}
      </div>
      <div className="flex justify-end pt-2">
        <Button
          size="sm"
          variant="default"
          className="font-normal"
          style={{ fontSize: 'var(--ui-font-size)' }}
          disabled={busy}
          onClick={() => setConfirmOpen(true)}
        >
          {busy ? (
            <HugeiconsIcon icon={Loading03Icon} className="animate-spin" aria-hidden="true" />
          ) : null}
          {busy ? t('providerUsage.resetCreditUsing') : t('providerUsage.resetCreditUse')}
        </Button>
      </div>
      <AlertDialog
        open={confirmOpen}
        onOpenChange={(open) => {
          if (!busy) setConfirmOpen(open);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('providerUsage.resetCreditConfirmTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('providerUsage.resetCreditConfirmDescription')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>{t('common.cancel')}</AlertDialogCancel>
            <Button
              disabled={busy}
              onClick={() => {
                void onConsume()
                  .then(() => setConfirmOpen(false))
                  .catch(() => undefined);
              }}
            >
              {busy ? (
                <HugeiconsIcon icon={Loading03Icon} className="animate-spin" aria-hidden="true" />
              ) : null}
              {busy ? t('providerUsage.resetCreditUsing') : t('providerUsage.resetCreditConfirm')}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

function ProviderUsagePanel({
  entry,
  state,
  snapshot,
  allUsage,
  now,
}: {
  entry: ProviderSettingsEntry;
  state: ProviderAccountState;
  snapshot?: ProviderAccountUsageSnapshot;
  allUsage: ProviderAccountUsageSnapshot[];
  now: number;
}) {
  const { t } = useTranslation();
  const { select, refresh, consumeResetCredit, actionIds } = useAppStore(
    useShallow((store) => ({
      select: store.selectProviderAccount,
      refresh: store.refreshProviderAccountUsage,
      consumeResetCredit: store.consumeCodexResetCredit,
      actionIds: store.providerAccountActionIds,
    })),
  );
  const activeId = state.activeAccountId;
  const selecting = actionIds.includes(`select:${state.providerInstanceId}`);
  const resetActionId = `reset-credit:${state.providerInstanceId}:${activeId ?? 'system'}`;
  const consumingReset = actionIds.includes(resetActionId);
  const refreshing = snapshot?.status === 'fetching';
  const unavailable =
    snapshot?.status === 'error' ||
    snapshot?.status === 'unavailable' ||
    (refreshing && Boolean(snapshot.error));
  const usage = visibleUsage(snapshot);
  const consume = async () => {
    if (!snapshot?.resetCredits) return;
    try {
      const result = await consumeResetCredit({
        providerInstanceId: state.providerInstanceId,
        accountId: activeId,
        offerRevision: snapshot.resetCredits.offerRevision,
      });
      if (result.status === 'rejected') {
        toast.warning(t(`providerUsage.resetCreditRejected.${result.reason}`));
        return;
      }
      const tone = result.outcome === 'reset' || result.outcome === 'alreadyRedeemed';
      const message = t(`providerUsage.resetCreditOutcome.${result.outcome}`);
      if (tone) toast.success(message);
      else toast.warning(message);
    } catch (reason) {
      toast.error(userErrorMessage(reason, 'providerUsage.resetCreditRequestFailed', t));
      throw reason;
    }
  };
  return (
    <section className="px-4 py-3" aria-busy={refreshing || selecting}>
      <div className="mb-1 flex min-h-7 items-center gap-2">
        <ProviderIcon
          kind={entry.config.kind}
          displayName={entry.config.displayName}
          showTitle={false}
          className="size-5"
        />
        <span className="min-w-0 flex-1 truncate font-semibold">{entry.config.displayName}</span>
        {usage?.resetCredits && usage.resetCredits.availableCount > 0 ? (
          <Badge
            variant="secondary"
            className="h-auto min-h-5 text-[length:var(--ui-font-size)] font-normal tabular-nums"
          >
            {t('providerUsage.resetCredits', { count: usage.resetCredits.availableCount })}
          </Badge>
        ) : null}
        {usage?.planType ? (
          <Badge variant="secondary" className="h-auto min-h-5 text-[length:var(--ui-font-size)]">
            {usage.planType}
          </Badge>
        ) : null}
      </div>
      <div className="mb-2 flex min-h-7 items-center justify-between gap-2 pl-7">
        <DropdownMenu modal={false}>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="xs"
              className="-ml-2 min-w-0 max-w-56 text-[length:var(--ui-font-size)]"
              disabled={selecting || consumingReset}
            >
              <span className="truncate">
                {accountLabel(
                  state,
                  activeId,
                  t('settings.providerAccounts.systemDefault'),
                  t('providerUsage.unavailable'),
                )}
              </span>
              <HugeiconsIcon icon={ArrowDown01Icon} className="size-3" aria-hidden="true" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-72">
            <DropdownMenuLabel className="text-[length:var(--ui-font-size)]">
              {t('providerUsage.account')}
            </DropdownMenuLabel>
            <DropdownMenuRadioGroup
              value={activeId ?? SYSTEM_ACCOUNT}
              onValueChange={(value) =>
                void select(
                  state.providerInstanceId,
                  value === SYSTEM_ACCOUNT ? null : (value as ProviderAccountId),
                )
              }
            >
              <AccountUsageItem
                value={SYSTEM_ACCOUNT}
                label={t('settings.providerAccounts.systemDefault')}
                detail={
                  state.systemDefault.email ? maskEmail(state.systemDefault.email) : undefined
                }
                snapshot={allUsage.find(
                  (item) =>
                    item.providerInstanceId === state.providerInstanceId && item.accountId === null,
                )}
              />
              {state.accounts.map((account) => (
                <AccountUsageItem
                  key={account.accountId}
                  value={account.accountId}
                  label={maskEmail(account.email)}
                  detail={account.workspaceName ?? account.organizationName ?? undefined}
                  snapshot={allUsage.find(
                    (item) =>
                      item.providerInstanceId === state.providerInstanceId &&
                      item.accountId === account.accountId,
                  )}
                />
              ))}
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>
        <Button
          variant="ghost"
          size="icon-xs"
          disabled={refreshing || consumingReset}
          aria-label={t('providerUsage.refreshProvider', { provider: entry.config.displayName })}
          onClick={() =>
            void refresh({
              providerInstanceId: state.providerInstanceId,
              accountId: activeId,
            }).catch(() => toast.error(t('providerUsage.refreshFailed')))
          }
        >
          <HugeiconsIcon
            icon={refreshing ? Loading03Icon : Refresh01Icon}
            className={cn(refreshing && 'animate-spin')}
          />
        </Button>
      </div>
      <div className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-2">
        {usage?.session ? (
          <UsageWindowRow
            label={t('providerUsage.sessionLimit')}
            window={usage.session}
            now={now}
          />
        ) : null}
        {usage?.weekly ? (
          <UsageWindowRow label={t('providerUsage.weeklyLimit')} window={usage.weekly} now={now} />
        ) : null}
        {refreshing && !unavailable && !usage?.session && !usage?.weekly ? (
          <div className="col-span-2 flex flex-col gap-2" aria-hidden="true">
            <Skeleton className="h-11 w-full" />
            <Skeleton className="h-11 w-full" />
          </div>
        ) : null}
      </div>
      {entry.config.kind === 'codex' && usage ? (
        <CodexResetCredits snapshot={usage} busy={consumingReset} now={now} onConsume={consume} />
      ) : null}
      {unavailable ? (
        <p className="mt-2 text-[length:var(--ui-font-size)] text-muted-foreground">
          {t('providerUsage.unavailable')}
        </p>
      ) : null}
    </section>
  );
}

function AccountUsageItem({
  value,
  label,
  detail,
  snapshot,
}: {
  value: string;
  label: string;
  detail?: string;
  snapshot?: ProviderAccountUsageSnapshot;
}) {
  const tightest = tightestWindow(snapshot);
  return (
    <DropdownMenuRadioItem value={value}>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate">{label}</span>
        {detail ? <span className="truncate text-muted-foreground">{detail}</span> : null}
      </span>
      {tightest ? (
        <span className={cn('ml-3 tabular-nums', quotaTone(remainingPercent(tightest)))}>
          {remainingPercent(tightest)}%
        </span>
      ) : snapshot?.status === 'fetching' ? (
        <HugeiconsIcon icon={Loading03Icon} className="ml-3 size-3 animate-spin" />
      ) : null}
    </DropdownMenuRadioItem>
  );
}

/** Shows active Provider quotas in the Bottom Bar and all account details in a vertical Popover. */
export function ProviderAccountUsageStatus() {
  const { t } = useTranslation();
  const { entries, states, usage, refresh } = useAppStore(
    useShallow((state) => ({
      entries: state.providerEntries,
      states: state.providerAccountStates,
      usage: state.providerAccountUsage,
      refresh: state.refreshProviderAccountUsage,
    })),
  );
  const [open, setOpen] = useState(false);
  const [now, setNow] = useState(Date.now());
  const lastAllRefresh = useRef(0);
  const panelRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 60_000);
    return () => window.clearInterval(timer);
  }, []);
  const supported = useMemo(
    () =>
      entries
        .filter(
          ({ config }) => config.enabled && (config.kind === 'codex' || config.kind === 'claude'),
        )
        .flatMap((entry) => {
          const state = states.find(
            (candidate) => candidate.providerInstanceId === entry.config.instanceId,
          );
          if (!state) return [];
          const snapshot = usage.find(
            (candidate) =>
              candidate.providerInstanceId === entry.config.instanceId &&
              candidate.accountId === state.activeAccountId,
          );
          return [{ entry, state, snapshot }];
        }),
    [entries, states, usage],
  );
  if (supported.length === 0) return null;
  const refreshing = supported.some(({ snapshot }) => snapshot?.status === 'fetching');
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (next && Date.now() - lastAllRefresh.current >= ALL_USAGE_CACHE_MS) {
          lastAllRefresh.current = Date.now();
          void refresh({ allAccounts: true }).catch(() =>
            toast.error(t('providerUsage.refreshFailed')),
          );
        }
      }}
    >
      <PopoverTrigger asChild>
        <button
          type="button"
          className="mr-auto flex h-full min-w-0 select-none items-center gap-3 rounded px-2 text-[length:var(--ui-font-size)] hover:bg-state-hover focus-visible:outline-none focus-visible:ring-(length:--focus-ring-width) focus-visible:ring-ring/70"
          aria-label={t('providerUsage.title')}
        >
          {supported.map(({ entry, snapshot }) => {
            const tightest = tightestWindow(snapshot);
            const visible = visibleUsage(snapshot);
            const windows = [visible?.session, visible?.weekly].filter(
              (window): window is ProviderUsageWindow => Boolean(window),
            );
            return (
              <span
                key={entry.config.instanceId}
                className="inline-flex min-w-0 items-center gap-1.5"
              >
                <span className="md:hidden">
                  {tightest ? (
                    <CircularQuota entry={entry} window={tightest} />
                  ) : (
                    <ProviderIcon
                      kind={entry.config.kind}
                      displayName={entry.config.displayName}
                      showTitle={false}
                      className="size-4"
                    />
                  )}
                </span>
                <ProviderIcon
                  kind={entry.config.kind}
                  displayName={entry.config.displayName}
                  showTitle={false}
                  className="hidden size-4 md:inline-flex"
                />
                {tightest ? (
                  <>
                    <QuotaBar
                      remaining={remainingPercent(tightest)}
                      className="hidden w-12 lg:block"
                    />
                    <span
                      className={cn(
                        'hidden whitespace-nowrap tabular-nums md:inline lg:hidden',
                        quotaTone(remainingPercent(tightest)),
                      )}
                    >
                      {t('providerUsage.remaining')} {remainingPercent(tightest)}%
                    </span>
                    <span className="hidden items-center gap-1.5 lg:inline-flex">
                      {windows.map((window, index) => (
                        <span key={window.windowMinutes} className="contents">
                          {index > 0 ? <span className="text-muted-foreground">·</span> : null}
                          <span
                            className={cn(
                              'whitespace-nowrap tabular-nums',
                              quotaTone(remainingPercent(window)),
                            )}
                          >
                            {t('providerUsage.remaining')} {remainingPercent(window)}%
                            {formatCountdown(window.resetsAt, now)
                              ? ` ${formatCountdown(window.resetsAt, now)}`
                              : ''}
                          </span>
                        </span>
                      ))}
                    </span>
                  </>
                ) : null}
              </span>
            );
          })}
        </button>
      </PopoverTrigger>
      <PopoverContent
        ref={panelRef}
        tabIndex={-1}
        aria-label={t('providerUsage.title')}
        onOpenAutoFocus={(event) => {
          // Focus the panel instead of opening the first button's tooltip on every visit.
          event.preventDefault();
          panelRef.current?.focus({ preventScroll: true });
        }}
        side="top"
        align="start"
        sideOffset={8}
        className="w-[min(28rem,calc(100vw-1rem))] gap-0 p-0 text-[length:var(--ui-font-size)]"
      >
        <div className="flex h-11 shrink-0 items-center justify-between border-b px-4">
          <span className="font-medium">{t('providerUsage.title')}</span>
          <Tooltip delayDuration={500}>
            <TooltipTrigger asChild>
              <Button
                variant="ghost"
                size="icon-xs"
                disabled={refreshing}
                aria-label={t('providerUsage.refreshAll')}
                onClick={() => {
                  lastAllRefresh.current = Date.now();
                  void refresh({ allAccounts: true }).catch(() =>
                    toast.error(t('providerUsage.refreshFailed')),
                  );
                }}
              >
                <HugeiconsIcon
                  icon={refreshing ? Loading03Icon : Refresh01Icon}
                  className={cn(refreshing && 'animate-spin')}
                />
              </Button>
            </TooltipTrigger>
            <TooltipContent side="top" className="text-[length:var(--ui-font-size)]">
              {t('providerUsage.refreshAll')}
            </TooltipContent>
          </Tooltip>
        </div>
        <div className="flex max-h-[min(34rem,calc(100vh-7rem))] flex-col divide-y overflow-y-auto overscroll-contain [scrollbar-gutter:stable]">
          {supported.map(({ entry, state, snapshot }) => (
            <ProviderUsagePanel
              key={entry.config.instanceId}
              entry={entry}
              state={state}
              snapshot={snapshot}
              allUsage={usage}
              now={now}
            />
          ))}
        </div>
      </PopoverContent>
    </Popover>
  );
}
