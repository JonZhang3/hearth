import {
  Add01Icon,
  CheckmarkCircle02Icon,
  Delete01Icon,
  Loading03Icon,
  Refresh01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type {
  ProviderAccountId,
  ProviderAccountState,
  ProviderInstanceId,
  ProviderManagedAccountSummary,
} from '@hearth/contracts';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@hearth/ui/components/alert-dialog';
import { Badge } from '@hearth/ui/components/badge';
import { Button } from '@hearth/ui/components/button';
import { toast } from '@hearth/ui/components/sonner';
import { cn } from '@hearth/ui/lib/utils';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { useAppStore } from '../../store/app-store';
import { ProviderIcon } from '../providers/provider-icons';
import { RedactedSensitiveText } from './redacted-sensitive-text';

/** Renders managed accounts while keeping all credentials inside Runtime. */
export function ProviderAccountsSectionContent() {
  const { t, i18n } = useTranslation();
  const { entries, states, actionIds, add, cancelAdd, reauthenticate, select, remove } =
    useAppStore(
      useShallow((state) => ({
        entries: state.providerEntries,
        states: state.providerAccountStates,
        actionIds: state.providerAccountActionIds,
        add: state.addProviderAccount,
        cancelAdd: state.cancelProviderAccountLogin,
        reauthenticate: state.reauthenticateProviderAccount,
        select: state.selectProviderAccount,
        remove: state.removeProviderAccount,
      })),
    );
  const selectAccount = (instanceId: ProviderInstanceId, accountId: ProviderAccountId | null) =>
    void select(instanceId, accountId)
      .then(() => toast.success(t('settings.providerAccounts.switched')))
      .catch(() => undefined);
  const supportedEntries = entries.filter(
    ({ config }) => config.kind === 'codex' || config.kind === 'claude',
  );

  return (
    <div className="divide-y">
      <p className="px-5 py-4 text-muted-foreground">
        {t('settings.providerAccounts.description')}
      </p>
      {supportedEntries.map((entry) => {
        const state = states.find(
          ({ providerInstanceId }) => providerInstanceId === entry.config.instanceId,
        );
        if (!state) return null;
        const adding = actionIds.includes(`add:${entry.config.instanceId}`);
        return (
          <div className="flex flex-col gap-3 p-5" key={entry.config.instanceId}>
            <div className="flex items-center justify-between gap-4">
              <div className="flex min-w-0 items-center gap-3">
                <ProviderIcon
                  kind={entry.config.kind}
                  displayName={entry.config.displayName}
                  className="size-5 shrink-0"
                />
                <div className="min-w-0">
                  <div className="truncate font-medium">{entry.config.displayName}</div>
                  <div className="text-muted-foreground tabular-nums">
                    {t('settings.providerAccounts.accountCount', {
                      count: state.accounts.length,
                    })}
                  </div>
                </div>
              </div>
              <div className="flex items-center gap-2">
                {adding ? (
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => void cancelAdd(entry.config.instanceId)}
                  >
                    {t('common.cancel')}
                  </Button>
                ) : null}
                <Button
                  variant="outline"
                  size="sm"
                  disabled={adding}
                  onClick={() =>
                    void add(entry.config.instanceId)
                      .then((status) => {
                        if (status === 'completed')
                          toast.success(t('settings.providerAccounts.added'));
                        if (status === 'timed_out')
                          toast.error(t('settings.providerAccounts.loginTimedOut'));
                      })
                      .catch(() => undefined)
                  }
                >
                  <HugeiconsIcon
                    icon={adding ? Loading03Icon : Add01Icon}
                    className={cn(adding && 'animate-spin')}
                    data-icon="inline-start"
                    aria-hidden="true"
                  />
                  {t('settings.providerAccounts.add')}
                </Button>
              </div>
            </div>

            <AccountRow
              label={t('settings.providerAccounts.systemDefault')}
              detail={
                state.systemDefault.email ? (
                  <RedactedSensitiveText
                    value={state.systemDefault.email}
                    revealLabel={t('settings.providerStatus.revealAccount')}
                    hideLabel={t('settings.providerStatus.hideAccount')}
                  />
                ) : (
                  (state.systemDefault.label ?? t('settings.providerAccounts.unknownStatus'))
                )
              }
              active={state.activeAccountId === null}
              busy={actionIds.includes(`select:${entry.config.instanceId}`)}
              onSelect={() => selectAccount(entry.config.instanceId, null)}
            />
            {state.accounts.map((account) => (
              <ManagedAccountRow
                key={account.accountId}
                account={account}
                state={state}
                locale={i18n.resolvedLanguage}
                actionIds={actionIds}
                onSelect={() => selectAccount(entry.config.instanceId, account.accountId)}
                onReauthenticate={() =>
                  void reauthenticate(entry.config.instanceId, account.accountId)
                    .then((status) => {
                      if (status === 'timed_out')
                        toast.error(t('settings.providerAccounts.loginTimedOut'));
                    })
                    .catch(() => undefined)
                }
                onRemove={() =>
                  void remove(entry.config.instanceId, account.accountId).catch(() => undefined)
                }
              />
            ))}
          </div>
        );
      })}
    </div>
  );
}

