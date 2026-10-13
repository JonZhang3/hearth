import { userErrorMessage } from '../../user-error-message';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type {
  ProviderSettingsEntry,
  ProviderAccountState,
  SshTarget,
  ProviderInstanceId,
} from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Input } from '@hearth/ui/components/input';
import { Alert, AlertDescription } from '@hearth/ui/components/alert';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from '@hearth/ui/components/dialog';
import { useAppStore } from '../../store/app-store';
import { withSshAuthentication } from '../../store/ssh-workspace-state';

/** Account commands always run on the selected host and retain credentials there. */
export function SshProviderSettings({ target, onClose }: { target: SshTarget; onClose(): void }) {
  const { t } = useTranslation();
  const [entries, setEntries] = useState<ProviderSettingsEntry[]>([]);
  const [accounts, setAccounts] = useState<ProviderAccountState[]>([]);
  const [error, setError] = useState('');
  const [login, setLogin] = useState<ProviderInstanceId>();
  const [progress, setProgress] = useState('');
  const [code, setCode] = useState('');
  const [busy, setBusy] = useState(false);
  const host = { kind: 'ssh' as const, connectionProfileId: target.id };
  const api = window.hearth.providers;
  const refresh = async () => {
    const [providers, states] = await withSshAuthentication(target.id, () =>
      Promise.all([
        api.requestForHost(host, 'provider.list', {}),
        api.requestForHost(host, 'provider.accounts.list', {}),
      ]),
    );
    setEntries(providers);
    setAccounts(states);
    useAppStore.setState((state) => {
      const workspaces = state.projects.flatMap((project) =>
        project.workspaces.filter((workspace) =>
          project.hostBindings?.some(
            (binding) =>
              binding.id === workspace.bindingId &&
              binding.host.kind === 'ssh' &&
              binding.host.connectionProfileId === target.id,
          ),
        ),
      );
      return {
        workspaceProviderEntries: {
          ...state.workspaceProviderEntries,
          ...Object.fromEntries(workspaces.map((workspace) => [workspace.id, providers])),
        },
        workspaceProviderAccounts: {
          ...state.workspaceProviderAccounts,
          ...Object.fromEntries(workspaces.map((workspace) => [workspace.id, states])),
        },
      };
    });
  };
  useEffect(() => {
    void refresh().catch((error: Error) => setError(userErrorMessage(error, 'userErrors.ssh')));
  }, [target.id]);
  useEffect(() => {
    if (!login) return;
    let active = true;
    const poll = () => {
      void api
        .requestForHost(host, 'provider.accounts.loginProgress', { providerInstanceId: login })
        .then(({ text }) => {
          if (active) setProgress(text);
        })
        .catch(() => undefined);
    };
    poll();
    const timer = setInterval(poll, 1000);
    return () => {
      active = false;
      clearInterval(timer);
    };
  }, [login, target.id]);
  const run = async (operation: () => Promise<unknown>) => {
    setBusy(true);
    setError('');
    try {
      await withSshAuthentication(target.id, operation);
      await refresh();
    } catch (error) {
      setError(userErrorMessage(error, 'userErrors.ssh'));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent
        closeLabel={t('ssh.cancel')}
        className="max-h-[85vh] overflow-y-auto [overflow-wrap:anywhere] sm:max-w-[min(40rem,calc(100vw-2rem))]"
      >
        <DialogHeader>
          <DialogTitle>
            {target.label} · {t('settings.providers.title')}
          </DialogTitle>
          <DialogDescription>{t('ssh.hostAccountsDescription')}</DialogDescription>
        </DialogHeader>
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}
        <div className="flex max-h-[60vh] flex-col gap-4 overflow-y-auto">
          {entries.map((entry) => {
            const state = accounts.find(
              (state) => state.providerInstanceId === entry.config.instanceId,
            );
            return (
              <div
                key={entry.config.instanceId}
                className="flex flex-col gap-2 rounded-md border p-3"
              >
                <div className="flex items-center justify-between gap-2">
                  <span>{entry.config.displayName}</span>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={busy}
                    onClick={() =>
                      void run(() =>
                        api.requestForHost(host, 'provider.refresh', {
                          instanceId: entry.config.instanceId,
                        }),
                      )
                    }
                  >
                    {t('ssh.sync')}
                  </Button>
                </div>
                <p className="break-all text-muted-foreground">{entry.config.binaryPath}</p>
                <Input
                  aria-label={t('ssh.providerBinary')}
                  defaultValue={entry.config.binaryPath}
                  disabled={busy}
                  onBlur={(event) => {
                    const binaryPath = event.target.value.trim();
                    if (binaryPath && binaryPath !== entry.config.binaryPath)
                      void run(() =>
                        api.requestForHost(host, 'provider.update', {
                          patch: { instanceId: entry.config.instanceId, binaryPath },
                        }),
                      );
                  }}
                />
                {state ? (
                  <>
                    <Button
                      variant={state.activeAccountId === null ? 'secondary' : 'outline'}
                      size="sm"
                      disabled={busy}
                      onClick={() =>
                        void run(() =>
                          api.requestForHost(host, 'provider.accounts.select', {
                            providerInstanceId: entry.config.instanceId,
                            accountId: null,
                          }),
                        )
                      }
                    >
                      {t('settings.providerAccounts.systemDefault')} ·{' '}
                      {state.systemDefault.email ?? state.systemDefault.authStatus}
                    </Button>
                    {state.accounts.map((account) => (
                      <div key={account.accountId} className="flex items-center gap-2">
                        <Button
                          className="min-w-0 flex-1 truncate"
                          variant={
                            state.activeAccountId === account.accountId ? 'secondary' : 'outline'
                          }
                          size="sm"
                          disabled={busy}
                          onClick={() =>
                            void run(() =>
                              api.requestForHost(host, 'provider.accounts.select', {
                                providerInstanceId: entry.config.instanceId,
                                accountId: account.accountId,
                              }),
                            )
                          }
                        >
                          {account.email}
                        </Button>
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={busy}
                          onClick={() =>
                            void run(() =>
                              api.requestForHost(host, 'provider.accounts.remove', {
                                providerInstanceId: entry.config.instanceId,
                                accountId: account.accountId,
                              }),
                            )
                          }
                        >
                          {t('ssh.remove')}
                        </Button>
                      </div>
                    ))}
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      onClick={() => {
                        setLogin(entry.config.instanceId);
                        setProgress('');
                        void run(async () => {
                          try {
                            await api.requestForHost(host, 'provider.accounts.add', {
                              providerInstanceId: entry.config.instanceId,
                            });
                          } finally {
                            setLogin(undefined);
                            setProgress('');
                            setCode('');
                          }
                        });
                      }}
                    >
                      {t('settings.providerAccounts.add')}
                    </Button>
                  </>
                ) : (
                  <p className="text-muted-foreground">{t('ssh.hostToolsAuthentication')}</p>
                )}
              </div>
            );
          })}
          {login ? (
            <div className="flex flex-col gap-2">
              <pre
                className="max-h-48 overflow-auto whitespace-pre-wrap break-all"
                style={{ fontSize: 'var(--code-font-size)' }}
              >
                {progress}
              </pre>
              <form
                className="flex gap-2"
                onSubmit={(event) => {
                  event.preventDefault();
                  void api
                    .requestForHost(host, 'provider.accounts.loginInput', {
                      providerInstanceId: login,
                      value: code,
                    })
                    .then(() => setCode(''))
                    .catch((error: Error) => setError(userErrorMessage(error, 'userErrors.ssh')));
                }}
              >
                <Input
                  aria-label={t('ssh.authenticationCode')}
                  value={code}
                  type="password"
                  autoComplete="off"
                  onChange={(event) => setCode(event.target.value)}
                />
                <Button type="submit">{t('ssh.continue')}</Button>
              </form>
              <Button
                variant="outline"
                onClick={() =>
                  void api.requestForHost(host, 'provider.accounts.cancelAdd', {
                    providerInstanceId: login,
                  })
                }
              >
                {t('ssh.cancel')}
              </Button>
            </div>
          ) : null}
        </div>
      </DialogContent>
    </Dialog>
  );
}
