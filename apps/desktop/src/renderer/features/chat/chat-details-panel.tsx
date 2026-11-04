import { useGitHubState } from '../github/github-state';
import { HeaderToolbarAction, HeaderToolbarContext } from '../shell/header-toolbar';
import './chat-details-panel.css';
import { AnimatePresence, motion, useIsPresent, useReducedMotion } from 'motion/react';
import { EASE_OUT, EASE_DISMISS, MOTION_MS } from '@hearth/ui/lib/ease';
import { createPortal } from 'react-dom';
import { useChatDetailsHeader } from './chat-details-header';
import {
  useEffect,
  useMemo,
  useSyncExternalStore,
  useRef,
  useState,
  type ReactNode,
  type ComponentPropsWithRef,
} from 'react';
import { useTranslation } from 'react-i18next';
import type {
  AvailableExternalApplication,
  ChatTab,
  ProjectWithWorkspaces,
  Workspace,
} from '@hearth/contracts';
import {
  ComputerIcon,
  ComputerTerminal01Icon,
  CopyLinkIcon,
  GithubIcon,
  FolderOpenIcon,
  InformationCircleIcon,
  MoreHorizontalIcon,
  ServerStack01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import {
  Popover,
  PopoverAnchor,
  PopoverContent,
  PopoverTrigger,
} from '@hearth/ui/components/popover';
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuTrigger,
  ContextMenuSub,
  ContextMenuSubTrigger,
  ContextMenuSubContent,
  ContextMenuPortal,
  ContextMenuSeparator,
} from '@hearth/ui/components/context-menu';
import { Separator } from '@hearth/ui/components/separator';
import { toast } from '@hearth/ui/components/toast';
import { cn } from '@hearth/ui/lib/utils';
import { useAppStore } from '../../store/app-store';
import { userErrorMessage } from '../../user-error-message';
import { navigateWorkspace } from '../detached-tabs/workspace-navigation';
import { ExternalApplicationIcon } from '../external-applications/external-application-icon';
import { homeRelativePath } from '../files/file-path';
import { resolveFileExplorerOpenInState } from '../files/file-explorer-open-in';
import { useWorkspaceGitWatch } from '../files/use-workspace-git-watch';
import { useWorkspaceFileWatch } from '../files/use-workspace-file-watch';
import { SourceControlStatusBar } from '../source-control/source-control-status-bar';
import { useWorkspaceSshStatus } from '../workspace/use-workspace-ssh-status';

import { getSourceControlData } from '../source-control/source-control-data';
import { getGitHubRepositoryUrl } from '../source-control/source-control-history-actions';

const ROW_CLASS = 'h-9 w-full justify-start gap-2.5 rounded-lg px-2.5 font-normal';

