import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { GitHubResult } from '@hearth/contracts';
import githubLight from '../../assets/brands/github-light.svg';
import githubDark from '../../assets/brands/github-dark.svg';
import { cn } from '@hearth/ui/lib/utils';
import {
  Breadcrumb,
  BreadcrumbList,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbSeparator,
  BreadcrumbPage,
} from '@hearth/ui/components/breadcrumb';
import { Button } from '@hearth/ui/components/button';
import { HugeiconsIcon } from '@hugeicons/react';
import { Add01Icon, MoreHorizontalIcon } from '@hugeicons/core-free-icons';
import { Avatar, AvatarImage, AvatarFallback } from '@hearth/ui/components/avatar';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from '@hearth/ui/components/dialog';
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
} from '@hearth/ui/components/dropdown-menu';
import { Tooltip, TooltipTrigger, TooltipContent } from '@hearth/ui/components/tooltip';
import { Spinner } from '@hearth/ui/components/spinner';
import { github, githubError, useGitHubState } from './github-state';

/** Native integration controls are separate from bundled Skill execution policy. */
export function GitHubConnection({
  details = false,
  onDetailsChange = () => {},
}: {
  details?: boolean;
  onDetailsChange?: (open: boolean) => void;
}) {
  const { t, i18n } = useTranslation();
  const connection = useGitHubState((s) => s.connection);
  const [authorization, setAuthorization] = useState<GitHubResult['authorization']>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [authOpen, setAuthOpen] = useState(false);
  useEffect(() => {
    void github({ action: 'status' }).catch((e) => setError(githubError(e)));
  }, []);
  useEffect(() => {
    if (details && connection?.login && connection.enabled)
      void github({ action: 'profile' }).catch((e) => setError(githubError(e)));
  }, [details, connection?.login, connection?.enabled]);
  useEffect(() => {
    if (!authorization) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const result = await github({ action: 'poll', sessionId: authorization.sessionId });
        if (!active) return;
        if (result.pending) timer = setTimeout(poll, authorization.interval);
        else {
          setAuthorization(undefined);
          setAuthOpen(false);
          onDetailsChange(true);
        }
      } catch (e) {
        if (active) {
          setError(githubError(e));
          setAuthorization(undefined);
        }
      }
    };
    timer = setTimeout(poll, authorization.interval);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [authorization, onDetailsChange]);
  const run = async (action: 'authorize' | 'disconnect' | 'cancel') => {
    setBusy(true);
    setError('');
    try {
      const result = await github({ action });
      setAuthorization(result.authorization);
      if (action === 'cancel') setAuthOpen(false);
    } catch (e) {
      setError(githubError(e));
    } finally {
      setBusy(false);
    }
  };
  const website =
    connection?.installationUrl?.replace(/\/installations\/new$/, '') ?? 'https://github.com/';
  const installed = Boolean(connection?.login);
  const authorize = () => {
    setAuthOpen(true);
    void run('authorize');
  };
  const uninstall = async () => {
    setBusy(true);
    setError('');
    try {
      await github({ action: 'disconnect' });
      await github({ action: 'enable', enabled: false });
      setAuthorization(undefined);
      setAuthOpen(false);
      onDetailsChange(false);
    } catch (e) {
      setError(githubError(e));
    } finally {
      setBusy(false);
    }
  };
  const logo = (
    <span className="flex size-12 shrink-0 items-center justify-center rounded-xl bg-panel ring-1 ring-edge">
      <img src={githubLight} alt="" draggable={false} className="size-8 dark:hidden" />
      <img src={githubDark} alt="" draggable={false} className="hidden size-8 dark:block" />
    </span>
  );
  const installButton = (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          aria-label={t('github.install')}
          disabled={!connection?.configured || busy}
          onClick={authorize}
        >
          {busy ? <Spinner /> : <HugeiconsIcon icon={Add01Icon} />}
        </Button>
      </TooltipTrigger>
      <TooltipContent>
        {t(connection?.configured ? 'github.install' : 'github.notConfigured')}
      </TooltipContent>
    </Tooltip>
  );
  return (
    <section
      id="plugins-github"
      tabIndex={-1}
      className={cn(
        'flex min-w-0 flex-col gap-6 outline-none',
        details && 'mx-auto w-full max-w-3xl',
      )}
      aria-label="GitHub"
    >
      {details ? (
        <Breadcrumb aria-label={t('github.backToPlugins')}>
          <BreadcrumbList>
            <BreadcrumbItem>
              <BreadcrumbLink asChild>
                <button
                  type="button"
                  className="focus-ring cursor-pointer rounded-lg"
                  aria-label={t('github.backToPlugins')}
                  onClick={() => onDetailsChange(false)}
                >
                  {t('settings.sections.plugins')}
                </button>
              </BreadcrumbLink>
            </BreadcrumbItem>
            <BreadcrumbSeparator />
            <BreadcrumbItem>
              <BreadcrumbPage>GitHub</BreadcrumbPage>
            </BreadcrumbItem>
          </BreadcrumbList>
        </Breadcrumb>
      ) : null}
      <div
        className={cn(
          'flex min-w-0 items-center gap-3.5 rounded-lg py-3',
          !details &&
            '-mx-3 px-3 transition-colors duration-150 ease-standard hover:bg-state-hover focus-within:bg-state-hover',
        )}
      >
        {details ? (
          <>
            {logo}
            <div className="min-w-0 flex-1">
              <h2 className="text-[length:calc(var(--ui-font-size)*1.25)] font-semibold">GitHub</h2>
              <p className="mt-1 text-muted-foreground">{t('github.description')}</p>
            </div>
          </>
        ) : (
          <button
            type="button"
            className="focus-ring flex min-w-0 flex-1 cursor-pointer items-center gap-3.5 rounded-lg text-left"
            aria-label={t('settings.plugins.detailsFor', { name: 'GitHub' })}
            onClick={() => onDetailsChange(true)}
          >
            {logo}
            <span className="min-w-0 flex-1">
              <span className="block font-medium">GitHub</span>
              <span className="mt-1 block text-muted-foreground">{t('github.pluginSummary')}</span>
            </span>
          </button>
        )}
        {!connection ? (
          <Spinner />
        ) : !details ? (
          installed ? (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon" aria-label={t('github.more')} disabled={busy}>
                  <HugeiconsIcon icon={MoreHorizontalIcon} />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuGroup>
                  <DropdownMenuItem onSelect={() => onDetailsChange(true)}>
                    {t('github.details')}
                  </DropdownMenuItem>
                  <DropdownMenuItem variant="destructive" onSelect={() => void uninstall()}>
                    {t('github.uninstall')}
                  </DropdownMenuItem>
                </DropdownMenuGroup>
              </DropdownMenuContent>
            </DropdownMenu>
          ) : (
            installButton
          )
        ) : null}
      </div>
      {details ? (
        <>
          <section className="flex flex-col gap-3" aria-label={t('github.connectedAccounts')}>
            <h3 className="font-medium">{t('github.connectedAccounts')}</h3>
            <div className="overflow-hidden rounded-card border border-edge bg-well">
              <div className="flex items-center gap-3 px-4 py-3">
                {installed ? (
                  <>
                    <Avatar size="lg">
                      {connection?.avatarUrl ? (
                        <AvatarImage
                          src={connection.avatarUrl}
                          alt=""
                          referrerPolicy="no-referrer"
                        />
                      ) : null}
                      <AvatarFallback>
                        {connection!.login!.slice(0, 2).toUpperCase()}
                      </AvatarFallback>
                    </Avatar>
                    <div className="min-w-0 flex-1">
                      <p className="truncate font-medium">
                        {connection!.email ?? `@${connection!.login}`}
                      </p>
                      {connection!.email ? (
                        <p className="mt-0.5 truncate text-muted-foreground">
                          @{connection!.login}
                        </p>
                      ) : null}
                    </div>
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button
                          variant="ghost"
                          size="icon"
                          disabled={busy}
                          aria-label={t('github.accountActions')}
                        >
                          <HugeiconsIcon icon={MoreHorizontalIcon} />
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuGroup>
                          <DropdownMenuItem onSelect={authorize}>
                            {t('github.reconnect')}
                          </DropdownMenuItem>
                          <DropdownMenuItem variant="destructive" onSelect={() => void uninstall()}>
                            {t('github.disconnect')}
                          </DropdownMenuItem>
                        </DropdownMenuGroup>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </>
                ) : (
                  <>
                    <span className="flex-1 text-muted-foreground">{t('github.disconnected')}</span>
                    {installButton}
                  </>
                )}
              </div>
              <div className="flex flex-wrap items-center justify-between gap-3 border-t border-edge px-4 py-3">
                <span>{t('github.repositoryAccess')}</span>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={!connection?.installationUrl}
                  onClick={() => void window.hearth.openExternal(connection!.installationUrl!)}
                >
                  {t('github.configureOnGitHub')}
                </Button>
              </div>
            </div>
          </section>
          <section className="flex flex-col gap-3">
            <h3 className="font-medium">{t('github.about')}</h3>
            <dl className="divide-y divide-edge rounded-card border border-edge bg-well px-4">
              {[
                ...(connection?.connectedAt
                  ? [
                      [
                        t('github.connectedAt'),
                        new Intl.DateTimeFormat(i18n.language, { dateStyle: 'long' }).format(
                          connection.connectedAt,
                        ),
                      ],
                    ]
                  : []),
                [t('github.category'), t('github.developerTools')],
                [t('github.developer'), 'Hearth'],
                [t('github.authorizationMethod'), 'OAuth'],
              ].map(([label, value]) => (
                <div
                  key={label}
                  className="grid grid-cols-1 gap-1 py-3 sm:grid-cols-[11rem_minmax(0,1fr)] sm:gap-4"
                >
                  <dt className="text-muted-foreground">{label}</dt>
                  <dd className="min-w-0 break-words">{value}</dd>
                </div>
              ))}
              <div className="grid grid-cols-1 items-center gap-1 py-3 sm:grid-cols-[11rem_minmax(0,1fr)] sm:gap-4">
                <dt className="text-muted-foreground">{t('github.website')}</dt>
                <dd>
                  <Button
                    variant="link"
                    className="h-auto max-w-full justify-start whitespace-normal break-all p-0 text-left"
                    onClick={() => void window.hearth.openExternal(website)}
                  >
                    {website.replace('https://', '')}
                  </Button>
                </dd>
              </div>
            </dl>
          </section>
        </>
      ) : null}
      {error && !authOpen ? (
        <p role="alert" className="text-destructive">
          {error}
        </p>
      ) : null}
      <Dialog
        open={authOpen}
        onOpenChange={(open) => {
          if (!open && !busy) void run('cancel');
        }}
      >
        <DialogContent closeLabel={t('common.close')} className="settings-ui-font-size">
          <DialogHeader>
            <DialogTitle>{t('github.connect')}</DialogTitle>
            <DialogDescription>{t('github.enterCode')}</DialogDescription>
          </DialogHeader>
          {authorization ? (
            <div role="status" className="flex flex-wrap items-center gap-3">
              <code className="select-text tabular-nums">{authorization.userCode}</code>
              <Button
                variant="outline"
                onClick={() =>
                  void navigator.clipboard
                    .writeText(authorization.userCode)
                    .catch((e) => setError(githubError(e)))
                }
              >
                {t('github.copy')}
              </Button>
            </div>
          ) : busy ? (
            <Spinner />
          ) : null}
          {error ? (
            <p role="alert" className="text-destructive">
              {error}
            </p>
          ) : null}
          <div className="flex justify-end gap-2">
            {error ? (
              <Button variant="outline" disabled={busy} onClick={authorize}>
                {t('github.reconnect')}
              </Button>
            ) : null}
            <Button variant="ghost" disabled={busy} onClick={() => void run('cancel')}>
              {t('common.cancel')}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </section>
  );
}
