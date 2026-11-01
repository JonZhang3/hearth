import { getGitHubQueryFilter, setGitHubQueryFilter } from '@hearth/core';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type {
  GitHubItem,
  GitHubMapping,
  GitHubResult,
  Workspace,
  WorkspaceId,
} from '@hearth/contracts';
import githubLight from '../../assets/brands/github-light.svg';
import githubDark from '../../assets/brands/github-dark.svg';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowLeft01Icon,
  Add01Icon,
  RefreshIcon,
  FilterHorizontalIcon,
} from '@hugeicons/core-free-icons';
import { Alert, AlertDescription } from '@hearth/ui/components/alert';
import {
  Empty,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
  EmptyDescription,
} from '@hearth/ui/components/empty';
import { Tooltip, TooltipTrigger, TooltipContent } from '@hearth/ui/components/tooltip';
import { Button } from '@hearth/ui/components/button';
import { Input } from '@hearth/ui/components/input';
import { Textarea } from '@hearth/ui/components/textarea';
import { Badge } from '@hearth/ui/components/badge';
import { Spinner } from '@hearth/ui/components/spinner';
import { ToggleGroup, ToggleGroupItem } from '@hearth/ui/components/toggle-group';
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from '@hearth/ui/components/motion/select';
import {
  MorphPopover,
  MorphPopoverTrigger,
  MorphPopoverContent,
} from '@hearth/ui/components/motion/popover-morph';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from '@hearth/ui/components/dialog';
import { Field, FieldLabel } from '@hearth/ui/components/field';
import { Checkbox } from '@hearth/ui/components/checkbox';
import { useAppStore } from '../../store/app-store';
import { ChatMarkdown } from '../chat/chat-markdown';
import { DiffCard } from '../files/diff-viewer';
import { GitHubConnection } from './github-connection';
import { github, githubError, useGitHubState } from './github-state';

