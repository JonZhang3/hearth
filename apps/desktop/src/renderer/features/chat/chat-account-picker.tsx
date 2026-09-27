import { ArrowDown01Icon, UserCircleIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { ProviderAccountId, ProviderAccountState } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@hearth/ui/components/dropdown-menu';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { useTranslation } from 'react-i18next';

const SYSTEM_DEFAULT_VALUE = 'system-default';

/** Masks the local part so the composer never shows a full address during screen sharing. */
function maskEmail(email: string): string {
  const [local = '', domain = ''] = email.split('@');
  return `${local.slice(0, 2)}•••@${domain}`;
}

/**
 * Chooses the Provider account for one conversation. Unstarted conversations follow the active
 * account until the user picks one; started conversations stay pinned to their session's account.
 */
export function ChatAccountPicker({
  state,
  value,
  locked,
  accountMissing,
  disabled,
  onSelect,
}: {
  state?: ProviderAccountState;
  value?: ProviderAccountId | null;
  locked: boolean;
  accountMissing: boolean;
  disabled: boolean;
  onSelect(accountId: ProviderAccountId | null): void;
}) {
  const { t } = useTranslation();
  if (!state || (state.accounts.length === 0 && !accountMissing)) return null;

  // Conversations started before accounts existed always used the system default.
  const effective = value !== undefined ? value : locked ? null : state.activeAccountId;
  const account = effective
    ? state.accounts.find(({ accountId }) => accountId === effective)
    : undefined;
  const label =
    effective === null
      ? state.systemDefault.email
        ? maskEmail(state.systemDefault.email)
        : t('settings.providerAccounts.systemDefault')
      : account
        ? maskEmail(account.email)
        : t('chatComposer.accountUnavailable');
  const selectable = !locked || accountMissing;

  const trigger = (
    <Button
      variant="ghost"
      size="sm"
      className="max-w-44 min-w-0 gap-1 px-2 text-muted-foreground"
      disabled={disabled || !selectable}
      aria-label={t('chatComposer.account')}
    >
      <HugeiconsIcon icon={UserCircleIcon} className="size-4 shrink-0" aria-hidden="true" />
      <span className="truncate">{label}</span>
      {selectable ? (
        <HugeiconsIcon icon={ArrowDown01Icon} className="size-3 shrink-0" aria-hidden="true" />
      ) : null}
    </Button>
  );

  if (!selectable)
    return (
      <Tooltip>
        <TooltipTrigger asChild>
          <span className="inline-flex min-w-0">{trigger}</span>
        </TooltipTrigger>
        <TooltipContent side="top">{t('chatComposer.accountLocked')}</TooltipContent>
      </Tooltip>
    );

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{trigger}</DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-72">
        <DropdownMenuLabel>{t('chatComposer.account')}</DropdownMenuLabel>
        <DropdownMenuRadioGroup
          value={effective ?? SYSTEM_DEFAULT_VALUE}
          onValueChange={(next) =>
            onSelect(next === SYSTEM_DEFAULT_VALUE ? null : (next as ProviderAccountId))
          }
        >
          <DropdownMenuRadioItem value={SYSTEM_DEFAULT_VALUE}>
            <span className="flex min-w-0 flex-col">
              <span className="truncate">{t('settings.providerAccounts.systemDefault')}</span>
              {state.systemDefault.email ? (
                <span className="truncate text-muted-foreground">
                  {maskEmail(state.systemDefault.email)}
                </span>
              ) : null}
            </span>
          </DropdownMenuRadioItem>
          {state.accounts.map((candidate) => (
            <DropdownMenuRadioItem key={candidate.accountId} value={candidate.accountId}>
              <span className="flex min-w-0 flex-col">
                <span className="truncate">{maskEmail(candidate.email)}</span>
                {candidate.authStatus !== 'authenticated' ? (
                  <span className="truncate text-muted-foreground">
                    {t('chatComposer.accountNeedsSignIn')}
                  </span>
                ) : candidate.workspaceName || candidate.organizationName ? (
                  <span className="truncate text-muted-foreground">
                    {candidate.workspaceName ?? candidate.organizationName}
                  </span>
                ) : null}
              </span>
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
