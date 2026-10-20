import {
  HostEnvironmentContext,
  useHostEnvironment,
  activeHostDocument,
  subscribeActiveHost,
} from '@hearth/ui/lib/host-environment';
import { useDetachedTabs } from '../detached-tabs/detached-tab-state';
import { tabWindows, tabTargetKey } from '../detached-tabs/tab-hosts';
import { userErrorMessage } from '../../user-error-message';
import { SshProviderSettings } from './ssh-provider-settings';
import {
  useEffect,
  useState,
  useCallback,
  useRef,
  useSyncExternalStore,
  type ComponentProps,
} from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  BotIcon,
  Delete02Icon,
  Edit02Icon,
  Link01Icon,
  LinkOffIcon,
  Loading03Icon,
  Key01Icon,
} from '@hugeicons/core-free-icons';
import { useTranslation } from 'react-i18next';
import {
  SshTargetCreateSchema,
  type SshTarget,
  type SshConnectionState,
  type SshPrompt,
  type SshPortForward,
  type SshPasswordlessAuthorization,
} from '@hearth/contracts';
import { runSshPasswordlessOperation } from './ssh-passwordless-operation';
import { selectSshPasswordlessStatus } from './ssh-passwordless-status';
import { Checkbox } from '@hearth/ui/components/checkbox';
import { Button } from '@hearth/ui/components/button';
import { toast } from '@hearth/ui/components/sonner';
import { cn } from '@hearth/ui/lib/utils';
import { Input } from '@hearth/ui/components/input';
import { Badge } from '@hearth/ui/components/badge';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { Field, FieldGroup, FieldLabel, FieldDescription } from '@hearth/ui/components/field';
import { Alert, AlertDescription } from '@hearth/ui/components/alert';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from '@hearth/ui/components/dialog';
import { SettingsPageHeader, SettingsSectionPanel, SettingsRow } from './settings-section';
import { useAppStore } from '../../store/app-store';
import { useSshWorkspaceState, withSshAuthentication } from '../../store/ssh-workspace-state';

// Show a directed connection between two ports using the shared icon geometry.
const SshPortForwardIcon: ComponentProps<typeof HugeiconsIcon>['icon'] = [
  [
    'path',
    {
      d: 'M7 9V7C7 5.89543 6.10457 5 5 5H4C2.89543 5 2 5.89543 2 7V17C2 18.1046 2.89543 19 4 19H5C6.10457 19 7 18.1046 7 17V15M17 9V7C17 5.89543 17.8954 5 19 5H20C21.1046 5 22 5.89543 22 7V17C22 18.1046 21.1046 19 20 19H19C17.8954 19 17 18.1046 17 17V15M6 12H18M14.5 8.5L18 12L14.5 15.5',
      stroke: 'currentColor',
      strokeWidth: '1.5',
      strokeLinecap: 'round',
      strokeLinejoin: 'round',
      key: '0',
    },
  ],
];

function SshHostAction({
  label,
  icon,
  iconClassName,
  disabled,
  onClick,
  variant = 'ghost',
}: {
  label: string;
  icon: ComponentProps<typeof HugeiconsIcon>['icon'];
  iconClassName?: string;
  disabled?: boolean;
  onClick(): void;
  variant?: ComponentProps<typeof Button>['variant'];
}) {
  const button = (
    <Button
      variant={variant}
      size="icon-sm"
      disabled={disabled}
      aria-label={label}
      onClick={onClick}
    >
      <HugeiconsIcon icon={icon} className={iconClassName} aria-hidden />
    </Button>
  );
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        {disabled ? (
          <span className="inline-flex" tabIndex={0} aria-label={label}>
            {button}
          </span>
        ) : (
          button
        )}
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
}

