import { userErrorMessage } from '../../user-error-message';
import { useEffect, useRef, useState } from 'react';
import { isRemoteOperationOutcomeUnknown } from '../../store/remote-operation-retry';
import { withSshAuthentication } from '../../store/ssh-workspace-state';
import { useTranslation } from 'react-i18next';
import {
  ProjectHostBindInputSchema,
  type ProjectWithWorkspaces,
  type SshTarget,
} from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Input } from '@hearth/ui/components/input';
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
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { HugeiconsIcon } from '@hugeicons/react';
import { ServerStack01Icon } from '@hugeicons/core-free-icons';
import { ToggleGroup, ToggleGroupItem } from '@hearth/ui/components/toggle-group';

/** Binds an existing remote checkout or performs an explicit remote clone. */
export function ProjectSshDialog({
  project,
  onClose,
  onSaved,
}: {
  project: ProjectWithWorkspaces;
  onClose(): void;
  onSaved(project: ProjectWithWorkspaces): void;
}) {
  const { t } = useTranslation();
  const [targets, setTargets] = useState<SshTarget[]>([]);
  const [targetId, setTargetId] = useState('');
  const [mode, setMode] = useState<'existing' | 'clone'>('existing');
  const [path, setPath] = useState('');
  const [remoteUrl, setRemoteUrl] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const receipt = useRef<{ signature: string; id: string } | undefined>(undefined);
  useEffect(() => {
    void window.hearth.sshTargets
      .list()
      .then((targets) => {
        setTargets(targets);
        setTargetId(targets[0]?.id ?? '');
      })
      .catch((error: Error) => setError(userErrorMessage(error, 'userErrors.ssh')));
  }, []);
  const submit = async () => {
    const source =
      mode === 'existing'
        ? { kind: mode, path: path.trim() }
        : {
            kind: mode,
            input: {
              operationId: String(crypto.randomUUID()),
              remoteUrl: remoteUrl.trim(),
              parentPath: path.trim(),
            },
          };
    const signature = JSON.stringify({ targetId, mode, path, remoteUrl });
    if (receipt.current?.signature !== signature)
      receipt.current = { signature, id: crypto.randomUUID() };
    if (source.kind === 'clone') source.input.operationId = receipt.current.id;
    const parsed = ProjectHostBindInputSchema.safeParse({
      projectId: project.project.id,
      connectionProfileId: targetId,
      source,
      operationId: receipt.current.id,
    });
    if (!parsed.success) {
      setError(t('ssh.bindInvalid'));
      return;
    }
    setError('');
    setBusy(true);
    try {
      onSaved(
        await withSshAuthentication(targetId, () => window.hearth.bindProjectHost(parsed.data)),
      );
      onClose();
    } catch (error) {
      if (!isRemoteOperationOutcomeUnknown(error)) receipt.current = undefined;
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
      <DialogContent closeLabel={t('ssh.cancel')}>
        <DialogHeader>
          <DialogTitle>{t('ssh.bindProject')}</DialogTitle>
          <DialogDescription>
            {t('ssh.bindDescription', { project: project.project.name })}
          </DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            void submit();
          }}
        >
          {(project.hostBindings ?? [])
            .filter((binding) => binding.host.kind === 'ssh')
            .map((binding) => (
              <div
                key={binding.id}
                className="flex items-center justify-between gap-2 rounded-md border p-3"
              >
                <div className="min-w-0">
                  <p className="truncate">{binding.label}</p>
                  <p className="truncate text-muted-foreground">{binding.rootPath}</p>
                </div>
                <div className="flex gap-2">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={busy}
                    onClick={() => {
                      if (binding.host.kind !== 'ssh') return;
                      setBusy(true);
                      setError('');
                      void withSshAuthentication(binding.host.connectionProfileId, () =>
                        window.hearth.syncProjectHost(binding.id),
                      )
                        .then(onSaved)
                        .catch((error: Error) =>
                          setError(userErrorMessage(error, 'userErrors.ssh')),
                        )
                        .finally(() => setBusy(false));
                    }}
                  >
                    {t('ssh.sync')}
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={busy}
                    onClick={() => {
                      if (binding.host.kind !== 'ssh') return;
                      setBusy(true);
                      setError('');
                      void withSshAuthentication(binding.host.connectionProfileId, () =>
                        window.hearth.unbindProjectHost(binding.id),
                      )
                        .then(onSaved)
                        .catch((error: Error) =>
                          setError(userErrorMessage(error, 'userErrors.ssh')),
                        )
                        .finally(() => setBusy(false));
                    }}
                  >
                    {t('ssh.unbind')}
                  </Button>
                </div>
              </div>
            ))}
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="ssh-bind-host">{t('ssh.host')}</FieldLabel>
              <Select
                value={targetId}
                onValueChange={setTargetId}
                disabled={busy || targets.length === 0}
              >
                <SelectTrigger id="ssh-bind-host">
                  <SelectValue placeholder={t('ssh.empty')} />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {targets.map((target) => (
                      <SelectItem
                        key={target.id}
                        value={target.id}
                        label={target.label}
                        textValue={target.label}
                      >
                        <HugeiconsIcon
                          icon={ServerStack01Icon}
                          className="size-4 shrink-0"
                          aria-hidden="true"
                        />
                        {target.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel>{t('ssh.repository')}</FieldLabel>
              <ToggleGroup
                type="single"
                value={mode}
                onValueChange={(value) => {
                  if (value === 'existing' || value === 'clone') setMode(value);
                }}
                disabled={busy}
                variant="outline"
              >
                <ToggleGroupItem value="existing">{t('ssh.existing')}</ToggleGroupItem>
                <ToggleGroupItem value="clone">{t('ssh.clone')}</ToggleGroupItem>
              </ToggleGroup>
            </Field>
            {mode === 'clone' ? (
              <Field>
                <FieldLabel htmlFor="ssh-remote-url">{t('ssh.remoteUrl')}</FieldLabel>
                <Input
                  id="ssh-remote-url"
                  value={remoteUrl}
                  onChange={(event) => setRemoteUrl(event.target.value)}
                  disabled={busy}
                />
              </Field>
            ) : null}
            <Field>
              <FieldLabel htmlFor="ssh-repo-path">
                {t(mode === 'existing' ? 'ssh.repositoryPath' : 'ssh.cloneParent')}
              </FieldLabel>
              <Input
                id="ssh-repo-path"
                value={path}
                onChange={(event) => setPath(event.target.value)}
                disabled={busy}
                autoCapitalize="off"
                autoCorrect="off"
              />
            </Field>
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
            <Button type="submit" disabled={busy || !targetId}>
              {t(busy ? 'ssh.settingUp' : 'ssh.bind')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
