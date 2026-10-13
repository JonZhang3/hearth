import { userErrorMessage } from '../../user-error-message';
import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  RemoteProjectAddInputSchema,
  type RemoteProjectAddInput,
  type ProjectAddResult,
  type ProjectDirectoryResult,
  type ProjectCloneProgressEvent,
} from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Input } from '@hearth/ui/components/input';
import { Field, FieldGroup, FieldLabel, FieldError } from '@hearth/ui/components/field';
import { CommandGroup, CommandItem, CommandList } from '@hearth/ui/components/command';
import { Progress } from '@hearth/ui/components/progress';
import { toast } from '@hearth/ui/components/sonner';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  FolderOpenIcon,
  FolderGitTwoIcon,
  Add01Icon,
  ArrowLeft01Icon,
} from '@hugeicons/core-free-icons';
import { withSshAuthentication } from '../../store/ssh-workspace-state';
import { isRemoteOperationOutcomeUnknown } from '../../store/remote-operation-retry';

type Mode = 'existing' | 'clone' | 'create';

/** Keeps host paths and operation receipts scoped to one explicit remote add flow. */
export function RemoteProjectForm({
  hostId,
  addProject,
  onDone,
  onBusyChange,
}: {
  hostId: string;
  addProject(input: RemoteProjectAddInput): Promise<ProjectAddResult>;
  onDone(): void;
  onBusyChange(busy: boolean): void;
}) {
  const { t } = useTranslation();
  const [mode, setMode] = useState<Mode>();
  const [path, setPath] = useState('~/');
  const [value, setValue] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [confirmation, setConfirmation] = useState<string>();
  const [browsing, setBrowsing] = useState(false);
  const [listing, setListing] = useState<ProjectDirectoryResult>();
  const [browsePath, setBrowsePath] = useState('~');
  const [loading, setLoading] = useState(false);
  const [progress, setProgress] = useState<ProjectCloneProgressEvent>();
  const receipt = useRef<{ signature: string; id: string } | undefined>(undefined);
  const generation = useRef(0);
  const pending = useRef(false);

  useEffect(
    () =>
      window.hearth.onProjectCloneProgress((event) => {
        if (
          event.host?.kind === 'ssh' &&
          event.host.connectionProfileId === hostId &&
          event.operationId === receipt.current?.id
        )
          setProgress(event);
      }),
    [hostId],
  );
  useEffect(
    () => () => {
      generation.current++;
    },
    [],
  );

  async function browse(nextPath: string) {
    const current = ++generation.current;
    setBrowsePath(nextPath);
    setLoading(true);
    setListing(undefined);
    try {
      const result = await withSshAuthentication(hostId, () =>
        window.hearth.browseRemoteProjectDirectory({
          connectionProfileId: hostId as RemoteProjectAddInput['connectionProfileId'],
          path: nextPath,
        }),
      );
      if (current !== generation.current) return;
      setListing(result);
      setBrowsePath(result.path);
    } catch (reason) {
      if (current === generation.current)
        toast.error(userErrorMessage(reason, 'userErrors.project'));
    } finally {
      if (current === generation.current) setLoading(false);
    }
  }

  async function submit(folder = false, selectedPath = path) {
    if (pending.current || !mode) return;
    const source =
      mode === 'existing'
        ? {
            kind: mode,
            input: {
              path: confirmation ?? selectedPath.trim(),
              mode: folder ? 'folder' : 'detect',
            },
          }
        : mode === 'clone'
          ? {
              kind: mode,
              input: { remoteUrl: value.trim(), parentPath: path.trim(), operationId: '' },
            }
          : { kind: mode, input: { name: value.trim(), parentPath: path.trim() } };
    const signature = JSON.stringify({ hostId, source });
    if (receipt.current?.signature !== signature)
      receipt.current = { signature, id: crypto.randomUUID() };
    if (source.kind === 'clone') source.input.operationId = receipt.current.id;
    const parsed = RemoteProjectAddInputSchema.safeParse({
      connectionProfileId: hostId,
      operationId: receipt.current.id,
      source,
    });
    if (!parsed.success) {
      setError(t('projectAdd.remoteInvalid'));
      return;
    }
    pending.current = true;
    setBusy(true);
    onBusyChange(true);
    setError('');
    setProgress(undefined);
    try {
      const result = await withSshAuthentication(hostId, () => addProject(parsed.data));
      receipt.current = undefined;
      if (result.status === 'confirmation-required') setConfirmation(result.path);
      else onDone();
    } catch (reason) {
      if (!isRemoteOperationOutcomeUnknown(reason)) receipt.current = undefined;
      toast.error(userErrorMessage(reason, 'userErrors.project'));
    } finally {
      pending.current = false;
      setBusy(false);
      onBusyChange(false);
    }
  }

  if (!mode)
    return (
      <CommandList className="min-h-52">
        <CommandGroup heading={t('projectAdd.sources')}>
          {(
            [
              ['existing', FolderOpenIcon, 'remoteOpen', 'remoteOpenDescription'],
              ['clone', FolderGitTwoIcon, 'gitTitle', 'remoteCloneDescription'],
              ['create', Add01Icon, 'sourceCreateTitle', 'remoteCreateDescription'],
            ] as const
          ).map(([kind, icon, title, description]) => (
            <CommandItem
              key={kind}
              value={t(`projectAdd.${title}`)}
              onSelect={() => {
                setMode(kind);
                setValue('');
              }}
            >
              <HugeiconsIcon icon={icon} aria-hidden="true" />
              <span className="flex flex-col">
                <span>{t(`projectAdd.${title}`)}</span>
                <span className="text-xs text-muted-foreground">
                  {t(`projectAdd.${description}`)}
                </span>
              </span>
            </CommandItem>
          ))}
        </CommandGroup>
      </CommandList>
    );

  if (browsing)
    return (
      <div className="flex flex-col gap-3 p-4">
        <form
          className="flex gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            void browse(browsePath);
          }}
        >
          <Input
            aria-label={t('projectAdd.remotePath')}
            value={browsePath}
            onChange={(event) => setBrowsePath(event.target.value)}
          />
          <Button type="submit" disabled={loading}>
            {t('projectAdd.openDirectory')}
          </Button>
        </form>
        <div className="flex max-h-64 min-h-32 flex-col overflow-auto" aria-busy={loading}>
          {loading ? (
            <p>{t('projectAdd.loadingDirectories')}</p>
          ) : (
            <>
              {listing?.parentPath ? (
                <Button
                  variant="ghost"
                  className="justify-start"
                  onClick={() => void browse(listing.parentPath!)}
                >
                  ..
                </Button>
              ) : null}
              {listing?.entries.map((entry) => (
                <Button
                  key={entry.path}
                  variant="ghost"
                  className="justify-start"
                  onClick={() => void browse(entry.path)}
                >
                  <HugeiconsIcon icon={FolderOpenIcon} data-icon="inline-start" />
                  {entry.name}
                </Button>
              ))}
            </>
          )}
        </div>
        <div className="flex justify-end gap-2">
          <Button
            variant="outline"
            onClick={() => {
              generation.current++;
              setBrowsing(false);
              setLoading(false);
            }}
          >
            {t('common.cancel')}
          </Button>
          <Button
            disabled={loading || !listing}
            onClick={() => {
              const selectedPath = listing!.path;
              setPath(selectedPath);
              setBrowsing(false);
              if (mode === 'existing') void submit(false, selectedPath);
            }}
          >
            {t('projectAdd.selectDirectory')}
          </Button>
        </div>
      </div>
    );

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        void submit(Boolean(confirmation));
      }}
    >
      <FieldGroup className="min-h-52 p-4">
        <Button
          type="button"
          variant="ghost"
          className="self-start"
          disabled={busy}
          onClick={() => {
            setMode(undefined);
            setConfirmation(undefined);
            setError('');
          }}
        >
          <HugeiconsIcon icon={ArrowLeft01Icon} data-icon="inline-start" aria-hidden="true" />
          {t('common.back')}
        </Button>
        {mode !== 'existing' ? (
          <Field>
            <FieldLabel htmlFor="remote-project-value">
              {t(mode === 'clone' ? 'projectAdd.gitTitle' : 'projectAdd.name')}
            </FieldLabel>
            <Input
              id="remote-project-value"
              autoFocus
              value={value}
              disabled={busy || !!confirmation}
              onChange={(event) => setValue(event.target.value)}
            />
          </Field>
        ) : null}
        <Field>
          <FieldLabel htmlFor="remote-project-path">
            {t(mode === 'existing' ? 'projectAdd.remotePath' : 'projectAdd.remoteParent')}
          </FieldLabel>
          <div className="flex gap-2">
            <Input
              id="remote-project-path"
              value={path}
              disabled={busy || !!confirmation}
              onChange={(event) => setPath(event.target.value)}
              autoCapitalize="off"
              autoCorrect="off"
              spellCheck={false}
            />
            <Button
              type="button"
              variant="outline"
              disabled={busy || !!confirmation}
              onClick={() => {
                setListing(undefined);
                setBrowsing(true);
                void browse(path || '~');
              }}
            >
              {t('common.browse')}
            </Button>
          </div>
        </Field>
        {error ? <FieldError>{error}</FieldError> : null}
        {confirmation ? (
          <>
            <p>{t('projectAdd.remoteFolderConfirmation')}</p>
            <div className="flex justify-end gap-2">
              <Button
                type="button"
                variant="outline"
                disabled={busy}
                onClick={() => setConfirmation(undefined)}
              >
                {t('common.cancel')}
              </Button>
              <Button type="button" disabled={busy} onClick={() => void submit(true)}>
                {t('projectAdd.openAsFolder')}
              </Button>
            </div>
          </>
        ) : (
          <Button
            type="submit"
            disabled={busy || !path.trim() || (mode !== 'existing' && !value.trim())}
          >
            {t(
              busy
                ? 'ssh.settingUp'
                : mode === 'existing'
                  ? 'projectAdd.remoteOpen'
                  : mode === 'clone'
                    ? 'projectAdd.clone'
                    : 'projectAdd.createProject',
            )}
          </Button>
        )}
        {busy && progress ? (
          <>
            <p>
              {t(`clonePhase.${progress.phase}`)} {progress.percent}%
            </p>
            <Progress value={progress.percent} />
          </>
        ) : null}
      </FieldGroup>
    </form>
  );
}
