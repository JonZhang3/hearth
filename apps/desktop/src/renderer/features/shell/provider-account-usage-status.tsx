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
import { toast } from '@hearth/ui/components/sonner';
import { cn } from '@hearth/ui/lib/utils';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { useAppStore } from '../../store/app-store';
import { ProviderIcon } from '../providers/provider-icons';

const SYSTEM_ACCOUNT = 'system-default';
const ALL_USAGE_CACHE_MS = 15 * 60_000;

function remainingPercent(window: ProviderUsageWindow): number {
  return Math.round(Math.min(100, Math.max(0, 100 - window.usedPercent)));
}

function tightestWindow(snapshot: ProviderAccountUsageSnapshot | undefined) {
  return [snapshot?.session, snapshot?.weekly]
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

function formatCountdown(resetsAt: string | null, now: number): string | null {
  if (!resetsAt) return null;
  const remaining = Math.max(0, Date.parse(resetsAt) - now);
  const minutes = Math.ceil(remaining / 60_000);
  if (minutes <= 0) return null;
  const days = Math.floor(minutes / 1_440);
  const hours = Math.floor((minutes % 1_440) / 60);
  const rest = minutes % 60;
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${rest}m`;
  return `${rest}m`;
}

function elapsedPercent(window: ProviderUsageWindow, now: number): number | null {
  if (!window.resetsAt) return null;
  const end = Date.parse(window.resetsAt);
  const start = end - window.windowMinutes * 60_000;
  return Math.min(100, Math.max(0, ((now - start) / (end - start)) * 100));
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
    <div className={cn('h-1.5 overflow-hidden rounded-full bg-muted', className)}>
      <div
        className={cn(
          'h-full rounded-full bg-current transition-[width] duration-200',
          quotaTone(remaining),
        )}
        style={{ width: `${remaining}%` }}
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
  const remaining = remainingPercent(window);
  const elapsed = elapsedPercent(window, now);
  const countdown = formatCountdown(window.resetsAt, now);
  return (
    <div className="grid grid-cols-[2.5rem_minmax(0,1fr)_auto] items-center gap-3">
      <span className="font-medium tabular-nums text-muted-foreground">{label}</span>
      <div className="flex min-w-0 flex-col gap-1">
        <QuotaBar remaining={remaining} />
        {elapsed !== null ? (
          <div className="h-1 overflow-hidden rounded-full bg-muted">
            <div
              className="h-full rounded-full bg-muted-foreground/50"
              style={{ width: `${elapsed}%` }}
            />
          </div>
        ) : null}
      </div>
      <span className={cn('min-w-12 text-right font-semibold tabular-nums', quotaTone(remaining))}>
        {remaining}%
        {countdown ? (
          <span className="ml-1 hidden text-xs font-normal text-muted-foreground sm:inline">
            {countdown}
          </span>
        ) : null}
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
    <div className="mt-3 rounded-md bg-muted/40 px-3">
      {credits.availableCredits.length > 0 ? (
        <div className="divide-y">
          {credits.availableCredits.map((credit, index) => {
            const expiresAt = formatCreditDate(credit.expiresAt, i18n.language);
            return (
              <div
                key={`${credit.grantedAt ?? 'unknown'}:${credit.expiresAt ?? 'unknown'}:${index}`}
                className="flex min-h-12 items-center justify-between gap-4 py-3"
              >
                <span className="min-w-0 font-semibold">{t('providerUsage.resetCreditItem')}</span>
                <span className="shrink-0 text-right text-xs tabular-nums text-muted-foreground">
                  {expiresAt
                    ? t('providerUsage.resetCreditExpiresAt', { date: expiresAt })
                    : t('providerUsage.resetCreditDateUnavailable')}
                </span>
              </div>
            );
          })}
        </div>
      ) : (
        <div className="flex min-h-12 items-center justify-between gap-4 py-3">
          <span className="min-w-0 font-semibold">
            {t('providerUsage.resetCreditsAvailable', { count: credits.availableCount })}
          </span>
          <span className="shrink-0 text-right text-xs text-muted-foreground">
            {nextExpiry
              ? t('providerUsage.resetCreditNextExpiry', { duration: nextExpiry })
              : t('providerUsage.resetCreditDetailsUnavailable')}
          </span>
        </div>
      )}
      <div className="flex justify-end border-t py-3">
        <Button size="sm" variant="secondary" disabled={busy} onClick={() => setConfirmOpen(true)}>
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
    <section className="rounded-lg border bg-card/40 p-3">
      <div className="mb-3 flex items-center gap-2">
        <ProviderIcon
          kind={entry.config.kind}
          displayName={entry.config.displayName}
          showTitle={false}
          className="size-5"
        />
        <span className="min-w-0 flex-1 truncate font-semibold">{entry.config.displayName}</span>
        {snapshot?.resetCredits && snapshot.resetCredits.availableCount > 0 ? (
          <Badge variant="secondary">
            {t('providerUsage.resetCredits', { count: snapshot.resetCredits.availableCount })}
          </Badge>
        ) : null}
        {snapshot?.planType ? <Badge variant="secondary">{snapshot.planType}</Badge> : null}
      </div>
      <div className="mb-3 flex items-center justify-between gap-2">
        <DropdownMenu modal={false}>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="xs"
              className="min-w-0 max-w-56 px-1.5"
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
            <DropdownMenuLabel>{t('providerUsage.account')}</DropdownMenuLabel>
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
      <div className="flex flex-col gap-2.5">
        {snapshot?.session ? (
          <UsageWindowRow label="5h" window={snapshot.session} now={now} />
        ) : null}
        {snapshot?.weekly ? <UsageWindowRow label="7d" window={snapshot.weekly} now={now} /> : null}
      </div>
      {entry.config.kind === 'codex' && snapshot ? (
        <CodexResetCredits
          snapshot={snapshot}
          busy={consumingReset}
          now={now}
          onConsume={consume}
        />
      ) : null}
      {snapshot?.status === 'error' || snapshot?.status === 'unavailable' ? (
        <p className="mt-2 text-xs text-muted-foreground">{t('providerUsage.unavailable')}</p>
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
          className="mr-auto flex h-full min-w-0 select-none items-center gap-3 rounded px-2 text-xs hover:bg-accent/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          aria-label={t('providerUsage.title')}
        >
          {supported.map(({ entry, snapshot }) => {
            const tightest = tightestWindow(snapshot);
            const windows = [snapshot?.session, snapshot?.weekly].filter(
              (window): window is ProviderUsageWindow => Boolean(window),
            );
            return (
              <span
                key={entry.config.instanceId}
                className="inline-flex min-w-0 items-center gap-1.5"
              >
                <span className="md:hidden">
                  <CircularQuota entry={entry} window={tightest} />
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
                ) : (
                  <span className="hidden text-muted-foreground md:inline">--</span>
                )}
              </span>
            );
          })}
          {refreshing ? (
            <HugeiconsIcon
              icon={Loading03Icon}
              className="size-3 animate-spin text-muted-foreground"
              aria-hidden="true"
            />
          ) : null}
        </button>
      </PopoverTrigger>
      <PopoverContent
        side="top"
        align="start"
        sideOffset={8}
        className="w-[min(28rem,calc(100vw-1rem))] gap-2 p-2"
      >
        <div className="flex items-center justify-between px-1 py-0.5">
          <span className="font-medium">{t('providerUsage.title')}</span>
          <Tooltip>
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
            <TooltipContent side="top">{t('providerUsage.refreshAll')}</TooltipContent>
          </Tooltip>
        </div>
        <div className="flex max-h-[min(34rem,calc(100vh-4rem))] flex-col gap-2 overflow-y-auto">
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