/** Keeps the conversation mounted while its workspace controls change placement. */
export function ChatDetailsLayout({
  tab,
  active,
  children,
  className,
  ...sectionProps
}: ComponentPropsWithRef<'section'> & {
  tab: ChatTab;
  active: boolean;
}) {
  const { t } = useTranslation();
  const root = useRef<HTMLDivElement>(null);
  const header = useChatDetailsHeader(tab.workspaceId, tab.id);
  const overflowAnchor = useRef<HTMLButtonElement | null>(null);
  const interactedOutside = useRef(false);
  const [wide, setWide] = useState(false);
  const wideRef = useRef(false);
  const [expanded, setExpanded] = useState(true);
  const [popupOpen, setPopupOpen] = useState(false);
  const project = useAppStore((state) =>
    state.projects.find((entry) => entry.workspaces.some(({ id }) => id === tab.workspaceId)),
  );
  const workspace = project?.workspaces.find(({ id }) => id === tab.workspaceId);

  useEffect(() => {
    const element = root.current;
    if (!element || !active) return;
    const measure = () => {
      const next = element.clientWidth >= 800;
      if (wideRef.current !== next) setPopupOpen(false);
      wideRef.current = next;
      setWide(next);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [active]);

  useEffect(() => {
    if (!active) setPopupOpen(false);
  }, [active]);
  const inline = Boolean(workspace && wide && expanded);
  const content =
    project && workspace ? <ChatDetailsPanel project={project} workspace={workspace} /> : null;
  return (
    <section
      {...sectionProps}
      className={cn('relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden', className)}
    >
      <div
        ref={root}
        data-chat-details-layout
        className="chat-details-layout relative min-h-0 min-w-0 flex-1"
      >
        <div
          data-chat-details-conversation
          className="chat-details-conversation relative min-h-0 min-w-0"
        >
          {children}
        </div>
        {workspace ? (
          <>
            <Popover
              open={!wide && active && popupOpen}
              onOpenChange={(open) => {
                if (!wide) setPopupOpen(open);
              }}
            >
              {header && active
                ? createPortal(
                    <HeaderToolbarContext.Provider value={header.toolbar}>
                      <HeaderToolbarAction
                        id="details"
                        order={0}
                        label={t('chatDetails.title')}
                        icon={InformationCircleIcon}
                        selected={wide ? expanded : popupOpen}
                        onSelect={() => {
                          if (wide) setExpanded((value) => !value);
                          else setPopupOpen((value) => !value);
                        }}
                      >
                        {({ anchor }) => {
                          overflowAnchor.current = anchor;
                          return (
                            <PopoverTrigger asChild>
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                className="rounded-lg text-muted-foreground"
                                aria-label={t('chatDetails.title')}
                                title={t('chatDetails.title')}
                                aria-expanded={wide ? expanded : popupOpen}
                                onClick={() => {
                                  if (wide) setExpanded((value) => !value);
                                }}
                              >
                                <HugeiconsIcon icon={InformationCircleIcon} />
                              </Button>
                            </PopoverTrigger>
                          );
                        }}
                      </HeaderToolbarAction>
                    </HeaderToolbarContext.Provider>,
                    header.element,
                  )
                : null}
              {/* This zero-height anchor defines a position, not a visible reference.
                  Tab state owns visibility; reference-hidden detection would hide this boundary point. */}
              <PopoverAnchor asChild>
                <div
                  aria-hidden="true"
                  className="pointer-events-none absolute inset-x-3 top-3 h-0"
                />
              </PopoverAnchor>
              <PopoverContent
                data-chat-details-popup
                onCloseAutoFocus={(event) => {
                  if (overflowAnchor.current && !interactedOutside.current) {
                    event.preventDefault();
                    overflowAnchor.current.focus();
                  }
                  interactedOutside.current = false;
                }}
                inert={!popupOpen}
                align="end"
                side="bottom"
                sideOffset={0}
                collisionBoundary={root.current}
                collisionPadding={12}
                aria-label={t('chatDetails.title')}
                onInteractOutside={(event) => {
                  // Child menus and dialogs live in portals outside this card.
                  const target = event.target;
                  if (
                    target instanceof Element &&
                    target.closest('[role="dialog"], [role="menu"], [data-slot="popover-content"]')
                  ) {
                    event.preventDefault();
                    return;
                  }
                  interactedOutside.current = true;
                }}
                className="chat-details-popup app-scrollbar max-h-[var(--radix-popover-content-available-height)] w-[280px] max-w-[var(--radix-popover-trigger-width)] overflow-y-auto rounded-panel p-2.5"
              >
                {!wide && active ? content : null}
              </PopoverContent>
            </Popover>
            {wide && active ? (
              <AnimatePresence initial={false}>
                {inline ? (
                  <ChatDetailsInline key="details" label={t('chatDetails.title')}>
                    {content}
                  </ChatDetailsInline>
                ) : null}
              </AnimatePresence>
            ) : null}
          </>
        ) : null}
      </div>
    </section>
  );
}

/** Keeps the card content mounted through dismissal, but removes its interaction immediately. */
function ChatDetailsInline({ label, children }: { label: string; children: ReactNode }) {
  const present = useIsPresent();
  const reduced = useReducedMotion();
  return (
    <motion.aside
      aria-label={label}
      aria-hidden={!present || undefined}
      inert={!present}
      data-chat-details-panel
      initial={{ x: reduced ? 0 : 12, opacity: reduced ? 1 : 0 }}
      animate={{
        x: 0,
        opacity: 1,
        transition: { duration: reduced ? 0 : MOTION_MS.slow / 1000, ease: EASE_OUT },
      }}
      exit={{
        x: reduced ? 0 : 12,
        opacity: 0,
        transition: { duration: reduced ? 0 : MOTION_MS.base / 1000, ease: EASE_DISMISS },
      }}
      className="chat-details-inline app-scrollbar relative z-10 m-3 ml-0 min-h-0 w-[280px] overflow-y-auto rounded-panel bg-popover p-2.5 text-popover-foreground shadow-panel ring-1 ring-edge"
    >
      {children}
    </motion.aside>
  );
}

/** Binds all actions to the tab's workspace, including tabs hosted in another window. */
function ChatDetailsPanel({
  project,
  workspace,
}: {
  project: ProjectWithWorkspaces;
  workspace: Workspace;
}) {
  const { t } = useTranslation();
  const session = useAppStore((state) => state.workspaceSessions[workspace.id]);
  const { profileId, status, error } = useWorkspaceSshStatus(workspace);
  const binding = project.hostBindings?.find(({ id }) => id === workspace.bindingId);
  const unavailable =
    workspace.availability !== 'available' || Boolean(profileId && status !== 'connected');
  const gitEnabled = (binding?.vcs ?? project.project.vcs) === 'git';
  useWorkspaceGitWatch(workspace.id, gitEnabled && !unavailable);
  useWorkspaceFileWatch(workspace.id, gitEnabled && !unavailable);
  const openSourceControl = () =>
    void navigateWorkspace(workspace.id, async () => {
      await useAppStore.getState().setWorkspaceSidebarTool('source-control');
      await useAppStore.getState().setWorkspaceSidebarVisible(true);
    });
  return (
    <div className="text-[length:var(--ui-font-size)]">
      {!unavailable ? (
        <ChatDetailsProjectMenu
          workspace={workspace}
          projectName={project.project.name}
          gitEnabled={gitEnabled}
          local={!profileId}
        />
      ) : null}
      <Popover>
        <PopoverTrigger asChild>
          <Button variant="ghost" className={cn(ROW_CLASS, 'h-8')}>
            <HugeiconsIcon
              icon={profileId ? ServerStack01Icon : ComputerIcon}
              className="size-4 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
            <span className="min-w-0 flex-1 truncate text-left">
              {profileId ? (binding?.label ?? profileId) : t('projectAdd.localHost')}
            </span>
          </Button>
        </PopoverTrigger>
        <PopoverContent align="end" className="w-80 max-w-[calc(100vw-24px)]">
          <p className="font-medium">{project.project.name}</p>
          <p className="break-all text-muted-foreground">
            {binding?.label ?? (profileId ? 'SSH' : t('chatDetails.local'))}
          </p>
          <p className="select-text break-all">{workspace.path}</p>
          <p className="text-muted-foreground">
            {profileId
              ? t(`ssh.status.${status ?? 'disconnected'}`)
              : t(unavailable ? 'chatDetails.unavailable' : 'chatDetails.available')}
          </p>
          {error ? <p className="break-words text-destructive">{error.message}</p> : null}
          <Button
            variant="ghost"
            onClick={() =>
              void window.hearth.clipboard
                .writeText(workspace.path)
                .catch((reason) => toast.error(userErrorMessage(reason, 'userErrors.project')))
            }
          >
            {t('fileExplorer.copyPath')}
          </Button>
        </PopoverContent>
      </Popover>
      {unavailable ? (
        <p role="status" className="px-2.5 py-2 text-muted-foreground">
          {t('chatDetails.unavailable')}
        </p>
      ) : (
        <>
          {gitEnabled && session ? (
            <>
              <div className="px-2.5 py-2">
                <Separator className="bg-edge" />
              </div>
              <GitHubWorkspaceAction workspaceId={workspace.id} />
              <SourceControlStatusBar
                workspaceId={workspace.id}
                preferences={session.sidebar.sourceControl}
                onOpenSourceControl={openSourceControl}
                layout="panel"
              />
            </>
          ) : null}
        </>
      )}
    </div>
  );
}

function ChatDetailsProjectMenu({
  workspace,
  projectName,
  gitEnabled,
  local,
}: {
  workspace: Workspace;
  projectName: string;
  gitEnabled: boolean;
  local: boolean;
}) {
  const [homeDirectory, setHomeDirectory] = useState<string>();
  useEffect(() => {
    let current = true;
    if (local)
      void window.hearth
        .getHomeDirectory()
        .then((home) => {
          if (current) setHomeDirectory(home);
        })
        .catch(() => {});
    return () => {
      current = false;
    };
  }, [local]);
  const displayPath = homeRelativePath(workspace.path, local ? homeDirectory : undefined);
  const [menuOpen, setMenuOpen] = useState(false);
  const menuOpenOnPointerDown = useRef(false);
  const { t } = useTranslation();
  const applications = useAppStore((state) => state.availableExternalApplications);
  const preferred = useAppStore((state) => state.defaultExternalApplicationId);
  const loading = useAppStore((state) => state.externalApplicationsLoading);
  const error = useAppStore((state) => state.externalApplicationsError);
  useEffect(() => {
    if (local) void useAppStore.getState().loadExternalApplications();
  }, [local]);
  const data = useMemo(() => getSourceControlData(workspace.id, window.hearth.git), [workspace.id]);
  const snapshot = useSyncExternalStore(data.subscribe, data.getSnapshot);
  const repositoryUrl =
    gitEnabled && !snapshot.errors.remotes
      ? getGitHubRepositoryUrl(snapshot.remotes ?? [])
      : undefined;
  const normalizedPath = displayPath.replace(/[\\/]+$/, '') || displayPath;
  const separator = Math.max(normalizedPath.lastIndexOf('/'), normalizedPath.lastIndexOf('\\'));
  const pathPrefix = normalizedPath.slice(0, separator + 1);
  const directory = normalizedPath.slice(separator + 1);
  const state = resolveFileExplorerOpenInState(
    undefined,
    applications,
    preferred,
    loading || Boolean(error),
  );
  const open = async (application: AvailableExternalApplication) => {
    if (!local) return;
    try {
      await window.hearth.files.openWith(workspace.id, '', application.id);
    } catch {
      toast.error(t('fileExplorer.openInFailed', { application: application.label }));
    }
  };
  return (
    <ContextMenu open={menuOpen} onOpenChange={setMenuOpen}>
      <ContextMenuTrigger asChild>
        <Button
          variant="ghost"
          className={cn(ROW_CLASS, 'min-w-0')}
          title={displayPath}
          aria-label={`${projectName} · ${displayPath}`}
          data-chat-project-menu=""
          aria-haspopup="menu"
          aria-expanded={menuOpen}
          onPointerDownCapture={() => {
            menuOpenOnPointerDown.current = menuOpen;
          }}
          onPointerCancel={() => {
            menuOpenOnPointerDown.current = false;
          }}
          onClick={(event) => {
            // Outside dismissal may run between pointerdown and click.
            const close = menuOpen || (event.detail > 0 && menuOpenOnPointerDown.current);
            menuOpenOnPointerDown.current = false;
            if (close) {
              setMenuOpen(false);
              return;
            }
            const button = event.currentTarget;
            const rect = button.getBoundingClientRect();
            const MouseEvent = button.ownerDocument.defaultView!.MouseEvent;
            button.dispatchEvent(
              new MouseEvent('contextmenu', {
                bubbles: true,
                cancelable: true,
                clientX: rect.right - 4,
                clientY: rect.bottom + 4,
              }),
            );
          }}
        >
          <HugeiconsIcon icon={FolderOpenIcon} className="size-4 shrink-0 text-muted-foreground" />
          <span className="flex min-w-0 flex-1 items-center gap-2 text-left">
            <span data-chat-project-name className="max-w-[40%] shrink-0 truncate font-medium">
              {projectName}
            </span>
            <span aria-hidden="true" className="shrink-0 text-faint-foreground">
              ·
            </span>
            <span data-chat-project-path className="flex min-w-0 flex-1 text-faint-foreground">
              <span className="min-w-0 truncate">{pathPrefix}</span>
              <span className="max-w-full shrink-0 truncate">{directory}</span>
            </span>
          </span>
          <HugeiconsIcon
            icon={MoreHorizontalIcon}
            className="size-4 shrink-0 text-faint-foreground"
            aria-hidden="true"
          />
        </Button>
      </ContextMenuTrigger>
      <ContextMenuContent side="left" className="w-max max-w-[calc(100vw-1rem)]">
        <ContextMenuGroup>
          <ContextMenuSub>
            <ContextMenuSubTrigger
              disabled={!local || !state}
              onClick={(event) => {
                event.preventDefault();
                if (!local || !state) return;
                setMenuOpen(false);
                void open(state.defaultApplication);
              }}
            >
              {state ? <ExternalApplicationIcon application={state.defaultApplication} /> : null}
              {state
                ? t('fileExplorer.openInApplication', {
                    application: state.defaultApplication.label,
                  })
                : t('fileExplorer.openIn')}
            </ContextMenuSubTrigger>
            {local ? (
              <ContextMenuPortal>
                <ContextMenuSubContent className="w-max max-w-[calc(100vw-1rem)]">
                  <ContextMenuGroup>
                    {applications.map((application) => (
                      <ContextMenuItem
                        key={application.id}
                        onSelect={() => {
                          useAppStore.getState().setDefaultExternalApplication(application.id);
                          void open(application);
                        }}
                      >
                        <ExternalApplicationIcon application={application} />
                        {application.label}
                      </ContextMenuItem>
                    ))}
                  </ContextMenuGroup>
                </ContextMenuSubContent>
              </ContextMenuPortal>
            ) : null}
          </ContextMenuSub>
          <ContextMenuItem
            disabled={!repositoryUrl}
            onSelect={() => {
              if (repositoryUrl)
                void window.hearth
                  .openExternal(repositoryUrl)
                  .catch((reason) => toast.error(userErrorMessage(reason, 'userErrors.project')));
            }}
          >
            <HugeiconsIcon icon={GithubIcon} aria-hidden="true" />
            {t('chatDetails.openRepository')}
          </ContextMenuItem>
        </ContextMenuGroup>
        <ContextMenuSeparator />
        <ContextMenuGroup>
          <ContextMenuItem
            onSelect={() =>
              void window.hearth.clipboard
                .writeText(workspace.path)
                .catch((reason) => toast.error(userErrorMessage(reason, 'userErrors.project')))
            }
          >
            <HugeiconsIcon icon={CopyLinkIcon} aria-hidden="true" />
            {t('fileExplorer.copyPath')}
          </ContextMenuItem>
        </ContextMenuGroup>
        <ContextMenuSeparator />
        <ContextMenuGroup>
          <ContextMenuItem
            onSelect={() =>
              void navigateWorkspace(workspace.id, () =>
                useAppStore.getState().createTab('terminal'),
              )
            }
          >
            <HugeiconsIcon icon={ComputerTerminal01Icon} aria-hidden="true" />
            {t('chatDetails.openTerminal')}
          </ContextMenuItem>
        </ContextMenuGroup>
      </ContextMenuContent>
    </ContextMenu>
  );
}

function GitHubWorkspaceAction({
  workspaceId,
}: {
  workspaceId: import('@hearth/contracts').WorkspaceId;
}) {
  const { t } = useTranslation();
  const enabled = useGitHubState((state) => state.connection?.enabled);
  if (!enabled) return null;
  return (
    <Button
      variant="ghost"
      className={ROW_CLASS}
      onClick={() => useGitHubState.setState({ tasksOpen: true, requestedWorkspace: workspaceId })}
    >
      <HugeiconsIcon icon={GithubIcon} aria-hidden="true" />
      <span>{t('github.createPR')}</span>
    </Button>
  );
}