function ManagedAccountRow({
  account,
  state,
  locale,
  actionIds,
  onSelect,
  onReauthenticate,
  onRemove,
}: {
  account: ProviderManagedAccountSummary;
  state: ProviderAccountState;
  locale?: string;
  actionIds: string[];
  onSelect(): void;
  onReauthenticate(): void;
  onRemove(): void;
}) {
  const { t } = useTranslation();
  const active = state.activeAccountId === account.accountId;
  const selecting = actionIds.includes(`select:${account.providerInstanceId}`);
  const reauthenticating = actionIds.includes(`reauth:${account.accountId}`);
  const removing = actionIds.includes(`remove:${account.accountId}`);
  const organization = account.workspaceName ?? account.organizationName;
  const detail = [
    organization,
    t('settings.providerAccounts.lastAuthenticated', {
      time: new Date(account.lastAuthenticatedAt).toLocaleString(locale),
    }),
  ]
    .filter(Boolean)
    .join(' · ');

  return (
    <div className="flex items-center justify-between gap-4 rounded-lg border px-3 py-2.5">
      <div className="min-w-0">
        <div className="flex items-center gap-2">
          <RedactedSensitiveText
            value={account.email}
            revealLabel={t('settings.providerStatus.revealAccount')}
            hideLabel={t('settings.providerStatus.hideAccount')}
          />
          {active ? (
            <Badge variant="secondary" className="font-normal">
              <HugeiconsIcon
                icon={CheckmarkCircle02Icon}
                data-icon="inline-start"
                aria-hidden="true"
              />
              {t('settings.providerAccounts.active')}
            </Badge>
          ) : null}
        </div>
        <div className="truncate text-muted-foreground">{detail}</div>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        {!active ? (
          <Button variant="ghost" size="sm" disabled={selecting || removing} onClick={onSelect}>
            {t('settings.providerAccounts.use')}
          </Button>
        ) : null}
        <Button
          variant="ghost"
          size="icon-sm"
          disabled={reauthenticating || removing}
          aria-label={t('settings.providerAccounts.reauthenticate')}
          onClick={onReauthenticate}
        >
          <HugeiconsIcon
            icon={reauthenticating ? Loading03Icon : Refresh01Icon}
            className={cn(reauthenticating && 'animate-spin')}
            aria-hidden="true"
          />
        </Button>
        <AlertDialog>
          <AlertDialogTrigger asChild>
            <Button
              variant="ghost"
              size="icon-sm"
              disabled={removing}
              aria-label={t('settings.providerAccounts.remove')}
            >
              <HugeiconsIcon icon={Delete01Icon} aria-hidden="true" />
            </Button>
          </AlertDialogTrigger>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>{t('settings.providerAccounts.removeTitle')}</AlertDialogTitle>
              <AlertDialogDescription>
                {t(
                  account.provider === 'codex'
                    ? 'settings.providerAccounts.removeCodexDescription'
                    : 'settings.providerAccounts.removeDescription',
                  { email: account.email },
                )}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
              <AlertDialogAction onClick={onRemove}>
                {t('settings.providerAccounts.remove')}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </div>
    </div>
  );
}

function AccountRow({
  label,
  detail,
  active,
  busy,
  onSelect,
}: {
  label: string;
  detail: ReactNode;
  active: boolean;
  busy: boolean;
  onSelect(): void;
}) {
  const { t } = useTranslation();
  return (
    <div className="flex items-center justify-between gap-4 rounded-lg border px-3 py-2.5">
      <div className="min-w-0">
        <div className="flex items-center gap-2">
          <span className="font-medium">{label}</span>
          {active ? (
            <Badge variant="secondary" className="font-normal">
              <HugeiconsIcon
                icon={CheckmarkCircle02Icon}
                data-icon="inline-start"
                aria-hidden="true"
              />
              {t('settings.providerAccounts.active')}
            </Badge>
          ) : null}
        </div>
        <div className="flex min-w-0 text-muted-foreground">{detail}</div>
      </div>
      {!active ? (
        <Button variant="ghost" size="sm" disabled={busy} onClick={onSelect}>
          {t('settings.providerAccounts.use')}
        </Button>
      ) : null}
    </div>
  );
}
