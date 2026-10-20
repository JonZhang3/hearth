import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { EASE_OUT, MOTION_MS } from '@hearth/ui/lib/ease';
import {
  ArrowDown01Icon,
  Cancel01Icon,
  FilterHorizontalIcon,
  Refresh01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  ScriptCreateInputSchema,
  type Project,
  type ScriptDiscoverResult,
  type ScriptDiscoveryCandidate,
  type WorkspaceId,
} from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
} from '@hearth/ui/components/dropdown-menu';
import { Checkbox } from '@hearth/ui/components/checkbox';
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@hearth/ui/components/collapsible';
import { Empty, EmptyDescription } from '@hearth/ui/components/empty';
import { DialogFooter } from '@hearth/ui/components/dialog';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@hearth/ui/components/field';
import { Input } from '@hearth/ui/components/input';
import { Textarea } from '@hearth/ui/components/textarea';
import { Badge } from '@hearth/ui/components/badge';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { Separator } from '@hearth/ui/components/separator';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { useAppStore } from '../../store/app-store';
import { userErrorMessage } from '../../user-error-message';
import { createDiscoverySearch } from './script-discovery-search';

const EMPTY: never[] = [];
type Draft = { candidate: ScriptDiscoveryCandidate; reviewed: boolean };
const fingerprint = (candidate: ScriptDiscoveryCandidate) => JSON.stringify(candidate);
const commandKey = (candidate: { workingDirectory?: string; command: string }) =>
  `${candidate.workingDirectory || '.'}\0${candidate.command.trimEnd()}`;
type AdditionStatus = 'all' | 'notAdded' | 'added' | 'selected';
const hasPlaceholder = (command: string) =>
  /<(?:device|destination|value|build-directory|[\w-]+)>/u.test(command);

