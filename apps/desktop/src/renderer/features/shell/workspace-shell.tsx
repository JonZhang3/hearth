import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  Suspense,
  type CSSProperties,
  type MouseEvent as ReactMouseEvent,
} from "react";
import {
  Add01Icon,
  Chat01Icon,
  ComputerTerminal01Icon,
  Files01Icon,
  GitMergeIcon,
  Globe02Icon,
  HistoryIcon,
  SidebarRightIcon,
} from "@hugeicons/core-free-icons";
import { HugeiconsIcon } from "@hugeicons/react";
import type { BrowserTab, ChatTab, FileTab, GitDiffTab, WorkspaceTab } from "@hearth/contracts";
import type {
  PlaceholderTabKind,
  WorkspaceSidebarTool,
} from "@hearth/contracts";
import { Button } from "@hearth/ui/components/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@hearth/ui/components/dialog";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuTrigger,
} from "@hearth/ui/components/context-menu";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@hearth/ui/components/empty";
import { MorphingTabs } from "@hearth/ui/components/motion/morphing-tabs";
import {
  SidebarInset,
  SidebarProvider,
  SidebarTrigger,
  useSidebar,
} from "@hearth/ui/components/sidebar";
import { cn } from "@hearth/ui/lib/utils";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { notifySyncTerminalFit } from "../../terminal-fit-events";
import { useWorkspaceModel } from "../workspace/use-workspace-model";
import { useAppStore } from "../../store/app-store";
import { getTabDisplayTitle, TAB_TITLE_KEYS } from "../workspace/tab-titles";
import { RetainedTerminalLayer } from "../terminal/retained-terminal-layer";
import { FileExplorer } from "../files/file-explorer";
import { FileEditor } from "../files/file-editor";
import { GitDiffView } from "../files/git-diff-view";
import { ChatView } from "../chat/chat-view";
import { RetainedBrowserLayer } from "../browser/retained-browser-layer";
import { SourceControlPanel } from "../source-control/source-control-panel";
import { workspaceNeedsFileWatch, workspaceNeedsGitWatch } from "../files/file-watch-policy";
import { useWorkspaceFileWatch } from "../files/use-workspace-file-watch";
import { useWorkspaceGitWatch } from "../files/use-workspace-git-watch";
import { AddProjectPalette } from "../projects/add-project-palette";
import { matchesKeyboardShortcut } from "../shortcuts/shortcut-registry";
import {
  MIN_WORKSPACE_MAIN_WIDTH,
  clampSidebarWidth,
  resolveWorkspaceLayoutWidths,
} from "./shell-state";
import { SidebarResizeHandle } from "./sidebar-resize-handle";
import { WorkspaceSidebar } from "./workspace-sidebar";
import { WorkspaceToolsResizeHandle } from "./workspace-tools-resize-handle";
import { FileTypeIcon } from '../../components/file-type-icon';

const RESOURCE_ACTIONS: ReadonlyArray<{
  kind: Exclude<PlaceholderTabKind, "file">;
  icon: typeof Chat01Icon;
}> = [
  { kind: "chat", icon: Chat01Icon },
  { kind: "terminal", icon: ComputerTerminal01Icon },
  { kind: "browser", icon: Globe02Icon },
];

const RIGHT_TOOLS = [
  { id: "file-explorer", labelKey: "workspace.files", icon: Files01Icon },
  { id: "source-control", labelKey: "workspace.sourceControl", icon: GitMergeIcon },
  { id: "agent-chat-history", labelKey: "workspace.agentHistory", icon: HistoryIcon },
] as const satisfies ReadonlyArray<{
  id: WorkspaceSidebarTool;
  labelKey: "workspace.files" | "workspace.sourceControl" | "workspace.agentHistory";
  icon: typeof Files01Icon;
}>;

const TOOLBAR_ICON_BUTTON_CLASS =
  "text-muted-foreground hover:bg-background hover:text-foreground hover:shadow-xs aria-expanded:bg-background aria-expanded:text-foreground aria-expanded:shadow-xs active:bg-background/80 focus-visible:bg-background";