let saved = {
  project: 'all',
  scope: 'target' as 'target' | 'development',
  kind: 'issue' as 'issue' | 'pr',
  query: { issue: 'is:issue is:open', pr: 'is:pr is:open' },
  scroll: 0,
};
function Choice({
  value,
  onChange,
  label,
  options,
}: {
  value: string;
  onChange(value: string): void;
  label: string;
  options: { value: string; label: string }[];
}) {
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger aria-label={label}>
        <SelectValue placeholder={label} />
      </SelectTrigger>
      <SelectContent>
        {options.map((o) => (
          <SelectItem key={o.value} value={o.value}>
            {o.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

/** Project-scoped remote tasks; Workbench content remains retained behind this view. */
export function GitHubTasks({ active: visible = true }: { active?: boolean }) {
  const { t } = useTranslation();
  const projects = useAppStore((s) => s.projects);
  const connection = useGitHubState((s) => s.connection);
  const [project, setProject] = useState(saved.project);
  const [kind, setKind] = useState(saved.kind);
  const [scope, setScope] = useState(saved.scope);
  const [queries, setQueries] = useState(saved.query);
  const query = queries[kind];
  const [mappings, setMappings] = useState<GitHubMapping[]>([]);
  const [candidates, setCandidates] = useState<Record<string, string[]>>({});
  const [discoveryErrors, setDiscoveryErrors] = useState<
    { workspaceId: string; message: string }[]
  >([]);
  const [discovering, setDiscovering] = useState(true);
  const [result, setResult] = useState<GitHubResult>();
  const [detail, setDetail] = useState<GitHubResult>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [page, setPage] = useState(1);
  const [refresh, setRefresh] = useState(0);
  const [create, setCreate] = useState<'issue' | 'pr' | 'work' | null>(null);
  const [selectedWorkspace, setSelectedWorkspace] = useState('');
  const [title, setTitle] = useState('');
  const [body, setBody] = useState('');
  const [labels, setLabels] = useState('');
  const [assignees, setAssignees] = useState('');
  const [base, setBase] = useState('');
  const [draft, setDraft] = useState(false);
  const [push, setPush] = useState(true);
  const [branch, setBranch] = useState('');
  const [prepared, setPrepared] = useState<GitHubResult>();
  const [forks, setForks] = useState<NonNullable<GitHubResult['repositories']>>([]);
  const [mutationBusy, setMutationBusy] = useState(false);
  const listRef = useRef<HTMLDivElement>(null);
  const detailRequest = useRef(0);
  const workspaceRequest = useRef(0);
  const workspaces = useMemo(
    () =>
      projects.flatMap((p) => p.workspaces.map((workspace) => ({ workspace, project: p.project }))),
    [projects],
  );
  const roots = useMemo(() => {
    const map = new Map<string, (typeof workspaces)[number]>();
    for (const entry of workspaces) {
      const key = `${entry.project.id}:${entry.workspace.bindingId ?? 'local'}`;
      if (!map.has(key) || entry.workspace.isMainWorktree) map.set(key, entry);
    }
    return [...map.values()].filter((x) => x.project.vcs === 'git');
  }, [workspaces]);
  const eligible = useMemo(
    () =>
      mappings.filter(
        (m) =>
          project === 'all' ||
          workspaces.find((w) => w.workspace.id === m.workspaceId)?.project.id === project,
      ),
    [mappings, project, workspaces],
  );
  const selected = workspaces.find((w) => w.workspace.id === selectedWorkspace);
  const selectedMapping =
    prepared?.mapping?.workspaceId === selectedWorkspace ? prepared.mapping : undefined;
  const setQuery = (value: string) => {
    setQueries((q) => ({ ...q, [kind]: value }));
    setPage(1);
  };
  useEffect(() => {
    saved = { ...saved, project, scope, kind, query: queries };
  }, [project, scope, kind, queries]);
  useEffect(() => {
    void github({ action: 'status' }).catch((e) => setError(githubError(e)));
  }, []);
  useEffect(() => {
    if (!visible) return;
    if (!connection?.enabled || !connection.login) {
      setDiscovering(false);
      return;
    }
    let active = true;
    void (async () => {
      const next: GitHubMapping[] = [];
      setDiscovering(true);
      const errors: { workspaceId: string; message: string }[] = [];
      const options: Record<string, string[]> = {};
      for (const { workspace, project: entryProject } of roots) {
        try {
          const value = await github({ action: 'discover', workspaceId: workspace.id });
          if (value.mapping) next.push(value.mapping);
          else options[workspace.id] = value.candidates ?? [];
        } catch (e) {
          errors.push({
            workspaceId: workspace.id,
            message: `${entryProject.name}: ${githubError(e)}`,
          });
        }
        if (!active) return;
      }
      setMappings(next);
      setCandidates(options);
      setDiscoveryErrors(errors);
      setDiscovering(false);
    })();
    return () => {
      active = false;
    };
  }, [roots, connection?.login, connection?.enabled, refresh, visible]);
  useEffect(() => {
    if (!visible) return;
    if (!connection?.login || !connection.enabled || !eligible.length) {
      setResult(undefined);
      setBusy(false);
      return;
    }
    let active = true;
    const timer = setTimeout(() => {
      setBusy(true);
      setError('');
      void github({
        action: 'search',
        workspaceIds: eligible.map((m) => m.workspaceId),
        scope,
        kind,
        query,
        page,
      })
        .then((value) => {
          if (active) setResult(value);
        })
        .catch((e) => {
          if (active) setError(githubError(e));
        })
        .finally(() => {
          if (active) setBusy(false);
        });
    }, 300);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [eligible, scope, kind, query, page, connection?.login, connection?.enabled, visible]);
  useEffect(() => {
    ++detailRequest.current;
    setDetail(undefined);
    setResult(undefined);
    setCreate(null);
    setPrepared(undefined);
  }, [connection?.login, connection?.enabled]);
  useEffect(() => {
    if (!detail && listRef.current) listRef.current.scrollTop = saved.scroll;
  }, [detail]);
  const openDetail = async (item: GitHubItem) => {
    const request = ++detailRequest.current;
    setBusy(true);
    setError('');
    try {
      const value = await github({
        action: 'detail',
        repository: item.repository,
        number: item.number,
        kind: item.kind,
      });
      if (request === detailRequest.current) setDetail(value);
    } catch (e) {
      if (request === detailRequest.current) setError(githubError(e));
    } finally {
      if (request === detailRequest.current) setBusy(false);
    }
  };
  const run = async (operation: () => Promise<void>) => {
    setMutationBusy(true);
    setError('');
    try {
      await operation();
    } catch (e) {
      setError(githubError(e));
    } finally {
      setMutationBusy(false);
    }
  };
  const chooseWorkspace = async (id: string) => {
    const request = ++workspaceRequest.current;
    setSelectedWorkspace(id);
    setPrepared(undefined);
    setForks([]);
    const workspace = workspaces.find((w) => w.workspace.id === id)?.workspace;
    if (!workspace) return;
    const found = await github({ action: 'discover', workspaceId: workspace.id });
    if (!found.mapping) throw new Error('GITHUB_SELECT_REPOSITORY');
    const value = await github({ action: 'preparePull', workspaceId: workspace.id });
    if (request !== workspaceRequest.current) return;
    setPrepared(value);
    if (value.mapping)
      setMappings((previous) =>
        previous.map((m) => {
          const owner = workspaces.find((w) => w.workspace.id === m.workspaceId)?.workspace;
          return owner?.projectId === workspace.projectId && owner.bindingId === workspace.bindingId
            ? { ...value.mapping!, workspaceId: m.workspaceId }
            : m;
        }),
      );
    setBase(value.pull?.base ?? '');
  };
  const startCreate = (mode: 'issue' | 'pr' | 'work') => {
    setCreate(mode);
    setTitle('');
    setBody('');
    setLabels('');
    setAssignees('');
    setBranch('');
    setDraft(false);
    setPush(true);
    setPrepared(undefined);
    setSelectedWorkspace('');
    setForks([]);
    const entry =
      mode === 'work' && detail?.item
        ? mappings.find((m) =>
            [m.repository.fullName, m.target, m.repository.parent, m.repository.source].includes(
              detail.item!.repository,
            ),
          )
        : eligible[0];
    if (entry) void run(() => chooseWorkspace(entry.workspaceId));
  };
  const requestedWorkspace = useGitHubState((state) => state.requestedWorkspace);
  useEffect(() => {
    if (!requestedWorkspace || !workspaces.some((w) => w.workspace.id === requestedWorkspace))
      return;
    useGitHubState.setState({ requestedWorkspace: undefined });
    setCreate('pr');
    void run(() => chooseWorkspace(requestedWorkspace));
  }, [requestedWorkspace, workspaces]);
  const submit = () =>
    run(async () => {
      if (!selected || !selectedMapping) return;
      if (create === 'issue') {
        const value = await github({
          action: 'createIssue',
          repository:
            scope === 'target' ? selectedMapping.target : selectedMapping.repository.fullName,
          title,
          body,
          labels: labels
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean),
          assignees: assignees
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean),
        });
        setCreate(null);
        setRefresh((value) => value + 1);
        if (value.item) await openDetail(value.item);
      } else if (create === 'pr') {
        const value = await github({
          action: 'createPull',
          workspaceId: selected.workspace.id,
          expectedBranch: prepared!.pull!.head!,
          expectedHead: prepared!.pull!.headSha,
          base,
          title,
          body,
          draft,
          push,
        });
        setCreate(null);
        setRefresh((value) => value + 1);
        if (value.item) await openDetail(value.item);
      } else if (create === 'work' && detail?.item) {
        let workspace: Workspace = selected.workspace;
        if (branch.trim()) {
          const created = await window.hearth.createWorkspace({
            projectId: selected.project.id,
            bindingId: selected.workspace.bindingId,
            branchName: branch.trim(),
            reuseExistingBranch: false,
          });
          workspace = created.workspace;
          await useAppStore.getState().refreshProjects();
          await github({
            action: 'discover',
            workspaceId: workspace.id,
            repository: selectedMapping.repository.fullName,
          });
          await github({
            action: 'mapping',
            workspaceId: workspace.id,
            target: selectedMapping.target,
            pushRepository: selectedMapping.pushRepository,
          });
        }
        await github({ action: 'link', workspaceId: workspace.id, item: detail.item });
        useGitHubState.getState().setTasksOpen(false);
        await useAppStore.getState().selectWorkspace(workspace);
        setCreate(null);
      }
    });
  const setQualifier = (key: string, value: string) =>
    setQuery(setGitHubQueryFilter(query, key, value));
  const qualifier = (key: string) => getGitHubQueryFilter(query, key);
  const inScope = (id: string) =>
    project === 'all' || workspaces.find((w) => w.workspace.id === id)?.project.id === project;
  const repositoryChoices = Object.entries(candidates).filter(
    ([id, options]) => inScope(id) && options.length > 0,
  );
  const repositoryNotices = [
    ...new Set([
      ...discoveryErrors.filter((e) => inScope(e.workspaceId)).map((e) => e.message),
      ...Object.entries(candidates)
        .filter(([id, options]) => inScope(id) && !options.length)
        .map(
          ([id]) =>
            `${workspaces.find((w) => w.workspace.id === id)?.project.name}: ${t('github.noRepository')}`,
        ),
      ...(result?.unavailableRepositories ?? []).map(
        (name) => `${name}: ${t('github.errors.GITHUB_NOT_ACCESSIBLE')}`,
      ),
    ]),
  ];
  return (
    <div className="relative flex h-full min-h-0 flex-col bg-background px-6 pb-5 pt-3">
      <div data-window-header-spacer className="window-drag-region absolute inset-x-0 top-0 h-3" />
      {detail ? (
        <div className="mb-6 flex items-center gap-3">
          {detail ? (
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={t('common.back')}
                  onClick={() => {
                    ++detailRequest.current;
                    setDetail(undefined);
                  }}
                >
                  <HugeiconsIcon icon={ArrowLeft01Icon} />
                </Button>
              </TooltipTrigger>
              <TooltipContent>{t('common.back')}</TooltipContent>
            </Tooltip>
          ) : null}
          {busy ? <Spinner /> : null}
        </div>
      ) : null}
      {!connection?.login || !connection.enabled ? (
        <GitHubConnection />
      ) : (
        <>
          {error ? (
            <Alert variant="destructive" className="mb-4">
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          ) : null}
          {!detail ? (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <ToggleGroup
                  type="single"
                  value={kind}
                  onValueChange={(value) => {
                    if (value) {
                      setKind(value as 'issue' | 'pr');
                      setPage(1);
                    }
                  }}
                  aria-label={t('github.type')}
                >
                  <ToggleGroupItem value="issue">{t('github.issues')}</ToggleGroupItem>
                  <ToggleGroupItem value="pr">PR</ToggleGroupItem>
                </ToggleGroup>
                <Choice
                  label={t('github.project')}
                  value={project}
                  onChange={(value) => {
                    setProject(value);
                    setPage(1);
                  }}
                  options={[
                    { value: 'all', label: t('github.allProjects') },
                    ...projects.map((p) => ({ value: p.project.id, label: p.project.name })),
                  ]}
                />
                <Choice
                  label={t('github.scope')}
                  value={scope}
                  onChange={(value) => {
                    setScope(value as typeof scope);
                    setPage(1);
                  }}
                  options={[
                    { value: 'target', label: t('github.upstream') },
                    { value: 'development', label: t('github.development') },
                  ]}
                />
                {eligible.length === 1 ? (
                  <Button
                    variant="ghost"
                    onClick={() =>
                      void window.hearth.openExternal(
                        `https://github.com/${scope === 'target' ? eligible[0]!.target : eligible[0]!.repository.fullName}/${kind === 'issue' ? 'issues' : 'pulls'}`,
                      )
                    }
                  >
                    {t('github.openGitHub')}
                  </Button>
                ) : null}
              </div>
              {eligible.length === 1 ? (
                <p className="mt-2 text-muted-foreground">
                  {scope === 'target' ? eligible[0]!.target : eligible[0]!.repository.fullName}
                </p>
              ) : null}
              <div className="my-4 flex flex-wrap gap-1">
                {[
                  { label: t('github.open'), key: 'state', value: 'open' },
                  ...(kind === 'issue'
                    ? [{ label: t('github.mine'), key: 'assignee', value: '@me' }]
                    : []),
                  { label: t('github.created'), key: 'author', value: '@me' },
                  ...(kind === 'pr'
                    ? [
                        {
                          label: t('github.reviewRequested'),
                          key: 'review-requested',
                          value: '@me',
                        },
                        { label: t('github.merged'), key: 'state', value: 'merged' },
                      ]
                    : []),
                ].map((item) => (
                  <Button
                    key={item.label}
                    size="sm"
                    variant={qualifier(item.key) === item.value ? 'secondary' : 'ghost'}
                    aria-pressed={qualifier(item.key) === item.value}
                    onClick={() =>
                      setQualifier(item.key, qualifier(item.key) === item.value ? '' : item.value)
                    }
                  >
                    {item.label}
                  </Button>
                ))}
              </div>
              <div className="mb-5 flex items-center gap-2">
                <MorphPopover>
                  <MorphPopoverTrigger>
                    <Button variant="outline" className="shrink-0">
                      <HugeiconsIcon icon={FilterHorizontalIcon} />
                      {t('github.filters')}
                    </Button>
                  </MorphPopoverTrigger>
                  <MorphPopoverContent className="flex w-72 flex-col gap-3">
                    <Choice
                      label={t('github.state')}
                      value={qualifier('state') || 'all'}
                      onChange={(value) => setQualifier('state', value === 'all' ? '' : value)}
                      options={[
                        { value: 'all', label: t('github.anyState') },
                        { value: 'open', label: t('github.open') },
                        { value: 'closed', label: t('github.closed') },
                        ...(kind === 'pr' ? [{ value: 'merged', label: t('github.merged') }] : []),
                      ]}
                    />

                    {[
                      'assignee',
                      'author',
                      'label',
                      ...(kind === 'pr' ? ['review-requested'] : []),
                    ].map((key) => (
                      <Field key={key}>
                        <FieldLabel>{t(`github.filter.${key}`, { defaultValue: key })}</FieldLabel>
                        <Input
                          aria-label={t(`github.filter.${key}`, { defaultValue: key })}
                          value={qualifier(key)}
                          onChange={(e) => setQualifier(key, e.target.value)}
                        />
                      </Field>
                    ))}
                  </MorphPopoverContent>
                </MorphPopover>
                <Input
                  aria-label={t('github.query')}
                  className="min-w-0 flex-1"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                />
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button
                      variant="outline"
                      size="icon"
                      className="shrink-0"
                      aria-label={t('github.create')}
                      onClick={() => startCreate(kind)}
                      disabled={!eligible.length}
                    >
                      <HugeiconsIcon icon={Add01Icon} />
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent>{t('github.create')}</TooltipContent>
                </Tooltip>
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button
                      variant="ghost"
                      size="icon"
                      className="shrink-0"
                      aria-label={t('github.refresh')}
                      disabled={busy || discovering}
                      onClick={() =>
                        void run(async () => {
                          await github({ action: 'refresh' });
                          setRefresh((x) => x + 1);
                        })
                      }
                    >
                      {busy || discovering ? <Spinner /> : <HugeiconsIcon icon={RefreshIcon} />}
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent>{t('github.refresh')}</TooltipContent>
                </Tooltip>
              </div>
              {repositoryNotices.length || repositoryChoices.length ? (
                <details className="mb-4 rounded-lg bg-panel px-4 py-3">
                  <summary className="focus-ring cursor-pointer rounded-lg text-muted-foreground">
                    {t('github.repositoryAttention')}
                  </summary>
                  <div className="mt-3 flex flex-col gap-3">
                    {repositoryNotices.map((message) => (
                      <p key={message} className="text-muted-foreground">
                        {message}
                      </p>
                    ))}
                    {connection.installationUrl ? (
                      <Button
                        variant="outline"
                        size="sm"
                        className="self-start"
                        onClick={() => void window.hearth.openExternal(connection.installationUrl!)}
                      >
                        {t('github.configureOnGitHub')}
                      </Button>
                    ) : null}
                    {repositoryChoices.map(([id, options]) => (
                      <div key={id} className="mb-3 flex flex-wrap items-center gap-2">
                        <span>
                          {workspaces.find((w) => w.workspace.id === id)?.project.name}:{' '}
                          {t(options.length ? 'github.chooseRepository' : 'github.noRepository')}
                        </span>
                        {options.length ? (
                          <Choice
                            label={t('github.project')}
                            value=""
                            options={options.map((name) => ({ value: name, label: name }))}
                            onChange={(name) =>
                              void run(async () => {
                                const value = await github({
                                  action: 'discover',
                                  workspaceId: id as WorkspaceId,
                                  repository: name,
                                });
                                if (value.mapping)
                                  setMappings((m) => [
                                    ...m.filter((x) => x.workspaceId !== id),
                                    value.mapping!,
                                  ]);
                                setCandidates((previous) => {
                                  const next = { ...previous };
                                  delete next[id];
                                  return next;
                                });
                              })
                            }
                          />
                        ) : null}
                      </div>
                    ))}
                  </div>
                </details>
              ) : null}
              {result?.incomplete ? (
                <p role="status" className="text-muted-foreground">
                  {t('github.incomplete')}
                </p>
              ) : null}
              <div
                ref={listRef}
                aria-busy={busy}
                className="min-h-0 flex-1 overflow-auto border-t border-edge pt-3"
                onScroll={(event) => {
                  saved.scroll = event.currentTarget.scrollTop;
                }}
              >
                {result?.items?.map((item) => (
                  <Button
                    variant="ghost"
                    key={`${item.repository}:${item.number}`}
                    disabled={busy}
                    className="focus-ring-inset h-auto w-full items-start justify-start gap-3 rounded-lg p-3 text-left font-normal"
                    onClick={() => void openDetail(item)}
                  >
                    <Badge variant="secondary">
                      {item.draft
                        ? 'Draft'
                        : t(`github.${item.state}`, { defaultValue: item.state })}
                    </Badge>
                    <span className="min-w-0 flex-1">
                      <span className="block truncate font-medium">{item.title}</span>
                      <span className="text-muted-foreground">
                        {item.repository} <span className="tabular-nums">#{item.number}</span> ·{' '}
                        {item.author}
                      </span>
                    </span>
                  </Button>
                ))}
                {!busy && !discovering && (!eligible.length || result?.items?.length === 0) ? (
                  <Empty className="min-h-64">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <img src={githubLight} alt="" className="size-5 dark:hidden" />
                        <img src={githubDark} alt="" className="hidden size-5 dark:block" />
                      </EmptyMedia>
                      <EmptyTitle>
                        {t(!eligible.length ? 'github.noAvailableRepositories' : 'github.empty')}
                      </EmptyTitle>
                      <EmptyDescription>
                        {t(!eligible.length ? 'github.repositoryHelp' : 'github.filterHelp')}
                      </EmptyDescription>
                    </EmptyHeader>
                    {!eligible.length && connection.installationUrl ? (
                      <Button
                        variant="outline"
                        onClick={() => void window.hearth.openExternal(connection.installationUrl!)}
                      >
                        {t('github.configureOnGitHub')}
                      </Button>
                    ) : null}
                  </Empty>
                ) : null}
              </div>
              {(result?.total ?? 0) > 100 ? (
                <div className="mt-3 flex items-center justify-end gap-2">
                  <Button
                    variant="ghost"
                    disabled={page === 1 || busy}
                    onClick={() => setPage((p) => p - 1)}
                  >
                    {t('github.previous')}
                  </Button>
                  <span className="tabular-nums">{page}</span>
                  <Button
                    variant="ghost"
                    disabled={busy || page >= 10 || page * 100 >= (result?.total ?? 0)}
                    onClick={() => setPage((p) => p + 1)}
                  >
                    {t('github.next')}
                  </Button>
                </div>
              ) : null}
            </>
          ) : (
            <div className="min-h-0 flex-1 overflow-auto">
              <div className="mb-4 flex flex-wrap items-center gap-2">
                <h2 className="font-semibold">{detail.item?.title}</h2>
                <Badge>{detail.item?.state}</Badge>
                <Button variant="outline" onClick={() => startCreate('work')}>
                  {t('github.startWork')}
                </Button>
                <Button
                  variant="ghost"
                  onClick={() => void window.hearth.openExternal(detail.item!.url)}
                >
                  {t('github.openGitHub')}
                </Button>
              </div>
              <p className="mb-4 text-muted-foreground">
                {detail.item?.repository}{' '}
                <span className="tabular-nums">#{detail.item?.number}</span>
              </p>
              <ChatMarkdown
                content={detail.item?.body ?? ''}
                streaming={false}
                onOpenFile={() => {}}
              />
              <div className="my-4 flex flex-wrap gap-2">
                {detail.checks?.map((check, i) => (
                  <Badge key={i} variant="secondary">
                    {check.name}: {check.state}
                  </Badge>
                ))}
              </div>
              {detail.comments?.map((comment, i) => (
                <section key={i} className="my-4 rounded-card bg-panel p-4">
                  <p className="mb-2 font-medium">
                    {comment.author} {comment.state}
                  </p>
                  <ChatMarkdown content={comment.body} streaming={false} onOpenFile={() => {}} />
                </section>
              ))}
              {detail.files?.map((file) => (
                <DiffCard
                  key={file.path}
                  path={file.path}
                  patch={file.patch}
                  defaultOpen={false}
                  summaryStats={{ add: file.additions, del: file.deletions }}
                  message={!file.patch ? t('github.patchUnavailable') : undefined}
                />
              ))}
              {detail.incomplete ? (
                <p className="text-muted-foreground">{t('github.incomplete')}</p>
              ) : null}
            </div>
          )}
        </>
      )}
      <Dialog
        open={Boolean(create)}
        onOpenChange={(open) => {
          if (!open && !mutationBusy) setCreate(null);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {t(
                create === 'work'
                  ? 'github.startWork'
                  : create === 'pr'
                    ? 'github.createPR'
                    : 'github.createIssue',
              )}
            </DialogTitle>
            <DialogDescription>{t('github.explicitTarget')}</DialogDescription>
          </DialogHeader>
          <div className="flex max-h-[65vh] flex-col gap-4 overflow-auto">
            <Choice
              label={t('github.workspace')}
              value={selectedWorkspace}
              onChange={(id) => void run(() => chooseWorkspace(id))}
              options={workspaces
                .filter(
                  (w) =>
                    (project === 'all' || w.project.id === project) &&
                    (create !== 'work' ||
                      !detail?.item ||
                      mappings.some(
                        (m) =>
                          workspaces.some(
                            (root) =>
                              root.workspace.id === m.workspaceId &&
                              root.project.id === w.project.id &&
                              root.workspace.bindingId === w.workspace.bindingId,
                          ) &&
                          [
                            m.target,
                            m.repository.fullName,
                            m.repository.parent,
                            m.repository.source,
                          ].includes(detail.item!.repository),
                      )),
                )
                .map((w) => ({
                  value: w.workspace.id,
                  label: `${w.project.name} · ${w.workspace.displayName ?? w.workspace.branch ?? w.workspace.path}`,
                }))}
            />
            {prepared?.item ? (
              <Button
                variant="outline"
                onClick={() => {
                  setCreate(null);
                  void openDetail(prepared.item!);
                }}
              >
                {t('github.viewPR')} #{prepared.item.number}
              </Button>
            ) : null}
            {prepared?.items
              ?.filter((item) => item.kind === 'issue')
              .map((item) => (
                <Button
                  key={`${item.repository}:${item.number}`}
                  variant="ghost"
                  onClick={() => {
                    setCreate(null);
                    void openDetail(item);
                  }}
                >
                  {item.repository} #{item.number} {item.title}
                </Button>
              ))}
            {selectedMapping ? (
              <>
                <p className="break-all text-muted-foreground">
                  {selectedMapping.pushRepository ?? t('github.chooseFork')}:
                  {prepared?.pull?.head ?? '—'} → {selectedMapping.target}:{base}
                </p>
                <Choice
                  label={t('github.target')}
                  value={selectedMapping.target}
                  options={[
                    ...new Set(
                      [
                        selectedMapping.repository.fullName,
                        selectedMapping.repository.parent,
                        selectedMapping.repository.source,
                      ].filter((x): x is string => Boolean(x)),
                    ),
                  ].map((name) => ({ value: name, label: name }))}
                  onChange={(target) =>
                    void run(async () => {
                      await github({
                        action: 'mapping',
                        workspaceId: selectedMapping.workspaceId,
                        target,
                        pushRepository: selectedMapping.pushRepository,
                      });
                      await chooseWorkspace(selectedMapping.workspaceId);
                    })
                  }
                />
                {create !== 'issue' ? (
                  <div className="flex flex-wrap gap-2">
                    <Button
                      variant="outline"
                      onClick={() =>
                        void run(async () => {
                          const value = await github({
                            action: 'forks',
                            workspaceId: selectedMapping.workspaceId,
                          });
                          setForks(value.repositories ?? []);
                        })
                      }
                    >
                      {t('github.detectFork')}
                    </Button>
                    <Button
                      variant="ghost"
                      onClick={() =>
                        void window.hearth.openExternal(
                          `https://github.com/${selectedMapping.target}/fork`,
                        )
                      }
                    >
                      {t('github.createFork')}
                    </Button>
                    {forks.length ? (
                      <Choice
                        label={t('github.chooseFork')}
                        value={selectedMapping.pushRepository ?? ''}
                        options={forks.map((r) => ({ value: r.fullName, label: r.fullName }))}
                        onChange={(pushRepository) =>
                          void run(async () => {
                            await github({
                              action: 'mapping',
                              workspaceId: selectedMapping.workspaceId,
                              target: selectedMapping.target,
                              pushRepository,
                            });
                            await chooseWorkspace(selectedMapping.workspaceId);
                          })
                        }
                      />
                    ) : null}
                  </div>
                ) : null}
              </>
            ) : null}
            {selected && create !== 'issue' ? (
              <Button
                variant="ghost"
                onClick={() =>
                  void run(async () => {
                    await useAppStore.getState().selectWorkspace(selected.workspace);
                    await useAppStore.getState().setWorkspaceSidebarTool('source-control');
                    await useAppStore.getState().setWorkspaceSidebarVisible(true);
                    useGitHubState.getState().setTasksOpen(false);
                    setCreate(null);
                  })
                }
              >
                {t('github.openSourceControl')}
              </Button>
            ) : null}
            {create === 'work' ? (
              <Field>
                <FieldLabel>{t('github.branchOptional')}</FieldLabel>
                <Input
                  aria-label={t('github.branchOptional')}
                  value={branch}
                  onChange={(e) => setBranch(e.target.value)}
                />
              </Field>
            ) : (
              <>
                <Field>
                  <FieldLabel>{t('github.title')}</FieldLabel>
                  <Input
                    aria-label={t('github.title')}
                    value={title}
                    onChange={(e) => setTitle(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel>{t('github.body')}</FieldLabel>
                  <Textarea
                    aria-label={t('github.body')}
                    value={body}
                    onChange={(e) => setBody(e.target.value)}
                  />
                </Field>
                {create === 'issue' ? (
                  <>
                    <Field>
                      <FieldLabel>{t('github.filter.label')}</FieldLabel>
                      <Input
                        value={labels}
                        onChange={(event) => setLabels(event.target.value)}
                        placeholder={t('github.commaSeparated')}
                      />
                    </Field>
                    <Field>
                      <FieldLabel>{t('github.filter.assignee')}</FieldLabel>
                      <Input
                        value={assignees}
                        onChange={(event) => setAssignees(event.target.value)}
                        placeholder={t('github.commaSeparated')}
                      />
                    </Field>
                  </>
                ) : null}
                {create === 'pr' ? (
                  <>
                    <Field>
                      <FieldLabel>{t('github.base')}</FieldLabel>
                      <Input
                        aria-label={t('github.base')}
                        value={base}
                        onChange={(e) => setBase(e.target.value)}
                      />
                    </Field>
                    <label className="flex items-center gap-2">
                      <Checkbox checked={draft} onCheckedChange={(v) => setDraft(v === true)} />
                      Draft PR
                    </label>
                    <label className="flex items-center gap-2">
                      <Checkbox checked={push} onCheckedChange={(v) => setPush(v === true)} />
                      {t('github.pushFirst')}
                    </label>
                    {!push && (prepared?.pull?.ahead ?? 0) > 0 ? (
                      <p className="text-muted-foreground">{t('github.unpushed')}</p>
                    ) : null}
                    {prepared?.pull?.dirty ? (
                      <p className="text-muted-foreground">{t('github.dirty')}</p>
                    ) : null}
                  </>
                ) : null}
              </>
            )}
            {error && connection?.installationUrl ? (
              <Button
                variant="ghost"
                onClick={() => void window.hearth.openExternal(connection.installationUrl!)}
              >
                {t('github.manageAccess')}
              </Button>
            ) : null}
            {error ? (
              <p role="alert" className="text-destructive">
                {error}
              </p>
            ) : null}
            <Button
              disabled={
                mutationBusy ||
                !selectedMapping ||
                (create !== 'work' && !title.trim()) ||
                (create === 'pr' && !selectedMapping.pushRepository) ||
                (create === 'pr' && !prepared?.pull?.head)
              }
              onClick={() => void submit()}
            >
              {mutationBusy ? <Spinner /> : null}
              {t(
                create === 'work'
                  ? 'github.startWork'
                  : create === 'pr' && push
                    ? 'github.pushCreate'
                    : 'github.create',
              )}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
