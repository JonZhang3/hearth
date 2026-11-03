import { useGitHubState } from '../github/github-state';
import { HeaderToolbarAction } from './header-toolbar';
import type { WindowsHeaderSidebar } from './windows-header';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { HostEnvironmentContext } from '@hearth/ui/lib/host-environment';
import { tabSurfaces, tabTargetKey } from '../detached-tabs/tab-hosts';
import { ChatProviderTabIcon, TerminalAgentTabIcon } from './workspace-agent-tab-icon';
import { SimulatorSidebarPanel } from '../simulator/simulator-panel';
import {
  BrowserFloatingTabIndicator,
  BrowserFloatingTabPlaceholder,
} from '../browser/browser-floating-tab-state';
import { SmartPhone01Icon } from '@hugeicons/core-free-icons';
import type { ThreadId } from '@hearth/contracts';
import { useShortcutHandler } from '../shortcuts/shortcut-dispatch';
import { isSshWorkspaceError } from '../../store/ssh-workspace-state';
import { toast } from '@hearth/ui/components/toast';
import { workspaceErrorMessage } from '../workspace/workspace-error-message';
import { ShortcutKbd } from '../shortcuts/shortcut-kbd';
import {
  lazy,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  Suspense,
  type ComponentProps,
  type CSSProperties,
  type MouseEvent as ReactMouseEvent,
} from 'react';
import {
  Add01Icon,
  Chat01Icon,
  ComputerTerminal01Icon,
  Files01Icon,
  GitMergeIcon,
  Globe02Icon,
  PanelRightCloseIcon,
  PanelRightOpenIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  TerminalTabSchema,
  SimulatorTabSchema,
  type BrowserTab,
  type ChatTab,
  type FileTab,
  type GitDiffTab,
  type ProjectId,
  type ProjectWithWorkspaces,
  type ProviderInstanceId,
  type SubagentTab,
  type ProviderSettingsEntry,
  type TerminalTab,
  type Workspace,
  type WorkspaceId,
  type WorkspaceTab,
  type WorkspaceTabGroupId,
} from '@hearth/contracts';
import type { PlaceholderTabKind, WorkspaceSidebarTool } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from '@hearth/ui/components/context-menu';
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from '@hearth/ui/components/empty';
import {
  SidebarInset,
  SidebarProvider,
  SidebarTrigger,
  useSidebar,
} from '@hearth/ui/components/sidebar';
import { cn } from '@hearth/ui/lib/utils';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { notifySyncTerminalFit } from '../../terminal-fit-events';
import { useWorkspaceModel } from '../workspace/use-workspace-model';
import { useAppStore } from '../../store/app-store';
import { getTabDisplayTitle, TAB_TITLE_KEYS } from '../workspace/tab-titles';
import { WorkspaceTitle } from '../workspace/workspace-title';
import { RetainedTerminalLayer } from '../terminal/retained-terminal-layer';
import { FileExplorer } from '../files/file-explorer';
import { ExternalFileEditor } from '../files/external-file-editor';
import { FileEditor } from '../files/file-editor';
import { GitDiffView } from '../files/git-diff-view';
import { RetainedChatLayer } from '../chat/retained-chat-layer';
import { SubagentView } from '../chat/provider-agent-view';
import { ChatAgentAvatar } from '../chat/chat-agent-avatar';
import { ProviderHistoryDialog } from '../chat/provider-history-dialog';
import { RetainedBrowserLayer } from '../browser/retained-browser-layer';
import { BrowserAnnotationTray } from '../browser/browser-annotation-tray';
import { BrowserFloatingPreview } from '../browser/browser-floating-preview';
import { useBrowserWorkspaceState } from '../browser/browser-workspace-state';
import { SourceControlPanel } from '../source-control/source-control-panel';
import { ProviderAccountUsageStatus } from './provider-account-usage-status';
import { ResourceUsageStatus } from '../resources/resource-usage-status';
import { workspaceNeedsFileWatch, workspaceNeedsGitWatch } from '../files/file-watch-policy';
import { useWorkspaceFileWatch } from '../files/use-workspace-file-watch';
import { useWorkspaceGitWatch } from '../files/use-workspace-git-watch';
import { AddProjectPalette } from '../projects/add-project-palette';
import {
  MIN_WORKSPACE_MAIN_WIDTH,
  clampSidebarWidth,
  isTerminalForegroundActive,
  macSidebarTriggerPositionClass,
  macTitlebarStartContentClass,
  resolveWorkspaceLayoutWidths,
} from './shell-state';
import { SidebarResizeHandle } from './sidebar-resize-handle';
import { WorkspaceSidebar } from './workspace-sidebar';
import { WorkspaceToolsResizeHandle } from './workspace-tools-resize-handle';
import { WorkspaceTabLayout } from './workspace-tab-layout';
import { WorkspaceSurfacePlane, visibleWorkspaceTabIds } from './workspace-tab-surfaces';
import { FileTypeIcon } from '../../components/file-type-icon';
import { ProviderIcon } from '../providers/provider-icons';
import { ScriptsControl } from '../scripts/scripts-control';
import { terminalSessionDisplayTitle } from '../providers/provider-presentation';

const RESOURCE_ACTIONS: ReadonlyArray<{
  kind: Exclude<PlaceholderTabKind, 'file'>;
  icon: typeof Chat01Icon;
}> = [
  { kind: 'chat', icon: Chat01Icon },
  { kind: 'terminal', icon: ComputerTerminal01Icon },
  { kind: 'browser', icon: Globe02Icon },
];

const RIGHT_TOOLS = [
  { id: 'file-explorer', labelKey: 'workspace.files', icon: Files01Icon },
  { id: 'source-control', labelKey: 'workspace.sourceControl', icon: GitMergeIcon },
] as const satisfies ReadonlyArray<{
  id: WorkspaceSidebarTool;
  labelKey: 'workspace.files' | 'workspace.sourceControl';
  icon: typeof Files01Icon;
}>;

const TOOLBAR_ICON_BUTTON_CLASS =
  'rounded-lg text-muted-foreground hover:bg-background hover:text-foreground hover:shadow-whisper aria-expanded:bg-background aria-expanded:text-foreground aria-expanded:shadow-whisper active:bg-background/80 focus-visible:bg-background';

/** Opens the shared Context Menu below a button for ordinary click and keyboard activation. */
function openCreateResourceMenu(event: ReactMouseEvent<HTMLButtonElement>): void {
  const bounds = event.currentTarget.getBoundingClientRect();
  event.currentTarget.dispatchEvent(
    new MouseEvent('contextmenu', {
      bubbles: true,
      cancelable: true,
      clientX: bounds.left,
      clientY: bounds.bottom,
    }),
  );
}

