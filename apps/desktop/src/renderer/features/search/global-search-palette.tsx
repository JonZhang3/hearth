import {
  Chat01Icon,
  ComputerTerminal01Icon,
  Files01Icon,
  Folder01Icon,
  FolderGitTwoIcon,
  GitBranchIcon,
  GitMergeIcon,
  Globe02Icon,
  Settings02Icon,
  SidebarLeftIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  TerminalTabSchema,
  type ProjectWithWorkspaces,
  type TerminalSession,
  type Workspace,
  type WorkspaceAgentSummary,
  type WorkspaceTab,
} from '@hearth/contracts';
import { rankQuickSearchCandidates } from '@hearth/core';
import {
  Command,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@hearth/ui/components/command';
import { Spinner } from '@hearth/ui/components/spinner';
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { FileTypeIcon } from '../../components/file-type-icon';
import { useAppStore } from '../../store/app-store';
import { terminalSessionDisplayTitle } from '../providers/provider-presentation';
import { matchesKeyboardShortcut } from '../shortcuts/shortcut-registry';
import { getTabDisplayTitle } from '../workspace/tab-titles';

const TAB_RESULT_LIMIT = 12;
const FILE_RESULT_LIMIT = 40;
const WORKSPACE_RESULT_LIMIT = 12;
const PROJECT_RESULT_LIMIT = 8;
const FILE_SEARCH_DEBOUNCE_MS = 100;

interface WorkspaceSearchEntry {
  workspace: Workspace;
  projectName: string;
}

interface SearchCommand {
  id: string;
  label: string;
  description?: string;
  context?: string;
  keywords: string;
  icon: typeof Chat01Icon;
  run(): void | Promise<void>;
}

interface SearchCommandLabels {
  newChat: string;
  newTerminal: string;
  newBrowser: string;
  settings: string;
  toggleSidebar: string;
  fileExplorer: string;
  sourceControl: string;
}

/** Owns the single app-wide quick-open shortcut while mounting result subscriptions only when visible. */
export function GlobalSearchPalette({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange(open: boolean): void;
}) {
  useEffect(() => {
    const platform = window.hearth.getPlatform();
    const handleKeyDown = (event: KeyboardEvent): void => {
      if (event.repeat || !matchesKeyboardShortcut('navigation.quickOpen', event, platform)) return;
      event.preventDefault();
      event.stopPropagation();
      onOpenChange(!open);
    };
    window.addEventListener('keydown', handleKeyDown, true);
    return () => window.removeEventListener('keydown', handleKeyDown, true);
  }, [onOpenChange, open]);

  return open ? <GlobalSearchContent open={open} onOpenChange={onOpenChange} /> : null;
}

function GlobalSearchContent({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange(open: boolean): void;
}) {
  const { t } = useTranslation();
  const [query, setQuery] = useState('');
  const [fileMatches, setFileMatches] = useState<string[]>([]);
  const [fileSearchLoading, setFileSearchLoading] = useState(false);
  const [fileSearchError, setFileSearchError] = useState(false);
  const [fileSearchIncomplete, setFileSearchIncomplete] = useState(false);
  const fileSearchGeneration = useRef(0);
  const {
    projects,
    application,
    workspaceSession,
    pendingTabClosures,
    workspaceAgentSummaries,
    terminalSessions,
  } = useAppStore(
    useShallow((state) => ({
      projects: state.projects,
      application: state.application,
      workspaceSession: state.workspaceSession,
      pendingTabClosures: state.pendingTabClosures,
      workspaceAgentSummaries: state.workspaceAgentSummaries,
      terminalSessions: state.terminalSessions,
    })),
  );

  const normalizedQuery = query.trim();
  const currentWorkspace = useMemo(
    () =>
      application?.currentWorkspaceId
        ? projects
            .flatMap(({ workspaces }) => workspaces)
            .find(({ id }) => id === application.currentWorkspaceId)
        : undefined,
    [application?.currentWorkspaceId, projects],
  );
  const currentProject = useMemo(
    () =>
      currentWorkspace
        ? projects.find(({ project }) => project.id === currentWorkspace.projectId)
        : undefined,
    [currentWorkspace, projects],
  );

  useEffect(() => {
    const generation = fileSearchGeneration.current + 1;
    fileSearchGeneration.current = generation;
    if (!normalizedQuery || !currentWorkspace || currentWorkspace.availability !== 'available') {
      setFileMatches([]);
      setFileSearchLoading(false);
      setFileSearchError(false);
      setFileSearchIncomplete(false);
      return;
    }
    setFileSearchLoading(true);
    setFileSearchError(false);
    const timer = window.setTimeout(() => {
      void window.hearth.files
        .search({
          workspaceId: currentWorkspace.id,
          query: normalizedQuery,
          limit: 50,
        })
        .then((result) => {
          if (fileSearchGeneration.current !== generation) return;
          setFileMatches(result.matches);
          setFileSearchIncomplete(result.incomplete);
          setFileSearchLoading(false);
        })
        .catch(() => {
          if (fileSearchGeneration.current !== generation) return;
          setFileMatches([]);
          setFileSearchIncomplete(false);
          setFileSearchError(true);
          setFileSearchLoading(false);
        });
    }, FILE_SEARCH_DEBOUNCE_MS);
    return () => {
      window.clearTimeout(timer);
      if (fileSearchGeneration.current === generation) fileSearchGeneration.current += 1;
    };
  }, [currentWorkspace, normalizedQuery]);

  const tabEntries = useMemo(() => {
    if (!workspaceSession || workspaceSession.workspaceId !== currentWorkspace?.id) return [];
    const visible = workspaceSession.tabs.filter((tab) => !pendingTabClosures[tab.id]);
    const active = workspaceSession.activeTabId;
    const ordered = active
      ? [...visible.filter(({ id }) => id === active), ...visible.filter(({ id }) => id !== active)]
      : visible;
    if (!normalizedQuery) return ordered.slice(0, TAB_RESULT_LIMIT);
    return rankQuickSearchCandidates(ordered, normalizedQuery, TAB_RESULT_LIMIT, (tab) => ({
      primary: resolveTabTitle(tab, workspaceAgentSummaries, terminalSessions, t),
      secondary: tabSearchContext(tab),
    }));
  }, [
    currentWorkspace?.id,
    normalizedQuery,
    pendingTabClosures,
    t,
    terminalSessions,
    workspaceAgentSummaries,
    workspaceSession,
  ]);

  const openFilePaths = useMemo(
    () =>
      new Set(
        workspaceSession?.tabs.flatMap((tab) =>
          tab.kind === 'file' && tab.status === 'ready' ? [tab.relativePath] : [],
        ) ?? [],
      ),
    [workspaceSession?.tabs],
  );
  const visibleFileMatches = useMemo(
    () => fileMatches.filter((path) => !openFilePaths.has(path)).slice(0, FILE_RESULT_LIMIT),
    [fileMatches, openFilePaths],
  );

  const workspaceEntries = useMemo(() => {
    const entries = projects.flatMap(({ project, workspaces }) =>
      workspaces.map((workspace) => ({ workspace, projectName: project.name })),
    );
    const ordered = currentWorkspace
      ? [
          ...entries.filter(({ workspace }) => workspace.id === currentWorkspace.id),
          ...entries.filter(({ workspace }) => workspace.id !== currentWorkspace.id),
        ]
      : entries;
    if (!normalizedQuery) return ordered.slice(0, WORKSPACE_RESULT_LIMIT);
    return rankQuickSearchCandidates(
      ordered,
      normalizedQuery,
      WORKSPACE_RESULT_LIMIT,
      ({ workspace, projectName }) => ({
        primary: workspaceDisplayName(workspace),
        secondary: `${projectName} ${workspace.branch ?? ''} ${workspace.path}`,
      }),
    );
  }, [currentWorkspace, normalizedQuery, projects]);

  const projectEntries = useMemo(() => {
    const ordered = currentProject
      ? [
          currentProject,
          ...projects.filter(({ project }) => project.id !== currentProject.project.id),
        ]
      : projects;
    if (!normalizedQuery) return ordered.slice(0, PROJECT_RESULT_LIMIT);
    return rankQuickSearchCandidates(
      ordered,
      normalizedQuery,
      PROJECT_RESULT_LIMIT,
      ({ project }) => ({
        primary: project.name,
        secondary: project.rootPath,
      }),
    );
  }, [currentProject, normalizedQuery, projects]);

  const commandLabels = useMemo<SearchCommandLabels>(
    () => ({
      newChat: t('quickSearch.commands.newChat'),
      newTerminal: t('quickSearch.commands.newTerminal'),
      newBrowser: t('quickSearch.commands.newBrowser'),
      settings: t('quickSearch.commands.settings'),
      toggleSidebar: t('quickSearch.commands.toggleSidebar'),
      fileExplorer: t('quickSearch.commands.fileExplorer'),
      sourceControl: t('quickSearch.commands.sourceControl'),
    }),
    [t],
  );
  const commands = useMemo(
    () => buildCommands(commandLabels, currentWorkspace, currentProject),
    [commandLabels, currentProject, currentWorkspace],
  );
  const visibleCommands = useMemo(
    () =>
      normalizedQuery
        ? rankQuickSearchCandidates(commands, normalizedQuery, commands.length, (command) => ({
            primary: command.label,
            secondary: `${command.keywords} ${command.context ?? ''}`,
          }))
        : commands,
    [commands, normalizedQuery],
  );
  const hasResults =
    tabEntries.length > 0 ||
    visibleFileMatches.length > 0 ||
    visibleCommands.length > 0 ||
    workspaceEntries.length > 0 ||
    projectEntries.length > 0;
  const closeAndRun = (action: () => void | Promise<void>): void => {
    onOpenChange(false);
    void action();
  };

  return (
    <CommandDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('quickSearch.title')}
      description={t('quickSearch.description')}
      className="top-[20%] sm:max-w-2xl"
    >
      <Command shouldFilter={false}>
        <CommandInput
          autoFocus
          value={query}
          onValueChange={setQuery}
          placeholder={t('quickSearch.placeholder')}
        />
        <CommandList className="max-h-[min(60vh,32rem)]" aria-busy={fileSearchLoading}>
          {!hasResults && !fileSearchLoading ? (
            <CommandEmpty>{t('quickSearch.noResults')}</CommandEmpty>
          ) : null}
          {tabEntries.length > 0 ? (
            <CommandGroup heading={t('quickSearch.groups.tabs')}>
              {tabEntries.map((tab) => {
                const title = resolveTabTitle(tab, workspaceAgentSummaries, terminalSessions, t);
                const context = tabSearchContext(tab);
                return (
                  <SearchItem
                    key={`tab:${tab.id}`}
                    value={`tab:${tab.id}:${title}:${context}`}
                    icon={<TabResultIcon tab={tab} />}
                    title={title}
                    description={context}
                    onSelect={() =>
                      closeAndRun(async () => {
                        if (!currentWorkspace) return;
                        await showWorkspace(currentWorkspace);
                        await useAppStore.getState().activateTab(tab.id);
                      })
                    }
                  />
                );
              })}
            </CommandGroup>
          ) : null}
          {normalizedQuery &&
          (visibleFileMatches.length > 0 ||
            fileSearchLoading ||
            fileSearchError ||
            fileSearchIncomplete) ? (
            <CommandGroup heading={t('quickSearch.groups.files')}>
              {visibleFileMatches.map((path) => (
                <SearchItem
                  key={`file:${path}`}
                  value={`file:${path}`}
                  icon={<FileTypeIcon path={path} />}
                  title={path.split('/').at(-1) ?? path}
                  description={path}
                  onSelect={() =>
                    closeAndRun(async () => {
                      if (!currentWorkspace) return;
                      await showWorkspace(currentWorkspace);
                      await useAppStore.getState().openFile(path, path.split('/').at(-1) ?? path);
                    })
                  }
                />
              ))}
              {fileSearchLoading ? (
                <SearchStatus>
                  <Spinner />
                  {t('quickSearch.searchingFiles')}
                </SearchStatus>
              ) : null}
              {fileSearchError ? (
                <SearchStatus>{t('quickSearch.fileSearchFailed')}</SearchStatus>
              ) : null}
              {fileSearchIncomplete ? (
                <SearchStatus>{t('quickSearch.resultsLimited')}</SearchStatus>
              ) : null}
            </CommandGroup>
          ) : null}
          {visibleCommands.length > 0 ? (
            <CommandGroup heading={t('quickSearch.groups.commands')}>
              {visibleCommands.map((command) => (
                <SearchItem
                  key={`command:${command.id}`}
                  value={`command:${command.id}:${command.label}:${command.keywords}:${command.context ?? ''}`}
                  icon={<HugeiconsIcon icon={command.icon} aria-hidden="true" strokeWidth={1.75} />}
                  title={command.label}
                  description={command.description}
                  trailing={command.context}
                  onSelect={() => closeAndRun(command.run)}
                />
              ))}
            </CommandGroup>
          ) : null}
          {workspaceEntries.length > 0 ? (
            <CommandGroup heading={t('quickSearch.groups.workspaces')}>
              {workspaceEntries.map(({ workspace, projectName }) => (
                <SearchItem
                  key={`workspace:${workspace.id}`}
                  value={`workspace:${workspace.id}:${workspaceDisplayName(workspace)}:${projectName}:${workspace.path}`}
                  icon={
                    <HugeiconsIcon
                      icon={workspace.branch ? GitBranchIcon : Folder01Icon}
                      aria-hidden="true"
                      strokeWidth={1.75}
                    />
                  }
                  title={workspaceDisplayName(workspace)}
                  description={
                    workspace.availability === 'available'
                      ? projectName
                      : t('quickSearch.unavailable')
                  }
                  disabled={workspace.availability !== 'available'}
                  onSelect={() => closeAndRun(() => showWorkspace(workspace))}
                />
              ))}
            </CommandGroup>
          ) : null}
          {projectEntries.length > 0 ? (
            <CommandGroup heading={t('quickSearch.groups.projects')}>
              {projectEntries.map((entry) => {
                const mainWorkspace = entry.workspaces.find(
                  ({ isMainWorktree, availability }) =>
                    isMainWorktree && availability === 'available',
                );
                return (
                  <SearchItem
                    key={`project:${entry.project.id}`}
                    value={`project:${entry.project.id}:${entry.project.name}:${entry.project.rootPath}`}
                    icon={
                      <HugeiconsIcon
                        icon={entry.project.vcs === 'git' ? FolderGitTwoIcon : Folder01Icon}
                        aria-hidden="true"
                        strokeWidth={1.75}
                      />
                    }
                    title={entry.project.name}
                    description={
                      mainWorkspace ? entry.project.rootPath : t('quickSearch.noMainWorkspace')
                    }
                    disabled={!mainWorkspace}
                    onSelect={() => {
                      if (mainWorkspace) closeAndRun(() => showWorkspace(mainWorkspace));
                    }}
                  />
                );
              })}
            </CommandGroup>
          ) : null}
        </CommandList>
      </Command>
    </CommandDialog>
  );
}

