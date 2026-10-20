import { RemoteProjectForm } from './remote-project-form';
import { SshProfileDialog } from '../settings/ssh-settings';
import { useSshWorkspaceState } from '../../store/ssh-workspace-state';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
} from '@hearth/ui/components/motion/select';
import { useEffect, useRef, useState, type FormEvent, type KeyboardEvent } from 'react';
import {
  Add01Icon,
  ArrowLeft01Icon,
  ComputerIcon,
  Folder01Icon,
  FolderGitTwoIcon,
  FolderOpenIcon,
  ServerStack01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  parseProjectCloneRemoteUrl,
  ProjectCreateNameSchema,
  ProjectOperationIdSchema,
  ProjectParentPathSchema,
  type SshTarget,
  type RemoteProjectAddInput,
  type ProjectAddInput,
  type ProjectAddResult,
  type ProjectCloneInput,
  type ProjectCloneProgressEvent,
  type ProjectCreateInput,
} from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  Command,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@hearth/ui/components/command';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from '@hearth/ui/components/field';
import { Input } from '@hearth/ui/components/input';
import { Kbd, KbdGroup } from '@hearth/ui/components/kbd';
import { Progress } from '@hearth/ui/components/progress';
import { toast } from '@hearth/ui/components/sonner';
import { useTranslation } from 'react-i18next';
import {
  errorMessage,
  isProjectMutation,
  joinNativePath,
  localProjectActivity,
  previousAddProjectStep,
  resolveLocalProjectResult,
  shouldNavigateBackFromForm,
  type AddProjectActivity,
} from './add-project-palette-logic';

type AddProjectStep = 'source' | 'clone' | 'create';

interface AddProjectPaletteProps {
  open: boolean;
  platform: string;
  onOpenChange(open: boolean): void;
  pickDirectory(): Promise<string | null>;
  getDefaultParentDirectory(): Promise<string>;
  addLocalProject(input: ProjectAddInput): Promise<ProjectAddResult>;
  addRemoteProject(input: RemoteProjectAddInput): Promise<ProjectAddResult>;
  cloneProject(input: ProjectCloneInput): Promise<unknown>;
  createProject(input: ProjectCreateInput): Promise<unknown>;
  onCloneProgress(listener: (event: ProjectCloneProgressEvent) => void): () => void;
}