/** Owns one Group-local resource menu so multiple split headers do not share open state. */
export function CreateResourceControl({
  groupId,
  onCreate,
  onCreateProviderTerminal,
  onOpenProviderHistory,
  providers,
}: {
  groupId: WorkspaceTabGroupId;
  onCreate: (kind: Exclude<PlaceholderTabKind, 'file'>, groupId: WorkspaceTabGroupId) => void;
  onCreateProviderTerminal: (
    providerInstanceId: ProviderInstanceId,
    groupId: WorkspaceTabGroupId,
  ) => void;
  onOpenProviderHistory: (groupId: WorkspaceTabGroupId) => void;
  providers: readonly ProviderSettingsEntry[];
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  useShortcutHandler('tab.new', (context) => {
    const session = useAppStore.getState().workspaceSession;
    const group =
      context.groupId ??
      session?.tabGroups.find((group) => group.tabIds.includes(context.tabId ?? ''))?.id ??
      session?.focusedGroupId;
    if (group !== groupId || !triggerRef.current) return false;
    openCreateResourceMenu({
      currentTarget: triggerRef.current,
    } as ReactMouseEvent<HTMLButtonElement>);
    return true;
  });
  return (
    <ContextMenu open={open} onOpenChange={setOpen}>
      <ContextMenuTrigger asChild>
        <Button
          className={cn('window-no-drag shrink-0', TOOLBAR_ICON_BUTTON_CLASS)}
          ref={triggerRef}
          aria-label={t('workspace.createResource')}
          aria-expanded={open}
          aria-haspopup="menu"
          title={t('workspace.createResource')}
          variant="ghost"
          size="icon-sm"
          onClick={openCreateResourceMenu}
        >
          <HugeiconsIcon icon={Add01Icon} aria-hidden="true" />
        </Button>
      </ContextMenuTrigger>
      <ContextMenuContent>
        <ContextMenuGroup>
          {RESOURCE_ACTIONS.map((action) => (
            <ContextMenuItem key={action.kind} onSelect={() => onCreate(action.kind, groupId)}>
              <HugeiconsIcon icon={action.icon} aria-hidden="true" />
              {t(TAB_TITLE_KEYS[action.kind])}
              <ShortcutKbd
                className="ml-auto"
                commandId={`tab.${action.kind}` as 'tab.chat' | 'tab.terminal' | 'tab.browser'}
              />
            </ContextMenuItem>
          ))}
        </ContextMenuGroup>
        {providers.length > 0 ? (
          <>
            <ContextMenuSeparator />
            <ContextMenuGroup>
              {providers.map((entry) => {
                const launchable = entry.terminalLaunchable === true;
                const status =
                  !launchable && entry.snapshot?.status === 'ready'
                    ? 'checking'
                    : (entry.snapshot?.status ?? 'checking');
                return (
                  <ContextMenuItem
                    key={entry.config.instanceId}
                    disabled={!launchable}
                    onSelect={() => onCreateProviderTerminal(entry.config.instanceId, groupId)}
                  >
                    <ProviderIcon
                      kind={entry.config.kind}
                      displayName={entry.config.displayName}
                      className="size-3.5"
                    />
                    <span className="min-w-0 flex-1 truncate">{entry.config.displayName}</span>
                    {status !== 'ready' ? (
                      <span className="text-muted-foreground">
                        {t(`settings.providers.status.${status}`)}
                      </span>
                    ) : null}
                  </ContextMenuItem>
                );
              })}
            </ContextMenuGroup>
          </>
        ) : null}
        <ContextMenuSeparator />
        <ContextMenuItem onSelect={() => onOpenProviderHistory(groupId)}>
          <HugeiconsIcon icon={Chat01Icon} aria-hidden="true" />
          {t('providerHistory.openMenu')}
        </ContextMenuItem>
      </ContextMenuContent>
    </ContextMenu>
  );
}

/** Registers the product-owned Sidebar shortcut against the active Sidebar adapter. */
const GitHubTasks = lazy(() =>
  import('../github/github-tasks').then((module) => ({ default: module.GitHubTasks })),
);

function WorkspaceSidebarShortcut({
  onSidebarChange,
}: {
  onSidebarChange?: (sidebar: WindowsHeaderSidebar) => void;
}) {
  const { toggleSidebar, isMobile, open, openMobile } = useSidebar();
  const active = useAppStore((state) => state.activeView === 'workbench');

  // The titlebar sits outside the provider; use the same state and action as its shortcuts.
  useLayoutEffect(() => {
    onSidebarChange?.({ open: isMobile ? openMobile : open, onToggle: toggleSidebar });
  }, [onSidebarChange, isMobile, openMobile, open, toggleSidebar]);

  useShortcutHandler('view.toggleSidebar', () => {
    if (!active) return false;
    toggleSidebar();
    return true;
  });
  useShortcutHandler('view.toggleSidebars', () => {
    if (!active) return false;
    toggleSidebar();
    const state = useAppStore.getState();
    void state.setWorkspaceSidebarVisible(!state.workspaceSession?.sidebar.visible);
    return true;
  });

  return null;
}

/** Pauses Source Control refresh work without invalidating the retained Workspace tree. */
function ActiveSourceControlPanel({
  workspaceId,
  projectId,
}: {
  workspaceId: WorkspaceId;
  projectId: ProjectId;
}) {
  const tasksOpen = useGitHubState((state) => state.tasksOpen);
  const active = useAppStore((state) => {
    const sidebar = state.workspaceSessions[workspaceId]?.sidebar;
    return (
      state.activeView === 'workbench' &&
      Boolean(sidebar?.visible && !sidebar.activeTabId && sidebar.activeTool === 'source-control')
    );
  });
  return (
    <SourceControlPanel
      workspaceId={workspaceId}
      projectId={projectId}
      active={active && !tasksOpen}
    />
  );
}

type ActiveRetainedTerminalLayerProps = Omit<
  ComponentProps<typeof RetainedTerminalLayer>,
  'foregroundActive' | 'workbenchVisible'
> & {
  layoutVisible: boolean;
};

/** Pauses Terminal output delivery in Settings without collapsing its retained layout anchor. */
function ActiveRetainedTerminalLayer({
  layoutVisible,
  ...props
}: ActiveRetainedTerminalLayerProps) {
  const tasksOpen = useGitHubState((state) => state.tasksOpen);
  const workbenchActive = useAppStore((state) => state.activeView === 'workbench');
  return (
    <RetainedTerminalLayer
      {...props}
      foregroundActive={isTerminalForegroundActive(layoutVisible, workbenchActive && !tasksOpen)}
      workbenchVisible={layoutVisible}
    />
  );
}

/** Composes Project navigation, recoverable placeholder tabs, and Workspace tools. */
export function WorkspaceShell({
  onOpenSearch,
  onSidebarChange,
}: {
  onOpenSearch(): void;
  onSidebarChange?: (sidebar: WindowsHeaderSidebar) => void;
}) {
  const { t } = useTranslation();
  const tasksOpen = useGitHubState((state) => state.tasksOpen);
  const activeView = useAppStore((state) => state.activeView);
  const [tasksMounted, setTasksMounted] = useState(tasksOpen);
  useEffect(() => {
    if (tasksOpen) setTasksMounted(true);
  }, [tasksOpen]);
  const shellRootRef = useRef<HTMLDivElement>(null);
  const [shellWidth, setShellWidth] = useState(() => window.innerWidth);
  const sidebarOpen = useAppStore((state) => state.shellSidebarOpen);
  const sidebarWidth = useAppStore((state) => state.shellSidebarWidth);
  const addProjectOpen = useAppStore((state) => state.addProjectOpen);
  const pendingTabClosures = useAppStore((state) => state.pendingTabClosures);
  const setSidebarOpen = useAppStore((state) => state.setShellSidebarOpen);
  const setSidebarWidth = useAppStore((state) => state.setShellSidebarWidth);
  const setAddProjectOpen = useAppStore((state) => state.setAddProjectOpen);
  const initializeWorkspace = useAppStore((state) => state.initializeWorkspace);
  const providerEntries = useAppStore((state) => state.providerEntries);
  const agentSummaries = useAppStore((state) => state.workspaceAgentSummaries);
  const openChatThread = useAppStore((state) => state.openChatThread);
  const importProviderHistory = useAppStore((state) => state.importProviderHistory);
  const terminalSessions = useAppStore((state) => state.terminalSessions);
  const loadProviders = useAppStore((state) => state.loadProviders);
  const openSettings = useAppStore((state) => state.openSettings);
  const model = useWorkspaceModel();
  const [providerHistoryGroupId, setProviderHistoryGroupId] = useState<WorkspaceTabGroupId>();
  const isMac = window.hearth.getPlatform() === 'darwin';
  const isWindows = window.hearth.getPlatform() === 'win32';
  const [windowFullScreen, setWindowFullScreen] = useState(false);
  const standalone = model.application?.currentView === 'standalone-chat';
  const fileWatchNeeded = workspaceNeedsFileWatch(model.workspaceSession);
  const gitWatchNeeded = workspaceNeedsGitWatch(model.workspaceSession);
  const gitEnabled = model.currentProject?.vcs === 'git';

  useWorkspaceFileWatch(model.workspaceSession?.workspaceId, fileWatchNeeded);
  useWorkspaceGitWatch(model.workspaceSession?.workspaceId, gitWatchNeeded && gitEnabled);

  useEffect(() => {
    const error = model.error;
    if (!error || useAppStore.getState().workspaceError !== error) return;
    // Consume once so remounts do not replay failures and retries can report the same error.
    useAppStore.setState({ workspaceError: undefined });
    if (!isSshWorkspaceError(error)) toast.error(workspaceErrorMessage(error, t));
  }, [model.error, t]);

  useEffect(() => {
    if (!isMac) return;
    let receivedTransition = false;
    const removeListener = window.hearth.system.onWindowFullScreenChange((fullScreen) => {
      receivedTransition = true;
      setWindowFullScreen(fullScreen);
    });
    void window.hearth.system
      .getWindowFullScreen()
      .then((fullScreen) => {
        if (!receivedTransition) setWindowFullScreen(fullScreen);
      })
      .catch(() => undefined);
    return removeListener;
  }, [isMac]);

  useEffect(() => {
    void initializeWorkspace();
  }, [initializeWorkspace]);

  useEffect(() => {
    void loadProviders();
  }, [loadProviders]);

  /** Tracks the actual shell width so persisted Sidebar preferences cannot squeeze the content. */
  useLayoutEffect(() => {
    const shellRoot = shellRootRef.current;
    if (!shellRoot) return;

    const updateShellWidth = (): void => {
      const nextWidth = shellRoot.getBoundingClientRect().width;
      if (nextWidth > 0) setShellWidth(nextWidth);
    };
    updateShellWidth();
    const observer = new ResizeObserver(updateShellWidth);
    observer.observe(shellRoot);
    return () => observer.disconnect();
  }, []);

  // Discrete Sidebar visibility changes and Terminal reflow land in the same paint.
  useLayoutEffect(() => {
    notifySyncTerminalFit();
  }, [sidebarOpen, model.workspaceSession?.sidebar.visible]);

  const handleSidebarOpenChange = useCallback(
    (open: boolean) => {
      setSidebarOpen(open);
    },
    [setSidebarOpen],
  );

  const workspaceSidebarVisible = Boolean(
    model.currentWorkspace &&
    model.application?.currentView !== 'standalone-chat' &&
    model.workspaceSession?.sidebar.visible,
  );
  const layoutWidths = resolveWorkspaceLayoutWidths({
    containerWidth: shellWidth,
    shellSidebarOpen: sidebarOpen,
    shellSidebarWidth: sidebarWidth,
    workspaceSidebarVisible,
    workspaceSidebarWidth: model.workspaceSession?.sidebar.width ?? 320,
  });

  const handleSidebarWidthCommit = useCallback(
    (width: number) => {
      setSidebarWidth(clampSidebarWidth(width, layoutWidths.maxShellSidebarWidth));
    },
    [layoutWidths.maxShellSidebarWidth, setSidebarWidth],
  );

  const handleWorkspaceSidebarWidthCommit = useCallback(
    (width: number) => {
      void model.setSidebarWidth(Math.round(width));
    },
    [model.setSidebarWidth],
  );

  const sidebarStyle = {
    // Offcanvas collapse needs the retained width to move the fixed Sidebar fully out of view.
    '--sidebar-width': `${sidebarOpen ? layoutWidths.shellSidebarWidth : sidebarWidth}px`,
  } as CSSProperties;
  const terminalLayoutVisible = Boolean(!standalone && model.workspaceSession);
  const workspaceId = model.workspaceSession?.workspaceId;
  const hiddenTabIds = useMemo(
    () => new Set(Object.keys(pendingTabClosures)),
    [pendingTabClosures],
  );
  const floatingPreview = useBrowserWorkspaceState((state) =>
    workspaceId ? state.floatingByWorkspace[workspaceId] : undefined,
  );
  const workspacePath = model.currentWorkspace?.path;
  const projectId = model.currentProject?.id;
  const currentProjectEntry = model.projects.find(({ project }) => project.id === projectId);
  const [deviceThreads, setDeviceThreads] = useState<Record<string, ThreadId>>({});
  const activeChat = model.workspaceSession?.tabs.find(
    (tab) => tab.id === model.workspaceSession?.activeTabId && isReadyChatTab(tab),
  );
  const activeThreadId = activeChat && isReadyChatTab(activeChat) ? activeChat.threadId : undefined;
  useEffect(() => {
    if (workspaceId && activeThreadId)
      setDeviceThreads((current) =>
        current[workspaceId] === activeThreadId
          ? current
          : { ...current, [workspaceId]: activeThreadId },
      );
  }, [workspaceId, activeThreadId]);
  const rememberedThread = workspaceId ? deviceThreads[workspaceId] : undefined;
  const selectedDeviceTab = SimulatorTabSchema.safeParse(
    model.workspaceSession?.tabs.find((tab) => tab.id === model.workspaceSession?.activeTabId),
  );
  const selectedDeviceThread = selectedDeviceTab.success ? selectedDeviceTab.data.threadId : null;
  const deviceThreadId =
    activeThreadId ??
    selectedDeviceThread ??
    (model.workspaceSession?.tabs.some(
      (tab) => isReadyChatTab(tab) && tab.threadId === rememberedThread,
    )
      ? rememberedThread
      : undefined);
  const localDevices =
    Boolean(model.currentWorkspace) &&
    currentProjectEntry?.hostBindings?.find(
      (binding) => binding.id === model.currentWorkspace?.bindingId,
    )?.host.kind !== 'ssh';
  const visibleDeviceTabs =
    model.workspaceSession?.tabs.filter(
      (tab) =>
        tab.kind === 'simulator' &&
        ((workspaceSidebarVisible && model.workspaceSession!.sidebar.tabIds.includes(tab.id)) ||
          visibleWorkspaceTabIds(model.workspaceSession!, !standalone, hiddenTabIds).includes(
            tab.id,
          )),
    ) ?? [];
  const visibleDeviceTab =
    visibleDeviceTabs.find(
      (tab) => tab.kind === 'simulator' && tab.threadId === (deviceThreadId ?? null),
    ) ??
    visibleDeviceTabs.find((tab) => tab.id === model.workspaceSession?.activeTabId) ??
    visibleDeviceTabs[0];
  const devicesVisible = Boolean(visibleDeviceTab);
  const toggleSimulator = useCallback(() => {
    if (visibleDeviceTab) void model.closeTab(visibleDeviceTab.id, false, workspaceId);
    else void useAppStore.getState().openSimulatorTab(deviceThreadId);
  }, [visibleDeviceTab, model.closeTab, workspaceId, deviceThreadId]);
  const toggleSidebarTool = useCallback(
    (tool: WorkspaceSidebarTool) => {
      if (workspaceSidebarVisible && model.workspaceSession?.sidebar.openTools.includes(tool))
        void model.closeSidebarTool(tool);
      else void model.setSidebarTool(tool);
    },
    [workspaceSidebarVisible, model.workspaceSession, model.closeSidebarTool, model.setSidebarTool],
  );

  const sourceControlUnavailable = model.currentProject?.vcs === 'none';
  /** Reveals the active File tab only while File Explorer is the visible Sidebar surface. */
  const activeFileTab = model.workspaceSession?.tabs.find(
    (tab): tab is FileTab =>
      tab.id === model.workspaceSession?.activeTabId &&
      tab.kind === 'file' &&
      tab.status === 'ready',
  );
  const fileExplorerRevealPath =
    workspaceSidebarVisible &&
    model.workspaceSession?.sidebar.activeTool === 'file-explorer' &&
    !model.workspaceSession.sidebar.activeTabId
      ? activeFileTab?.externalPath
        ? undefined
        : activeFileTab?.relativePath
      : undefined;

  const sidebarTools = useMemo(() => {
    if (!workspaceId || !workspacePath || !projectId) return [];
    return (model.workspaceSession?.sidebar.openTools ?? [])
      .flatMap((id) => RIGHT_TOOLS.find((tool) => tool.id === id) ?? [])
      .map((tool) => {
        const unavailable = tool.id === 'source-control' && sourceControlUnavailable;
        const label = t(tool.labelKey);
        return {
          id: tool.id,
          label,
          title: unavailable ? t('workspace.sourceControlUnavailableReason') : label,
          disabled: unavailable,
          icon: <HugeiconsIcon icon={tool.icon} className="size-4" aria-hidden="true" />,
          content:
            tool.id === 'file-explorer' ? (
              <FileExplorer
                key={workspaceId}
                gitEnabled={gitEnabled}
                rootName={terminalLocationName(workspacePath)}
                workspacePath={workspacePath}
                workspaceId={workspaceId}
                revealRelativePath={fileExplorerRevealPath}
              />
            ) : unavailable ? (
              <PlaceholderContent
                compact
                title={t('workspace.sourceControlUnavailable')}
                description={t('workspace.sourceControlUnavailableDescription')}
              />
            ) : (
              <ActiveSourceControlPanel
                key={workspaceId}
                workspaceId={workspaceId}
                projectId={projectId}
              />
            ),
        };
      });
  }, [
    model.workspaceSession?.sidebar.openTools,
    fileExplorerRevealPath,
    gitEnabled,
    projectId,
    sourceControlUnavailable,
    t,
    workspaceId,
    workspacePath,
  ]);

  const startContent = useMemo(
    () =>
      isMac ? (
        !sidebarOpen ? (
          <div className={macTitlebarStartContentClass(windowFullScreen)} aria-hidden="true" />
        ) : null
      ) : isWindows ? null : (
        <div className="window-no-drag px-1">
          <SidebarTrigger aria-label={t('navigation.toggleSidebar')} />
        </div>
      ),
    [isMac, isWindows, sidebarOpen, t, windowFullScreen],
  );
  const endContent = useMemo(
    () => (
      <>
        {model.currentProject && workspaceId && model.workspaceSession ? (
          <ScriptsControl
            project={model.currentProject}
            workspaceId={workspaceId}
            groupId={model.workspaceSession.focusedGroupId}
            buttonClassName={TOOLBAR_ICON_BUTTON_CLASS}
          />
        ) : null}
        {localDevices && (
          <HeaderToolbarAction
            id="simulator"
            order={2}
            label={t('simulator.title')}
            icon={SmartPhone01Icon}
            selected={devicesVisible}
            onSelect={toggleSimulator}
          >
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  className="text-muted-foreground"
                  aria-label={t('simulator.title')}
                  aria-expanded={devicesVisible}
                  variant="toggle"
                  size="icon-sm"
                  onClick={toggleSimulator}
                >
                  <HugeiconsIcon icon={SmartPhone01Icon} aria-hidden="true" />
                </Button>
              </TooltipTrigger>
              <TooltipContent side="bottom">{t('simulator.title')}</TooltipContent>
            </Tooltip>
          </HeaderToolbarAction>
        )}
        {RIGHT_TOOLS.map((tool) => (
          <HeaderToolbarAction
            key={tool.id}
            id={tool.id}
            order={tool.id === 'file-explorer' ? 3 : 4}
            label={t(tool.labelKey)}
            icon={tool.icon}
            disabled={!workspaceId || (tool.id === 'source-control' && sourceControlUnavailable)}
            selected={
              workspaceSidebarVisible &&
              Boolean(model.workspaceSession?.sidebar.openTools.includes(tool.id))
            }
            onSelect={() => toggleSidebarTool(tool.id)}
          >
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  variant="toggle"
                  size="icon-sm"
                  className="text-muted-foreground"
                  aria-label={t(tool.labelKey)}
                  disabled={
                    !workspaceId || (tool.id === 'source-control' && sourceControlUnavailable)
                  }
                  aria-pressed={
                    workspaceSidebarVisible &&
                    Boolean(model.workspaceSession?.sidebar.openTools.includes(tool.id))
                  }
                  onClick={() => toggleSidebarTool(tool.id)}
                >
                  <HugeiconsIcon icon={tool.icon} aria-hidden="true" />
                </Button>
              </TooltipTrigger>
              <TooltipContent side="bottom">{t(tool.labelKey)}</TooltipContent>
            </Tooltip>
          </HeaderToolbarAction>
        ))}
        <HeaderToolbarAction
          id="sidebar"
          order={5}
          icon={workspaceSidebarVisible ? PanelRightCloseIcon : PanelRightOpenIcon}
          label={t(
            model.workspaceSession?.sidebar.visible ? 'workspace.hideTools' : 'workspace.showTools',
          )}
          selected={workspaceSidebarVisible}
          disabled={
            !model.workspaceSession ||
            (model.workspaceSession.sidebar.openTools.length === 0 &&
              model.workspaceSession.sidebar.tabIds.length === 0)
          }
          onSelect={() => void model.setSidebarVisible(!model.workspaceSession?.sidebar.visible)}
        >
          <Button
            disabled={
              !model.workspaceSession ||
              (model.workspaceSession.sidebar.openTools.length === 0 &&
                model.workspaceSession.sidebar.tabIds.length === 0)
            }
            className={TOOLBAR_ICON_BUTTON_CLASS}
            aria-label={
              model.workspaceSession?.sidebar.visible
                ? t('workspace.hideTools')
                : t('workspace.showTools')
            }
            title={
              model.workspaceSession?.sidebar.visible
                ? t('workspace.hideTools')
                : t('workspace.showTools')
            }
            variant="ghost"
            size="icon-sm"
            onClick={() => void model.setSidebarVisible(!model.workspaceSession?.sidebar.visible)}
          >
            <HugeiconsIcon
              icon={workspaceSidebarVisible ? PanelRightCloseIcon : PanelRightOpenIcon}
              data-icon="inline-start"
            />
          </Button>
        </HeaderToolbarAction>
      </>
    ),
    [
      model.currentProject,
      toggleSidebarTool,
      sourceControlUnavailable,
      workspaceSidebarVisible,
      model.setSidebarVisible,
      model.workspaceSession,
      toggleSimulator,
      localDevices,
      devicesVisible,
      t,
      workspaceId,
    ],
  );
  const emptyContent = useMemo(
    () => (
      <WorkspaceEmptyActions
        showWorkspaceActions
        projects={model.projects}
        project={currentProjectEntry}
        workspace={model.currentWorkspace}
        onSelectWorkspace={(workspace) => {
          useGitHubState.getState().setTasksOpen(false);
          void model.selectWorkspace(workspace);
        }}
        onAddProject={() => setAddProjectOpen(true)}
        onCreate={model.createTab}
      />
    ),
    [
      currentProjectEntry,
      model.createTab,
      model.currentWorkspace,
      model.projects,
      model.selectWorkspace,
      setAddProjectOpen,
    ],
  );
  const createControl = useCallback(
    (groupId: WorkspaceTabGroupId) => (
      <CreateResourceControl
        groupId={groupId}
        onCreate={model.createTab}
        onCreateProviderTerminal={model.createProviderTerminal}
        onOpenProviderHistory={setProviderHistoryGroupId}
        providers={providerEntries.filter(({ config }) => config.enabled)}
      />
    ),
    [model.createProviderTerminal, model.createTab, providerEntries],
  );
  const renderWorkspaceTabContent = useCallback(
    (tab: WorkspaceTab) => {
      const simulator = SimulatorTabSchema.safeParse(tab);
      if (simulator.success)
        return simulator.data.threadId ? (
          <SimulatorSidebarPanel
            key={simulator.data.threadId}
            threadId={simulator.data.threadId}
            active={Boolean(
              model.workspaceSession &&
              visibleWorkspaceTabIds(model.workspaceSession, !standalone, hiddenTabIds).includes(
                tab.id,
              ),
            )}
          />
        ) : (
          <PlaceholderContent
            compact
            title={t('simulator.title')}
            description={t('simulator.selectConversation')}
          />
        );
      return workspacePath ? renderTabContent(workspacePath, tab, t, !standalone) : null;
    },
    [standalone, t, workspacePath, model.workspaceSession, hiddenTabIds],
  );
  const getWorkspaceTabTitle = useCallback(
    (tab: WorkspaceTab) => {
      if (tab.kind === 'simulator') return t('simulator.title');
      if (isReadyChatTab(tab)) {
        const summary = agentSummaries.find(
          (agent) => agent.kind === 'chat' && agent.threadId === tab.threadId,
        );
        if (summary) return getTabDisplayTitle({ ...tab, title: summary.title }, t);
      }
      if (tab.kind === 'terminal') {
        const session = Object.values(terminalSessions).find(
          (candidate) => candidate.tabId === tab.id && candidate.paneId === tab.activePaneId,
        );
        const sessionTitle = session
          ? terminalSessionDisplayTitle(
              session.agent,
              session.terminalTitle,
              typeof tab.customTitle === 'string' ? tab.customTitle : null,
            )
          : undefined;
        if (sessionTitle) return sessionTitle;
      }
      return getTabDisplayTitle(tab, t);
    },
    [t, terminalSessions, agentSummaries],
  );
  const handleActivateTab = useCallback(
    (tabId: string) => {
      void model.activateTab(tabId);
    },
    [model.activateTab],
  );
  const handlePinTab = useCallback(
    (tabId: string) => {
      void model.pinTab(tabId);
    },
    [model.pinTab],
  );
  const handleActivateTool = useCallback(
    (toolId: WorkspaceSidebarTool) => {
      void model.setSidebarTool(toolId);
    },
    [model.setSidebarTool],
  );
  const handleCloseTab = useCallback(
    (tabId: string) => {
      if (workspaceId) useBrowserWorkspaceState.getState().removeTab(workspaceId, tabId);
      void model.closeTab(tabId);
    },
    [model.closeTab, workspaceId],
  );
  const handleMoveTab = useCallback(
    (tabId: string, target: Parameters<typeof model.moveTab>[1]) => {
      void model.moveTab(tabId, target);
    },
    [model.moveTab],
  );
  const handleReorderTabs = useCallback(
    (groupId: WorkspaceTabGroupId, orderedIds: string[], movedTabId: string) => {
      void model.reorderTabs(groupId, orderedIds, movedTabId);
    },
    [model.reorderTabs],
  );
  const handleReorderSidebarTabs = useCallback(
    (orderedIds: string[]) => {
      void model.reorderSidebarTabs(orderedIds);
    },
    [model.reorderSidebarTabs],
  );
  const handleResizeSplit = useCallback(
    (path: readonly ('first' | 'second')[], ratio: number) => {
      void model.setWorkspaceSplitRatio(path, ratio);
    },
    [model.setWorkspaceSplitRatio],
  );
  const surfaceTabIds = useMemo(() => {
    if (!model.workspaceSession) return [];
    const tabsById = new Map(model.workspaceSession.tabs.map((tab) => [tab.id, tab]));
    const visible = visibleWorkspaceTabIds(
      model.workspaceSession,
      !standalone,
      hiddenTabIds,
    ).filter((tabId) => {
      const tab = tabsById.get(tabId);
      return (
        (tab ? isReadyChatTab(tab) : false) ||
        tab?.kind === 'browser' ||
        (tab?.kind === 'terminal' && terminalLayoutVisible)
      );
    });
    const floatingTab = floatingPreview ? tabsById.get(floatingPreview.tabId) : undefined;
    if (!standalone && floatingTab && isReadyBrowserTab(floatingTab)) visible.push(floatingTab.id);
    return [...new Set(visible)];
  }, [
    floatingPreview,
    hiddenTabIds,
    model.workspaceSession?.sidebar.activeTabId,
    model.workspaceSession?.sidebar.visible,
    model.workspaceSession?.tabGroups,
    model.workspaceSession?.tabs,
    standalone,
    terminalLayoutVisible,
  ]);
  const floatingBrowserTab = useMemo(() => {
    if (!floatingPreview) return undefined;
    const tab = model.workspaceSession?.tabs.find(
      (candidate) => candidate.id === floatingPreview.tabId,
    );
    return tab && isReadyBrowserTab(tab) ? tab : undefined;
  }, [floatingPreview, model.workspaceSession?.tabs]);
  const retainedContent = useMemo(
    () => (
      <>
        <RetainedChatLayer
          projects={model.projects}
          currentSession={model.workspaceSession}
          hiddenTabIds={hiddenTabIds}
          workbenchVisible={!standalone}
        />
        <ActiveRetainedTerminalLayer
          projects={model.projects}
          currentSession={model.workspaceSession}
          hiddenTabIds={hiddenTabIds}
          layoutVisible={terminalLayoutVisible}
          onDefaultTitleResolved={model.resolveDefaultTerminalTitle}
          onTitleChange={model.setTerminalTitle}
        />
        <RetainedBrowserLayer
          projects={model.projects}
          currentSession={model.workspaceSession}
          hiddenTabIds={hiddenTabIds}
          workbenchVisible={!standalone}
          floatingTabId={!standalone ? floatingBrowserTab?.id : undefined}
        />
      </>
    ),
    [
      model.projects,
      hiddenTabIds,
      model.resolveDefaultTerminalTitle,
      model.setTerminalTitle,
      model.workspaceSession?.activeTabId,
      model.workspaceSession?.browser.recentEntries,
      model.workspaceSession?.sidebar.activeTabId,
      model.workspaceSession?.sidebar.visible,
      model.workspaceSession?.tabGroups,
      model.workspaceSession?.tabs,
      model.workspaceSession?.workspaceId,
      standalone,
      terminalLayoutVisible,
      floatingBrowserTab?.id,
    ],
  );
  const browserFloatingOverlay = useMemo(
    () =>
      workspaceId && floatingBrowserTab ? (
        <BrowserFloatingPreview
          workspaceId={workspaceId}
          tab={floatingBrowserTab}
          onRestore={() => {
            useBrowserWorkspaceState.getState().closeFloating(workspaceId);
            void model.activateTab(floatingBrowserTab.id);
          }}
        />
      ) : undefined,
    [floatingBrowserTab, model.activateTab, workspaceId],
  );
  const workspaceSidebarResizeHandle = useMemo(
    () =>
      workspaceSidebarVisible ? (
        <WorkspaceToolsResizeHandle
          maxWidth={layoutWidths.maxWorkspaceSidebarWidth}
          width={layoutWidths.workspaceSidebarWidth}
          onWidthCommit={handleWorkspaceSidebarWidthCommit}
        />
      ) : null,
    [
      handleWorkspaceSidebarWidthCommit,
      layoutWidths.maxWorkspaceSidebarWidth,
      layoutWidths.workspaceSidebarWidth,
      workspaceSidebarVisible,
    ],
  );

  return (
    <SidebarProvider
      ref={shellRootRef}
      className="workspace-shell-with-status-bar relative h-svh min-h-0 overflow-hidden bg-canvas"
      data-workspace-surface-root
      style={sidebarStyle}
      open={sidebarOpen}
      onOpenChange={handleSidebarOpenChange}
    >
      {/* Keep guests in one application-level DOM plane; reparenting a webview recreates its guest. */}
      <WorkspaceSurfacePlane
        hidden={tasksOpen}
        floatingClosing={floatingPreview?.closingId !== undefined}
        layoutRootRef={shellRootRef}
        anchorRevision={JSON.stringify({
          layout: model.workspaceSession?.mainLayout,
          groups: model.workspaceSession?.tabGroups.map((group) => [group.id, group.activeTabId]),
          sidebar: model.workspaceSession?.sidebar,
          floating: floatingBrowserTab?.id,
          standalone,
        })}
        tabIds={surfaceTabIds}
        floatingTabId={!standalone ? floatingBrowserTab?.id : undefined}
      >
        {retainedContent}
      </WorkspaceSurfacePlane>
      {!standalone && !tasksOpen ? browserFloatingOverlay : null}
      <WorkspaceSidebarShortcut onSidebarChange={onSidebarChange} />
      <WorkspaceSidebar
        isMac={isMac}
        projects={model.projects}
        application={model.application}
        onOpenSearch={onOpenSearch}
        onAddProject={() => setAddProjectOpen(true)}
        onSelectWorkspace={(workspace) => {
          useGitHubState.getState().setTasksOpen(false);
          void model.selectWorkspace(workspace);
        }}
        onSelectChat={(workspace, threadId) => {
          useGitHubState.getState().setTasksOpen(false);
          void openChatThread(workspace, threadId);
        }}
        onShowStandaloneChat={() => {
          useGitHubState.getState().setTasksOpen(false);
          void model.showStandaloneChat();
        }}
        onOpenSettings={() => openSettings()}
      />
      <AddProjectPalette
        open={addProjectOpen}
        platform={window.hearth.getPlatform()}
        onOpenChange={setAddProjectOpen}
        pickDirectory={() => window.hearth.pickProjectDirectory()}
        getDefaultParentDirectory={window.hearth.getDefaultProjectParentDirectory}
        addLocalProject={model.addLocalProject}
        addRemoteProject={model.addRemoteProject}
        cloneProject={model.cloneProject}
        createProject={model.createProject}
        onCloneProgress={window.hearth.onProjectCloneProgress}
      />
      {sidebarOpen && (
        <SidebarResizeHandle
          maxWidth={layoutWidths.maxShellSidebarWidth}
          width={layoutWidths.shellSidebarWidth}
          onWidthCommit={handleSidebarWidthCommit}
        />
      )}
      <div data-workbench-content className="flex h-full min-h-0 min-w-0 flex-1 flex-col bg-canvas">
        <div
          className={cn(
            'relative flex min-h-0 min-w-0 flex-1 transition-[padding-left] duration-200 ease-linear md:pt-2 md:pr-2',
            !sidebarOpen && 'md:pl-2',
          )}
        >
          <SidebarInset
            data-workspace-content-clip
            className="h-full min-h-0 overflow-hidden md:rounded-panel md:shadow-panel"
          >
            <div
              className={cn(
                'flex h-full min-h-0 flex-1 flex-col',
                tasksOpen && 'pointer-events-none opacity-0',
              )}
              inert={tasksOpen}
              aria-hidden={tasksOpen}
            >
              {(!model.currentWorkspace || standalone) && (
                <div className="window-drag-region pointer-events-none absolute inset-x-0 top-0 z-20 flex h-10 items-center px-1">
                  {!isMac && !isWindows && (
                    <div className="window-no-drag pointer-events-auto">
                      <SidebarTrigger aria-label={t('navigation.toggleSidebar')} />
                    </div>
                  )}
                </div>
              )}
              {model.currentWorkspace && model.workspaceSession ? (
                <>
                  <div
                    className={cn('flex min-h-0 min-w-0 flex-1', standalone && 'hidden')}
                    aria-hidden={standalone}
                    inert={standalone}
                  >
                    <WorkspaceTabLayout
                      session={model.workspaceSession}
                      mainMinWidth={MIN_WORKSPACE_MAIN_WIDTH}
                      mainAriaLabel={t('workspace.tabs')}
                      sidebarAriaLabel={t('workspace.tools')}
                      sidebarVisible={workspaceSidebarVisible}
                      sidebarWidth={layoutWidths.workspaceSidebarWidth}
                      sidebarResizeHandle={workspaceSidebarResizeHandle}
                      sidebarTools={sidebarTools}
                      startContent={startContent}
                      endContent={endContent}
                      emptyContent={emptyContent}
                      createControl={createControl}
                      renderTabContent={renderWorkspaceTabContent}
                      renderTabIcon={workspaceTabIcon}
                      getTabTitle={getWorkspaceTabTitle}
                      onActivateTab={handleActivateTab}
                      onPinTab={handlePinTab}
                      onActivateTool={handleActivateTool}
                      onCloseTool={model.closeSidebarTool}
                      onCloseTab={handleCloseTab}
                      onMoveTab={handleMoveTab}
                      onReorderTabs={handleReorderTabs}
                      onReorderSidebarTabs={handleReorderSidebarTabs}
                      onResizeSplit={handleResizeSplit}
                    />
                    {workspaceId ? <BrowserAnnotationTray workspaceId={workspaceId} /> : null}
                  </div>
                  {standalone ? (
                    <PlaceholderContent
                      title={t('navigation.standaloneChat')}
                      description={t('workspace.standaloneDescription')}
                    />
                  ) : null}
                </>
              ) : standalone ? (
                <PlaceholderContent
                  title={t('navigation.standaloneChat')}
                  description={t('workspace.standaloneDescription')}
                />
              ) : model.loading ? (
                <PlaceholderContent
                  title={t('workspace.loadingTitle')}
                  description={t('workspace.loadingDescription')}
                />
              ) : (
                <WorkspaceEmptyActions
                  onAddProject={() => setAddProjectOpen(true)}
                  onCreate={model.createTab}
                />
              )}
            </div>
            {tasksOpen || tasksMounted ? (
              <div
                className={cn(
                  'absolute inset-0 overflow-hidden bg-background',
                  !tasksOpen && 'pointer-events-none opacity-0',
                )}
                inert={!tasksOpen}
                aria-hidden={!tasksOpen}
              >
                <Suspense fallback={null}>
                  <GitHubTasks active={tasksOpen && activeView === 'workbench'} />
                </Suspense>
              </div>
            ) : null}
          </SidebarInset>
        </div>
        <footer
          className="flex h-8 w-full shrink-0 items-center justify-end"
          data-workbench-status-bar
        >
          <ProviderAccountUsageStatus />
          <ResourceUsageStatus workspaceId={standalone ? undefined : workspaceId} />
        </footer>
      </div>
      <ProviderHistoryDialog
        open={Boolean(providerHistoryGroupId)}
        workspaceId={model.currentWorkspace?.id}
        targetGroupId={providerHistoryGroupId}
        onOpenChange={(open) => {
          if (!open) setProviderHistoryGroupId(undefined);
        }}
        onImport={(providerInstanceId, sessionKey, targetGroupId) =>
          model.currentWorkspace
            ? importProviderHistory(
                model.currentWorkspace.id,
                providerInstanceId,
                sessionKey,
                targetGroupId,
              )
            : Promise.resolve()
        }
      />
      {isMac && (
        <div
          className={cn(
            'window-no-drag pointer-events-auto fixed top-2 z-30 flex h-9 items-center',
            macSidebarTriggerPositionClass(windowFullScreen),
          )}
        >
          <SidebarTrigger aria-label={t('navigation.toggleSidebar')} />
        </div>
      )}
      <Dialog
        open={Boolean(model.fileCloseConfirmation)}
        onOpenChange={(open) => {
          if (!open) model.cancelFileClose();
        }}
      >
        <DialogContent closeLabel={t('common.close')}>
          <DialogHeader>
            <DialogTitle>{t('workspace.unsavedTitle')}</DialogTitle>
            <DialogDescription>{t('workspace.unsavedTabDescription')}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <DialogClose asChild>
              <Button variant="outline">{t('common.cancel')}</Button>
            </DialogClose>
            <Button variant="destructive" onClick={() => void model.confirmFileClose(false)}>
              {t('workspace.discard')}
            </Button>
            <Button onClick={() => void model.confirmFileClose(true)}>{t('workspace.save')}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog
        open={model.applicationCloseConfirmation}
        onOpenChange={(open) => {
          if (!open) model.cancelApplicationClose();
        }}
      >
        <DialogContent closeLabel={t('common.close')}>
          <DialogHeader>
            <DialogTitle>{t('workspace.unsavedTitle')}</DialogTitle>
            <DialogDescription>{t('workspace.unsavedApplicationDescription')}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={model.cancelApplicationClose}>
              {t('common.cancel')}
            </Button>
            <Button variant="destructive" onClick={() => void model.confirmApplicationClose(false)}>
              {t('workspace.discard')}
            </Button>
            <Button onClick={() => void model.confirmApplicationClose(true)}>
              {t('workspace.save')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <HostEnvironmentContext.Provider
        value={
          model.terminalCloseConfirmation?.workspaceId
            ? tabSurfaces.get(
                tabTargetKey({
                  workspaceId: model.terminalCloseConfirmation.workspaceId,
                  tabId: model.terminalCloseConfirmation.tabId,
                }),
              )?.host
            : undefined
        }
      >
        <Dialog
          open={Boolean(model.terminalCloseConfirmation)}
          onOpenChange={(open) => {
            if (!open) model.cancelTerminalClose();
          }}
        >
          <DialogContent closeLabel={t('common.close')}>
            <DialogHeader>
              <DialogTitle>{t('terminal.closeTitle')}</DialogTitle>
              <DialogDescription>{t('terminal.closeDescription')}</DialogDescription>
            </DialogHeader>
            <div className="flex flex-col gap-2">
              {model.terminalCloseConfirmation?.processes.map((process) => (
                <div key={process.sessionId} className="font-medium">
                  {t('terminal.processLocation', {
                    process: process.processName ?? t('terminal.name'),
                    location: terminalLocationName(process.cwd),
                  })}
                </div>
              ))}
            </div>
            <DialogFooter>
              <DialogClose asChild>
                <Button variant="outline">{t('common.cancel')}</Button>
              </DialogClose>
              <Button variant="destructive" onClick={() => void model.confirmTerminalClose()}>
                {t('terminal.stopAndClose')}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      </HostEnvironmentContext.Provider>
      <Dialog
        open={Boolean(model.chatCloseConfirmation)}
        onOpenChange={(open) => {
          if (!open) model.cancelChatClose();
        }}
      >
        <DialogContent closeLabel={t('common.close')}>
          <DialogHeader>
            <DialogTitle>
              {t(
                model.chatCloseConfirmation?.reason === 'status-unavailable'
                  ? 'chatCloseUnavailable.title'
                  : 'chat.closeTitle',
              )}
            </DialogTitle>
            <DialogDescription>
              {t(
                model.chatCloseConfirmation?.reason === 'status-unavailable'
                  ? 'chatCloseUnavailable.description'
                  : 'chat.closeDescription',
              )}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <DialogClose asChild>
              <Button variant="outline">{t('common.cancel')}</Button>
            </DialogClose>
            <Button variant="destructive" onClick={() => void model.confirmChatClose()}>
              {t(
                model.chatCloseConfirmation?.reason === 'status-unavailable'
                  ? 'chatCloseUnavailable.action'
                  : 'chat.stopAndClose',
              )}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </SidebarProvider>
  );
}

/** Returns a compact directory label without exposing Node path utilities to Renderer. */
function terminalLocationName(cwd: string): string {
  const segments = cwd.replaceAll('\\', '/').split('/').filter(Boolean);
  return segments.at(-1) ?? cwd;
}

function PlaceholderContent({
  title,
  description,
  compact = false,
}: {
  title: string;
  description: string;
  compact?: boolean;
}) {
  return (
    <section
      className={cn(
        'flex min-h-0 flex-1 select-none items-center justify-center',
        compact ? 'p-4' : 'p-6',
      )}
    >
      <Empty>
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <HugeiconsIcon icon={Chat01Icon} aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{title}</EmptyTitle>
          <EmptyDescription>{description}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    </section>
  );
}

function WorkspaceEmptyActions({
  showWorkspaceActions = false,
  projects,
  project,
  workspace,
  onSelectWorkspace,
  onAddProject,
  onCreate,
}: {
  showWorkspaceActions?: boolean;
  projects?: ProjectWithWorkspaces[];
  project?: ProjectWithWorkspaces;
  workspace?: Workspace;
  onSelectWorkspace?(workspace: Workspace): void;
  onAddProject(): void;
  onCreate(kind: Exclude<PlaceholderTabKind, 'file'>): void;
}) {
  const { t } = useTranslation();
  const actions = showWorkspaceActions
    ? [
        {
          id: 'add-project',
          icon: Add01Icon,
          label: t('navigation.addProject'),
          onSelect: onAddProject,
        },
        ...RESOURCE_ACTIONS.map((action) => ({
          id: action.kind,
          icon: action.icon,
          label: t(TAB_TITLE_KEYS[action.kind]),
          onSelect: () => onCreate(action.kind),
        })),
      ]
    : [
        {
          id: 'add-project',
          icon: Add01Icon,
          label: t('navigation.addProject'),
          onSelect: onAddProject,
        },
      ];

  return (
    <section className="flex min-h-0 flex-1 select-none items-center justify-center p-6">
      <div className="flex w-full flex-col items-center gap-8">
        <div className="flex flex-col items-center gap-4">
          <img
            src="./assets/logo-animated.svg"
            alt=""
            draggable={false}
            className="h-auto w-[72px]"
          />
          {showWorkspaceActions && projects && project && workspace && onSelectWorkspace ? (
            <WorkspaceTitle
              projects={projects}
              project={project}
              workspace={workspace}
              interactive
              disabled={false}
              onMove={(workspaceId) => {
                const target = projects
                  .flatMap((entry) => entry.workspaces)
                  .find((candidate) => candidate.id === workspaceId);
                if (target) onSelectWorkspace(target);
              }}
            />
          ) : (
            <p className="text-[length:calc(var(--ui-font-size)*1.125)] text-muted-foreground">
              {t(
                showWorkspaceActions
                  ? 'workspace.emptyActionPrompt'
                  : 'workspace.noActiveActionPrompt',
              )}
            </p>
          )}
        </div>
        <div
          className={cn(
            'grid w-full gap-3',
            showWorkspaceActions ? 'max-w-[440px] grid-cols-2' : 'max-w-[212px] grid-cols-1',
          )}
        >
          {actions.map((action) => (
            <button
              key={action.id}
              type="button"
              className="group flex min-h-24 min-w-0 flex-col items-start justify-between rounded-card bg-raised p-4 text-left text-foreground shadow-whisper ring-1 ring-edge focus-ring transition-press hover:bg-raised-hover hover:shadow-raised hover:ring-edge-strong active:scale-[0.98] motion-reduce:active:scale-100"
              onClick={action.onSelect}
            >
              <HugeiconsIcon
                icon={action.icon}
                className="size-5 text-muted-foreground transition-colors group-hover:text-foreground"
                aria-hidden="true"
              />
              <span className="text-[length:var(--ui-font-size)] font-medium">{action.label}</span>
            </button>
          ))}
        </div>
      </div>
    </section>
  );
}

function resourceName(kind: string, t: TFunction): string {
  switch (kind) {
    case 'chat':
      return t('workspace.chat');
    case 'subagent':
      return t('chat.agents.detailTitle');
    case 'terminal':
      return t('terminal.name');
    case 'browser':
      return t('workspace.browser');
    case 'file':
      return t('workspace.fileEditing');
    default:
      return kind;
  }
}

/** Narrows a validated Workspace tab without cloning its file state. */
function isReadyFileTab(tab: WorkspaceTab): tab is FileTab {
  return tab.kind === 'file' && 'status' in tab && tab.status === 'ready';
}

/** Narrows a validated Workspace tab without cloning its nested Git source. */
function isReadyGitDiffTab(tab: WorkspaceTab): tab is GitDiffTab {
  return tab.kind === 'git-diff' && 'status' in tab && tab.status === 'ready';
}

/** Narrows a validated Chat tab while preserving its immutable Thread reference. */
function isReadyChatTab(tab: WorkspaceTab): tab is ChatTab {
  return tab.kind === 'chat' && 'status' in tab && tab.status === 'ready' && 'threadId' in tab;
}

/** Narrows a read-only child execution tab. */
function isReadySubagentTab(tab: WorkspaceTab): tab is SubagentTab {
  return tab.kind === 'subagent' && 'status' in tab && tab.status === 'ready';
}

/** Narrows a validated Browser tab to its reconstructable guest state. */
function isReadyBrowserTab(tab: WorkspaceTab): tab is BrowserTab {
  return tab.kind === 'browser' && 'status' in tab && tab.status === 'ready' && 'url' in tab;
}

/** Displays file identity and overlays the live Working Copy dirty indicator. */
function workspaceTabIcon(tab: WorkspaceTab) {
  if (tab.kind === 'simulator')
    return <HugeiconsIcon icon={SmartPhone01Icon} className="size-4 shrink-0" aria-hidden="true" />;
  if (isReadyFileTab(tab)) return <WorkspaceFileTabIcon tab={tab} />;
  if (isReadyGitDiffTab(tab)) return <WorkspaceGitDiffTabIcon tab={tab} />;
  if (isReadyBrowserTab(tab)) return <BrowserWorkspaceTabIcon tab={tab} />;
  if (isReadyChatTab(tab)) return <ChatProviderTabIcon tab={tab} />;
  if (isReadySubagentTab(tab))
    return (
      <ChatAgentAvatar agent={{ id: tab.agentId, parentThreadId: tab.parentThreadId }} size={14} />
    );
  const terminal = TerminalTabSchema.safeParse(tab);
  if (terminal.success) return <TerminalAgentTabIcon tab={terminal.data} />;
  return undefined;
}

/** Shows the current page favicon and falls back when its image cannot load. */
function BrowserWorkspaceTabIcon({ tab }: { tab: BrowserTab }) {
  const [failedUrl, setFailedUrl] = useState<string>();
  return (
    <span className="relative inline-flex size-4 shrink-0">
      {tab.faviconUrl && failedUrl !== tab.faviconUrl ? (
        <img
          src={tab.faviconUrl}
          alt=""
          aria-hidden="true"
          draggable={false}
          referrerPolicy="no-referrer"
          className="size-4 shrink-0 rounded-sm object-contain"
          onError={() => setFailedUrl(tab.faviconUrl)}
        />
      ) : (
        <HugeiconsIcon icon={Globe02Icon} className="size-4" />
      )}
      <BrowserFloatingTabIndicator tab={tab} />
    </span>
  );
}

/** Displays Git diff identity and any unsaved modified-side draft. */
function WorkspaceGitDiffTabIcon({ tab }: { tab: GitDiffTab }) {
  const dirty = useAppStore((state) => {
    const workingCopy = state.fileWorkingCopies[tab.id];
    return workingCopy
      ? workingCopy.content !== workingCopy.savedContent
      : tab.dirtyDraftContent !== undefined;
  });
  return (
    <span className="relative grid size-4 place-items-center">
      <HugeiconsIcon icon={GitMergeIcon} className="size-4" />
      {dirty ? (
        <span className="absolute -top-0.5 -left-0.5 size-1.5 rounded-full bg-primary ring-2 ring-background" />
      ) : null}
    </span>
  );
}

/** Subscribes one file tab icon to its own transient dirty state without rerendering the shell for each edit. */
function WorkspaceFileTabIcon({ tab }: { tab: FileTab }) {
  const dirty = useAppStore((state) => {
    const workingCopy = state.fileWorkingCopies[tab.id];
    return workingCopy
      ? workingCopy.content !== workingCopy.savedContent
      : tab.dirtyDraftContent !== undefined;
  });
  return (
    <span className="relative grid size-4 place-items-center">
      <FileTypeIcon path={tab.relativePath} />
      {dirty ? (
        <span className="absolute -top-0.5 -left-0.5 size-1.5 rounded-full bg-primary ring-2 ring-background" />
      ) : null}
    </span>
  );
}

function renderTabContent(
  workspacePath: string,
  tab: WorkspaceTab,
  t: TFunction,
  enabled: boolean,
) {
  if ((tab.kind === 'terminal' && !('status' in tab)) || !enabled) return null;
  // WorkspaceSession is validated at the transport boundary; preserve tab identity during ordinary shell rerenders.
  if (isReadyFileTab(tab)) {
    return tab.externalPath ? (
      <ExternalFileEditor tab={tab} />
    ) : (
      <FileEditor tab={tab} workspacePath={workspacePath} />
    );
  }
  if (isReadyGitDiffTab(tab)) return <GitDiffView tab={tab} />;
  if (isReadyChatTab(tab)) return null;
  if (isReadySubagentTab(tab)) return <SubagentView tab={tab} workspacePath={workspacePath} />;
  if (isReadyBrowserTab(tab)) return <BrowserFloatingTabPlaceholder tab={tab} />;
  const placeholder = tab as { kind: string; title: string };
  return (
    <PlaceholderContent
      title={getTabDisplayTitle(placeholder, t)}
      description={t('workspace.placeholderDescription', {
        resource: resourceName(placeholder.kind, t),
      })}
    />
  );
}