/** Manages non-secret profiles separately from per-connection authentication. */
export function SshSettings() {
  const { t } = useTranslation();
  const [targets, setTargets] = useState<SshTarget[]>([]);
  const [connections, setConnections] = useState<SshConnectionState[]>([]);
  const [editing, setEditing] = useState<SshTarget | 'new'>();
  const [keyOnly, setKeyOnly] = useState(false);
  const [authorizations, setAuthorizations] = useState<SshPasswordlessAuthorization[]>([]);
  const [deleting, setDeleting] = useState<SshTarget>();
  const [busy, setBusy] = useState(false);
  const [forwardTarget, setForwardTarget] = useState<SshTarget>();
  const [providerTarget, setProviderTarget] = useState<SshTarget>();
  const refresh = useCallback(async () => {
    const [profiles, states] = await Promise.all([
      window.hearth.sshTargets.list(),
      window.hearth.sshTargets.connections(),
    ]);
    setTargets(profiles);
    setConnections(states);
  }, []);
  useEffect(() => {
    const stop = window.hearth.sshTargets.onConnectionEvent((event) => {
      if (event.type === 'ssh.passwordless') setAuthorizations(event.authorizations);
      if (event.type === 'ssh.connection')
        setConnections((current) => [
          ...current.filter(
            (state) => state.connectionProfileId !== event.state.connectionProfileId,
          ),
          event.state,
        ]);
    });
    void window.hearth.sshTargets
      .passwordlessAuthorizations()
      .then(setAuthorizations)
      .catch((error: Error) => toast.error(userErrorMessage(error, 'userErrors.ssh')));
    void refresh().catch((error: Error) => toast.error(userErrorMessage(error, 'userErrors.ssh')));
    return stop;
  }, [refresh]);
  const run = async (operation: () => Promise<unknown>) => {
    setBusy(true);
    try {
      await operation();
      await refresh();
    } catch (error) {
      toast.error(userErrorMessage(error, 'userErrors.ssh', t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <SettingsPageHeader title={t('settings.sections.ssh')} description={t('ssh.description')} />
      <SettingsSectionPanel
        title={t('ssh.targets')}
        headerAction={
          <div className="flex gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={() => void run(() => window.hearth.sshTargets.importConfig())}
            >
              {t('ssh.import')}
            </Button>
            <Button
              size="sm"
              disabled={busy}
              onClick={() => {
                setKeyOnly(false);
                setEditing('new');
              }}
            >
              {t('ssh.add')}
            </Button>
          </div>
        }
      >
        {targets.length === 0 ? (
          <SettingsRow
            id="ssh-empty"
            label={t('ssh.empty')}
            description={t('ssh.emptyDescription')}
          >
            <span />
          </SettingsRow>
        ) : null}
        {targets.map((target) => {
          const state = connections.find((state) => state.connectionProfileId === target.id);
          const status = state?.status ?? 'disconnected';
          const connected = status === 'connected' || status === 'connecting';
          const authorization = selectSshPasswordlessStatus(authorizations, target.id);
          return (
            <SettingsRow
              key={target.id}
              id={`ssh-${target.id}`}
              label={
                <span className="flex min-w-0 flex-wrap items-center gap-2">
                  <span className="min-w-0 break-all">{target.label}</span>
                  <Badge variant="secondary" className="shrink-0 font-normal">
                    {t(`ssh.status.${status}`)}
                  </Badge>
                  {authorization ? (
                    <Badge variant="secondary" className="font-normal">
                      {t(`ssh.passwordless.status.${authorization.status}`)}
                    </Badge>
                  ) : null}
                </span>
              }
              description={
                state?.error
                  ? userErrorMessage(state.error, 'userErrors.ssh', t)
                  : `${target.username}@${target.host}:${target.port}`
              }
            >
              <div className="flex flex-wrap justify-end gap-1">
                <SshHostAction
                  label={t(connected ? 'ssh.disconnect' : 'ssh.connect')}
                  icon={
                    status === 'connecting'
                      ? Loading03Icon
                      : status === 'connected'
                        ? Link01Icon
                        : LinkOffIcon
                  }
                  iconClassName={cn(
                    status === 'connected' && 'text-emerald-600 dark:text-emerald-400',
                    status === 'connecting' &&
                      'animate-spin text-warning-foreground motion-reduce:animate-none',
                    status === 'error' && 'text-destructive',
                    status === 'disconnected' && 'text-muted-foreground',
                  )}
                  onClick={() => {
                    const operation = connected
                      ? window.hearth.sshTargets.disconnect(target.id)
                      : withSshAuthentication(target.id, () =>
                          window.hearth.sshTargets.connect(target.id),
                        );
                    void operation.catch((error: Error) =>
                      toast.error(userErrorMessage(error, 'userErrors.ssh')),
                    );
                  }}
                />
                <SshHostAction
                  label={t('ssh.portForward')}
                  icon={SshPortForwardIcon}
                  disabled={busy}
                  onClick={() => setForwardTarget(target)}
                />
                <SshHostAction
                  label={t('ssh.hostAccounts')}
                  icon={BotIcon}
                  disabled={busy}
                  onClick={() => setProviderTarget(target)}
                />
                <SshHostAction
                  label={t('ssh.passwordless.manage')}
                  icon={Key01Icon}
                  iconClassName={cn(
                    authorizations.some(
                      (entry) =>
                        entry.connectionProfileId === target.id &&
                        entry.enabled &&
                        entry.status === 'configured',
                    ) && 'text-emerald-600 dark:text-emerald-400',
                  )}
                  disabled={
                    busy ||
                    authorizations.some(
                      (entry) =>
                        entry.connectionProfileId === target.id &&
                        ['configuring', 'revoking'].includes(entry.status),
                    )
                  }
                  onClick={() => {
                    setKeyOnly(true);
                    setEditing(target);
                  }}
                />
                <SshHostAction
                  label={t('ssh.edit')}
                  icon={Edit02Icon}
                  disabled={
                    connected ||
                    busy ||
                    authorizations.some(
                      (entry) =>
                        entry.connectionProfileId === target.id &&
                        ['configuring', 'revoking'].includes(entry.status),
                    )
                  }
                  onClick={() => {
                    setKeyOnly(false);
                    setEditing(target);
                  }}
                />
                <SshHostAction
                  label={t('ssh.remove')}
                  icon={Delete02Icon}
                  variant="destructive-ghost"
                  disabled={
                    connected ||
                    busy ||
                    authorizations.some(
                      (entry) =>
                        entry.connectionProfileId === target.id &&
                        ['configuring', 'revoking'].includes(entry.status),
                    )
                  }
                  onClick={() => setDeleting(target)}
                />
              </div>
            </SettingsRow>
          );
        })}
      </SettingsSectionPanel>
      {deleting ? (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open && !busy) setDeleting(undefined);
          }}
        >
          <DialogContent
            closeLabel={t('ssh.cancel')}
            className="max-h-[85vh] overflow-y-auto [overflow-wrap:anywhere] sm:max-w-[min(40rem,calc(100vw-2rem))]"
          >
            <DialogHeader>
              <DialogTitle>{t('ssh.remove')}</DialogTitle>
              <DialogDescription>
                {t('ssh.passwordless.removeDescription', { host: deleting.label })}
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="outline" disabled={busy} onClick={() => setDeleting(undefined)}>
                {t('ssh.cancel')}
              </Button>
              <Button
                variant="destructive"
                disabled={busy}
                onClick={() =>
                  void run(async () => {
                    await window.hearth.sshTargets.remove(deleting.id);
                    setDeleting(undefined);
                  })
                }
              >
                {t('ssh.remove')}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
      {forwardTarget ? (
        <SshForwardDialog target={forwardTarget} onClose={() => setForwardTarget(undefined)} />
      ) : null}
      {providerTarget ? (
        <SshProviderSettings target={providerTarget} onClose={() => setProviderTarget(undefined)} />
      ) : null}
      {editing ? (
        <SshProfileDialog
          initialAuthorizations={authorizations.filter(
            (entry) => editing !== 'new' && entry.connectionProfileId === editing.id,
          )}
          key={typeof editing === 'string' ? editing : editing.id}
          target={editing}
          keyOnly={keyOnly}
          onClose={() => setEditing(undefined)}
          onSaved={refresh}
        />
      ) : null}
    </>
  );
}

export function SshProfileDialog({
  target,
  onClose,
  onSaved,
  initialAuthorizations = [],
  keyOnly = false,
}: {
  target: SshTarget | 'new';
  keyOnly?: boolean;
  initialAuthorizations?: SshPasswordlessAuthorization[];
  onClose(): void;
  onSaved(target: SshTarget): Promise<void>;
}) {
  const { t } = useTranslation();
  const existing = target === 'new' ? undefined : target;
  const [values, setValues] = useState({
    label: existing?.label ?? '',
    host: existing?.host ?? '',
    username: existing?.username ?? '',
    port: String(existing?.port ?? 22),
    identity: existing?.identityFile ?? '',
  });
  const savedTarget = useRef<SshTarget | undefined>(existing);
  const [passwordless, setPasswordless] = useState(
    initialAuthorizations.some((entry) => entry.enabled),
  );
  const [authorizations, setAuthorizations] = useState(initialAuthorizations);
  const [configurationRequested, setConfigurationRequested] = useState(false);
  const [operationId, setOperationId] = useState<string>();
  const [revoking, setRevoking] = useState<SshPasswordlessAuthorization>();
  const [error, setError] = useState('');
  useEffect(
    () =>
      window.hearth.sshTargets.onConnectionEvent((event) => {
        if (event.type === 'ssh.passwordless')
          setAuthorizations(
            event.authorizations.filter(
              (entry) => entry.connectionProfileId === savedTarget.current?.id,
            ),
          );
      }),
    [],
  );
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    setError('');
    const parsed = SshTargetCreateSchema.safeParse({
      label: values.label.trim(),
      host: values.host.trim(),
      username: values.username.trim(),
      port: Number(values.port),
      source: existing?.source ?? 'manual',
      ...(existing?.configHost ? { configHost: existing.configHost } : {}),
      ...(values.identity.trim() ? { identityFile: values.identity.trim() } : {}),
    });
    if (!parsed.success) {
      setError(t('ssh.invalid'));
      return;
    }
    setBusy(true);
    try {
      const current = savedTarget.current;
      const saved =
        keyOnly && current
          ? current
          : current
            ? await window.hearth.sshTargets.update(
                current.id,
                current.source === 'ssh-config'
                  ? { label: parsed.data.label }
                  : { ...parsed.data, identityFile: parsed.data.identityFile },
              )
            : await window.hearth.sshTargets.add(parsed.data);
      savedTarget.current = saved;
      await onSaved(saved);
      const destinationChanged =
        !current ||
        saved.source !== current.source ||
        saved.configHost !== current.configHost ||
        saved.host !== current.host ||
        saved.username !== current.username ||
        saved.port !== current.port;
      const alreadyConfigured = authorizations.some(
        (entry) => entry.enabled && entry.status === 'configured',
      );
      if (passwordless && (configurationRequested || !alreadyConfigured || destinationChanged)) {
        await runSshPasswordlessOperation({ id: saved.id, action: 'configure' }, setOperationId);
      } else if (!passwordless && authorizations.some((entry) => entry.enabled)) {
        await window.hearth.sshTargets.disablePasswordless(saved.id);
      }
      await onSaved(saved);
      onClose();
    } catch (error) {
      setError(userErrorMessage(error, 'userErrors.ssh'));
    } finally {
      setOperationId(undefined);
      setBusy(false);
    }
  };
  return (
    <>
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
              {t(keyOnly ? 'ssh.passwordless.manage' : existing ? 'ssh.edit' : 'ssh.add')}
            </DialogTitle>
            <DialogDescription>
              {keyOnly
                ? `${existing?.username}@${existing?.host}:${existing?.port}`
                : t(
                    existing?.source === 'ssh-config'
                      ? 'ssh.configDescription'
                      : 'ssh.profileDescription',
                  )}
            </DialogDescription>
          </DialogHeader>
          <form
            className="flex flex-col gap-4"
            onSubmit={(event) => {
              event.preventDefault();
              void submit();
            }}
          >
            <FieldGroup>
              {!keyOnly &&
                (['label', 'host', 'username', 'port', 'identity'] as const).map((field) => (
                  <Field key={field}>
                    <FieldLabel htmlFor={`ssh-${field}`}>{t(`ssh.${field}`)}</FieldLabel>
                    <Input
                      id={`ssh-${field}`}
                      type={field === 'port' ? 'number' : 'text'}
                      min={field === 'port' ? 1 : undefined}
                      max={field === 'port' ? 65535 : undefined}
                      autoFocus={field === 'label'}
                      value={values[field]}
                      onChange={(event) =>
                        setValues((current) => ({ ...current, [field]: event.target.value }))
                      }
                      disabled={busy || (field !== 'label' && existing?.source === 'ssh-config')}
                      autoCapitalize="off"
                      autoCorrect="off"
                    />
                  </Field>
                ))}
              <Field orientation="horizontal" className="items-start" data-disabled={busy}>
                <Checkbox
                  id="ssh-passwordless"
                  checked={passwordless}
                  disabled={busy}
                  onCheckedChange={(checked) => {
                    setPasswordless(checked === true);
                    if (checked === true) setConfigurationRequested(true);
                  }}
                />
                <div className="flex min-w-0 flex-1 flex-col gap-2">
                  <FieldLabel htmlFor="ssh-passwordless">{t('ssh.passwordless.label')}</FieldLabel>
                  <FieldDescription>{t('ssh.passwordless.description')}</FieldDescription>
                </div>
              </Field>
            </FieldGroup>
            {authorizations.length ? (
              <div className="flex flex-col gap-3">
                {authorizations.map((authorization) => (
                  <div key={authorization.id} className="flex flex-col gap-2">
                    <Badge variant="secondary">
                      {t(`ssh.passwordless.status.${authorization.status}`)}
                    </Badge>
                    <FieldDescription>
                      {authorization.username}@{authorization.host}:{authorization.port}
                    </FieldDescription>
                    {authorization.fingerprint ? (
                      <FieldDescription className="break-all">
                        {authorization.fingerprint}
                      </FieldDescription>
                    ) : null}
                    {authorization.operationId &&
                    ['configuring', 'revoking'].includes(authorization.status) &&
                    authorization.phase ? (
                      <p role="status">{t(`ssh.passwordless.phase.${authorization.phase}`)}</p>
                    ) : null}
                    {authorization.remoteMayContainKey && authorization.status !== 'configured' ? (
                      <FieldDescription>{t('ssh.passwordless.remoteWarning')}</FieldDescription>
                    ) : null}
                    {authorization.error ? (
                      <FieldDescription>
                        {userErrorMessage(authorization.error, 'userErrors.ssh', t)}
                      </FieldDescription>
                    ) : null}
                    <Button
                      type="button"
                      variant="destructive-ghost"
                      size="sm"
                      disabled={busy}
                      onClick={() => setRevoking(authorization)}
                    >
                      {t('ssh.passwordless.revoke')}
                    </Button>
                  </div>
                ))}
              </div>
            ) : null}
            {error ? (
              <Alert variant="destructive">
                <AlertDescription>{error}</AlertDescription>
              </Alert>
            ) : null}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={busy && !operationId}
                onClick={() => {
                  if (operationId)
                    void window.hearth.sshTargets
                      .cancelPasswordless(operationId)
                      .catch((error: Error) => setError(userErrorMessage(error, 'userErrors.ssh')));
                  else onClose();
                }}
              >
                {t('ssh.cancel')}
              </Button>
              <Button type="submit" disabled={busy}>
                {t('ssh.save')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      {revoking ? (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open && !busy) setRevoking(undefined);
          }}
        >
          <DialogContent
            closeLabel={t('ssh.cancel')}
            className="max-h-[85vh] overflow-y-auto [overflow-wrap:anywhere] sm:max-w-[min(40rem,calc(100vw-2rem))]"
          >
            <DialogHeader>
              <DialogTitle>{t('ssh.passwordless.revoke')}</DialogTitle>
              <DialogDescription>
                {t('ssh.passwordless.revokeDescription', {
                  host: `${revoking.username}@${revoking.host}:${revoking.port}`,
                })}
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button
                variant="outline"
                disabled={busy && !operationId}
                onClick={() => {
                  if (operationId)
                    void window.hearth.sshTargets
                      .cancelPasswordless(operationId)
                      .catch((error: Error) => setError(userErrorMessage(error, 'userErrors.ssh')));
                  else setRevoking(undefined);
                }}
              >
                {t('ssh.cancel')}
              </Button>
              <Button
                variant="destructive"
                disabled={busy}
                onClick={() => {
                  setBusy(true);
                  setError('');
                  void runSshPasswordlessOperation(
                    {
                      id: revoking.connectionProfileId,
                      action: 'revoke',
                      authorizationId: revoking.id,
                    },
                    setOperationId,
                  )
                    .then((remaining) => {
                      const owned = remaining.filter(
                        (entry) => entry.connectionProfileId === savedTarget.current?.id,
                      );
                      setAuthorizations(owned);
                      setPasswordless(owned.some((entry) => entry.enabled));
                      setConfigurationRequested(false);
                      setRevoking(undefined);
                    })
                    .catch((error: Error) => {
                      setError(userErrorMessage(error, 'userErrors.ssh'));
                      setRevoking(undefined);
                    })
                    .finally(() => {
                      setOperationId(undefined);
                      setBusy(false);
                    });
                }}
              >
                {t('ssh.passwordless.revoke')}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
    </>
  );
}

/** Remains mounted across Settings changes so authentication cannot lose its presentation owner. */
export function SshAuthenticationDialog() {
  const [prompts, setPrompts] = useState<SshPrompt[]>([]);
  const host = useHostEnvironment();
  const activeDocument =
    useSyncExternalStore(subscribeActiveHost, activeHostDocument, () => undefined) ?? host.document;
  const detached = useDetachedTabs((state) => state.states);
  const presentedWorkspaceId = detached.find(
    (state) => tabWindows.get(tabTargetKey(state))?.document === activeDocument,
  )?.workspaceId;
  const authenticationHosts = useSshWorkspaceState((state) => state.authenticationHosts);
  const selectedHostId = useAppStore((state) => {
    const workspaceId =
      presentedWorkspaceId ??
      state.selectingWorkspaceId ??
      (state.application?.currentView === 'workspace'
        ? state.application.currentWorkspaceId
        : undefined);
    for (const project of state.projects) {
      const workspace = project.workspaces.find((entry) => entry.id === workspaceId);
      if (!workspace) continue;
      const host = project.hostBindings?.find((entry) => entry.id === workspace.bindingId)?.host;
      return host?.kind === 'ssh' ? host.connectionProfileId : undefined;
    }
    return undefined;
  });
  useEffect(() => {
    let active = true;
    const closed = new Set<string>();
    let loading = true;
    const stop = window.hearth.sshTargets.onConnectionEvent((event) => {
      if (event.type === 'ssh.prompt')
        setPrompts((current) => [
          ...current.filter((prompt) => prompt.id !== event.prompt.id),
          event.prompt,
        ]);
      if (event.type === 'ssh.prompt.closed') {
        if (loading) closed.add(event.id);
        setPrompts((current) => current.filter((prompt) => prompt.id !== event.id));
      }
    });
    void window.hearth.sshTargets
      .prompts()
      .then((pending) => {
        if (active)
          setPrompts((current) => [
            ...pending.filter(
              (prompt) =>
                !closed.has(prompt.id) && !current.some((entry) => entry.id === prompt.id),
            ),
            ...current,
          ]);
      })
      .catch(() => undefined)
      .finally(() => {
        loading = false;
        closed.clear();
      });
    return () => {
      active = false;
      stop();
    };
  }, []);
  // Explicit operations take priority; background requests remain scoped to the selected Workspace.
  const prompt =
    prompts.find((entry) => authenticationHosts[entry.connectionProfileId]) ??
    prompts.find((entry) => entry.connectionProfileId === selectedHostId);
  // Keep one prompt controller, but present it in the native window requesting authentication.
  return prompt ? (
    <HostEnvironmentContext
      value={{
        ...host,
        document: activeDocument,
        window: activeDocument.defaultView!,
        overlayContainer: activeDocument.body,
      }}
    >
      <SshAuthenticationPrompt key={prompt.id} prompt={prompt} />
    </HostEnvironmentContext>
  ) : null;
}

function SshAuthenticationPrompt({ prompt }: { prompt: SshPrompt }) {
  const { t } = useTranslation();
  const [value, setValue] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const hostKey = prompt.kind === 'host-key';
  const answer = async (accepted: boolean) => {
    setBusy(true);
    setError('');
    try {
      await window.hearth.sshTargets.answer({
        id: prompt.id,
        generation: prompt.generation,
        accepted,
        ...(!hostKey && accepted ? { value } : {}),
      });
      setValue('');
    } catch (error) {
      setError(userErrorMessage(error, 'userErrors.ssh'));
      setBusy(false);
    }
  };
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) void answer(false);
      }}
    >
      <DialogContent
        closeLabel={t('ssh.cancel')}
        className="max-h-[85vh] overflow-y-auto [overflow-wrap:anywhere] sm:max-w-[min(40rem,calc(100vw-2rem))]"
      >
        <DialogHeader>
          <DialogTitle>{t(hostKey ? 'ssh.trustTitle' : 'ssh.authentication')}</DialogTitle>
          <DialogDescription>
            {t(hostKey ? 'ssh.trustDescription' : 'ssh.secretDescription')}
          </DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            if (!busy) void answer(true);
          }}
        >
          <p className="max-h-48 overflow-y-auto whitespace-pre-wrap break-words">
            {prompt.message}
          </p>
          {hostKey ? (
            <code
              className="whitespace-pre-wrap break-all"
              style={{ fontSize: 'var(--code-font-size)' }}
            >
              {prompt.algorithm ? `${prompt.algorithm}\n` : ''}
              {prompt.fingerprint}
            </code>
          ) : (
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="ssh-secret">
                  {t(`ssh.secret.${prompt.kind === 'host-key' ? 'password' : prompt.kind}`)}
                </FieldLabel>
                <Input
                  id="ssh-secret"
                  type="password"
                  autoFocus
                  autoComplete="off"
                  value={value}
                  disabled={busy}
                  onChange={(event) => setValue(event.target.value)}
                />
              </Field>
            </FieldGroup>
          )}
          {error ? (
            <Alert variant="destructive">
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          ) : null}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              onClick={() => void answer(false)}
            >
              {t('ssh.cancel')}
            </Button>
            <Button type="submit" disabled={busy}>
              {t(hostKey ? 'ssh.trust' : 'ssh.continue')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function SshForwardDialog({ target, onClose }: { target: SshTarget; onClose(): void }) {
  const { t } = useTranslation();
  const [forwards, setForwards] = useState<SshPortForward[]>([]);
  const [remoteHost, setRemoteHost] = useState('127.0.0.1');
  const [port, setPort] = useState('3000');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const refresh = async () =>
    setForwards(
      (await window.hearth.sshTargets.listForwards()).filter(
        (forward) => forward.connectionProfileId === target.id,
      ),
    );
  useEffect(() => {
    void refresh().catch((error: Error) => setError(userErrorMessage(error, 'userErrors.ssh')));
  }, [target.id]);
  const run = async (operation: () => Promise<unknown>) => {
    setBusy(true);
    setError('');
    try {
      await operation();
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
            {target.label} · {t('ssh.portForward')}
          </DialogTitle>
          <DialogDescription>{t('ssh.portForwardDescription')}</DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            void run(() =>
              withSshAuthentication(target.id, () =>
                window.hearth.sshTargets.createForward({
                  connectionProfileId: target.id,
                  remoteHost,
                  remotePort: Number(port),
                }),
              ),
            );
          }}
        >
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="ssh-forward-host">{t('ssh.remoteHost')}</FieldLabel>
              <Input
                id="ssh-forward-host"
                value={remoteHost}
                disabled={busy}
                onChange={(event) => setRemoteHost(event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="ssh-forward-port">{t('ssh.remotePort')}</FieldLabel>
              <Input
                id="ssh-forward-port"
                type="number"
                min={1}
                max={65535}
                value={port}
                disabled={busy}
                onChange={(event) => setPort(event.target.value)}
              />
            </Field>
          </FieldGroup>
          {forwards.map((forward) => (
            <div key={forward.id} className="flex items-center justify-between gap-2">
              <code
                className="min-w-0 flex-1 break-all"
                style={{ fontSize: 'var(--code-font-size)' }}
              >
                127.0.0.1:{forward.localPort} → {forward.remoteHost}:{forward.remotePort}
              </code>
              <Button
                variant="outline"
                size="sm"
                type="button"
                disabled={busy}
                onClick={() => void run(() => window.hearth.sshTargets.removeForward(forward.id))}
              >
                {t('ssh.remove')}
              </Button>
            </div>
          ))}
          {error ? (
            <Alert variant="destructive">
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>
              {t('ssh.cancel')}
            </Button>
            <Button type="submit" disabled={busy}>
              {t('ssh.add')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