/** Opens the shared Context Menu below a button for ordinary click and keyboard activation. */
function openCreateResourceMenu(event: ReactMouseEvent<HTMLButtonElement>): void {
  const bounds = event.currentTarget.getBoundingClientRect();
  event.currentTarget.dispatchEvent(new MouseEvent("contextmenu", {
    bubbles: true,
    cancelable: true,
    clientX: bounds.left,
    clientY: bounds.bottom,
  }));
}

/** Registers the product-owned Sidebar shortcut against the active Sidebar adapter. */
function WorkspaceSidebarShortcut({ active }: { active: boolean }) {
  const { toggleSidebar } = useSidebar();

  useEffect(() => {
    if (!active) return;
    const platform = window.hearth.getPlatform();
    const handleSidebarShortcut = (event: KeyboardEvent): void => {
      if (!matchesKeyboardShortcut('view.toggleSidebar', event, platform)) return;
      event.preventDefault();
      toggleSidebar();
    };
    window.addEventListener('keydown', handleSidebarShortcut);
    return () => window.removeEventListener('keydown', handleSidebarShortcut);
  }, [active, toggleSidebar]);

  return null;
}

/** Composes Project navigation, recoverable placeholder tabs, and Workspace tools. */
export function WorkspaceShell({ active }: { active: boolean }) {
  const { t } = useTranslation();
  const shellRootRef = useRef<HTMLDivElement>(null);
  const [shellWidth, setShellWidth] = useState(() => window.innerWidth);
  const [createResourceMenuOpen, setCreateResourceMenuOpen] = useState(false);
  const sidebarOpen = useAppStore((state) => state.shellSidebarOpen);
  const sidebarWidth = useAppStore((state) => state.shellSidebarWidth);
  const addProjectOpen = useAppStore((state) => state.addProjectOpen);
  const setSidebarOpen = useAppStore((state) => state.setShellSidebarOpen);
  const setSidebarWidth = useAppStore((state) => state.setShellSidebarWidth);
  const setAddProjectOpen = useAppStore((state) => state.setAddProjectOpen);
  const initializeWorkspace = useAppStore((state) => state.initializeWorkspace);
  const openSettings = useAppStore((state) => state.openSettings);
  const model = useWorkspaceModel();
  const isMac = window.hearth.getPlatform() === "darwin";
  const fileWatchNeeded = workspaceNeedsFileWatch(model.workspaceSession);
  const gitWatchNeeded = workspaceNeedsGitWatch(model.workspaceSession);

  useWorkspaceFileWatch(model.workspaceSession?.workspaceId, fileWatchNeeded);
  useWorkspaceGitWatch(model.workspaceSession?.workspaceId, gitWatchNeeded);

  useEffect(() => {
    void initializeWorkspace();
  }, [initializeWorkspace]);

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

  const handleSidebarOpenChange = useCallback((open: boolean) => {
    setSidebarOpen(open);
  }, [setSidebarOpen]);

  const workspaceSidebarVisible = Boolean(
    model.currentWorkspace &&
      model.application?.currentView !== "standalone-chat" &&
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
      setSidebarWidth(
        clampSidebarWidth(width, layoutWidths.maxShellSidebarWidth),
      );
    },
    [layoutWidths.maxShellSidebarWidth, setSidebarWidth],
  );

  const handleWorkspaceSidebarWidthCommit = useCallback((width: number) => {
    void model.setSidebarWidth(Math.round(width));
  }, [model.setSidebarWidth]);

  const sidebarStyle = {
    "--sidebar-width": `${layoutWidths.shellSidebarWidth}px`,
  } as CSSProperties;
  const standalone = model.application?.currentView === "standalone-chat";
  const terminalWorkbenchVisible = Boolean(active && !standalone && model.workspaceSession);

  return (
    <SidebarProvider
      ref={shellRootRef}
      className={cn("workspace-shell-with-status-bar grid h-svh min-h-0 bg-sidebar", !active && "hidden")}
      style={sidebarStyle}
      open={sidebarOpen}
      onOpenChange={handleSidebarOpenChange}
      aria-hidden={!active}
      inert={!active}
    >
      <WorkspaceSidebarShortcut active={active} />
      <WorkspaceSidebar
        isMac={isMac}
        projects={model.projects}
        application={model.application}
        onAddProject={() => setAddProjectOpen(true)}
        onSyncProject={(id) => void model.syncProject(id)}
        onSelectWorkspace={(workspace) => void model.selectWorkspace(workspace)}
        onShowStandaloneChat={() => void model.showStandaloneChat()}
        onOpenSettings={() => openSettings()}
      />
      <AddProjectPalette
        open={addProjectOpen}
        platform={window.hearth.getPlatform()}
        onOpenChange={setAddProjectOpen}
        pickDirectory={() => window.hearth.pickProjectDirectory()}
        getDefaultParentDirectory={window.hearth.getDefaultProjectParentDirectory}
        addLocalProject={model.addLocalProject}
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
      <div
        data-workbench-content
        className={cn(
          "relative flex h-full min-h-0 min-w-0 flex-1 bg-sidebar transition-[padding-left] duration-200 ease-linear md:py-2 md:pr-2",
          !sidebarOpen && "md:pl-2",
        )}
      >
        <SidebarInset className="z-10 h-full min-h-0 overflow-hidden md:rounded-2xl md:shadow-sm">
          {(!model.currentWorkspace || standalone) && (
            <div className="window-drag-region pointer-events-none absolute inset-x-0 top-0 z-20 flex h-10 items-center px-1">
              {!isMac && (
                <div className="window-no-drag pointer-events-auto">
                  <SidebarTrigger aria-label={t('navigation.toggleSidebar')} />
                </div>
              )}
            </div>
          )}
          {model.error && (
            <div className="border-b border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive">
              {model.error}
            </div>
          )}

          {model.currentWorkspace && model.workspaceSession ? (
            <>
              <div
                className={cn(
                  "flex min-h-0 min-w-0 flex-1",
                  standalone && "hidden",
                )}
                aria-hidden={standalone}
                inert={standalone}
              >
              <main
                className="flex flex-1 flex-col"
                style={{ minWidth: MIN_WORKSPACE_MAIN_WIDTH }}
              >
                <MorphingTabs
                  ariaLabel={t('workspace.tabs')}
                  className="window-drag-region h-full"
                  classNames={{
                    rail: "select-none",
                    tab: "window-no-drag",
                    close: "window-no-drag",
                    content: "window-no-drag",
                  }}
                  items={model.workspaceSession.tabs.map((tab) => ({
                    id: tab.id,
                    label: getTabDisplayTitle(tab, t),
                    icon: workspaceTabIcon(tab),
                    content: renderTabContent(
                      model.currentWorkspace!.path,
                      tab,
                      t,
                      !standalone,
                    ),
                    contentTransition: tab.kind === "terminal" || tab.kind === "browser" ? "lightweight" as const : "standard" as const,
                  }))}
                  value={model.workspaceSession.activeTabId}
                  panelOverlay={
                    <>
                      <RetainedTerminalLayer
                        projects={model.projects}
                        currentSession={model.workspaceSession}
                        workbenchVisible={terminalWorkbenchVisible}
                        onDefaultTitleResolved={model.resolveDefaultTerminalTitle}
                        onTitleChange={model.setTerminalTitle}
                      />
                      <RetainedBrowserLayer currentSession={model.workspaceSession} workbenchVisible={!standalone} />
                    </>
                  }
                  onValueChange={(tabId) => {
                    if (tabId) void model.activateTab(tabId);
                  }}
                  onOrderChange={(orderedIds) =>
                    void model.reorderTabs(orderedIds)
                  }
                  onClose={(tabId) => void model.closeTab(tabId)}
                  startContent={
                    isMac ? (
                      !sidebarOpen ? (
                        <div className="w-28" aria-hidden="true" />
                      ) : null
                    ) : (
                      <div className="window-no-drag px-1">
                        <SidebarTrigger aria-label={t('navigation.toggleSidebar')} />
                      </div>
                    )
                  }
                  tabEndContent={
                    <ContextMenu
                      open={createResourceMenuOpen}
                      onOpenChange={setCreateResourceMenuOpen}
                    >
                      <ContextMenuTrigger asChild>
                        <Button
                          className={cn(
                            "window-no-drag",
                            TOOLBAR_ICON_BUTTON_CLASS,
                          )}
                          aria-label={t('workspace.createResource')}
                          aria-expanded={createResourceMenuOpen}
                          aria-haspopup="menu"
                          title={t('workspace.createResource')}
                          variant="ghost"
                          size="icon-sm"
                          onClick={openCreateResourceMenu}
                        >
                          <HugeiconsIcon
                            icon={Add01Icon}
                            aria-hidden="true"
                            strokeWidth={1.75}
                          />
                        </Button>
                      </ContextMenuTrigger>
                      <ContextMenuContent>
                        <ContextMenuGroup>
                          {RESOURCE_ACTIONS.map((action) => (
                            <ContextMenuItem
                              key={action.kind}
                              onSelect={() => void model.createTab(action.kind)}
                            >
                              <HugeiconsIcon
                                icon={action.icon}
                                aria-hidden="true"
                                strokeWidth={1.75}
                              />
                              {t(TAB_TITLE_KEYS[action.kind])}
                            </ContextMenuItem>
                          ))}
                        </ContextMenuGroup>
                      </ContextMenuContent>
                    </ContextMenu>
                  }
                  endContent={
                    <div className="window-no-drag flex items-center px-2">
                      <Button
                        className={TOOLBAR_ICON_BUTTON_CLASS}
                        aria-label={
                          model.workspaceSession.sidebar.visible
                            ? t('workspace.hideTools')
                            : t('workspace.showTools')
                        }
                        title={
                          model.workspaceSession.sidebar.visible
                            ? t('workspace.hideTools')
                            : t('workspace.showTools')
                        }
                        variant="ghost"
                        size="icon-sm"
                        onClick={() =>
                          void model.setSidebarVisible(
                            !model.workspaceSession?.sidebar.visible,
                          )
                        }
                      >
                        <HugeiconsIcon
                          icon={SidebarRightIcon}
                          data-icon="inline-start"
                          strokeWidth={1.75}
                        />
                      </Button>
                    </div>
                  }
                  emptyContent={
                    <PlaceholderContent
                      title={t('workspace.emptyTitle')}
                      description={t('workspace.emptyDescription')}
                    />
                  }
                />
              </main>
              <aside
                className={cn(
                  "workspace-tools-sidebar relative flex shrink-0 select-none flex-col overflow-hidden border-l",
                  !workspaceSidebarVisible && "border-transparent",
                )}
                data-workspace-tools-sidebar
                style={{ width: layoutWidths.workspaceSidebarWidth }}
                aria-hidden={!workspaceSidebarVisible}
                inert={!workspaceSidebarVisible}
              >
                {workspaceSidebarVisible && (
                  <WorkspaceToolsResizeHandle
                    maxWidth={layoutWidths.maxWorkspaceSidebarWidth}
                    width={layoutWidths.workspaceSidebarWidth}
                    onWidthCommit={handleWorkspaceSidebarWidthCommit}
                  />
                )}
                <MorphingTabs
                  ariaLabel={t('workspace.tools')}
                  className="h-full w-full min-w-60 self-stretch"
                  classNames={{
                    root: "w-full",
                    tab: "justify-center px-0 text-center",
                    icon: "size-5",
                    label: "sr-only",
                    content: "w-full [&>div]:w-full",
                  }}
                  items={RIGHT_TOOLS.map((tool) => {
                    const sourceControlUnavailable =
                      tool.id === "source-control" &&
                      model.currentProject?.vcs === "none";
                    const label = t(tool.labelKey);
                    return {
                      id: tool.id,
                      label,
                      title: sourceControlUnavailable
                        ? t('workspace.sourceControlUnavailableReason')
                        : label,
                      disabled: sourceControlUnavailable,
                      icon: (
                        <HugeiconsIcon
                          icon={tool.icon}
                          className="size-4"
                          aria-hidden="true"
                          strokeWidth={1.75}
                        />
                      ),
                      content: !standalone && tool.id === "file-explorer" ? (
                        // Workspace identity owns the file cache and expansion state.
                        <FileExplorer
                          key={model.workspaceSession!.workspaceId}
                          rootName={terminalLocationName(model.currentWorkspace!.path)}
                          workspacePath={model.currentWorkspace!.path}
                          workspaceId={model.workspaceSession!.workspaceId}
                        />
                      ) : !standalone && sourceControlUnavailable ? (
                        <PlaceholderContent
                          compact
                          title={t('workspace.sourceControlUnavailable')}
                          description={t('workspace.sourceControlUnavailableDescription')}
                        />
                      ) : !standalone && tool.id === "source-control" ? (
                        // Workspace identity owns Git snapshots, cursors, and pending request generations.
                        <SourceControlPanel
                          key={model.workspaceSession!.workspaceId}
                          workspaceId={model.workspaceSession!.workspaceId}
                          projectId={model.currentProject!.id}
                        />
                      ) : !standalone ? (
                        <PlaceholderContent
                          compact
                          title={label}
                          description={t('workspace.toolReserved')}
                        />
                      ) : null,
                    };
                  })}
                  reorderable={false}
                  value={model.workspaceSession.sidebar.activeTool}
                  onValueChange={(toolId) => {
                    const selectedTool = RIGHT_TOOLS.find(
                      (tool) => tool.id === toolId,
                    );
                    if (selectedTool) {
                      void model.setSidebarTool(selectedTool.id);
                    }
                  }}
                />
              </aside>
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
          ) : (
            <PlaceholderContent
              title={model.loading ? t('workspace.loadingTitle') : t('workspace.noActiveTitle')}
              description={
                model.loading
                  ? t('workspace.loadingDescription')
                  : t('workspace.noActiveDescription')
              }
            />
          )}
        </SidebarInset>
      </div>
      <footer className="h-6 w-full shrink-0" data-workbench-status-bar />
      {isMac && (
        <div className="window-no-drag pointer-events-auto fixed top-2 left-21 z-30 flex h-10 items-center">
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
            <DialogDescription>
              {t('workspace.unsavedTabDescription')}
            </DialogDescription>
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
            <Button variant="outline" onClick={model.cancelApplicationClose}>{t('common.cancel')}</Button>
            <Button variant="destructive" onClick={() => void model.confirmApplicationClose(false)}>{t('workspace.discard')}</Button>
            <Button onClick={() => void model.confirmApplicationClose(true)}>{t('workspace.save')}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(model.terminalCloseConfirmation)}
        onOpenChange={(open) => {
          if (!open) model.cancelTerminalClose();
        }}
      >
        <DialogContent closeLabel={t('common.close')}>
          <DialogHeader>
            <DialogTitle>{t('terminal.closeTitle')}</DialogTitle>
            <DialogDescription>
              {t('terminal.closeDescription')}
            </DialogDescription>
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
      <Dialog
        open={Boolean(model.chatCloseConfirmation)}
        onOpenChange={(open) => {
          if (!open) model.cancelChatClose();
        }}
      >
        <DialogContent closeLabel={t('common.close')}>
          <DialogHeader>
            <DialogTitle>{t(model.chatCloseConfirmation?.reason === 'status-unavailable' ? 'chatCloseUnavailable.title' : 'chat.closeTitle')}</DialogTitle>
            <DialogDescription>{t(model.chatCloseConfirmation?.reason === 'status-unavailable' ? 'chatCloseUnavailable.description' : 'chat.closeDescription')}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <DialogClose asChild><Button variant="outline">{t('common.cancel')}</Button></DialogClose>
            <Button variant="destructive" onClick={() => void model.confirmChatClose()}>{t(model.chatCloseConfirmation?.reason === 'status-unavailable' ? 'chatCloseUnavailable.action' : 'chat.stopAndClose')}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </SidebarProvider>
  );
}

