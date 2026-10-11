import { SshProviderSettings } from './ssh-provider-settings';
import { useEffect, useState, useCallback, type ComponentProps } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  BotIcon,
  Delete02Icon,
  Edit02Icon,
  LinkOffIcon,
  PlugSocketIcon,
  StopCircleIcon,
} from '@hugeicons/core-free-icons';
import { useTranslation } from 'react-i18next';
import {
  SshTargetCreateSchema,
  type SshTarget,
  type SshConnectionState,
  type SshPrompt,
  type SshPortForward,
} from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Input } from '@hearth/ui/components/input';
import { Badge } from '@hearth/ui/components/badge';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { Field, FieldGroup, FieldLabel } from '@hearth/ui/components/field';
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
  disabled,
  onClick,
  variant = 'ghost',
}: {
  label: string;
  icon: ComponentProps<typeof HugeiconsIcon>['icon'];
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
      <HugeiconsIcon icon={icon} aria-hidden />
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
  const [error, setError] = useState('');
  const [editing, setEditing] = useState<SshTarget | 'new'>();
  const [busy, setBusy] = useState(false);
  const [forwardTarget, setForwardTarget] = useState<SshTarget>();
  const [providerTarget, setProviderTarget] = useState<SshTarget>();
  const [ending, setEnding] = useState<SshTarget>();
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
      if (event.type === 'ssh.connection')
        setConnections((current) => [
          ...current.filter(
            (state) => state.connectionProfileId !== event.state.connectionProfileId,
          ),
          event.state,
        ]);
    });
    void refresh().catch((error: Error) => setError(error.message));
    return stop;
  }, [refresh]);
  const run = async (operation: () => Promise<unknown>) => {
    setError('');
    setBusy(true);
    try {
      await operation();
      await refresh();
    } catch (error) {
      setError(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <SettingsPageHeader title={t('settings.sections.ssh')} description={t('ssh.description')} />
      {error ? (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      ) : null}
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
            <Button size="sm" disabled={busy} onClick={() => setEditing('new')}>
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
          return (
            <SettingsRow
              key={target.id}
              id={`ssh-${target.id}`}
              label={
                <span className="flex min-w-0 flex-wrap items-center gap-2">
                  <span className="min-w-0 break-all">{target.label}</span>
                  <Badge variant="secondary" className="shrink-0">
                    {t(`ssh.status.${status}`)}
                  </Badge>
                </span>
              }
              description={
                state?.error?.message ?? `${target.username}@${target.host}:${target.port}`
              }
            >
              <div className="flex flex-wrap justify-end gap-1">
                <SshHostAction
                  label={t(connected ? 'ssh.disconnect' : 'ssh.connect')}
                  icon={connected ? LinkOffIcon : PlugSocketIcon}
                  variant={connected ? 'destructive-ghost' : 'outline'}
                  onClick={() => {
                    setError('');
                    const operation = connected
                      ? window.hearth.sshTargets.disconnect(target.id)
                      : withSshAuthentication(target.id, () =>
                          window.hearth.sshTargets.connect(target.id),
                        );
                    void operation.catch((error: Error) => setError(error.message));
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
                  label={t('ssh.endSessions')}
                  icon={StopCircleIcon}
                  variant="destructive-ghost"
                  disabled={busy}
                  onClick={() => setEnding(target)}
                />
                <SshHostAction
                  label={t('ssh.edit')}
                  icon={Edit02Icon}
                  disabled={connected || busy}
                  onClick={() => setEditing(target)}
                />
                <SshHostAction
                  label={t('ssh.remove')}
                  icon={Delete02Icon}
                  variant="destructive-ghost"
                  disabled={connected || busy}
                  onClick={() => void run(() => window.hearth.sshTargets.remove(target.id))}
                />
              </div>
            </SettingsRow>
          );
        })}
      </SettingsSectionPanel>
      {forwardTarget ? (
        <SshForwardDialog target={forwardTarget} onClose={() => setForwardTarget(undefined)} />
      ) : null}
      {providerTarget ? (
        <SshProviderSettings target={providerTarget} onClose={() => setProviderTarget(undefined)} />
      ) : null}
      {ending ? (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open && !busy) setEnding(undefined);
          }}
        >
          <DialogContent closeLabel={t('ssh.cancel')}>
            <DialogHeader>
              <DialogTitle>{t('ssh.endSessions')}</DialogTitle>
              <DialogDescription>
                {t('ssh.endSessionsDescription', { host: ending.label })}
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="outline" disabled={busy} onClick={() => setEnding(undefined)}>
                {t('ssh.cancel')}
              </Button>
              <Button
                variant="destructive"
                disabled={busy}
                onClick={() =>
                  void run(async () => {
                    await withSshAuthentication(ending.id, () =>
                      window.hearth.sshTargets.endSessions(ending.id),
                    );
                    setEnding(undefined);
                  })
                }
              >
                {t('ssh.endSessions')}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
      {editing ? (
        <SshProfileDialog
          key={typeof editing === 'string' ? editing : editing.id}
          target={editing}
          onClose={() => setEditing(undefined)}
          onSaved={refresh}
        />
      ) : null}
    </>
  );
}

function SshProfileDialog({
  target,
  onClose,
  onSaved,
}: {
  target: SshTarget | 'new';
  onClose(): void;
  onSaved(): Promise<void>;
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
  const [error, setError] = useState('');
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
      if (existing)
        await window.hearth.sshTargets.update(
          existing.id,
          existing.source === 'ssh-config'
            ? { label: parsed.data.label }
            : { ...parsed.data, identityFile: parsed.data.identityFile },
        );
      else await window.hearth.sshTargets.add(parsed.data);
      await onSaved();
      onClose();
    } catch (error) {
      setError(error instanceof Error ? error.message : String(error));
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
      <DialogContent closeLabel={t('ssh.cancel')}>
        <DialogHeader>
          <DialogTitle>{t(existing ? 'ssh.edit' : 'ssh.add')}</DialogTitle>
          <DialogDescription>
            {t(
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
            {(['label', 'host', 'username', 'port', 'identity'] as const).map((field) => (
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
          </FieldGroup>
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
              {t('ssh.save')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** Remains mounted across Settings changes so authentication cannot lose its presentation owner. */
export function SshAuthenticationDialog() {
  const [prompts, setPrompts] = useState<SshPrompt[]>([]);
  const authenticationHosts = useSshWorkspaceState((state) => state.authenticationHosts);
  const selectedHostId = useAppStore((state) => {
    const workspaceId =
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
  return prompt ? <SshAuthenticationPrompt key={prompt.id} prompt={prompt} /> : null;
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
      setError(error instanceof Error ? error.message : String(error));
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
      <DialogContent closeLabel={t('ssh.cancel')}>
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
    void refresh().catch((error: Error) => setError(error.message));
  }, [target.id]);
  const run = async (operation: () => Promise<unknown>) => {
    setBusy(true);
    setError('');
    try {
      await operation();
      await refresh();
    } catch (error) {
      setError(error instanceof Error ? error.message : String(error));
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
      <DialogContent closeLabel={t('ssh.cancel')}>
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
              <code className="break-all" style={{ fontSize: 'var(--code-font-size)' }}>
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