/** Keeps discovery transient until the user explicitly saves a selection. */
export function ScriptDiscoveryPanel({
  project,
  workspaceId,
  active,
  busy,
  onBusyChange,
  onClose,
}: {
  project: Project;
  workspaceId?: WorkspaceId;
  active: boolean;
  busy: boolean;
  onBusyChange(value: boolean): void;
  onClose(): void;
}) {
  const { t } = useTranslation();
  const reduceMotion = useReducedMotion();
  const projects = useAppStore((state) => state.projects);
  const currentWorkspace = useAppStore((state) => state.workspaceSession?.workspaceId);
  const saved = useAppStore((state) => state.scriptsByProject[project.id]) ?? EMPTY;
  const loadScripts = useAppStore((state) => state.loadScripts);
  const createScripts = useAppStore((state) => state.createScripts);
  const workspaces = useMemo(
    () =>
      projects
        .find((item) => item.project.id === project.id)
        ?.workspaces.filter((item) => item.availability === 'available') ?? EMPTY,
    [projects, project.id],
  );
  const defaultWorkspace =
    workspaceId ??
    workspaces.find((w) => w.id === currentWorkspace)?.id ??
    workspaces.find((w) => w.isMainWorktree)?.id ??
    workspaces[0]?.id;
  const [chosenWorkspace, setChosenWorkspace] = useState<WorkspaceId>();
  const scanWorkspace = chosenWorkspace ?? defaultWorkspace;
  const [result, setResult] = useState<ScriptDiscoverResult>();
  const [drafts, setDrafts] = useState<Record<string, Draft>>({});
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [query, setQuery] = useState('');
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [ecosystem, setEcosystem] = useState('all');
  const [additionStatus, setAdditionStatus] = useState<AdditionStatus>('all');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQuery(query), 200);
    return () => window.clearTimeout(timer);
  }, [query]);
  // Clearing the field restores the list immediately, including while a timer is pending.
  const searchQuery = query.trim() ? debouncedQuery : '';
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();
  const [revision, setRevision] = useState(0);
  const [expanded, setExpanded] = useState<string>();
  const generation = useRef(0);
  const previous = useRef<
    { workspace: WorkspaceId; revision: number; result: ScriptDiscoverResult } | undefined
  >(undefined);
  const entered = useRef(false);

  useEffect(() => {
    void loadScripts(project.id).catch(() => {});
  }, [loadScripts, project.id]);
  // Entering the discovery tab starts a scan once; later tab switches preserve its draft.
  useEffect(() => {
    if (active) entered.current = true;
    if (!entered.current || !scanWorkspace) return;
    if (previous.current?.workspace === scanWorkspace && previous.current.revision === revision)
      return;
    const request = ++generation.current;
    const old = previous.current;
    const sameWorkspace = old?.workspace === scanWorkspace;
    if (!sameWorkspace) {
      // A cleared view must not reuse the previous Workspace's completed-scan shortcut.
      previous.current = undefined;
      setResult(undefined);
      setDrafts({});
      setSelected(new Set());
      setExpanded(undefined);
    }
    setLoading(true);
    setError(undefined);
    void window.hearth.scripts
      .discover(scanWorkspace)
      .then((next) => {
        if (request !== generation.current) return;
        const unchanged = new Set(
          next.candidates
            .filter(
              (candidate) =>
                sameWorkspace &&
                old.result.candidates.some(
                  (item) =>
                    item.id === candidate.id && fingerprint(item) === fingerprint(candidate),
                ),
            )
            .map((c) => c.id),
        );
        setDrafts((current) =>
          Object.fromEntries(
            next.candidates.map((candidate) => [
              candidate.id,
              unchanged.has(candidate.id) && current[candidate.id]
                ? current[candidate.id]!
                : {
                    candidate: {
                      ...candidate,
                      workingDirectory:
                        candidate.workingDirectory === '.' ? '' : candidate.workingDirectory,
                    },
                    reviewed: !candidate.needsInput,
                  },
            ]),
          ),
        );
        setSelected((current) => new Set([...current].filter((id) => unchanged.has(id))));
        setEcosystem((current) =>
          next.candidates.some((candidate) => candidate.ecosystem === current) ? current : 'all',
        );
        previous.current = { workspace: scanWorkspace, revision, result: next };
        setResult(next);
      })
      .catch((reason) => {
        if (request === generation.current)
          setError(userErrorMessage(reason, 'scripts.discoveryFailed'));
      })
      .finally(() => {
        if (request === generation.current) setLoading(false);
      });
    return () => {
      generation.current++;
    };
  }, [active, scanWorkspace, revision]);

  const valid = (draft: Draft) =>
    draft.reviewed &&
    !hasPlaceholder(draft.candidate.command) &&
    ScriptCreateInputSchema.safeParse({ projectId: project.id, ...draft.candidate }).success;
  const savedKeys = useMemo(() => new Set(saved.map(commandKey)), [saved]);
  const added = (candidate: ScriptDiscoveryCandidate) => savedKeys.has(commandKey(candidate));
  const ecosystems = useMemo(
    () => [...new Set(result?.candidates.map((candidate) => candidate.ecosystem) ?? [])].sort(),
    [result],
  );
  const hasFilters = ecosystem !== 'all' || additionStatus !== 'all';
  const statusOptions = useMemo(() => {
    const available = new Set<AdditionStatus>(['all', additionStatus]);
    for (const original of result?.candidates ?? EMPTY) {
      const candidate = drafts[original.id]?.candidate ?? original;
      available.add(savedKeys.has(commandKey(candidate)) ? 'added' : 'notAdded');
      if (selected.has(original.id)) available.add('selected');
    }
    return (['all', 'notAdded', 'added', 'selected'] as const).filter((status) =>
      available.has(status),
    );
  }, [result, drafts, savedKeys, selected, additionStatus]);
  const visible = useMemo(() => {
    const matches = createDiscoverySearch(searchQuery);
    return (result?.candidates ?? EMPTY).filter((original) => {
      const candidate = drafts[original.id]?.candidate ?? original;
      if (ecosystem !== 'all' && candidate.ecosystem !== ecosystem) return false;
      const isAdded = savedKeys.has(commandKey(candidate));
      if (additionStatus === 'added' && !isAdded) return false;
      if (additionStatus === 'notAdded' && isAdded) return false;
      if (additionStatus === 'selected' && !selected.has(original.id)) return false;
      return matches(candidate);
    });
  }, [result, drafts, searchQuery, ecosystem, additionStatus, savedKeys, selected]);
  const groups = new Map<string, ScriptDiscoveryCandidate[]>();
  for (const candidate of visible) {
    const group = groups.get(candidate.workingDirectory) ?? [];
    group.push(candidate);
    groups.set(candidate.workingDirectory, group);
  }
  const selectable = visible
    .filter((c) => drafts[c.id] && valid(drafts[c.id]!) && !added(drafts[c.id]!.candidate))
    .map((c) => c.id);
  const chosen = [...selected]
    .map((id) => drafts[id])
    .filter((d): d is Draft => Boolean(d) && valid(d!) && !added(d!.candidate));
  const toggle = (id: string, checked: boolean) =>
    setSelected((current) => {
      const next = new Set(current);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  const update = (id: string, changes: Partial<ScriptDiscoveryCandidate>, reviewed?: boolean) =>
    setDrafts((current) => {
      const draft = current[id]!;
      return {
        ...current,
        [id]: {
          candidate: { ...draft.candidate, ...changes },
          reviewed: reviewed ?? draft.reviewed,
        },
      };
    });
  async function save() {
    if (!chosen.length || busy || loading) return;
    onBusyChange(true);
    setError(undefined);
    try {
      await createScripts({
        projectId: project.id,
        items: chosen.map(({ candidate: c }) => ({
          name: c.name,
          command: c.command,
          workingDirectory: c.workingDirectory || '.',
        })),
      });
      onClose();
    } catch (reason) {
      setError(userErrorMessage(reason, 'scripts.discoverySaveFailed'));
    } finally {
      onBusyChange(false);
    }
  }

  return (
    <div className={active ? 'flex min-h-0 flex-col gap-3' : 'hidden'} data-script-discovery>
      <div>
        <div className="flex min-w-0 items-center gap-2">
          <Input
            className="min-w-0 flex-1"
            aria-label={t('scripts.searchCommands')}
            placeholder={t('scripts.searchCommands')}
            value={query}
            disabled={!scanWorkspace}
            onChange={(event) => setQuery(event.target.value)}
          />
          {workspaces.length > 0 ? (
            <Select
              className="max-w-[30%] shrink-0"
              value={scanWorkspace}
              onValueChange={(value) => setChosenWorkspace(value as WorkspaceId)}
            >
              <SelectTrigger
                disabled={busy}
                aria-label={t('scripts.scanWorkspace')}
                className="w-full min-w-0"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {workspaces.map((workspace) => (
                    <SelectItem key={workspace.id} value={workspace.id}>
                      {workspace.displayName ?? workspace.branch ?? workspace.path}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          ) : (
            <p className="max-w-[30%] truncate text-sm text-muted-foreground">
              {workspaces[0]?.displayName ?? workspaces[0]?.branch ?? project.name}
            </p>
          )}
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant={hasFilters ? 'secondary' : 'ghost'}
                size="icon"
                aria-label={t('scripts.filters')}
                aria-expanded={filtersOpen}
                aria-controls="script-discovery-filters"
                disabled={!scanWorkspace}
                onClick={() => setFiltersOpen((open) => !open)}
              >
                <HugeiconsIcon icon={FilterHorizontalIcon} aria-hidden="true" />
              </Button>
            </TooltipTrigger>
            <TooltipContent>{t('scripts.filters')}</TooltipContent>
          </Tooltip>
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="ghost"
                size="icon"
                aria-label={t('scripts.refresh')}
                disabled={!scanWorkspace || loading || busy}
                onClick={() => setRevision((value) => value + 1)}
              >
                <HugeiconsIcon
                  icon={Refresh01Icon}
                  aria-hidden="true"
                  className={loading ? 'motion-safe:animate-spin' : undefined}
                />
              </Button>
            </TooltipTrigger>
            <TooltipContent>{t('scripts.refresh')}</TooltipContent>
          </Tooltip>
        </div>
        <AnimatePresence initial={false}>
          {filtersOpen && (
            <motion.div
              key="filters"
              initial={{ height: 0, opacity: 0, overflow: 'hidden' }}
              animate={{ height: 'auto', opacity: 1, overflow: 'visible' }}
              exit={{ height: 0, opacity: 0, overflow: 'hidden' }}
              transition={{
                duration: reduceMotion ? 0 : MOTION_MS.slow / 1000,
                ease: EASE_OUT,
              }}
              inert={!filtersOpen}
            >
              <div className="pt-3">
                <div
                  id="script-discovery-filters"
                  className="grid grid-cols-1 gap-3 rounded-card bg-well p-3 sm:grid-cols-2"
                >
                  <Field>
                    <FieldLabel id="script-filter-ecosystem-label">
                      {t('scripts.filterEcosystem')}
                    </FieldLabel>
                    <Select value={ecosystem} onValueChange={setEcosystem}>
                      <SelectTrigger
                        aria-labelledby="script-filter-ecosystem-label"
                        className="w-full"
                        aria-label={t('scripts.filterEcosystem')}
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent className="w-full min-w-0">
                        <SelectGroup>
                          <SelectItem value="all">{t('scripts.allEcosystems')}</SelectItem>
                          {ecosystems.map((value) => (
                            <SelectItem key={value} value={value}>
                              {value}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>
                  <Field>
                    <FieldLabel id="script-filter-status-label">
                      {t('scripts.filterAdditionStatus')}
                    </FieldLabel>
                    <Select
                      value={additionStatus}
                      onValueChange={(value) => setAdditionStatus(value as AdditionStatus)}
                    >
                      <SelectTrigger
                        aria-labelledby="script-filter-status-label"
                        className="w-full"
                        aria-label={t('scripts.filterAdditionStatus')}
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent className="w-full min-w-0">
                        <SelectGroup>
                          {statusOptions.map((value) => (
                            <SelectItem key={value} value={value}>
                              {t(`scripts.additionStatus.${value}`)}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>
                </div>
              </div>
            </motion.div>
          )}
        </AnimatePresence>
      </div>
      {hasFilters && (
        <div className="flex flex-wrap items-center gap-2">
          {ecosystem !== 'all' && (
            <Button
              size="sm"
              variant="secondary"
              onClick={() => setEcosystem('all')}
              aria-label={t('scripts.removeFilter', { filter: ecosystem })}
            >
              {ecosystem}
              <HugeiconsIcon icon={Cancel01Icon} aria-hidden="true" />
            </Button>
          )}
          {additionStatus !== 'all' && (
            <Button
              size="sm"
              variant="secondary"
              onClick={() => setAdditionStatus('all')}
              aria-label={t('scripts.removeFilter', {
                filter: t(`scripts.additionStatus.${additionStatus}`),
              })}
            >
              {t(`scripts.additionStatus.${additionStatus}`)}
              <HugeiconsIcon icon={Cancel01Icon} aria-hidden="true" />
            </Button>
          )}
          <Button
            size="sm"
            variant="ghost"
            onClick={() => {
              setEcosystem('all');
              setAdditionStatus('all');
            }}
          >
            {t('scripts.clearFilters')}
          </Button>
        </div>
      )}
      {!scanWorkspace ? (
        <Empty>
          <EmptyDescription>{t('scripts.noWorkspace')}</EmptyDescription>
        </Empty>
      ) : (
        <>
          <div className="flex items-center gap-2 text-sm">
            <Checkbox
              id="script-select-filtered"
              disabled={!selectable.length || loading || busy}
              checked={selectable.length > 0 && selectable.every((id) => selected.has(id))}
              onCheckedChange={(checked) =>
                setSelected((current) => {
                  const next = new Set(current);
                  for (const id of selectable)
                    if (checked) next.add(id);
                    else next.delete(id);
                  return next;
                })
              }
            />
            <FieldLabel htmlFor="script-select-filtered">{t('scripts.selectFiltered')}</FieldLabel>
            <span className="ml-auto tabular-nums text-muted-foreground">{visible.length}</span>
          </div>
          {/* Keep the viewport edge opaque independently of the scrolling sticky layer. */}
          <div className="relative isolate -mx-4 before:pointer-events-none before:absolute before:inset-x-0 before:-top-px before:z-20 before:h-0.5 before:bg-popover before:content-['']">
            <div
              className="min-h-32 max-h-[45vh] overflow-y-auto overscroll-contain"
              aria-busy={loading}
              data-discovery-scroll
            >
              <div className="px-4 pb-2">
                {loading ? (
                  <div className="flex flex-col gap-3 p-2">
                    <Skeleton className="h-14 w-full" />
                    <Skeleton className="h-14 w-full" />
                    <Skeleton className="h-14 w-full" />
                  </div>
                ) : visible.length === 0 ? (
                  <Empty className="py-8">
                    <EmptyDescription>
                      {t(
                        searchQuery || hasFilters
                          ? 'scripts.noMatchingCommands'
                          : 'scripts.noDiscoveredCommands',
                      )}
                    </EmptyDescription>
                  </Empty>
                ) : (
                  [...groups].map(([directory, candidates]) => (
                    <section key={directory} data-discovery-group>
                      <h3
                        className="sticky top-0 z-10 bg-popover px-3 py-2 text-xs font-medium text-muted-foreground"
                        title={directory}
                      >
                        <span className="block truncate">
                          {directory === '.' ? t('scripts.rootDirectory') : directory}
                        </span>
                      </h3>
                      {candidates.map((original, index) => {
                        const draft = drafts[original.id]!;
                        const c = draft.candidate;
                        const isAdded = added(c);
                        const id = `script-candidate-${c.id}`;
                        return (
                          <Collapsible
                            key={c.id}
                            open={expanded === c.id}
                            onOpenChange={(open) => setExpanded(open ? c.id : undefined)}
                          >
                            {index > 0 && (
                              <div className="ml-10 mr-3">
                                <Separator className="bg-edge" />
                              </div>
                            )}
                            <div className="flex items-start gap-3 rounded-full px-3 py-2">
                              <Checkbox
                                id={id}
                                className="self-center"
                                checked={selected.has(c.id) && valid(draft) && !isAdded}
                                disabled={busy || isAdded || !valid(draft)}
                                onCheckedChange={(checked) => toggle(c.id, checked === true)}
                              />
                              <div className="flex min-w-0 flex-1 flex-col items-start gap-1">
                                <FieldLabel
                                  htmlFor={id}
                                  className="block max-w-full truncate text-sm font-medium"
                                >
                                  {c.name}
                                </FieldLabel>
                                <code
                                  className="inline-code block max-w-full truncate"
                                  title={c.command}
                                >
                                  {c.command}
                                </code>
                                <div className="flex max-w-full min-w-0 items-center gap-2 text-xs">
                                  <span className="shrink-0 text-muted-foreground">
                                    {c.ecosystem}
                                  </span>
                                  <span aria-hidden="true" className="h-3 w-px shrink-0 bg-edge" />
                                  <span
                                    className="min-w-0 truncate text-faint-foreground"
                                    title={c.sources.join(', ')}
                                  >
                                    {c.sources.join(', ')}
                                  </span>
                                </div>
                              </div>
                              <Badge variant="secondary">
                                {t(
                                  isAdded
                                    ? 'scripts.alreadyAdded'
                                    : !valid(draft)
                                      ? 'scripts.needsInput'
                                      : c.kind === 'defined'
                                        ? 'scripts.definedCommand'
                                        : 'scripts.suggestedCommand',
                                )}
                              </Badge>
                              <CollapsibleTrigger asChild>
                                <Button
                                  variant="ghost"
                                  size="icon-sm"
                                  disabled={busy}
                                  aria-label={`${t('scripts.details')}: ${c.name}`}
                                  className="self-center text-muted-foreground aria-expanded:bg-transparent"
                                >
                                  <HugeiconsIcon
                                    icon={ArrowDown01Icon}
                                    aria-hidden="true"
                                    className={`transition-transform duration-200 ease-standard motion-reduce:transition-none ${expanded === c.id ? 'rotate-180' : ''}`}
                                  />
                                </Button>
                              </CollapsibleTrigger>
                            </div>
                            <CollapsibleContent className="ml-10 mr-3">
                              <div className="relative mb-2 overflow-hidden rounded-lg border-y border-edge bg-sunken px-3 py-2 dark:bg-panel before:pointer-events-none before:absolute before:inset-x-0 before:top-0 before:h-2 before:bg-linear-to-b before:from-border/40 before:to-transparent before:content-[''] after:pointer-events-none after:absolute after:inset-x-0 after:bottom-0 after:h-2 after:bg-linear-to-t after:from-border/40 after:to-transparent after:content-[''] motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-top-1 motion-safe:duration-200">
                                <FieldGroup className="gap-0">
                                  {c.notes.map((note) => (
                                    <p
                                      key={note}
                                      className="px-3 py-2 text-sm text-muted-foreground"
                                    >
                                      {t(`scripts.discoveryNotes.${note}`)}
                                    </p>
                                  ))}
                                  {c.alternatives && (
                                    <Field className="gap-2 border-t border-edge px-3 py-3 first:border-t-0 sm:grid sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-start sm:gap-4 [&>[data-slot=field-label]]:pt-1.5">
                                      <FieldLabel>{t('scripts.packageManager')}</FieldLabel>
                                      <DropdownMenu>
                                        <DropdownMenuTrigger asChild>
                                          <Button
                                            variant="outline"
                                            className="justify-between"
                                            aria-label={t('scripts.packageManager')}
                                          >
                                            {draft.reviewed
                                              ? (c.alternatives.find(
                                                  (option) => option.command === c.command,
                                                )?.label ?? t('scripts.chooseManager'))
                                              : t('scripts.chooseManager')}
                                            <HugeiconsIcon
                                              icon={ArrowDown01Icon}
                                              aria-hidden="true"
                                            />
                                          </Button>
                                        </DropdownMenuTrigger>
                                        <DropdownMenuContent className="min-w-[var(--radix-dropdown-menu-trigger-width)]">
                                          <DropdownMenuRadioGroup
                                            value={draft.reviewed ? c.command : ''}
                                            onValueChange={(value) =>
                                              update(c.id, { command: value }, true)
                                            }
                                          >
                                            {c.alternatives.map((option) => (
                                              <DropdownMenuRadioItem
                                                key={option.label}
                                                value={option.command}
                                              >
                                                {option.label}
                                              </DropdownMenuRadioItem>
                                            ))}
                                          </DropdownMenuRadioGroup>
                                        </DropdownMenuContent>
                                      </DropdownMenu>
                                    </Field>
                                  )}
                                  <Field className="gap-2 border-t border-edge px-3 py-3 first:border-t-0 sm:grid sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-start sm:gap-4 [&>[data-slot=field-label]]:pt-1.5">
                                    <FieldLabel htmlFor={`${id}-name`}>
                                      {t('scripts.name')}
                                    </FieldLabel>
                                    <Input
                                      id={`${id}-name`}
                                      value={c.name}
                                      maxLength={80}
                                      onChange={(event) =>
                                        update(c.id, { name: event.target.value })
                                      }
                                    />
                                  </Field>
                                  <Field className="gap-2 border-t border-edge px-3 py-3 first:border-t-0 sm:grid sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-start sm:gap-4 [&>[data-slot=field-label]]:pt-1.5">
                                    <FieldLabel htmlFor={`${id}-command`}>
                                      {t('scripts.command')}
                                    </FieldLabel>
                                    <Textarea
                                      id={`${id}-command`}
                                      value={c.command}
                                      maxLength={4000}
                                      className="max-h-[calc(8lh+1rem+2px)] overflow-y-auto font-mono text-[length:var(--code-font-size)] [font-family:var(--code-font-family)]"
                                      onChange={(event) =>
                                        update(
                                          c.id,
                                          { command: event.target.value },
                                          !hasPlaceholder(event.target.value),
                                        )
                                      }
                                    />
                                  </Field>
                                  <Field className="gap-2 border-t border-edge px-3 py-3 first:border-t-0 sm:grid sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-start sm:gap-4 [&>[data-slot=field-label]]:pt-1.5">
                                    <div className="flex flex-col gap-1 pt-1.5">
                                      <FieldLabel htmlFor={`${id}-cwd`}>
                                        {t('scripts.workingDirectory')}
                                      </FieldLabel>
                                      <FieldDescription
                                        id={`${id}-cwd-description`}
                                        className="text-[length:calc(var(--ui-font-size)*0.857142857)]"
                                      >
                                        {t('scripts.workingDirectoryDescription')}
                                      </FieldDescription>
                                    </div>
                                    <Input
                                      id={`${id}-cwd`}
                                      aria-describedby={`${id}-cwd-description`}
                                      value={c.workingDirectory}
                                      placeholder="."
                                      maxLength={1024}
                                      aria-invalid={
                                        !ScriptCreateInputSchema.safeParse({
                                          projectId: project.id,
                                          ...c,
                                        }).success
                                      }
                                      onChange={(event) =>
                                        update(c.id, { workingDirectory: event.target.value })
                                      }
                                    />
                                  </Field>
                                  {c.needsInput &&
                                    !c.alternatives &&
                                    !hasPlaceholder(c.command) && (
                                      <Field
                                        orientation="horizontal"
                                        className="border-t border-edge px-3 py-3"
                                      >
                                        <Checkbox
                                          id={`${id}-review`}
                                          checked={draft.reviewed}
                                          onCheckedChange={(checked) =>
                                            update(c.id, {}, checked === true)
                                          }
                                        />
                                        <FieldLabel htmlFor={`${id}-review`}>
                                          {t('scripts.reviewedCommand')}
                                        </FieldLabel>
                                      </Field>
                                    )}
                                </FieldGroup>
                              </div>
                            </CollapsibleContent>
                          </Collapsible>
                        );
                      })}
                    </section>
                  ))
                )}
              </div>
            </div>
          </div>
        </>
      )}
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <DialogFooter>
        <p
          aria-live="polite"
          className="mr-auto self-center text-sm tabular-nums text-muted-foreground"
        >
          {t('scripts.selectedCount', { count: chosen.length })}
        </p>
        <Button variant="outline" disabled={busy} onClick={onClose}>
          {t('scripts.cancel')}
        </Button>
        <Button disabled={!chosen.length || loading || busy} onClick={() => void save()}>
          {t(busy ? 'scripts.addingCommands' : 'scripts.addSelected', { count: chosen.length })}
        </Button>
      </DialogFooter>
    </div>
  );
}