/** Returns a compact directory label without exposing Node path utilities to Renderer. */
function terminalLocationName(cwd: string): string {
  const segments = cwd.replaceAll("\\", "/").split("/").filter(Boolean);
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
        "flex min-h-0 flex-1 select-none items-center justify-center",
        compact ? "p-4" : "p-6",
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

function resourceName(kind: string, t: TFunction): string {
  switch (kind) {
    case "chat":
      return t('workspace.chat');
    case "terminal":
      return t('terminal.name');
    case "browser":
      return t('workspace.browser');
    case "file":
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

/** Narrows a validated Browser tab to its reconstructable guest state. */
function isReadyBrowserTab(tab: WorkspaceTab): tab is BrowserTab {
  return tab.kind === 'browser' && 'status' in tab && tab.status === 'ready' && 'url' in tab;
}

/** Displays file identity and overlays the live Working Copy dirty indicator. */
function workspaceTabIcon(tab: WorkspaceTab) {
  if (isReadyFileTab(tab)) return <WorkspaceFileTabIcon tab={tab} />;
  if (isReadyGitDiffTab(tab)) return <WorkspaceGitDiffTabIcon tab={tab} />;
  if (isReadyBrowserTab(tab)) return <HugeiconsIcon icon={Globe02Icon} className="size-4" strokeWidth={1.6} />;
  return undefined;
}

/** Displays Git diff identity and any unsaved modified-side draft. */
function WorkspaceGitDiffTabIcon({ tab }: { tab: GitDiffTab }) {
  const dirty = useAppStore((state) => {
    const workingCopy = state.fileWorkingCopies[tab.id];
    return workingCopy ? workingCopy.content !== workingCopy.savedContent : tab.dirtyDraftContent !== undefined;
  });
  return <span className="relative grid size-4 place-items-center">
    <HugeiconsIcon icon={GitMergeIcon} className="size-4" strokeWidth={1.6} />
    {dirty ? <span className="absolute -top-0.5 -left-0.5 size-1.5 rounded-full bg-primary ring-2 ring-background" /> : null}
  </span>;
}

/** Subscribes one file tab icon to its own transient dirty state without rerendering the shell for each edit. */
function WorkspaceFileTabIcon({ tab }: { tab: FileTab }) {
  const dirty = useAppStore((state) => {
    const workingCopy = state.fileWorkingCopies[tab.id];
    return workingCopy ? workingCopy.content !== workingCopy.savedContent : tab.dirtyDraftContent !== undefined;
  });
  return <span className="relative grid size-4 place-items-center">
    <FileTypeIcon path={tab.relativePath} />
    {dirty ? <span className="absolute -top-0.5 -left-0.5 size-1.5 rounded-full bg-primary ring-2 ring-background" /> : null}
  </span>;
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
    return <FileEditor tab={tab} workspacePath={workspacePath} />;
  }
  if (isReadyGitDiffTab(tab)) return <GitDiffView tab={tab} />;
  if (isReadyChatTab(tab)) return <ChatView tab={tab} />;
  if (isReadyBrowserTab(tab)) return null;
  const placeholder = tab as { kind: string; title: string };
  return (
    <PlaceholderContent
      title={getTabDisplayTitle(placeholder, t)}
      description={t('workspace.placeholderDescription', { resource: resourceName(placeholder.kind, t) })}
    />
  );
}