/** Provides keyboard-first local, clone, and create Project flows. */
export function AddProjectPalette({
  open,
  platform,
  onOpenChange,
  pickDirectory,
  getDefaultParentDirectory,
  addLocalProject,
  addRemoteProject,
  cloneProject,
  createProject,
  onCloneProgress,
}: AddProjectPaletteProps) {
  const { t } = useTranslation();
  const [hostId, setHostId] = useState('local');
  const [hosts, setHosts] = useState<SshTarget[]>([]);
  const [addingHost, setAddingHost] = useState(false);
  const [remoteBusy, setRemoteBusy] = useState(false);
  const remoteBusyRef = useRef(false);
  const connections = useSshWorkspaceState((state) => state.connections);
  const [step, setStep] = useState<AddProjectStep>('source');
  const [query, setQuery] = useState('');
  const [cloneUrl, setCloneUrl] = useState('');
  const [cloneParentPath, setCloneParentPath] = useState('');
  const [createName, setCreateName] = useState('');
  const [createParentPath, setCreateParentPath] = useState('');
  const [activity, setActivity] = useState<AddProjectActivity>();
  const [error, setError] = useState<string>();
  const [cloneProgress, setCloneProgress] = useState<ProjectCloneProgressEvent>();
  const [localConfirmationPath, setLocalConfirmationPath] = useState<string>();
  const [confirmationError, setConfirmationError] = useState<string>();
  const activityRef = useRef<AddProjectActivity | undefined>(undefined);
  const cloneOperationIdRef = useRef<string | null>(null);

  useEffect(() => {
    activityRef.current = activity;
  }, [activity]);

  useEffect(() => {
    if (!open) return;
    setHostId('local');
    void window.hearth.sshTargets
      ?.list()
      .then(setHosts)
      .catch((reason) => toast.error(errorMessage(reason)));
    setStep('source');
    setQuery('');
    setCloneUrl('');
    setCloneParentPath('');
    setCreateName('');
    setCreateParentPath('');
    setActivity(undefined);
    setError(undefined);
    setCloneProgress(undefined);
    setLocalConfirmationPath(undefined);
    setConfirmationError(undefined);
    cloneOperationIdRef.current = null;
    let cancelled = false;
    void getDefaultParentDirectory()
      .then((parentPath) => {
        if (cancelled) return;
        setCloneParentPath((current) => current || parentPath);
        setCreateParentPath((current) => current || parentPath);
      })
      .catch((): void => {});
    return () => {
      cancelled = true;
    };
  }, [getDefaultParentDirectory, open]);

  useEffect(() => {
    if (!open) return;
    return onCloneProgress((event) => {
      if (event.operationId === cloneOperationIdRef.current) setCloneProgress(event);
    });
  }, [onCloneProgress, open]);

  const busy = activity !== undefined;
  const cloneDirectoryName = parseProjectCloneRemoteUrl(cloneUrl.trim())?.directoryName;
  const cloneTargetPreview =
    cloneDirectoryName && cloneParentPath.trim()
      ? joinNativePath(cloneParentPath, cloneDirectoryName, platform)
      : undefined;
  const createTargetPreview =
    createName.trim() && createParentPath.trim()
      ? joinNativePath(createParentPath, createName.trim(), platform)
      : undefined;

  /** Keeps an in-flight filesystem mutation visible until it settles. */
  function handleOpenChange(nextOpen: boolean): void {
    if (!nextOpen && (remoteBusyRef.current || isProjectMutation(activityRef.current))) return;
    onOpenChange(nextOpen);
  }

  /** Returns to Sources without discarding form values that may be useful on retry. */
  function goBack(): void {
    if (activityRef.current === 'cloning' || activityRef.current === 'creating') return;
    setError(undefined);
    setQuery('');
    const previousStep = previousAddProjectStep(step);
    if (previousStep) setStep(previousStep);
  }

  /** Uses Backspace as Back outside inputs while the current form is not mutating a Project. */
  function handlePaletteKeyDown(event: KeyboardEvent<HTMLElement>): void {
    if (
      step !== 'source' &&
      shouldNavigateBackFromForm(
        event.key,
        event.target instanceof HTMLElement ? event.target.tagName : '',
        activityRef.current,
      )
    ) {
      event.preventDefault();
      goBack();
    }
  }

  /** Opens the native picker and either adds the folder or requests a VCS decision. */
  async function chooseLocalProject(): Promise<void> {
    if (activityRef.current) return;
    setError(undefined);
    setActivity('picking-local');
    activityRef.current = 'picking-local';
    try {
      const path = await pickDirectory();
      if (!path) return;
      setActivity('detecting-local');
      activityRef.current = 'detecting-local';
      const result = await addLocalProject({ path, mode: 'detect' });
      const resolution = resolveLocalProjectResult(result);
      if (resolution.action === 'confirm') {
        setLocalConfirmationPath(resolution.path);
        setConfirmationError(undefined);
      } else {
        onOpenChange(false);
      }
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setActivity(undefined);
      activityRef.current = undefined;
    }
  }

  /** Completes the explicit non-Git decision while keeping initialization failures recoverable. */
  async function completeLocalProject(mode: 'initialize-git' | 'folder'): Promise<void> {
    if (activityRef.current || !localConfirmationPath) return;
    const nextActivity = localProjectActivity(mode);
    setConfirmationError(undefined);
    setActivity(nextActivity);
    activityRef.current = nextActivity;
    try {
      const result = await addLocalProject({ path: localConfirmationPath, mode });
      if (result.status !== 'added') {
        setLocalConfirmationPath(result.path);
        return;
      }
      setLocalConfirmationPath(undefined);
      onOpenChange(false);
    } catch (reason) {
      setConfirmationError(errorMessage(reason));
    } finally {
      setActivity(undefined);
      activityRef.current = undefined;
    }
  }

  /** Treats Cancel and Escape as returning to the still-open source Palette. */
  function handleConfirmationOpenChange(nextOpen: boolean): void {
    if (nextOpen || isProjectMutation(activityRef.current)) return;
    setLocalConfirmationPath(undefined);
    setConfirmationError(undefined);
  }

  /** Selects a parent directory without closing or advancing the current form. */
  async function chooseParent(kind: 'clone' | 'create'): Promise<void> {
    if (activityRef.current) return;
    const nextActivity = kind === 'clone' ? 'picking-clone-parent' : 'picking-create-parent';
    setError(undefined);
    setActivity(nextActivity);
    activityRef.current = nextActivity;
    try {
      const parentPath = await pickDirectory();
      if (parentPath) {
        if (kind === 'clone') setCloneParentPath(parentPath);
        else setCreateParentPath(parentPath);
      }
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setActivity(undefined);
      activityRef.current = undefined;
    }
  }

  /** Validates the clone form and tracks only progress for its generated operation ID. */
  async function submitClone(event: FormEvent): Promise<void> {
    event.preventDefault();
    if (activityRef.current) return;
    const remoteUrl = cloneUrl.trim();
    const parentPath = cloneParentPath.trim();
    if (!parseProjectCloneRemoteUrl(remoteUrl)) {
      setError(t('projectAdd.errorGitUrl'));
      return;
    }
    if (!ProjectParentPathSchema.safeParse(parentPath).success) {
      setError(t('projectAdd.errorParentPath'));
      return;
    }
    const operationId = ProjectOperationIdSchema.parse(crypto.randomUUID());
    cloneOperationIdRef.current = operationId;
    setError(undefined);
    setCloneProgress({
      type: 'project.clone.progress',
      operationId,
      phase: 'preparing',
      percent: 0,
    });
    setActivity('cloning');
    activityRef.current = 'cloning';
    try {
      await cloneProject({ operationId, remoteUrl, parentPath });
      onOpenChange(false);
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setActivity(undefined);
      activityRef.current = undefined;
      cloneOperationIdRef.current = null;
    }
  }

  /** Creates a Git Project from a safe name and parent directory. */
  async function submitCreate(event: FormEvent): Promise<void> {
    event.preventDefault();
    if (activityRef.current) return;
    const name = createName.trim();
    const parentPath = createParentPath.trim();
    if (!ProjectCreateNameSchema.safeParse(name).success) {
      setError(t('projectAdd.errorProjectName'));
      return;
    }
    if (!ProjectParentPathSchema.safeParse(parentPath).success) {
      setError(t('projectAdd.errorParentPath'));
      return;
    }
    setError(undefined);
    setActivity('creating');
    activityRef.current = 'creating';
    try {
      await createProject({ name, parentPath });
      onOpenChange(false);
    } catch (reason) {
      toast.error(t('projectAdd.projectCreationFailed'), { description: errorMessage(reason) });
      onOpenChange(false);
    } finally {
      setActivity(undefined);
      activityRef.current = undefined;
    }
  }

  return (
    <>
      <CommandDialog
        open={open}
        onOpenChange={handleOpenChange}
        title={t('projectAdd.addTitle')}
        description={t('projectAdd.addDescription')}
        className="top-1/2 -translate-y-1/2 sm:max-w-xl"
      >
        <Command
          shouldFilter={hostId === 'local' && step === 'source'}
          loop
          onKeyDown={handlePaletteKeyDown}
        >
          <div className="flex items-center gap-2 border-b p-3">
            <span className="text-muted-foreground">{t('projectAdd.host')}</span>
            <Select
              value={hostId}
              disabled={busy || remoteBusy}
              onValueChange={(value) => {
                if (value === 'add-host') {
                  setAddingHost(true);
                  return;
                }
                setHostId(value);
                setStep('source');
                setError(undefined);
              }}
            >
              <SelectTrigger className="min-w-0 flex-1">
                <span className="truncate">
                  {hostId === 'local'
                    ? t('projectAdd.localHost')
                    : `${hosts.find((host) => host.id === hostId)?.label ?? hostId} · ${t(`ssh.status.${connections[hostId]?.status ?? 'disconnected'}`)}`}
                </span>
              </SelectTrigger>
              <SelectContent className="min-w-72">
                <SelectGroup>
                  <SelectItem value="add-host" label={t('ssh.add')} textValue={t('ssh.add')}>
                    <HugeiconsIcon
                      icon={Add01Icon}
                      className="size-4 shrink-0"
                      aria-hidden="true"
                    />
                    {t('ssh.add')}
                  </SelectItem>
                  <SelectItem
                    value="local"
                    label={t('projectAdd.localHost')}
                    textValue={t('projectAdd.localHost')}
                  >
                    <HugeiconsIcon
                      icon={ComputerIcon}
                      className="size-4 shrink-0"
                      aria-hidden="true"
                    />
                    {t('projectAdd.localHost')}
                  </SelectItem>
                  {hosts.map((host) => {
                    const hostText = `${host.label} · ${t(`ssh.status.${connections[host.id]?.status ?? 'disconnected'}`)}`;
                    return (
                      <SelectItem
                        key={host.id}
                        value={host.id}
                        label={hostText}
                        textValue={hostText}
                      >
                        <HugeiconsIcon
                          icon={ServerStack01Icon}
                          className="size-4 shrink-0"
                          aria-hidden="true"
                        />
                        {hostText}
                      </SelectItem>
                    );
                  })}
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>
          {hostId !== 'local' ? (
            <RemoteProjectForm
              key={hostId}
              hostId={hostId}
              addProject={addRemoteProject}
              onDone={() => onOpenChange(false)}
              onBusyChange={(value) => {
                remoteBusyRef.current = value;
                setRemoteBusy(value);
              }}
            />
          ) : step === 'source' ? (
            <SourceStep
              query={query}
              busy={busy}
              onQueryChange={setQuery}
              onChooseLocal={() => void chooseLocalProject()}
              onChooseClone={() => {
                setStep('clone');
                setError(undefined);
              }}
              onChooseCreate={() => {
                setStep('create');
                setError(undefined);
              }}
            />
          ) : step === 'clone' ? (
            <ProjectFormStep
              kind="clone"
              busy={busy}
              firstValue={cloneUrl}
              parentPath={cloneParentPath}
              targetPreview={cloneTargetPreview}
              error={error}
              onFirstValueChange={setCloneUrl}
              onParentPathChange={setCloneParentPath}
              onBrowse={() => void chooseParent('clone')}
              onBack={goBack}
              onSubmit={(event) => void submitClone(event)}
            />
          ) : (
            <ProjectFormStep
              kind="create"
              busy={busy}
              firstValue={createName}
              parentPath={createParentPath}
              targetPreview={createTargetPreview}
              error={error}
              onFirstValueChange={setCreateName}
              onParentPathChange={setCreateParentPath}
              onBrowse={() => void chooseParent('create')}
              onBack={goBack}
              onSubmit={(event) => void submitCreate(event)}
            />
          )}

          {hostId === 'local' && step === 'source' && error ? (
            <p
              role="alert"
              className="border-t border-destructive/20 bg-destructive/10 px-4 py-2 text-xs text-destructive"
            >
              {error}
            </p>
          ) : null}

          {hostId !== 'local' ? null : activity === 'cloning' && cloneProgress ? (
            <CloneProgressFooter progress={cloneProgress} />
          ) : (
            <PaletteFooter step={step} activity={activity} />
          )}
        </Command>
      </CommandDialog>
      {addingHost ? (
        <SshProfileDialog
          target="new"
          onClose={() => setAddingHost(false)}
          onSaved={async (target) => {
            setHosts(await window.hearth.sshTargets.list());
            setHostId(target.id);
          }}
        />
      ) : null}
      <Dialog open={Boolean(localConfirmationPath)} onOpenChange={handleConfirmationOpenChange}>
        <DialogContent
          className="sm:max-w-md"
          showCloseButton={false}
          onEscapeKeyDown={(event) => {
            if (isProjectMutation(activityRef.current)) event.preventDefault();
          }}
          onInteractOutside={(event) => {
            if (isProjectMutation(activityRef.current)) event.preventDefault();
          }}
        >
          <DialogHeader>
            <DialogTitle>{t('projectAdd.confirmTitle')}</DialogTitle>
            <DialogDescription>{t('projectAdd.confirmDescription')}</DialogDescription>
          </DialogHeader>
          {confirmationError ? (
            <p
              role="alert"
              className="rounded-lg border border-destructive/20 bg-destructive/10 px-3 py-2 text-xs text-destructive"
            >
              {confirmationError}
            </p>
          ) : null}
          <DialogFooter className="sm:flex-nowrap">
            <Button
              variant="outline"
              disabled={busy}
              onClick={() => handleConfirmationOpenChange(false)}
            >
              {t('common.cancel')}
            </Button>
            <Button
              variant="secondary"
              disabled={busy}
              onClick={() => void completeLocalProject('initialize-git')}
            >
              {activity === 'initializing-git'
                ? t('projectAdd.initializing')
                : t('projectAdd.initialize')}
            </Button>
            <Button disabled={busy} onClick={() => void completeLocalProject('folder')}>
              {activity === 'opening-folder'
                ? t('projectAdd.opening')
                : t('projectAdd.openAsFolder')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

interface SourceStepProps {
  query: string;
  busy: boolean;
  onQueryChange(value: string): void;
  onChooseLocal(): void;
  onChooseClone(): void;
  onChooseCreate(): void;
}

/** Renders searchable Add Project entry methods. */
function SourceStep({
  query,
  busy,
  onQueryChange,
  onChooseLocal,
  onChooseClone,
  onChooseCreate,
}: SourceStepProps) {
  const { t } = useTranslation();

  return (
    <>
      <CommandInput
        autoFocus
        value={query}
        onValueChange={onQueryChange}
        placeholder={t('projectAdd.search')}
        disabled={busy}
      />
      <CommandList className="min-h-52">
        <CommandEmpty>{t('projectAdd.noMatches')}</CommandEmpty>
        <CommandGroup heading={t('projectAdd.sources')}>
          <SourceItem
            icon={Folder01Icon}
            value={`${t('projectAdd.folderTitle')} ${t('projectAdd.folderDescription')} local folder browse disk project`}
            title={t('projectAdd.folderTitle')}
            description={t('projectAdd.folderDescription')}
            disabled={busy}
            onSelect={onChooseLocal}
          />
          <SourceItem
            icon={FolderGitTwoIcon}
            value={`${t('projectAdd.gitTitle')} ${t('projectAdd.gitDescription')} git url clone remote repository`}
            title={t('projectAdd.gitTitle')}
            description={t('projectAdd.gitDescription')}
            disabled={busy}
            onSelect={onChooseClone}
          />
          <SourceItem
            icon={Add01Icon}
            value={`${t('projectAdd.sourceCreateTitle')} ${t('projectAdd.sourceCreateDescription')} create new project git repository`}
            title={t('projectAdd.sourceCreateTitle')}
            description={t('projectAdd.sourceCreateDescription')}
            disabled={busy}
            onSelect={onChooseCreate}
          />
        </CommandGroup>
      </CommandList>
    </>
  );
}

interface SourceItemProps {
  icon: typeof Folder01Icon;
  value: string;
  title: string;
  description: string;
  disabled: boolean;
  onSelect(): void;
}

/** Keeps source rows visually and semantically consistent. */
function SourceItem({ icon, value, title, description, disabled, onSelect }: SourceItemProps) {
  return (
    <CommandItem value={value} disabled={disabled} onSelect={onSelect}>
      <HugeiconsIcon icon={icon} className="size-5 text-muted-foreground" aria-hidden="true" />
      <span className="flex min-w-0 flex-col">
        <span className="font-medium">{title}</span>
        <span className="text-xs text-muted-foreground">{description}</span>
      </span>
    </CommandItem>
  );
}

interface ProjectFormStepProps {
  kind: 'clone' | 'create';
  busy: boolean;
  firstValue: string;
  parentPath: string;
  targetPreview?: string;
  error?: string;
  onFirstValueChange(value: string): void;
  onParentPathChange(value: string): void;
  onBrowse(): void;
  onBack(): void;
  onSubmit(event: FormEvent): void;
}

/** Renders the shared two-field layout for cloning and creating Projects. */
function ProjectFormStep({
  kind,
  busy,
  firstValue,
  parentPath,
  targetPreview,
  error,
  onFirstValueChange,
  onParentPathChange,
  onBrowse,
  onBack,
  onSubmit,
}: ProjectFormStepProps) {
  const { t } = useTranslation();
  const isClone = kind === 'clone';
  const firstInputId = isClone ? 'clone-git-url' : 'create-project-name';
  const parentInputId = isClone ? 'clone-parent-path' : 'create-parent-path';
  return (
    <form onSubmit={onSubmit}>
      <StepHeader
        title={isClone ? t('projectAdd.cloneTitle') : t('projectAdd.createTitle')}
        description={isClone ? t('projectAdd.cloneDescription') : t('projectAdd.createDescription')}
        disabled={busy}
        onBack={onBack}
      />
      <FieldGroup className="min-h-52 p-4">
        <Field>
          <FieldLabel htmlFor={firstInputId}>
            {isClone ? t('projectAdd.gitTitle') : t('projectAdd.name')}
          </FieldLabel>
          <Input
            id={firstInputId}
            autoFocus
            autoComplete="off"
            spellCheck={false}
            value={firstValue}
            placeholder={isClone ? 'https://github.com/owner/repository.git' : 'my-project'}
            disabled={busy}
            onChange={(event) => onFirstValueChange(event.target.value)}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor={parentInputId}>{t('projectAdd.location')}</FieldLabel>
          <div className="flex gap-2">
            <Input
              id={parentInputId}
              value={parentPath}
              placeholder="/path/to/projects"
              disabled={busy}
              onChange={(event) => onParentPathChange(event.target.value)}
            />
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              aria-label={t('projectAdd.chooseParent')}
              title={t('projectAdd.chooseParent')}
              onClick={onBrowse}
            >
              <HugeiconsIcon icon={FolderOpenIcon} data-icon="inline-start" aria-hidden="true" />
              {t('common.browse')}
            </Button>
          </div>
          <FieldDescription>{t('projectAdd.parentDescription')}</FieldDescription>
        </Field>
        {targetPreview ? (
          <p
            className="truncate rounded-lg border bg-well px-3 py-2 font-mono text-xs text-muted-foreground"
            title={targetPreview}
          >
            {targetPreview}
          </p>
        ) : null}
        {error ? <FieldError>{error}</FieldError> : null}
        <Button
          type="submit"
          className="mt-auto w-full"
          disabled={busy || !firstValue.trim() || !parentPath.trim()}
        >
          {isClone
            ? busy
              ? t('projectAdd.cloning')
              : t('projectAdd.clone')
            : busy
              ? t('projectAdd.creating')
              : t('projectAdd.createProject')}
        </Button>
      </FieldGroup>
    </form>
  );
}

/** Gives form steps a consistent Back affordance and context. */
function StepHeader({
  title,
  description,
  disabled,
  onBack,
}: {
  title: string;
  description: string;
  disabled: boolean;
  onBack(): void;
}) {
  const { t } = useTranslation();

  return (
    <div className="flex items-start gap-3 border-b px-4 py-3">
      <Button
        type="button"
        variant="ghost"
        size="icon"
        disabled={disabled}
        aria-label={t('common.back')}
        title={t('common.back')}
        onClick={onBack}
      >
        <HugeiconsIcon icon={ArrowLeft01Icon} data-icon="inline-start" aria-hidden="true" />
      </Button>
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="font-medium">{title}</span>
        <span className="text-xs text-muted-foreground">{description}</span>
      </div>
    </div>
  );
}

/** Replaces keyboard hints with determinate clone progress while mutation is active. */
function CloneProgressFooter({ progress }: { progress: ProjectCloneProgressEvent }) {
  const { t } = useTranslation();
  const phase = t(`clonePhase.${progress.phase}`);

  return (
    <div className="-mx-1 -mb-1 flex min-h-14 shrink-0 flex-col justify-center gap-2 border-t bg-well px-4">
      <div className="flex items-center justify-between text-xs text-muted-foreground">
        <span>{phase}</span>
        <span>{progress.percent}%</span>
      </div>
      <Progress value={progress.percent} aria-label={`${phase} ${progress.percent}%`} />
    </div>
  );
}

/** Keeps keyboard guidance stable while labels reflect the current action. */
function PaletteFooter({
  step,
  activity,
}: {
  step: AddProjectStep;
  activity?: AddProjectActivity;
}) {
  const { t } = useTranslation();
  const actionLabel =
    activity === 'detecting-local'
      ? t('projectAdd.actionAdding')
      : activity === 'initializing-git'
        ? t('projectAdd.actionInitializing')
        : activity === 'opening-folder'
          ? t('projectAdd.actionOpening')
          : activity === 'creating'
            ? t('projectAdd.actionCreating')
            : activity?.startsWith('picking')
              ? t('projectAdd.actionChoosing')
              : step === 'clone'
                ? t('projectAdd.actionClone')
                : step === 'create'
                  ? t('projectAdd.actionCreate')
                  : t('projectAdd.actionSelect');

  if (isProjectMutation(activity)) {
    return (
      <div className="-mx-1 -mb-1 flex min-h-11 shrink-0 items-center border-t bg-well px-4 text-xs text-muted-foreground">
        <span>{t('projectAdd.projectPending', { action: actionLabel })}</span>
        <span className="ml-auto">{t('common.pleaseWait')}</span>
      </div>
    );
  }

  return (
    <div className="-mx-1 -mb-1 flex min-h-11 shrink-0 items-center gap-4 border-t bg-well px-4 text-xs text-muted-foreground">
      {step === 'source' ? (
        <KbdGroup>
          <Kbd>↑</Kbd>
          <Kbd>↓</Kbd>
          <span>{t('projectAdd.navigate')}</span>
        </KbdGroup>
      ) : null}
      <KbdGroup>
        <Kbd>Enter</Kbd>
        <span>{actionLabel}</span>
      </KbdGroup>
      {step !== 'source' ? (
        <KbdGroup>
          <Kbd>Backspace</Kbd>
          <span>{t('common.back')}</span>
        </KbdGroup>
      ) : null}
      <KbdGroup className="ml-auto">
        <Kbd>Esc</Kbd>
        <span>{t('projectAdd.closeHint')}</span>
      </KbdGroup>
    </div>
  );
}