function SearchItem({
  icon,
  title,
  description,
  trailing,
  ...props
}: {
  icon: ReactNode;
  title: string;
  description?: string;
  trailing?: string;
} & React.ComponentProps<typeof CommandItem>) {
  return (
    <CommandItem {...props}>
      <span className="flex size-5 shrink-0 items-center justify-center text-muted-foreground [&_svg]:size-4">
        {icon}
      </span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate">{title}</span>
        {description && description !== title ? (
          <span className="truncate text-xs text-muted-foreground">{description}</span>
        ) : null}
      </span>
      {trailing ? (
        <span className="hidden max-w-56 shrink-0 truncate text-xs text-muted-foreground sm:block">
          {trailing}
        </span>
      ) : null}
    </CommandItem>
  );
}

function SearchStatus({ children }: { children: ReactNode }) {
  return (
    <div role="status" className="flex items-center gap-2 px-3 py-2 text-xs text-muted-foreground">
      {children}
    </div>
  );
}

function TabResultIcon({ tab }: { tab: WorkspaceTab }) {
  if (tab.kind === 'file' && tab.status === 'ready')
    return <FileTypeIcon path={tab.relativePath} />;
  const icon =
    tab.kind === 'chat'
      ? Chat01Icon
      : tab.kind === 'terminal'
        ? ComputerTerminal01Icon
        : tab.kind === 'browser'
          ? Globe02Icon
          : tab.kind === 'git-diff'
            ? GitMergeIcon
            : Files01Icon;
  return <HugeiconsIcon icon={icon} aria-hidden="true" strokeWidth={1.75} />;
}

function resolveTabTitle(
  tab: WorkspaceTab,
  agentSummaries: readonly WorkspaceAgentSummary[],
  terminalSessions: Readonly<Record<string, TerminalSession>>,
  translate: (
    key: Parameters<typeof getTabDisplayTitle>[1] extends (key: infer K) => string ? K : never,
  ) => string,
): string {
  if (tab.kind === 'chat' && tab.status === 'ready') {
    const summary = agentSummaries.find(
      (agent) => agent.kind === 'chat' && agent.threadId === tab.threadId,
    );
    if (summary) return getTabDisplayTitle({ ...tab, title: summary.title }, translate);
  }
  if (tab.kind === 'terminal') {
    const terminal = TerminalTabSchema.safeParse(tab);
    if (terminal.success) {
      const terminalTab = terminal.data;
      const session = Object.values(terminalSessions).find(
        (candidate) => candidate.tabId === tab.id && candidate.paneId === terminalTab.activePaneId,
      );
      const sessionTitle = session
        ? terminalSessionDisplayTitle(
            session.agent,
            session.terminalTitle,
            terminalTab.customTitle ?? null,
          )
        : undefined;
      if (sessionTitle) return sessionTitle;
    }
  }
  return getTabDisplayTitle(tab, translate);
}

function tabSearchContext(tab: WorkspaceTab): string {
  if (tab.kind === 'file' && tab.status === 'ready') return tab.relativePath;
  if (tab.kind === 'git-diff' && tab.status === 'ready') return tab.source.path;
  if (tab.kind === 'browser' && tab.status === 'ready') return tab.url;
  return tab.kind;
}

function workspaceDisplayName(workspace: Workspace): string {
  if (workspace.displayName) return workspace.displayName;
  if (workspace.branch) return workspace.branch;
  return (
    workspace.path
      .replace(/[\\/]+$/, '')
      .split(/[\\/]/)
      .at(-1) ?? workspace.path
  );
}

async function showWorkspace(workspace: Workspace): Promise<void> {
  const state = useAppStore.getState();
  state.closeSettings();
  await state.selectWorkspace(workspace);
}

function buildCommands(
  labels: SearchCommandLabels,
  currentWorkspace: Workspace | undefined,
  currentProject: ProjectWithWorkspaces | undefined,
): SearchCommand[] {
  const commands: SearchCommand[] = [];
  const workspaceContext =
    currentWorkspace && currentProject
      ? `${currentProject.project.name} / ${workspaceDisplayName(currentWorkspace)}`
      : undefined;
  if (currentWorkspace?.availability === 'available') {
    for (const resource of [
      { kind: 'chat' as const, icon: Chat01Icon, label: labels.newChat },
      { kind: 'terminal' as const, icon: ComputerTerminal01Icon, label: labels.newTerminal },
      { kind: 'browser' as const, icon: Globe02Icon, label: labels.newBrowser },
    ]) {
      commands.push({
        id: `new-${resource.kind}`,
        label: resource.label,
        context: workspaceContext,
        keywords: `new create ${resource.kind}`,
        icon: resource.icon,
        run: async () => {
          await showWorkspace(currentWorkspace);
          await useAppStore.getState().createTab(resource.kind);
        },
      });
    }
    commands.push({
      id: 'file-explorer',
      label: labels.fileExplorer,
      context: workspaceContext,
      keywords: 'files explorer sidebar',
      icon: Files01Icon,
      run: async () => {
        await showWorkspace(currentWorkspace);
        await useAppStore.getState().setWorkspaceSidebarVisible(true);
        await useAppStore.getState().setWorkspaceSidebarTool('file-explorer');
      },
    });
    if (currentProject?.project.vcs === 'git') {
      commands.push({
        id: 'source-control',
        label: labels.sourceControl,
        context: workspaceContext,
        keywords: 'git source control sidebar',
        icon: GitMergeIcon,
        run: async () => {
          await showWorkspace(currentWorkspace);
          await useAppStore.getState().setWorkspaceSidebarVisible(true);
          await useAppStore.getState().setWorkspaceSidebarTool('source-control');
        },
      });
    }
  }
  commands.push(
    {
      id: 'settings',
      label: labels.settings,
      keywords: 'preferences settings',
      icon: Settings02Icon,
      run: () => useAppStore.getState().openSettings(),
    },
    {
      id: 'toggle-sidebar',
      label: labels.toggleSidebar,
      keywords: 'navigation left sidebar show hide',
      icon: SidebarLeftIcon,
      run: () => {
        const state = useAppStore.getState();
        state.closeSettings();
        state.setShellSidebarOpen(!state.shellSidebarOpen);
      },
    },
  );
  return commands;
}
