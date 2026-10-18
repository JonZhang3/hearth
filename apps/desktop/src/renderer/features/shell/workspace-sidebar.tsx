import { userErrorMessage } from '../../user-error-message';
import { shortcutIndex } from '../shortcuts/shortcut-registry';
import { isRemoteOperationOutcomeUnknown } from '../../store/remote-operation-retry';
import { useShortcutHandler } from '../shortcuts/shortcut-dispatch';
import {
  ContextMenu,
  ContextMenuTrigger,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuGroup,
  ContextMenuSeparator,
} from '@hearth/ui/components/context-menu';
import { Badge } from '@hearth/ui/components/badge';
import { ProjectSshDialog } from '../projects/project-ssh-dialog';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
} from '@hearth/ui/components/motion/select';
import type { ProjectHostBindingId } from '@hearth/contracts';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@hearth/ui/components/dialog';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@hearth/ui/components/alert-dialog';
import { Checkbox } from '@hearth/ui/components/checkbox';
import { Input } from '@hearth/ui/components/input';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@hearth/ui/components/input-group';
import {
  Add01Icon,
  Archive02Icon,
  Delete02Icon,
  Edit02Icon,
  Cancel01Icon,
  ArrowRight01Icon,
  Activity01Icon,
  AiBrain03Icon,
  AlertCircleIcon,
  BubbleChatQuestionIcon,
  Chat01Icon,
  ComputerTerminal01Icon,
  CheckmarkCircle01Icon,
  Folder01Icon,
  FolderAddIcon,
  GitBranchIcon,
  MoreHorizontalIcon,
  NoteDoneIcon,
  PauseCircleIcon,
  PlayIcon,
  Search01Icon,
  Settings02Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  TerminalTabSchema,
  type ThreadId,
  type AgentActivity,
  type ApplicationSession,
  type ProjectIconImage,
  type ProjectIconPreference,
  type ProjectRemoveInspection,
  type ProjectWithWorkspaces,
  type Workspace,
  type WorkspaceAgentSummary,
  type WorkspaceCreateOptions,
  type WorkspaceCreateReference,
  type WorkspaceRemoveInspection,
  type WorkspaceSession,
} from '@hearth/contracts';
import { Popover, PopoverContent, PopoverTrigger } from '@hearth/ui/components/popover';
import { Button } from '@hearth/ui/components/button';
import { Spinner } from '@hearth/ui/components/spinner';
import { toast } from '@hearth/ui/components/sonner';
import { HoverCard, HoverCardContent, HoverCardTrigger } from '@hearth/ui/components/hover-card';
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
  SidebarMenuSubButton,
  SidebarMenuSubItem,
} from '@hearth/ui/components/sidebar';
import {
  ActivityIcon as AnimatedActivityIcon,
  Loading02Icon as AnimatedLoadingIcon,
} from '@animateicons/react/huge';
import type { IconHandle } from '@animateicons/react';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import { motion, useReducedMotion } from 'motion/react';
import type { TFunction } from 'i18next';
import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useCallback,
  createContext,
  useContext,
  type MouseEvent as ReactMouseEvent,
  type RefObject,
  type ReactNode,
} from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { useAppStore, workspaceAgentSummaryKey } from '../../store/app-store';
import { withSshAuthentication } from '../../store/ssh-workspace-state';
import {
  agentNavigation,
  agentNavigationEstimatedRowCount,
  agentNavigationRows,
  agentNavigationVisibleSummaries,
  collapsedAgentGroups,
  COLLAPSED_AGENT_ACTIVITY_PRIORITY,
  COLLAPSED_AGENT_GROUP_LIMIT,
  compareAgentChats,
  useAgentNavigation,
  visibleAgentActivity,
  EMPTY_AGENT_NAVIGATION,
  type CollapsedAgentGroup,
  type WorkspaceAgentNavigation,
} from '../../store/agent-navigation';
import { SidebarVirtualList } from './sidebar-virtual-list';
import { SidebarFxLayer } from './sidebar-fx-layer';
import {
  SIDEBAR_AGENT_META_ATTRIBUTE,
  SIDEBAR_AGENT_VISUAL_ATTRIBUTE,
  runAgentDeparture,
  useSidebarFx,
} from './sidebar-fx';
import { ProviderUpdatesNotice } from './provider-updates-notice';
import { ProviderIcon } from '../providers/provider-icons';
import { BadgedIcon, sshBadgeTone } from '../../components/badged-icon';
import { useWorkspaceSshStatus } from '../workspace/use-workspace-ssh-status';
import { providerDisplayName } from '../providers/provider-presentation';
import { clearFileExplorerSessionState } from '../files/file-explorer-session-state';
import { clearFileExplorerGitData } from '../files/file-explorer-git-data';
import { clearFileViewerSessionState } from '../files/file-viewer-session-state';
import { clearSourceControlData } from '../source-control/source-control-data';
import { clearSourceControlSessionState } from '../source-control/source-control-session-state';
import { clearSourceControlViewState } from '../source-control/source-control-view-state';
import { ShortcutKbd } from '../shortcuts/shortcut-kbd';
import { ProjectIconView } from '../projects/project-icon';
import { ProjectIconPicker } from '../projects/project-icon-picker';
import { ScriptCommandDialogs, type ScriptEditorState } from '../scripts/script-command-dialogs';

const COLLAPSED_WORKSPACES_STORAGE_KEY = 'hearth-sidebar-collapsed-workspaces';
const COLLAPSED_PROJECTS_STORAGE_KEY = 'hearth-sidebar-collapsed-projects';
/** Separates adjacent Project, Workspace, and Agent navigation items. */
const NAVIGATION_ITEM_GAP = 2;

/** Releases bounded Renderer state after removed Workspaces have left the mounted tree. */
function releaseRemovedWorkspaceStates(
  removedWorkspaceIds: readonly Workspace['id'][],
  projects: readonly ProjectWithWorkspaces[],
): void {
  const liveWorkspaces = new Set(
    projects.flatMap(({ workspaces }) => workspaces.map(({ id }) => id)),
  );
  requestAnimationFrame(() => {
    for (const workspaceId of removedWorkspaceIds) {
      clearFileExplorerSessionState(workspaceId);
      clearFileViewerSessionState(`${workspaceId}:`);
      clearSourceControlSessionState(workspaceId);
      clearSourceControlViewState(workspaceId);
    }
    clearFileExplorerGitData(liveWorkspaces);
    clearSourceControlData(liveWorkspaces);
  });
}

interface WorkspaceSidebarProps {
  isMac: boolean;
  projects: ProjectWithWorkspaces[];
  application?: ApplicationSession;
  onOpenSearch(): void;
  onAddProject(): void;
  onSelectWorkspace(workspace: Workspace): void;
  onSelectChat(workspace: Workspace, threadId: ThreadId): void;
  onShowStandaloneChat(): void;
  onOpenSettings(): void;
}

/** Reads remembered disclosure identifiers and rejects malformed storage. */
function readDisclosure(key: string): Set<string> {
  if (typeof window === 'undefined') return new Set();
  try {
    const value = JSON.parse(window.localStorage.getItem(key) ?? '[]');
    return new Set(
      Array.isArray(value) ? value.filter((item): item is string => typeof item === 'string') : [],
    );
  } catch {
    return new Set();
  }
}

/** Persists disclosure state without making navigation depend on storage access. */
function writeDisclosure(key: string, identifiers: ReadonlySet<string>): void {
  try {
    window.localStorage.setItem(key, JSON.stringify([...identifiers]));
  } catch {
    // The in-memory disclosure state remains usable when persistence is unavailable.
  }
}

/** Animates measured content height so nested disclosures and wrapping remain interruptible. */
function SidebarDisclosure({
  id,
  expanded = true,
  children,
}: {
  id: string;
  expanded?: boolean;
  children: ReactNode;
}) {
  const content = useRef<HTMLDivElement>(null);
  const [height, setHeight] = useState<number>();
  const reducedMotion = useReducedMotion();
  useLayoutEffect(() => {
    const element = content.current;
    if (!element) return;
    setHeight(element.getBoundingClientRect().height);
    const observer = new ResizeObserver(([entry]) => {
      if (entry) setHeight(entry.contentRect.height);
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  return (
    <motion.div
      id={id}
      initial={false}
      animate={{ height: expanded ? (height ?? 'auto') : 0, opacity: expanded ? 1 : 0 }}
      transition={{ duration: reducedMotion ? 0 : 0.2, ease: [0.22, 1, 0.36, 1] }}
      className="overflow-hidden"
      inert={!expanded}
      aria-hidden={!expanded}
    >
      <div ref={content} className="flow-root">
        {children}
      </div>
    </motion.div>
  );
}

/** Returns whether one Provider CLI owns the currently selected Terminal pane. */
function isTerminalAgentActive(
  session: Pick<WorkspaceSession, 'workspaceId' | 'activeTabId' | 'tabs'> | undefined,
  workspaceId: Workspace['id'],
  tabId: string,
  paneId: string,
): boolean {
  if (session?.workspaceId !== workspaceId || session.activeTabId !== tabId) return false;
  const tab = session.tabs.find((candidate) => candidate.id === tabId);
  const terminal = tab ? TerminalTabSchema.safeParse(tab) : undefined;
  return terminal?.success === true && terminal.data.activePaneId === paneId;
}

/** Selects the highest-priority activity for a Workspace summary indicator. */
function aggregateActivity(activities: readonly AgentActivity[]): AgentActivity | undefined {
  return COLLAPSED_AGENT_ACTIVITY_PRIORITY.find((activity) => activities.includes(activity));
}

/** Starts native icon motion unless the user requests reduced motion. */
function RoutineStatusIcon({ activity }: { activity: 'working' | 'connecting' }) {
  const ref = useRef<IconHandle>(null);
  useEffect(() => {
    const preference = window.matchMedia('(prefers-reduced-motion: reduce)');
    const update = () => {
      if (preference.matches) ref.current?.stopAnimation();
      else ref.current?.startAnimation();
    };
    update();
    preference.addEventListener('change', update);
    return () => preference.removeEventListener('change', update);
  }, [activity]);
  const Icon = activity === 'working' ? AnimatedActivityIcon : AnimatedLoadingIcon;
  return <Icon ref={ref} size={14} isAnimated={false} aria-hidden />;
}

/** Renders one accessible activity indicator with shared semantic color and motion. */
function AgentActivityIndicator({
  activity,
  compact,
  showLabel: showLabelOverride,
  tooltip = true,
  t,
}: {
  activity: AgentActivity;
  compact?: boolean;
  showLabel?: boolean;
  tooltip?: boolean;
  t: TFunction;
}) {
  if (activity === 'idle') return null;
  const label = agentActivityLabel(activity, t);
  const color =
    activity === 'waiting-permission'
      ? 'text-amber-600 dark:text-amber-300/90'
      : activity === 'waiting-input'
        ? 'text-amber-600 dark:text-amber-300/90'
        : activity === 'plan-ready'
          ? 'text-violet-600 dark:text-violet-300/90'
          : activity === 'done'
            ? 'text-emerald-600 dark:text-emerald-300/90'
            : activity === 'failed'
              ? 'text-destructive'
              : activity === 'interrupted'
                ? 'text-orange-600 dark:text-orange-300/90'
                : ['idle', 'unknown'].includes(activity)
                  ? 'text-muted-foreground'
                  : 'text-sky-600 dark:text-sky-300/80';
  const icon =
    activity === 'waiting-permission' || activity === 'waiting-input'
      ? BubbleChatQuestionIcon
      : activity === 'plan-ready'
        ? NoteDoneIcon
        : activity === 'done'
          ? CheckmarkCircle01Icon
          : activity === 'failed'
            ? AlertCircleIcon
            : activity === 'interrupted'
              ? PauseCircleIcon
              : Activity01Icon;
  const showLabel =
    showLabelOverride ??
    (!compact && ['waiting-permission', 'waiting-input', 'plan-ready'].includes(activity));

  const content = (
    <span
      role="img"
      aria-label={label}
      className={cn(
        'inline-flex shrink-0 items-center justify-center gap-1 text-[calc(var(--ui-font-size)-2px)]',
        color,
      )}
    >
      {activity === 'working' || activity === 'connecting' ? (
        <RoutineStatusIcon activity={activity} />
      ) : (
        <HugeiconsIcon icon={icon} className="size-3.5" strokeWidth={1.75} aria-hidden />
      )}
      {showLabel ? <span className="whitespace-nowrap">{label}</span> : null}
    </span>
  );
  if (!tooltip) return content;
  return (
    <Tooltip>
      <TooltipTrigger asChild>{content}</TooltipTrigger>
      <TooltipContent side="right" sideOffset={6}>
        {label}
      </TooltipContent>
    </Tooltip>
  );
}

/** Renders the Provider identity without adding nested hover targets. */
function AgentIdentityIcon({
  summary,
  providerName,
  sourceName,
}: {
  summary: WorkspaceAgentSummary;
  providerName: string;
  /** Adds the Chat/Terminal source badge and names it for assistive technology. */
  sourceName?: string;
}) {
  return (
    <span
      className="inline-flex size-4 shrink-0 items-center justify-center"
      aria-label={sourceName ? `${providerName} · ${sourceName}` : providerName}
    >
      <BadgedIcon badge={sourceName ? summary.kind : undefined}>
        {summary.providerKind ? (
          <ProviderIcon
            kind={summary.providerKind}
            displayName={providerName}
            showTitle={false}
            className="size-3.5"
          />
        ) : (
          <HugeiconsIcon icon={AiBrain03Icon} className="size-3.5" aria-hidden="true" />
        )}
      </BadgedIcon>
    </span>
  );
}

/** Keeps compact relative timestamps current without creating one timer per Agent row. */
function useSidebarNow(): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const refresh = () => setNow(Date.now());
    const timer = window.setInterval(refresh, 60_000);
    document.addEventListener('visibilitychange', refresh);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', refresh);
    };
  }, []);
  return now;
}

/** Formats list-relative time, a local calendar label, and the full timestamp. */
function agentRelativeTime(
  summary: WorkspaceAgentSummary,
  now: number,
  locale: string,
  t: TFunction,
): { compact: string; calendar: string; full: string } | undefined {
  const timestamp = summary.lastResponseAt;
  if (!timestamp) return undefined;
  const time = new Date(timestamp).getTime();
  if (!Number.isFinite(time)) return undefined;
  const minutes = Math.max(0, Math.floor((now - time) / 60_000));
  const compact =
    minutes < 1
      ? t('navigation.agentTime.justNow')
      : minutes < 60
        ? t('navigation.agentTime.minutes', { count: minutes })
        : minutes < 1_440
          ? t('navigation.agentTime.hours', { count: Math.floor(minutes / 60) })
          : t('navigation.agentTime.days', { count: Math.floor(minutes / 1_440) });
  const date = new Date(time);
  const today = new Date(now);
  const yesterday = new Date(now);
  // Compare local calendar dates so midnight and daylight-saving changes stay correct.
  yesterday.setDate(yesterday.getDate() - 1);
  const dayOffset =
    date.toDateString() === today.toDateString()
      ? 0
      : date.toDateString() === yesterday.toDateString()
        ? -1
        : undefined;
  const day =
    dayOffset !== undefined
      ? new Intl.RelativeTimeFormat(locale, { numeric: 'auto' }).format(dayOffset, 'day')
      : new Intl.DateTimeFormat(locale, {
          year: date.getFullYear() === today.getFullYear() ? undefined : 'numeric',
          month: 'short',
          day: 'numeric',
        }).format(date);
  const clock = new Intl.DateTimeFormat(locale, {
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  }).format(date);
  return {
    compact,
    calendar: `${day} ${clock}`,
    full: new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' }).format(time),
  };
}

/** Groups compact Agent entries while holding their positions during pointer and keyboard interaction. */
interface AgentTreeBranch {
  first: boolean;
  terminal: boolean;
}

function CollapsedAgentGroups({
  summaries,
  receipts,
  renderAgent,
  activeKey,
  t,
}: {
  summaries: WorkspaceAgentSummary[];
  receipts: Readonly<Record<string, string>>;
  activeKey?: string;
  renderAgent: (
    summary: WorkspaceAgentSummary,
    compact: boolean,
    treeBranch?: AgentTreeBranch,
  ) => ReactNode;
  t: TFunction;
}) {
  const [pointerInside, setPointerInside] = useState(false);
  const [focusInside, setFocusInside] = useState(false);
  const [openGroup, setOpenGroup] = useState<AgentActivity>();
  const [heldGroups, setHeldGroups] = useState<CollapsedAgentGroup[]>();
  const currentGroups = collapsedAgentGroups(summaries, receipts, activeKey);
  const groups = heldGroups ?? currentGroups;
  const byKey = new Map(summaries.map((summary) => [workspaceAgentSummaryKey(summary), summary]));
  useEffect(() => {
    if (!pointerInside && !focusInside && !openGroup) setHeldGroups(undefined);
  }, [pointerInside, focusInside, openGroup]);
  // An exiting Agent can remove the overflow trigger while its list is open.
  const overflowAvailable =
    openGroup !== undefined &&
    groups.some(
      (group) =>
        group.activity === openGroup &&
        group.keys.filter((key) => byKey.has(key)).length > COLLAPSED_AGENT_GROUP_LIMIT,
    );
  useEffect(() => {
    if (openGroup && !overflowAvailable) {
      setOpenGroup(undefined);
      setFocusInside(false);
      setHeldGroups(undefined);
    }
  }, [openGroup, overflowAvailable]);
  return (
    <ul
      className="mt-0.5 flex min-w-0 flex-nowrap items-center gap-1.5 overflow-x-auto overscroll-x-contain pr-1.5 pb-1.5 pl-4"
      onPointerEnter={() => {
        setPointerInside(true);
        setHeldGroups((current) => current ?? currentGroups);
      }}
      onPointerLeave={() => setPointerInside(false)}
      onFocusCapture={() => {
        setFocusInside(true);
        setHeldGroups((current) => current ?? currentGroups);
      }}
      onBlurCapture={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null))
          setFocusInside(false);
      }}
    >
      {groups.map(({ activity, keys }) => {
        const entries = keys.flatMap((key) => {
          const summary = byKey.get(key);
          return summary ? [summary] : [];
        });
        if (!entries.length) return null;
        return (
          <li
            key={activity}
            className="flex shrink-0 items-center gap-1.5 rounded-md bg-sidebar-accent/30 px-1 py-0.5"
          >
            <AgentActivityIndicator
              activity={
                aggregateActivity(
                  entries.map((summary) => visibleAgentActivity(summary, receipts)),
                ) ?? 'idle'
              }
              showLabel={false}
              tooltip={false}
              t={t}
            />
            <ul className="isolate flex items-center [&>li+li]:-ml-1">
              {entries
                .slice(0, COLLAPSED_AGENT_GROUP_LIMIT)
                .map((summary) => renderAgent(summary, true))}
            </ul>
            {entries.length > COLLAPSED_AGENT_GROUP_LIMIT ? (
              <Popover
                open={openGroup === activity}
                onOpenChange={(open) => {
                  setOpenGroup(open ? activity : undefined);
                  if (open) setHeldGroups((current) => current ?? currentGroups);
                }}
              >
                <PopoverTrigger asChild>
                  <Button
                    variant="ghost"
                    size="sm"
                    className="h-7 px-1.5 font-normal tabular-nums"
                    aria-label={t('navigation.showAgentGroup', { count: entries.length })}
                  >
                    +{entries.length - COLLAPSED_AGENT_GROUP_LIMIT}
                  </Button>
                </PopoverTrigger>
                <PopoverContent
                  side="right"
                  align="start"
                  className="w-72 max-h-80 overflow-y-auto"
                  onClick={(event) => {
                    if ((event.target as HTMLElement).closest('button')) setOpenGroup(undefined);
                  }}
                >
                  <ul className="flex flex-col">
                    {entries.map((summary) => renderAgent(summary, false))}
                  </ul>
                </PopoverContent>
              </Popover>
            ) : null}
          </li>
        );
      })}
    </ul>
  );
}

interface AgentSidebarContextValue {
  application?: ApplicationSession;
  onSelectWorkspace: WorkspaceSidebarProps['onSelectWorkspace'];
  onSelectChat: WorkspaceSidebarProps['onSelectChat'];
  toggleWorkspace(workspaceId: string): void;
  setOpenAgentCardKey(key: string | undefined): void;
  openAgentCardKey?: string;
  contextAgent?: string;
  setContextAgent(key: string | undefined): void;
  busyAgent?: string;
  runAgentAction(
    summary: WorkspaceAgentSummary,
    action: 'rename' | 'archive' | 'remove' | 'close',
    title?: string,
  ): Promise<void>;
  setRenameTitle(title: string): void;
  setRenameAgent(summary: WorkspaceAgentSummary | undefined): void;
  openWorkspaceRename(workspace: Workspace): void;
  openWorkspaceRemove(workspace: Workspace): void;
  scrollRef: RefObject<HTMLDivElement | null>;
  now: number;
}
const AgentSidebarContext = createContext<AgentSidebarContextValue | null>(null);

/** Keeps Project navigation and independent row actions keyboard-accessible without nesting buttons. */
function ProjectNavigationRow({
  project,
  expanded,
  automaticIcon,
  onToggle,
  onEdit,
  onAddCommand,
  onRemove,
  onCreateWorkspace,
  onBindSsh,
}: {
  project: ProjectWithWorkspaces;
  expanded: boolean;
  automaticIcon?: ProjectIconImage | null;
  onToggle(): void;
  onEdit(): void;
  onAddCommand(): void;
  onRemove(): void;
  onCreateWorkspace(): void;
  onBindSsh(): void;
}) {
  const { t } = useTranslation();
  const [projectActionsOpen, setProjectActionsOpen] = useState(false);
  /** Opens the shared animated Context Menu at the icon button's lower-right edge. */
  const openProjectActions = (event: ReactMouseEvent<HTMLButtonElement>): void => {
    const bounds = event.currentTarget.getBoundingClientRect();
    event.currentTarget.dispatchEvent(
      new MouseEvent('contextmenu', {
        bubbles: true,
        cancelable: true,
        clientX: bounds.right,
        clientY: bounds.bottom,
      }),
    );
  };
  return (
    <div className="group/project flex h-8 min-w-0 items-center rounded-md transition-colors duration-150 ease-out hover:bg-sidebar-hover has-[:focus-visible]:bg-sidebar-hover motion-reduce:transition-none">
      <SidebarMenuButton
        className="min-w-0 flex-1 bg-transparent pr-1 hover:bg-transparent"
        aria-expanded={expanded}
        onClick={onToggle}
      >
        <ProjectIconView
          preference={project.project.iconPreference}
          automatic={automaticIcon}
          expanded={expanded}
        />
        <span className="min-w-0 flex-1 truncate text-left">{project.project.name}</span>
      </SidebarMenuButton>
      <span
        className={cn(
          'pointer-events-none flex w-16 shrink-0 translate-x-1 items-center justify-end gap-0.5 pr-1 opacity-0 transition-[opacity,translate] duration-150 ease-in-out group-hover/project:pointer-events-auto group-hover/project:translate-x-0 group-hover/project:opacity-100 group-hover/project:duration-200 group-hover/project:ease-[cubic-bezier(0.22,1,0.36,1)] group-has-[:focus-visible]/project:pointer-events-auto group-has-[:focus-visible]/project:translate-x-0 group-has-[:focus-visible]/project:opacity-100 group-has-[:focus-visible]/project:duration-200 group-has-[:focus-visible]/project:ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:translate-none motion-reduce:transition-none',
          projectActionsOpen &&
            'pointer-events-auto translate-x-0 opacity-100 duration-200 ease-[cubic-bezier(0.22,1,0.36,1)]',
        )}
      >
        <ContextMenu onOpenChange={setProjectActionsOpen}>
          <Tooltip delayDuration={300}>
            <TooltipTrigger asChild>
              <ContextMenuTrigger asChild>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('navigation.projectActions')}
                  aria-expanded={projectActionsOpen}
                  onClick={openProjectActions}
                >
                  <HugeiconsIcon icon={MoreHorizontalIcon} className="size-3.5" />
                </Button>
              </ContextMenuTrigger>
            </TooltipTrigger>
            <TooltipContent side="top" sideOffset={6}>
              {t('navigation.projectActions')}
            </TooltipContent>
          </Tooltip>
          <ContextMenuContent className="w-40">
            <ContextMenuItem onSelect={onAddCommand}>
              <HugeiconsIcon icon={PlayIcon} />
              {t('scripts.add')}
            </ContextMenuItem>
            <ContextMenuItem onSelect={onEdit}>
              <HugeiconsIcon icon={Edit02Icon} />
              {t('navigation.editProject')}
            </ContextMenuItem>
            <ContextMenuItem onSelect={onBindSsh}>{t('ssh.bindProject')}</ContextMenuItem>
            <ContextMenuSeparator />
            <ContextMenuItem variant="destructive" onSelect={onRemove}>
              <HugeiconsIcon icon={Delete02Icon} />
              {t('navigation.removeProject')}
            </ContextMenuItem>
          </ContextMenuContent>
        </ContextMenu>
        {project.project.vcs === 'git' ||
        project.hostBindings?.some((binding) => binding.host.kind === 'local') ? (
          <Tooltip delayDuration={300}>
            <TooltipTrigger asChild>
              <Button
                variant="ghost"
                size="icon-sm"
                className={cn(
                  'aria-disabled:opacity-50',
                  projectActionsOpen && 'pointer-events-none translate-x-1 opacity-0',
                )}
                aria-label={t('navigation.createWorkspace')}
                aria-disabled={project.project.vcs !== 'git'}
                onClick={() => {
                  if (project.project.vcs === 'git') onCreateWorkspace();
                }}
              >
                <HugeiconsIcon icon={Add01Icon} className="size-3.5" />
              </Button>
            </TooltipTrigger>
            <TooltipContent side="top" sideOffset={6}>
              {project.project.vcs === 'git'
                ? t('navigation.createWorkspace')
                : t('navigation.workspaceRequiresGit')}
            </TooltipContent>
          </Tooltip>
        ) : null}
      </span>
    </div>
  );
}

/** Renders the virtualized Chat list after loading one complete Workspace projection. */
function VirtualAgentRows({
  workspace,
  navigation,
  scrollRef,
  renderAgent,
  protectedKey,
}: {
  workspace: Workspace;
  navigation: WorkspaceAgentNavigation;
  scrollRef: RefObject<HTMLDivElement | null>;
  renderAgent(
    summary: WorkspaceAgentSummary,
    compact: boolean,
    treeBranch?: AgentTreeBranch,
  ): ReactNode;
  protectedKey?: string;
}) {
  const { t } = useTranslation();
  const reducedMotion = useReducedMotion();
  const layoutAnimating = useSidebarFx((state) => state.layoutAnimating);
  const reservedSlots = useSidebarFx((state) => state.slots);
  const rows = useMemo(
    () => agentNavigationRows(navigation),
    [navigation.active, navigation.items, navigation.loaded, navigation.showAll, navigation.error],
  );
  const firstBranchKey = rows.find((row) => row.summary)?.key;
  const terminalBranchKey = rows.findLast((row) => row.summary)?.key;
  useEffect(() => {
    if (!navigation.loaded && !navigation.loading && !navigation.error)
      void agentNavigation.load(workspace.id);
  }, [workspace.id, navigation.loaded, navigation.loading, navigation.error]);
  return (
    <div className="mt-0.5 min-w-0 pb-1.5">
      <SidebarVirtualList
        rows={rows}
        empty={
          <div
            role="status"
            className="mx-4 flex min-h-8 items-center justify-center gap-2 px-3 py-2 text-center text-[calc(var(--ui-font-size)-2px)] font-normal text-muted-foreground"
          >
            {navigation.loading && <Spinner className="size-3.5 shrink-0" />}
            {navigation.loading ? t('navigation.loadingAgents') : t('navigation.noAgents')}
          </div>
        }
        scrollRef={scrollRef}
        getKey={(row) => row.key}
        estimateSize={() => 28}
        gap={NAVIGATION_ITEM_GAP}
        protectedKeys={protectedKey ? [protectedKey] : []}
        animateLayout={layoutAnimating && !reducedMotion}
        reservedSlots={reservedSlots}
        renderRow={(row) =>
          row.summary ? (
            <ul>
              {renderAgent(row.summary, false, {
                first: row.key === firstBranchKey,
                terminal: row.key === terminalBranchKey,
              })}
            </ul>
          ) : row.footer ? (
            <Button
              variant="ghost"
              size="sm"
              className="ml-4 font-normal"
              disabled={navigation.loading}
              onClick={() =>
                void (navigation.error
                  ? agentNavigation.load(workspace.id, true)
                  : agentNavigation.expandAll(workspace.id))
              }
            >
              {navigation.loading ? (
                <Spinner className="size-3.5" />
              ) : navigation.error ? (
                t('common.refresh')
              ) : (
                t('navigation.expandAllAgents')
              )}
            </Button>
          ) : (
            <div aria-hidden className="mx-4 flex h-7 items-center">
              <span className="h-2 w-20 rounded bg-muted" />
            </div>
          )
        }
      />
    </div>
  );
}

/** Resolves the stable source name shown alongside an optional Workspace display name. */
function resolveWorkspaceSourceName(workspace: Workspace, folderFallback: string): string {
  if (workspace.branch) return workspace.branch;
  return (
    workspace.path
      .replace(/[\\/]+$/, '')
      .split(/[\\/]/)
      .at(-1) || folderFallback
  );
}

/** Subscribes to one Workspace so streamed updates do not rebuild unrelated navigation. */
function WorkspaceAgentSection({
  workspace,
  project,
  workspaceExpanded,
}: {
  workspace: Workspace;
  project: ProjectWithWorkspaces['project'];
  workspaceExpanded: boolean;
}) {
  const { t, i18n } = useTranslation();
  const {
    application,
    onSelectWorkspace,
    onSelectChat,
    toggleWorkspace,
    setOpenAgentCardKey,
    openAgentCardKey,
    contextAgent,
    setContextAgent,
    busyAgent,
    runAgentAction,
    setRenameTitle,
    setRenameAgent,
    openWorkspaceRename,
    openWorkspaceRemove,
    scrollRef,
    now,
  } = useContext(AgentSidebarContext)!;
  const workspaceSession = useAppStore(
    useShallow((state) => {
      const session = state.workspaceSession;
      return session?.workspaceId === workspace.id
        ? { workspaceId: session.workspaceId, activeTabId: session.activeTabId, tabs: session.tabs }
        : undefined;
    }),
  );
  const agentCompletionReadIds = useAppStore((state) => state.agentCompletionReadIds);
  const activateTerminalPane = useAppStore((state) => state.activateTerminalPane);
  const providerEntries = useAppStore((state) => state.providerEntries);
  const {
    profileId: sshProfileId,
    status: sshStatus,
    error: sshError,
  } = useWorkspaceSshStatus(workspace);
  const providerNames = useMemo(
    () =>
      new Map(providerEntries.map((entry) => [entry.config.instanceId, entry.config.displayName])),
    [providerEntries],
  );
  const [workspaceCardOpen, setWorkspaceCardOpen] = useState(false);
  const reducedMotion = useReducedMotion();
  const navigation = useAgentNavigation(
    (state) => state.workspaces[workspace.id] ?? EMPTY_AGENT_NAVIGATION,
  );
  // Runtime keeps running and actionable Threads active even after their Tabs close.
  // Only this Workspace's departing rows re-render the section.
  const leavingAgents = useSidebarFx(
    useShallow((state) =>
      [...navigation.active, ...navigation.items]
        .map(workspaceAgentSummaryKey)
        .filter((key) => state.leaving.has(key)),
    ),
  );
  const visibleSummaries = workspaceExpanded
    ? agentNavigationVisibleSummaries(navigation)
    : [...navigation.active].sort(compareAgentChats);
  const workspaceActive =
    application?.currentView === 'workspace' && application.currentWorkspaceId === workspace.id;
  const workspaceSourceName = resolveWorkspaceSourceName(workspace, t('navigation.folder'));
  const hostLabel = useAppStore(
    (state) =>
      state.projects
        .find((project) => project.project.id === workspace.projectId)
        ?.hostBindings?.find(
          (binding) => binding.id === workspace.bindingId && binding.host.kind === 'ssh',
        )?.label,
  );
  const workspaceDisplayName = `${workspace.displayName ?? workspaceSourceName}${hostLabel ? ` · ${hostLabel}` : ''}`;
  const showWorkspaceSourceName = Boolean(
    workspace.displayName && workspace.displayName !== workspaceSourceName,
  );
  const activeSummary = workspaceActive
    ? visibleSummaries.find((summary) =>
        summary.kind === 'chat'
          ? summary.tabId !== null &&
            workspaceSession?.workspaceId === workspace.id &&
            workspaceSession.activeTabId === summary.tabId
          : isTerminalAgentActive(workspaceSession, workspace.id, summary.tabId, summary.paneId),
      )
    : undefined;
  /** Shares activation, selection and hover details across compact and full Agent entries. */
  const renderAgent = (
    summary: WorkspaceAgentSummary,
    compact: boolean,
    treeBranch?: AgentTreeBranch,
  ): ReactNode => {
    const active =
      workspaceActive &&
      (summary.kind === 'chat'
        ? summary.tabId !== null &&
          workspaceSession?.workspaceId === workspace.id &&
          workspaceSession.activeTabId === summary.tabId &&
          workspaceSession.tabs.some(
            (tab) =>
              tab.id === summary.tabId && tab.kind === 'chat' && tab.threadId === summary.threadId,
          )
        : isTerminalAgentActive(workspaceSession, workspace.id, summary.tabId, summary.paneId));
    const visibleActivity = visibleAgentActivity(summary, agentCompletionReadIds);
    const relativeTime = agentRelativeTime(summary, now, i18n.resolvedLanguage ?? i18n.language, t);
    const agentKey = workspaceAgentSummaryKey(summary);
    const providerName = summary.providerInstanceId
      ? providerNames.get(summary.providerInstanceId)
      : undefined;
    const resolvedProviderName =
      providerName ??
      (summary.providerKind
        ? providerDisplayName(summary.providerKind)
        : t('navigation.agentProviderUnknown'));
    const sourceName = t(
      summary.kind === 'chat' ? 'navigation.agentSource.chat' : 'navigation.agentSource.terminal',
    );
    const canArchive = summary.kind === 'chat' && summary.canArchive === true;
    const disabled = busyAgent !== undefined;
    // Paint one path so the translucent tree guide has neither overlapping highlights nor segmented seams.
    const treeBranchPath = treeBranch
      ? treeBranch.terminal
        ? `M 0.5 ${treeBranch.first ? -16 : -2} V 10.5 Q 0.5 14.5 4.5 14.5 H 10.5`
        : `M 0.5 ${treeBranch.first ? -16 : -2} V 28 M 0.5 10.5 Q 0.5 14.5 4.5 14.5 H 10.5`
      : undefined;
    return (
      <ContextMenu
        key={agentKey}
        onOpenChange={(open) => {
          setContextAgent(open ? agentKey : undefined);
          if (open) setOpenAgentCardKey(undefined);
        }}
      >
        <ContextMenuTrigger asChild>
          <li
            key={agentKey}
            className={cn('group/agent relative', !compact ? 'mr-1.5 ml-4' : 'shrink-0')}
            style={compact ? { zIndex: active ? 2 : 1 } : undefined}
          >
            {treeBranchPath ? (
              <svg
                aria-hidden
                className="pointer-events-none absolute top-0 left-0 z-10 h-7 w-3 overflow-visible text-sidebar-border"
              >
                <path d={treeBranchPath} fill="none" stroke="currentColor" strokeWidth="1" />
              </svg>
            ) : null}
            <HoverCard
              open={!contextAgent && openAgentCardKey === agentKey}
              onOpenChange={(open) => setOpenAgentCardKey(open ? agentKey : undefined)}
              openDelay={250}
              closeDelay={100}
            >
              <HoverCardTrigger asChild>
                {/* Keep both row actions inside one non-button trigger so moving to Archive preserves the HoverCard. */}
                <div
                  {...(!compact ? { [SIDEBAR_AGENT_VISUAL_ATTRIBUTE]: agentKey } : {})}
                  className={cn(
                    'relative',
                    !compact && leavingAgents.includes(agentKey) && 'invisible',
                  )}
                >
                  <SidebarMenuSubButton
                    asChild
                    isActive={active}
                    className={cn(
                      'translate-x-0 text-muted-foreground transition-colors duration-150 ease-out motion-reduce:transition-none hover:bg-sidebar-hover hover:text-sidebar-accent-foreground data-active:bg-sidebar-accent data-active:text-sidebar-accent-foreground data-active:hover:bg-sidebar-accent',
                      !compact
                        ? 'w-full pl-3 pr-1.5 group-hover/agent:bg-sidebar-hover group-hover/agent:text-sidebar-accent-foreground group-hover/agent:data-active:bg-sidebar-accent'
                        : 'size-6 justify-center rounded-sm bg-sidebar px-0 ring-1 ring-border',
                    )}
                  >
                    <button
                      type="button"
                      aria-label={!compact ? undefined : summary.title}
                      aria-current={active ? 'page' : undefined}
                      onClick={() => {
                        setOpenAgentCardKey(undefined);
                        if (summary.kind === 'chat') onSelectChat(workspace, summary.threadId);
                        else void activateTerminalPane(workspace.id, summary.tabId, summary.paneId);
                      }}
                    >
                      <AgentIdentityIcon
                        summary={summary}
                        providerName={resolvedProviderName}
                        sourceName={sourceName}
                      />
                      {!compact ? (
                        <>
                          <span className="min-w-0 flex-1 truncate text-left font-normal">
                            {summary.title}
                          </span>
                          <span
                            {...{ [SIDEBAR_AGENT_META_ATTRIBUTE]: '' }}
                            className={cn(
                              'flex min-w-12 shrink-0 items-center justify-end gap-2 transition-opacity duration-150 motion-reduce:transition-none',
                              canArchive &&
                                'group-hover/agent:pointer-events-none group-hover/agent:opacity-0 group-focus-within/agent:pointer-events-none group-focus-within/agent:opacity-0',
                            )}
                          >
                            {relativeTime ? (
                              <span className="text-[calc(var(--ui-font-size)-2px)] font-normal tabular-nums text-muted-foreground">
                                {relativeTime.compact}
                              </span>
                            ) : null}
                            {visibleActivity !== 'idle' ? (
                              <span className="flex size-3.5 shrink-0 items-center justify-center">
                                <AgentActivityIndicator
                                  activity={visibleActivity}
                                  showLabel={false}
                                  tooltip={false}
                                  t={t}
                                />
                              </span>
                            ) : null}
                          </span>
                        </>
                      ) : null}
                    </button>
                  </SidebarMenuSubButton>
                  {!compact && canArchive ? (
                    // Center outside the Button so its pressed translation cannot replace row alignment.
                    <span className="pointer-events-none absolute inset-y-0 right-1 flex items-center opacity-0 transition-opacity duration-150 motion-reduce:transition-none group-hover/agent:opacity-100 group-focus-within/agent:opacity-100">
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <Button
                            variant="ghost"
                            size="icon"
                            className="size-6 group-hover/agent:pointer-events-auto group-focus-within/agent:pointer-events-auto"
                            aria-label={t('navigation.archiveChat')}
                            disabled={disabled}
                            onClick={(event) => {
                              event.stopPropagation();
                              void runAgentAction(summary, 'archive');
                            }}
                          >
                            <HugeiconsIcon icon={Archive02Icon} className="size-3.5" aria-hidden />
                          </Button>
                        </TooltipTrigger>
                        <TooltipContent side="top" sideOffset={6}>
                          {t('navigation.archiveChat')}
                        </TooltipContent>
                      </Tooltip>
                    </span>
                  ) : null}
                </div>
              </HoverCardTrigger>
              <HoverCardContent
                side="right"
                align="center"
                sideOffset={8}
                collisionPadding={8}
                className="w-[min(20rem,var(--radix-hover-card-content-available-width))] select-text flex flex-col gap-2.5"
              >
                <div className="flex items-start gap-3">
                  <span className="min-w-0 flex-1 break-words font-normal leading-snug">
                    {summary.title}
                  </span>
                  <span className="inline-flex shrink-0 items-center gap-1 whitespace-nowrap text-[calc(var(--ui-font-size)-2px)] font-normal text-muted-foreground">
                    <HugeiconsIcon
                      icon={summary.kind === 'chat' ? Chat01Icon : ComputerTerminal01Icon}
                      className="size-3.5"
                      strokeWidth={1.75}
                      aria-hidden="true"
                    />
                    {sourceName}
                  </span>
                </div>
                <div className="flex items-center gap-2 text-muted-foreground">
                  <AgentIdentityIcon summary={summary} providerName={resolvedProviderName} />
                  <span className="min-w-0 break-words">
                    {resolvedProviderName}
                    {summary.modelId
                      ? ` · ${summary.modelId}`
                      : ` · ${t('navigation.agentModelUnknown')}`}
                  </span>
                </div>
                {visibleActivity !== 'idle' || relativeTime ? (
                  <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                    <AgentActivityIndicator
                      activity={visibleActivity}
                      tooltip={false}
                      showLabel
                      t={t}
                    />
                    {relativeTime ? (
                      <time
                        dateTime={summary.lastResponseAt!}
                        title={relativeTime.full}
                        className="ml-auto text-right text-[calc(var(--ui-font-size)-2px)] font-normal tabular-nums text-muted-foreground"
                      >
                        {relativeTime.calendar}
                      </time>
                    ) : null}
                  </div>
                ) : null}
              </HoverCardContent>
            </HoverCard>
          </li>
        </ContextMenuTrigger>
        <ContextMenuContent>
          <ContextMenuGroup>
            <ContextMenuItem
              disabled={disabled || (summary.kind === 'terminal' && !summary.sessionId)}
              onSelect={() => {
                setRenameTitle(summary.title);
                setRenameAgent(summary);
              }}
            >
              <HugeiconsIcon icon={Edit02Icon} className="size-3.5" />
              {t('navigation.renameAgent')}
            </ContextMenuItem>
            {summary.kind === 'chat' ? (
              <ContextMenuItem
                disabled={disabled || !canArchive}
                onSelect={() => void runAgentAction(summary, 'archive')}
              >
                <HugeiconsIcon icon={Archive02Icon} className="size-3.5" />
                {t('navigation.archiveChat')}
              </ContextMenuItem>
            ) : null}
          </ContextMenuGroup>
          <ContextMenuSeparator />
          {summary.kind === 'chat' ? (
            <ContextMenuItem
              disabled={disabled}
              onSelect={() => void runAgentAction(summary, 'remove')}
            >
              <HugeiconsIcon icon={Delete02Icon} className="size-3.5" />
              {t('navigation.removeChat')}
            </ContextMenuItem>
          ) : null}
          <ContextMenuItem
            disabled={disabled || (summary.kind === 'chat' ? !summary.tabId : !summary.sessionId)}
            onSelect={() => void runAgentAction(summary, 'close')}
          >
            <HugeiconsIcon icon={Cancel01Icon} className="size-3.5" />
            {t('common.close')}
          </ContextMenuItem>
        </ContextMenuContent>
      </ContextMenu>
    );
  };
  return (
    <SidebarMenuSubItem
      key={workspace.id}
      className={cn(
        'rounded-lg border transition-colors duration-150 ease-out motion-reduce:transition-none',
        workspaceActive
          ? 'border-dashed border-sidebar-border bg-sidebar-accent/30'
          : 'border-transparent',
      )}
    >
      <ContextMenu
        onOpenChange={(open) => {
          if (open) setWorkspaceCardOpen(false);
        }}
      >
        <ContextMenuTrigger asChild>
          <div>
            <HoverCard
              open={!contextAgent && workspaceCardOpen}
              onOpenChange={(open) => {
                setWorkspaceCardOpen(open);
                if (open) setOpenAgentCardKey(undefined);
              }}
              openDelay={250}
              closeDelay={100}
            >
              <HoverCardTrigger asChild>
                {/* Match Chat rows by using the complete row as both the hover target and positioning anchor. */}
                <div className="flex min-w-0 items-center rounded-lg pr-1.5 transition-colors duration-150 ease-out hover:bg-sidebar-hover motion-reduce:transition-none">
                  <SidebarMenuSubButton
                    asChild
                    isActive={workspaceActive}
                    className={cn(
                      'min-w-0 flex-1 translate-x-0 bg-transparent pl-3 pr-1.5 font-normal transition-colors duration-150 ease-out motion-reduce:transition-none hover:bg-transparent data-active:bg-transparent data-active:font-normal data-active:hover:bg-transparent',
                      workspace.availability === 'unavailable' && 'text-muted-foreground',
                    )}
                  >
                    <button
                      type="button"
                      aria-current={workspaceActive ? 'location' : undefined}
                      aria-expanded={workspaceActive ? workspaceExpanded : undefined}
                      aria-controls={
                        workspaceActive ? `workspace-content-${workspace.id}` : undefined
                      }
                      onClick={() => {
                        setWorkspaceCardOpen(false);
                        setOpenAgentCardKey(undefined);
                        if (workspaceActive) toggleWorkspace(workspace.id);
                        else onSelectWorkspace(workspace);
                      }}
                    >
                      <BadgedIcon
                        badge={sshProfileId ? 'remote' : undefined}
                        tone={sshBadgeTone(sshStatus)}
                      >
                        <HugeiconsIcon
                          icon={GitBranchIcon}
                          className="size-3.5"
                          aria-hidden="true"
                        />
                      </BadgedIcon>
                      {sshProfileId ? (
                        <span className="sr-only">{`SSH · ${t(`ssh.status.${sshStatus ?? 'disconnected'}`)}`}</span>
                      ) : null}
                      <span className="flex min-w-0 flex-1 items-center gap-1 text-left">
                        <span className="min-w-0 truncate">{workspaceDisplayName}</span>
                        {showWorkspaceSourceName ? (
                          <>
                            <span aria-hidden="true" className="shrink-0 text-muted-foreground">
                              ·
                            </span>
                            <span className="max-w-[45%] truncate text-muted-foreground">
                              {workspaceSourceName}
                            </span>
                          </>
                        ) : null}
                        {workspace.isMainWorktree ? (
                          <Badge
                            variant="outline"
                            className="h-4 px-1.5 py-0 text-[calc(var(--ui-font-size)-3px)] font-normal"
                          >
                            {t('navigation.mainWorkspace')}
                          </Badge>
                        ) : null}
                      </span>
                    </button>
                  </SidebarMenuSubButton>
                  <Button
                    variant="ghost"
                    size="icon"
                    className="size-6 shrink-0 aria-expanded:bg-transparent"
                    aria-label={t(
                      workspaceExpanded
                        ? 'navigation.collapseWorkspace'
                        : 'navigation.expandWorkspace',
                    )}
                    aria-expanded={workspaceExpanded}
                    aria-controls={`workspace-content-${workspace.id}`}
                    onClick={() => toggleWorkspace(workspace.id)}
                  >
                    <motion.span
                      initial={false}
                      animate={{ rotate: workspaceExpanded ? 90 : 0 }}
                      transition={{ duration: reducedMotion ? 0 : 0.2 }}
                      className="inline-flex"
                    >
                      <HugeiconsIcon icon={ArrowRight01Icon} className="size-3.5" aria-hidden />
                    </motion.span>
                  </Button>
                </div>
              </HoverCardTrigger>
              <HoverCardContent
                side="right"
                align="start"
                sideOffset={8}
                collisionPadding={8}
                className="flex w-[min(20rem,var(--radix-hover-card-content-available-width))] select-text flex-col gap-2.5"
              >
                <div className="flex items-start gap-2">
                  <span className="min-w-0 flex-1 break-words font-normal leading-snug">
                    {workspaceDisplayName}
                  </span>
                  {workspace.isMainWorktree ? (
                    <Badge variant="outline" className="font-normal">
                      {t('navigation.mainWorkspace')}
                    </Badge>
                  ) : null}
                </div>
                <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-1">
                  {project.vcs === 'git' ? (
                    <>
                      <dt
                        className="flex items-start text-muted-foreground"
                        title={t('navigation.branchName')}
                      >
                        <HugeiconsIcon
                          icon={GitBranchIcon}
                          className="mt-0.5 size-3.5"
                          aria-hidden="true"
                        />
                        <span className="sr-only">{t('navigation.branchName')}</span>
                      </dt>
                      <dd className="min-w-0 break-all">
                        {workspace.branch ??
                          (project.vcs === 'git' ? t('navigation.detachedHead') : '—')}
                      </dd>
                    </>
                  ) : null}
                  <dt
                    className="flex items-start text-muted-foreground"
                    title={t('navigation.workspacePath')}
                  >
                    <HugeiconsIcon
                      icon={Folder01Icon}
                      className="mt-0.5 size-3.5"
                      aria-hidden="true"
                    />
                    <span className="sr-only">{t('navigation.workspacePath')}</span>
                  </dt>
                  <dd className="min-w-0 break-all">{workspace.path}</dd>
                </dl>
                {sshProfileId ? (
                  <div className="flex flex-col gap-1 border-t pt-2.5">
                    <span
                      className={cn('font-medium', sshStatus === 'error' && 'text-destructive')}
                    >
                      SSH · {t(`ssh.status.${sshStatus ?? 'disconnected'}`)}
                    </span>
                    {sshError && sshStatus === 'error' ? (
                      <>
                        <p className="whitespace-pre-wrap break-words leading-relaxed">
                          {userErrorMessage(sshError, 'userErrors.ssh', t)}
                        </p>
                      </>
                    ) : null}
                  </div>
                ) : null}
              </HoverCardContent>
            </HoverCard>
          </div>
        </ContextMenuTrigger>
        <ContextMenuContent>
          <ContextMenuItem onSelect={() => openWorkspaceRename(workspace)}>
            <HugeiconsIcon icon={Edit02Icon} className="size-3.5" />
            {t('navigation.renameWorkspace')}
          </ContextMenuItem>
          <ContextMenuSeparator />
          <ContextMenuItem
            variant="destructive"
            disabled={workspace.isMainWorktree && !sshProfileId}
            onSelect={() => openWorkspaceRemove(workspace)}
          >
            <HugeiconsIcon icon={Delete02Icon} className="size-3.5" />
            {t(sshProfileId ? 'navigation.detachWorkspace' : 'navigation.removeWorkspace')}
          </ContextMenuItem>
        </ContextMenuContent>
      </ContextMenu>
      <SidebarDisclosure
        id={`workspace-content-${workspace.id}`}
        expanded={workspaceExpanded || visibleSummaries.length > 0}
      >
        {workspaceExpanded ? (
          <VirtualAgentRows
            workspace={workspace}
            navigation={navigation}
            scrollRef={scrollRef}
            renderAgent={renderAgent}
            protectedKey={contextAgent ?? openAgentCardKey}
          />
        ) : (
          <CollapsedAgentGroups
            summaries={visibleSummaries}
            receipts={agentCompletionReadIds}
            activeKey={activeSummary ? workspaceAgentSummaryKey(activeSummary) : undefined}
            renderAgent={renderAgent}
            t={t}
          />
        )}
      </SidebarDisclosure>
    </SidebarMenuSubItem>
  );
}

/** Renders Project, Workspace, and Agent navigation without exposing runtime details. */
export function WorkspaceSidebar({
  isMac,
  projects,
  application,
  onOpenSearch,
  onAddProject,
  onSelectWorkspace,
  onSelectChat,
  onShowStandaloneChat,
  onOpenSettings,
}: WorkspaceSidebarProps) {
  const { t, i18n } = useTranslation();
  const agentSummariesLoading = useAppStore((state) => state.workspaceAgentSummariesLoading);
  const agentSummariesError = useAppStore((state) => state.workspaceAgentSummariesError);
  const loadChatSummaries = useAppStore((state) => state.loadWorkspaceAgentSummaries);
  const [collapsedProjects, setCollapsedProjects] = useState(() =>
    readDisclosure(COLLAPSED_PROJECTS_STORAGE_KEY),
  );
  const [closingProjects, setClosingProjects] = useState<Map<string, Set<string>>>(() => new Map());
  const visibleWorkspaceIds = useRef(new Set<string>());
  const projectTimers = useRef(new Map<string, ReturnType<typeof setTimeout>>());
  const [collapsedWorkspaces, setCollapsedWorkspaces] = useState(() =>
    readDisclosure(COLLAPSED_WORKSPACES_STORAGE_KEY),
  );
  const reducedMotion = useReducedMotion();
  const manageAgent = useAppStore((state) => state.manageAgent);
  const applyProjectMutation = useAppStore((state) => state.applyProjectMutation);
  const applyProjectListMutation = useAppStore((state) => state.applyProjectListMutation);
  const [renameAgent, setRenameAgent] = useState<WorkspaceAgentSummary>();
  const [renameTitle, setRenameTitle] = useState('');
  const [agentActionError, setAgentActionError] = useState<string>();
  const [busyAgent, setBusyAgent] = useState<string>();
  const [contextAgent, setContextAgent] = useState<string>();
  const [editProject, setEditProject] = useState<ProjectWithWorkspaces>();
  const [commandProject, setCommandProject] = useState<ProjectWithWorkspaces>();
  const [commandEditor, setCommandEditor] = useState<ScriptEditorState>(null);
  const [projectName, setProjectName] = useState('');
  const [projectIconPreference, setProjectIconPreference] = useState<ProjectIconPreference>({
    kind: 'automatic',
  });
  const [automaticProjectIcons, setAutomaticProjectIcons] = useState<
    Record<string, ProjectIconImage | null>
  >({});
  const [createForProject, setCreateForProject] = useState<ProjectWithWorkspaces>();
  const [bindSshProject, setBindSshProject] = useState<ProjectWithWorkspaces>();
  const [createBindingId, setCreateBindingId] = useState<ProjectHostBindingId>();
  const [createOptions, setCreateOptions] = useState<WorkspaceCreateOptions>();
  const [references, setReferences] = useState<WorkspaceCreateReference[]>([]);
  const [referenceCursor, setReferenceCursor] = useState<string | null>(null);
  const [referencesLoading, setReferencesLoading] = useState(false);
  const [selectedReference, setSelectedReference] = useState<WorkspaceCreateReference>();
  const [workspaceName, setWorkspaceName] = useState('');
  const [baseRef, setBaseRef] = useState('');
  const [branchName, setBranchName] = useState('');
  const [referenceSearch, setReferenceSearch] = useState('');
  const [reuseExistingBranch, setReuseExistingBranch] = useState(false);
  const [renameWorkspace, setRenameWorkspace] = useState<Workspace>();
  const [renameWorkspaceName, setRenameWorkspaceName] = useState('');
  const [removeProjectState, setRemoveProjectState] = useState<{
    project: ProjectWithWorkspaces;
    inspection?: ProjectRemoveInspection;
  }>();
  const [removeWorkspaceState, setRemoveWorkspaceState] = useState<{
    workspace: Workspace;
    inspection?: WorkspaceRemoveInspection;
  }>();
  const [deleteBranch, setDeleteBranch] = useState(false);
  const [managementBusy, setManagementBusy] = useState(false);
  const [managementError, setManagementError] = useState<string>();
  const workspaceCreateReceipt = useRef<{ signature: string; id: string } | undefined>(undefined);
  const workspaceCreateRequest = useRef(0);
  const referenceSearchRequest = useRef(0);
  const projectRemovalRequest = useRef(0);
  const workspaceRemovalRequest = useRef(0);
  useEffect(() => {
    let active = true;
    const available = projects.filter(
      ({ project }) => project.automaticIcon && !(project.id in automaticProjectIcons),
    );
    if (available.length === 0)
      return () => {
        active = false;
      };
    void Promise.all(
      available.map(
        async ({ project }) =>
          [project.id, await window.hearth.readProjectIcon(project.id).catch(() => null)] as const,
      ),
    ).then((entries) => {
      if (!active) return;
      setAutomaticProjectIcons((current) => ({ ...current, ...Object.fromEntries(entries) }));
    });
    return () => {
      active = false;
    };
  }, [automaticProjectIcons, projects]);
  /** Keeps rename errors in the dialog and reports other action failures through Sonner. */
  const runAgentAction = async (
    summary: WorkspaceAgentSummary,
    action: 'rename' | 'archive' | 'remove' | 'close',
    title?: string,
  ): Promise<void> => {
    setOpenAgentCardKey(undefined);
    setAgentActionError(undefined);
    setBusyAgent(workspaceAgentSummaryKey(summary));
    try {
      await runAgentDeparture(summary, action, () => manageAgent(summary, action, title));
      if (action === 'rename') setRenameAgent(undefined);
    } catch (error) {
      const message = userErrorMessage(error, 'userErrors.project');
      if (action === 'rename') setAgentActionError(message);
      else toast.error(message);
    } finally {
      setBusyAgent(undefined);
    }
  };
  const [openAgentCardKey, setOpenAgentCardKey] = useState<string>();
  const now = useSidebarNow();
  const [scrollElement, setScrollElement] = useState<HTMLDivElement | null>(null);
  const scrollRef = useMemo(() => ({ current: scrollElement }), [scrollElement]);

  /** Replaces one Project projection after a Runtime mutation. */
  const replaceProject = (project: ProjectWithWorkspaces): void => {
    applyProjectMutation(project);
  };

  /** Chooses a stable navigation target after a Project or Workspace disappears from application state. */
  const activateRemovalFallback = async (
    nextProjects: ProjectWithWorkspaces[],
    affectedProjectId: ProjectWithWorkspaces['project']['id'],
    removedWorkspaceId?: Workspace['id'],
    force = false,
  ): Promise<void> => {
    applyProjectListMutation(nextProjects, affectedProjectId);
    if (!force && (!removedWorkspaceId || application?.currentWorkspaceId !== removedWorkspaceId))
      return;
    const preferredProject = nextProjects.find(
      ({ project }) => project.id === application?.currentProjectId,
    );
    const fallback =
      preferredProject?.workspaces.find(
        ({ isMainWorktree, availability }) => isMainWorktree && availability === 'available',
      ) ??
      preferredProject?.workspaces.find(({ availability }) => availability === 'available') ??
      nextProjects
        .flatMap(({ workspaces }) => workspaces)
        .find(({ availability }) => availability === 'available');
    if (fallback) onSelectWorkspace(fallback);
    else onShowStandaloneChat();
  };

  /** Allows prompts for the explicitly chosen creation host, independently of the selected Workspace. */
  const withCreationAuthentication = <T,>(
    project: ProjectWithWorkspaces,
    bindingId: ProjectHostBindingId | undefined,
    operation: () => Promise<T>,
  ): Promise<T> => {
    const binding = project.hostBindings?.find((entry) => entry.id === bindingId);
    return withSshAuthentication(
      binding?.host.kind === 'ssh' ? binding.host.connectionProfileId : [],
      operation,
    );
  };

  /** Opens Workspace creation with freshly fetched Git references. */
  const openWorkspaceCreate = async (
    project: ProjectWithWorkspaces,
    bindingId?: ProjectHostBindingId,
  ): Promise<void> => {
    if (
      !bindingId &&
      project.hostBindings?.length &&
      !project.hostBindings.some((binding) => binding.host.kind === 'local')
    )
      bindingId = project.hostBindings[0]?.id;
    const request = ++workspaceCreateRequest.current;
    setCreateForProject(project);
    setCreateBindingId(bindingId);
    setCreateOptions(undefined);
    setReferences([]);
    setReferenceCursor(null);
    setSelectedReference(undefined);
    setWorkspaceName('');
    setBranchName('');
    setReferenceSearch('');
    setReuseExistingBranch(false);
    setManagementError(undefined);
    try {
      const options = await withCreationAuthentication(project, bindingId, () =>
        window.hearth.getWorkspaceCreateOptions(project.project.id, bindingId),
      );
      if (request !== workspaceCreateRequest.current) return;
      setCreateOptions(options);
      setBaseRef(options.defaultBaseRef ?? '');
    } catch (error) {
      if (request !== workspaceCreateRequest.current) return;
      setManagementError(userErrorMessage(error, 'userErrors.project'));
    }
  };

  /** Loads non-destructive Project removal blockers before confirmation. */
  const openProjectRemove = async (project: ProjectWithWorkspaces): Promise<void> => {
    const request = ++projectRemovalRequest.current;
    setRemoveProjectState({ project });
    setManagementError(undefined);
    try {
      const inspection = await withSshAuthentication(
        (project.hostBindings ?? []).flatMap((binding) =>
          binding.host.kind === 'ssh' ? [binding.host.connectionProfileId] : [],
        ),
        () => window.hearth.inspectProjectRemoval(project.project.id),
      );
      if (request === projectRemovalRequest.current) setRemoveProjectState({ project, inspection });
    } catch (error) {
      if (request === projectRemovalRequest.current)
        setManagementError(userErrorMessage(error, 'userErrors.project'));
    }
  };

  /** Loads Git and live Runtime blockers before Workspace removal confirmation. */
  const openWorkspaceRemove = async (workspace: Workspace): Promise<void> => {
    const request = ++workspaceRemovalRequest.current;
    setRemoveWorkspaceState({ workspace });
    setManagementError(undefined);
    try {
      const binding = projects
        .find((entry) => entry.project.id === workspace.projectId)
        ?.hostBindings?.find((entry) => entry.id === workspace.bindingId);
      const inspection =
        binding?.host.kind === 'ssh'
          ? await withSshAuthentication(binding.host.connectionProfileId, () =>
              window.hearth.inspectWorkspaceDetach(workspace.id),
            )
          : await window.hearth.inspectWorkspaceRemoval(workspace.id);
      if (request !== workspaceRemovalRequest.current) return;
      setRemoveWorkspaceState({ workspace, inspection });
      setDeleteBranch(inspection.mergeStatus === 'merged');
    } catch (error) {
      if (request === workspaceRemovalRequest.current)
        toast.error(userErrorMessage(error, 'userErrors.project'));
    }
  };

  /** Appends the next reference page only while the same Project and query remain active. */
  const loadMoreReferences = async (): Promise<void> => {
    if (!createForProject || !referenceCursor || referencesLoading) return;
    const request = ++referenceSearchRequest.current;
    setReferencesLoading(true);
    try {
      const result = await withCreationAuthentication(createForProject, createBindingId, () =>
        window.hearth.searchWorkspaceReferences({
          projectId: createForProject.project.id,
          bindingId: createBindingId,
          query: referenceSearch,
          cursor: referenceCursor,
          limit: 50,
        }),
      );
      if (request !== referenceSearchRequest.current) return;
      setReferences((current) => [...current, ...result.references]);
      setReferenceCursor(result.nextCursor);
    } catch (error) {
      if (request === referenceSearchRequest.current)
        setManagementError(userErrorMessage(error, 'userErrors.project'));
    } finally {
      if (request === referenceSearchRequest.current) setReferencesLoading(false);
    }
  };

  /** Updates one Project disclosure state and keeps it across Renderer restarts. */
  const toggleProject = (projectId: string): void => {
    setOpenAgentCardKey(undefined);
    const timer = projectTimers.current.get(projectId);
    if (timer) clearTimeout(timer);
    if (!collapsedProjects.has(projectId)) {
      const visible = new Set(visibleWorkspaceIds.current);
      setClosingProjects((current) => new Map(current).set(projectId, visible));
      projectTimers.current.set(
        projectId,
        setTimeout(() => {
          setClosingProjects((current) => {
            const next = new Map(current);
            next.delete(projectId);
            return next;
          });
          projectTimers.current.delete(projectId);
        }, 220),
      );
    } else
      setClosingProjects((current) => {
        const next = new Map(current);
        next.delete(projectId);
        return next;
      });
    setCollapsedProjects((current) => {
      const next = new Set(current);
      if (next.has(projectId)) next.delete(projectId);
      else next.add(projectId);
      writeDisclosure(COLLAPSED_PROJECTS_STORAGE_KEY, next);
      return next;
    });
  };

  /** Keeps Workspace selection independent from its persisted disclosure preference. */
  const toggleWorkspace = (workspaceId: string): void => {
    setOpenAgentCardKey(undefined);
    if (!collapsedWorkspaces.has(workspaceId))
      agentNavigation.setShowAll(workspaceId as Workspace['id'], false);
    setCollapsedWorkspaces((current) => {
      const next = new Set(current);
      if (next.has(workspaceId)) next.delete(workspaceId);
      else next.add(workspaceId);
      writeDisclosure(COLLAPSED_WORKSPACES_STORAGE_KEY, next);
      return next;
    });
  };

  useEffect(() => {
    setOpenAgentCardKey(undefined);
  }, [application?.currentView, application?.currentWorkspaceId]);
  useEffect(() => {
    if (!createForProject || !createOptions) return;
    const request = ++referenceSearchRequest.current;
    const projectId = createForProject.project.id;
    setReferencesLoading(true);
    setReferences([]);
    setReferenceCursor(null);
    const timer = window.setTimeout(() => {
      void withCreationAuthentication(createForProject, createBindingId, () =>
        window.hearth.searchWorkspaceReferences({
          projectId,
          bindingId: createBindingId,
          query: referenceSearch,
          cursor: null,
          limit: 50,
        }),
      )
        .then((result) => {
          if (request !== referenceSearchRequest.current) return;
          setReferences(result.references);
          setReferenceCursor(result.nextCursor);
        })
        .catch((error) => {
          if (request === referenceSearchRequest.current)
            setManagementError(userErrorMessage(error, 'userErrors.project'));
        })
        .finally(() => {
          if (request === referenceSearchRequest.current) setReferencesLoading(false);
        });
    }, 180);
    return () => {
      window.clearTimeout(timer);
      referenceSearchRequest.current += 1;
    };
  }, [createForProject, createOptions, referenceSearch, createBindingId]);
  useEffect(
    () => () => {
      workspaceCreateRequest.current += 1;
      referenceSearchRequest.current += 1;
      projectRemovalRequest.current += 1;
      workspaceRemovalRequest.current += 1;
      for (const timer of projectTimers.current.values()) clearTimeout(timer);
    },
    [],
  );

  const projectRows = useMemo(
    () =>
      projects.flatMap(({ project, workspaces }) => {
        const expanded = !collapsedProjects.has(project.id);
        return [
          { key: project.id, project, expanded, workspace: undefined as Workspace | undefined },
          ...workspaces
            .filter((workspace) => expanded || closingProjects.get(project.id)?.has(workspace.id))
            .map((workspace) => ({ key: workspace.id, project, expanded, workspace })),
        ];
      }),
    [projects, collapsedProjects, closingProjects],
  );
  const navigateWorkspaceShortcut = (
    id: 'workspace.previous' | 'workspace.next' | 'workspace.index',
    key: string,
    code?: string,
  ) => {
    const entries = projectRows.flatMap((row) => (row.workspace ? [row.workspace] : []));
    const current = entries.findIndex(
      (workspace) => workspace.id === useAppStore.getState().application?.currentWorkspaceId,
    );
    const index =
      id === 'workspace.index'
        ? shortcutIndex({ key, code })
        : (current + (id === 'workspace.next' ? 1 : -1) + entries.length) % entries.length;
    if (entries[index]) void onSelectWorkspace(entries[index]);
    return true;
  };
  useShortcutHandler('workspace.previous', (_context, event) =>
    navigateWorkspaceShortcut('workspace.previous', event.key, event.code),
  );
  useShortcutHandler('workspace.next', (_context, event) =>
    navigateWorkspaceShortcut('workspace.next', event.key, event.code),
  );
  useShortcutHandler('workspace.index', (_context, event) =>
    navigateWorkspaceShortcut('workspace.index', event.key, event.code),
  );
  useShortcutHandler('workspace.new', () => {
    const current = projects.find(
      (entry) => entry.project.id === useAppStore.getState().application?.currentProjectId,
    );
    if (!current || current.project.vcs !== 'git') return false;
    void openWorkspaceCreate(current);
    return true;
  });
  const remoteRemovalBinding = projects
    .find((entry) => entry.project.id === removeWorkspaceState?.workspace.projectId)
    ?.hostBindings?.find(
      (binding) =>
        binding.id === removeWorkspaceState?.workspace.bindingId && binding.host.kind === 'ssh',
    );
  const workspaceRemovalBlockers = removeWorkspaceState?.inspection?.blockers ?? [];
  const projectRemovalBlockers = removeProjectState?.inspection?.blockers ?? [];

  return (
    <AgentSidebarContext.Provider
      value={{
        application,
        onSelectWorkspace,
        onSelectChat,
        toggleWorkspace,
        setOpenAgentCardKey,
        openAgentCardKey,
        contextAgent,
        setContextAgent,
        busyAgent,
        runAgentAction,
        setRenameTitle,
        setRenameAgent,
        openWorkspaceRename: (workspace) => {
          setRenameWorkspace(workspace);
          setRenameWorkspaceName(workspace.displayName ?? workspace.branch ?? '');
          setManagementError(undefined);
        },
        openWorkspaceRemove,
        scrollRef,
        now,
      }}
    >
      <Sidebar className="workspace-sidebar-container select-none" collapsible="offcanvas">
        <SidebarHeader className="shrink-0 gap-0 p-0">
          <div className={cn('window-drag-region h-13 shrink-0', isMac && 'pl-21')} />
          <SidebarMenu className="px-2 pb-2">
            <SidebarMenuItem>
              {/* Shares the Button pill material; list rows below keep SidebarMenuButton. */}
              <Button
                variant="ghost"
                className="w-full justify-start gap-2 px-3 font-normal text-sidebar-foreground hover:text-sidebar-accent-foreground aria-expanded:text-sidebar-accent-foreground has-data-[icon=inline-start]:pl-3"
                onClick={() => {
                  setOpenAgentCardKey(undefined);
                  onOpenSearch();
                }}
              >
                <HugeiconsIcon icon={Search01Icon} data-icon="inline-start" aria-hidden="true" />
                <span className="truncate">{t('navigation.search')}</span>
                <ShortcutKbd className="ml-auto shrink-0" commandId="navigation.quickOpen" />
              </Button>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarHeader>
        <SidebarContent
          ref={setScrollElement}
          onScrollCapture={() => setOpenAgentCardKey(undefined)}
        >
          <SidebarGroup>
            <SidebarGroupLabel>{t('navigation.projects')}</SidebarGroupLabel>
            <Button
              className="absolute top-3 right-3 size-7 p-0"
              variant="ghost"
              size="sm"
              aria-label={t('navigation.addProject')}
              title={t('navigation.addProject')}
              onClick={() => {
                setOpenAgentCardKey(undefined);
                onAddProject();
              }}
            >
              <HugeiconsIcon icon={FolderAddIcon} aria-hidden="true" />
            </Button>
            <SidebarGroupContent>
              {projects.length === 0 ? (
                <p className="px-2 py-1 text-xs text-muted-foreground">
                  {t('navigation.noProjects')}
                </p>
              ) : (
                <SidebarVirtualList
                  scrollRef={scrollRef}
                  rows={projectRows}
                  getKey={(row) => row.key}
                  gap={NAVIGATION_ITEM_GAP}
                  overscan={1}
                  onRangeChange={(rows) => {
                    visibleWorkspaceIds.current = new Set(
                      rows.flatMap((row) => (row.workspace ? [row.workspace.id] : [])),
                    );
                  }}
                  protectedKeys={[
                    renameAgent?.workspaceId,
                    ...(contextAgent
                      ? useAppStore
                          .getState()
                          .workspaceAgentSummaries.filter(
                            (summary) => workspaceAgentSummaryKey(summary) === contextAgent,
                          )
                          .map((summary) => summary.workspaceId)
                      : []),
                  ].filter((id): id is Workspace['id'] => Boolean(id))}
                  estimateSize={(row) => {
                    if (!row.workspace) return 32;
                    if (!row.expanded) return 0;
                    const navigation = useAgentNavigation.getState().workspaces[row.workspace.id];
                    if (collapsedWorkspaces.has(row.workspace.id))
                      return navigation?.active.length ? 68 : 36;
                    const estimatedRows = agentNavigationEstimatedRowCount(
                      navigation ?? EMPTY_AGENT_NAVIGATION,
                    );
                    return 36 + estimatedRows * 28;
                  }}
                  renderRow={(row) =>
                    row.workspace ? (
                      <SidebarDisclosure
                        id={`project-workspace-${row.workspace.id}`}
                        expanded={row.expanded}
                      >
                        <ul className="ml-4 w-[calc(100%-1rem)] pb-2">
                          <WorkspaceAgentSection
                            workspace={row.workspace}
                            project={row.project}
                            workspaceExpanded={!collapsedWorkspaces.has(row.workspace.id)}
                          />
                        </ul>
                      </SidebarDisclosure>
                    ) : (
                      <ProjectNavigationRow
                        project={projects.find(({ project }) => project.id === row.project.id)!}
                        expanded={row.expanded}
                        automaticIcon={automaticProjectIcons[row.project.id]}
                        onToggle={() => toggleProject(row.project.id)}
                        onEdit={() => {
                          const entry = projects.find(
                            ({ project }) => project.id === row.project.id,
                          )!;
                          setEditProject(entry);
                          setProjectName(entry.project.name);
                          setProjectIconPreference(entry.project.iconPreference);
                          setManagementError(undefined);
                        }}
                        onAddCommand={() => {
                          setCommandProject(
                            projects.find(({ project }) => project.id === row.project.id)!,
                          );
                          setCommandEditor({ mode: 'create' });
                        }}
                        onRemove={() =>
                          void openProjectRemove(
                            projects.find(({ project }) => project.id === row.project.id)!,
                          )
                        }
                        onCreateWorkspace={() =>
                          void openWorkspaceCreate(
                            projects.find(({ project }) => project.id === row.project.id)!,
                          )
                        }
                        onBindSsh={() =>
                          setBindSshProject(
                            projects.find(({ project }) => project.id === row.project.id)!,
                          )
                        }
                      />
                    )
                  }
                />
              )}
              {agentSummariesError ? (
                <div className="flex items-center gap-2 px-2 py-1 text-xs text-muted-foreground">
                  <span className="min-w-0 flex-1 truncate">
                    {t('navigation.agentListUnavailable')}
                  </span>
                  <Button variant="ghost" size="xs" onClick={() => void loadChatSummaries()}>
                    {t('common.refresh')}
                  </Button>
                </div>
              ) : agentSummariesLoading ? (
                <div className="flex items-center gap-2 px-2 py-1 text-xs text-muted-foreground">
                  <Spinner className="size-3 motion-reduce:animate-none" />
                  <span>{t('navigation.loadingAgents')}</span>
                </div>
              ) : null}
            </SidebarGroupContent>
          </SidebarGroup>
          <SidebarGroup>
            <SidebarGroupLabel>{t('navigation.chats')}</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={application?.currentView === 'standalone-chat'}
                    onClick={() => {
                      setOpenAgentCardKey(undefined);
                      onShowStandaloneChat();
                    }}
                  >
                    <HugeiconsIcon icon={Chat01Icon} aria-hidden="true" />
                    <span>{t('navigation.standaloneChat')}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        </SidebarContent>
        <Dialog
          open={Boolean(renameAgent)}
          onOpenChange={(open) => {
            if (!open && !busyAgent) {
              setRenameAgent(undefined);
              setAgentActionError(undefined);
            }
          }}
        >
          <DialogContent closeLabel={t('common.close')}>
            <DialogHeader>
              <DialogTitle>{t('navigation.renameAgent')}</DialogTitle>
            </DialogHeader>
            <form
              onSubmit={(event) => {
                event.preventDefault();
                if (renameAgent && renameTitle.trim() && !busyAgent)
                  void runAgentAction(renameAgent, 'rename', renameTitle.trim());
              }}
            >
              <Input
                autoFocus
                aria-label={t('navigation.agentTitle')}
                value={renameTitle}
                maxLength={renameAgent?.kind === 'terminal' ? 80 : 160}
                onChange={(event) => setRenameTitle(event.target.value)}
              />
              {agentActionError ? (
                <p role="alert" className="mt-2 text-destructive">
                  {agentActionError}
                </p>
              ) : null}
              <DialogFooter className="mt-4">
                <Button type="submit" disabled={!renameTitle.trim() || Boolean(busyAgent)}>
                  {t('navigation.renameAgent')}
                </Button>
              </DialogFooter>
            </form>
          </DialogContent>
        </Dialog>
        <Dialog
          open={Boolean(editProject)}
          onOpenChange={(open) => {
            if (!open && !managementBusy) {
              setEditProject(undefined);
              setManagementError(undefined);
            }
          }}
        >
          <DialogContent
            onEscapeKeyDown={(event) => {
              if (document.querySelector('[data-morph-popover-portal]')) event.preventDefault();
            }}
            closeLabel={t('common.close')}
          >
            <DialogHeader>
              <DialogTitle>{t('navigation.editProject')}</DialogTitle>
            </DialogHeader>
            <form
              onSubmit={(event) => {
                event.preventDefault();
                if (!editProject || !projectName.trim() || managementBusy) return;
                setManagementBusy(true);
                setManagementError(undefined);
                void window.hearth
                  .updateProject({
                    projectId: editProject.project.id,
                    name: projectName.trim(),
                    iconPreference: projectIconPreference,
                  })
                  .then((result) => {
                    replaceProject(result);
                    setEditProject(undefined);
                  })
                  .catch((error) =>
                    setManagementError(userErrorMessage(error, 'userErrors.project')),
                  )
                  .finally(() => setManagementBusy(false));
              }}
            >
              <InputGroup>
                <InputGroupAddon align="inline-start" className="pr-0">
                  <ProjectIconPicker
                    value={projectIconPreference}
                    automatic={editProject ? automaticProjectIcons[editProject.project.id] : null}
                    onChange={setProjectIconPreference}
                  />
                </InputGroupAddon>
                <InputGroupInput
                  autoFocus
                  value={projectName}
                  maxLength={160}
                  aria-label={t('navigation.projectName')}
                  onChange={(event) => setProjectName(event.target.value)}
                />
              </InputGroup>
              {managementError ? (
                <p role="alert" className="mt-2 text-destructive">
                  {managementError}
                </p>
              ) : null}
              <DialogFooter className="mt-4">
                <Button type="submit" disabled={!projectName.trim() || managementBusy}>
                  {t('workspace.save')}
                </Button>
              </DialogFooter>
            </form>
          </DialogContent>
        </Dialog>
        {bindSshProject ? (
          <ProjectSshDialog
            project={bindSshProject}
            onClose={() => setBindSshProject(undefined)}
            onSaved={replaceProject}
          />
        ) : null}
        {commandProject ? (
          <ScriptCommandDialogs
            project={commandProject.project}
            editor={commandEditor}
            onEditorChange={(next) => {
              setCommandEditor(next);
              if (!next) setCommandProject(undefined);
            }}
            onDeletingChange={() => undefined}
          />
        ) : null}
        <Dialog
          open={Boolean(renameWorkspace)}
          onOpenChange={(open) => {
            if (!open && !managementBusy) {
              setRenameWorkspace(undefined);
              setManagementError(undefined);
            }
          }}
        >
          <DialogContent closeLabel={t('common.close')}>
            <DialogHeader>
              <DialogTitle>{t('navigation.renameWorkspace')}</DialogTitle>
            </DialogHeader>
            <form
              onSubmit={(event) => {
                event.preventDefault();
                if (!renameWorkspace || !renameWorkspaceName.trim() || managementBusy) return;
                setManagementBusy(true);
                setManagementError(undefined);
                void window.hearth
                  .updateWorkspace({
                    workspaceId: renameWorkspace.id,
                    displayName: renameWorkspaceName.trim(),
                  })
                  .then((updated) => {
                    const project = projects.find(
                      ({ project }) => project.id === updated.projectId,
                    );
                    if (project)
                      replaceProject({
                        ...project,
                        workspaces: project.workspaces.map((workspace) =>
                          workspace.id === updated.id ? updated : workspace,
                        ),
                      });
                    setRenameWorkspace(undefined);
                  })
                  .catch((error) =>
                    setManagementError(userErrorMessage(error, 'userErrors.project')),
                  )
                  .finally(() => setManagementBusy(false));
              }}
            >
              <Input
                autoFocus
                value={renameWorkspaceName}
                maxLength={160}
                aria-label={t('navigation.workspaceName')}
                onChange={(event) => setRenameWorkspaceName(event.target.value)}
              />
              {managementError ? (
                <p role="alert" className="mt-2 text-destructive">
                  {managementError}
                </p>
              ) : null}
              <DialogFooter className="mt-4">
                <Button type="submit" disabled={!renameWorkspaceName.trim() || managementBusy}>
                  {t('workspace.save')}
                </Button>
              </DialogFooter>
            </form>
          </DialogContent>
        </Dialog>
        <Dialog
          open={Boolean(createForProject)}
          onOpenChange={(open) => {
            if (!open && !managementBusy) {
              workspaceCreateRequest.current += 1;
              referenceSearchRequest.current += 1;
              setCreateForProject(undefined);
              setCreateOptions(undefined);
              setReferences([]);
              setReferenceCursor(null);
              setSelectedReference(undefined);
              setManagementError(undefined);
            }
          }}
        >
          <DialogContent className="max-w-lg" closeLabel={t('common.close')}>
            <DialogHeader>
              <DialogTitle>{t('navigation.createWorkspace')}</DialogTitle>
            </DialogHeader>
            {createForProject?.hostBindings?.some((binding) => binding.host.kind === 'ssh') ? (
              <Select
                value={createBindingId ?? 'local'}
                disabled={managementBusy}
                onValueChange={(value) => {
                  if (createForProject)
                    void openWorkspaceCreate(
                      createForProject,
                      value === 'local' ? undefined : (value as ProjectHostBindingId),
                    );
                }}
              >
                <SelectTrigger aria-label={t('ssh.executionHost')}>
                  <span className="truncate">
                    {createBindingId
                      ? (createForProject.hostBindings?.find(
                          (binding) => binding.id === createBindingId,
                        )?.label ??
                        createForProject.hostBindings?.find(
                          (binding) => binding.id === createBindingId,
                        )?.rootPath)
                      : t('ssh.local')}
                  </span>
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {createForProject.hostBindings?.some(
                      (binding) => binding.host.kind === 'local',
                    ) ? (
                      <SelectItem value="local">{t('ssh.local')}</SelectItem>
                    ) : null}
                    {createForProject.hostBindings
                      .filter((binding) => binding.host.kind === 'ssh')
                      .map((binding) => (
                        <SelectItem key={binding.id} value={binding.id}>
                          {binding.label ?? binding.rootPath}
                        </SelectItem>
                      ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            ) : null}
            {!createOptions && !managementError ? (
              <div className="flex min-h-32 items-center justify-center">
                <Spinner />
              </div>
            ) : (
              <form
                className="space-y-3"
                onSubmit={(event) => {
                  event.preventDefault();
                  if (!createForProject || !createOptions || !baseRef || managementBusy) return;
                  const signature = JSON.stringify({
                    projectId: createForProject.project.id,
                    bindingId: createBindingId,
                    workspaceName,
                    baseRef,
                    branchName,
                    reuseExistingBranch,
                  });
                  if (workspaceCreateReceipt.current?.signature !== signature)
                    workspaceCreateReceipt.current = { signature, id: crypto.randomUUID() };
                  const operationId = workspaceCreateReceipt.current.id;
                  setManagementBusy(true);
                  setManagementError(undefined);
                  void withCreationAuthentication(createForProject, createBindingId, () =>
                    window.hearth.createWorkspace({
                      operationId,
                      projectId: createForProject.project.id,
                      bindingId: createBindingId,
                      name: workspaceName.trim() || undefined,
                      baseRef,
                      branchName: branchName.trim() || undefined,
                      reuseExistingBranch,
                    }),
                  )
                    .then((result) => {
                      replaceProject(result.project);
                      workspaceCreateReceipt.current = undefined;
                      setCreateForProject(undefined);
                      if (result.warning) toast.warning(result.warning);
                      onSelectWorkspace(result.workspace);
                    })
                    .catch((error) => {
                      if (!isRemoteOperationOutcomeUnknown(error))
                        workspaceCreateReceipt.current = undefined;
                      setManagementError(userErrorMessage(error, 'userErrors.project'));
                    })
                    .finally(() => setManagementBusy(false));
                }}
              >
                <label className="grid gap-1.5">
                  <span>{t('navigation.workspaceName')}</span>
                  <Input
                    value={workspaceName}
                    maxLength={160}
                    placeholder={createOptions?.suggestedName}
                    onChange={(event) => setWorkspaceName(event.target.value)}
                  />
                </label>
                <label className="grid gap-1.5">
                  <span>{t('navigation.branchName')}</span>
                  <Input
                    value={branchName}
                    maxLength={1024}
                    placeholder={workspaceName.trim() || createOptions?.suggestedName}
                    disabled={reuseExistingBranch}
                    onChange={(event) => setBranchName(event.target.value)}
                  />
                </label>
                <label className="grid gap-1.5">
                  <span>{t('navigation.createFrom')}</span>
                  <Input
                    value={referenceSearch}
                    placeholder={t('navigation.searchReferences')}
                    onChange={(event) => setReferenceSearch(event.target.value)}
                  />
                </label>
                <div className="max-h-40 overflow-y-auto rounded-md border p-1">
                  {references.map((reference) => (
                    <button
                      key={reference.fullName}
                      type="button"
                      disabled={reference.checkedOut}
                      className={cn(
                        'flex w-full items-center justify-between gap-2 rounded px-2 py-1.5 text-left hover:bg-accent disabled:opacity-50',
                        baseRef === reference.fullName && 'bg-accent',
                      )}
                      onClick={() => {
                        setSelectedReference(reference);
                        setBaseRef(reference.fullName);
                        setReuseExistingBranch(reference.kind === 'local');
                      }}
                    >
                      <span className="truncate">{reference.name}</span>
                      <span className="text-xs text-muted-foreground">{reference.kind}</span>
                    </button>
                  ))}
                  {referenceCursor ? (
                    <Button
                      className="w-full"
                      type="button"
                      variant="ghost"
                      size="sm"
                      disabled={referencesLoading}
                      onClick={() => void loadMoreReferences()}
                    >
                      {referencesLoading
                        ? t('navigation.loadingReferences')
                        : t('navigation.loadMoreReferences')}
                    </Button>
                  ) : referencesLoading ? (
                    <div className="flex justify-center py-2">
                      <Spinner className="size-4" />
                    </div>
                  ) : references.length === 0 ? (
                    <p className="px-2 py-2 text-center text-xs text-muted-foreground">
                      {t('navigation.noReferences')}
                    </p>
                  ) : null}
                </div>
                <label className="flex items-center gap-2">
                  <Checkbox
                    checked={reuseExistingBranch}
                    disabled={
                      !selectedReference ||
                      selectedReference.fullName !== baseRef ||
                      selectedReference.kind !== 'local' ||
                      selectedReference.checkedOut
                    }
                    onCheckedChange={(checked) => setReuseExistingBranch(checked === true)}
                  />
                  <span>{t('navigation.reuseExistingBranch')}</span>
                </label>
                {createOptions?.fetchWarning ? (
                  <p className="text-muted-foreground">{createOptions.fetchWarning}</p>
                ) : null}
                {managementError ? (
                  <p role="alert" className="text-destructive">
                    {managementError}
                  </p>
                ) : null}
                <DialogFooter>
                  <Button type="submit" disabled={!createOptions || !baseRef || managementBusy}>
                    {t('navigation.createWorkspace')}
                  </Button>
                </DialogFooter>
              </form>
            )}
          </DialogContent>
        </Dialog>
        <AlertDialog
          open={Boolean(removeProjectState)}
          onOpenChange={(open) => {
            if (!open && !managementBusy) {
              projectRemovalRequest.current += 1;
              setRemoveProjectState(undefined);
              setManagementError(undefined);
            }
          }}
        >
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>{t('navigation.removeProject')}</AlertDialogTitle>
              <AlertDialogDescription>
                {t('navigation.removeProjectDescription', {
                  name: removeProjectState?.project.project.name,
                })}
              </AlertDialogDescription>
            </AlertDialogHeader>
            {projectRemovalBlockers.length ? (
              <p role="alert" className="text-destructive">
                {t('navigation.removalBlocked', { blockers: projectRemovalBlockers.join(', ') })}
              </p>
            ) : null}
            {managementError ? (
              <p role="alert" className="text-destructive">
                {managementError}
              </p>
            ) : null}
            <AlertDialogFooter>
              <AlertDialogCancel disabled={managementBusy}>{t('common.cancel')}</AlertDialogCancel>
              <AlertDialogAction
                variant="destructive"
                disabled={
                  !removeProjectState?.inspection ||
                  projectRemovalBlockers.length > 0 ||
                  managementBusy
                }
                onClick={(event) => {
                  event.preventDefault();
                  if (!removeProjectState) return;
                  const removingCurrent =
                    application?.currentProjectId === removeProjectState.project.project.id;
                  const removedProjectId = removeProjectState.project.project.id;
                  const removedWorkspaceIds = removeProjectState.project.workspaces.map(
                    ({ id }) => id,
                  );
                  setManagementBusy(true);
                  void withSshAuthentication(
                    (removeProjectState.project.hostBindings ?? []).flatMap((binding) =>
                      binding.host.kind === 'ssh' ? [binding.host.connectionProfileId] : [],
                    ),
                    () => window.hearth.removeProject(removedProjectId),
                  )
                    .then(async (next) => {
                      await activateRemovalFallback(
                        next,
                        removedProjectId,
                        removingCurrent
                          ? (application?.currentWorkspaceId ?? undefined)
                          : undefined,
                        removingCurrent,
                      );
                      releaseRemovedWorkspaceStates(removedWorkspaceIds, next);
                    })
                    .then(() => setRemoveProjectState(undefined))
                    .catch((error) =>
                      setManagementError(userErrorMessage(error, 'userErrors.project')),
                    )
                    .finally(() => setManagementBusy(false));
                }}
              >
                {t('navigation.removeProject')}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
        <AlertDialog
          open={Boolean(removeWorkspaceState)}
          onOpenChange={(open) => {
            if (!open && !managementBusy) {
              workspaceRemovalRequest.current += 1;
              setRemoveWorkspaceState(undefined);
              setManagementError(undefined);
            }
          }}
        >
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>
                {remoteRemovalBinding
                  ? t('navigation.detachWorkspaceTitle', {
                      name:
                        removeWorkspaceState?.workspace.displayName ??
                        removeWorkspaceState?.workspace.branch ??
                        t('navigation.detachWorkspace'),
                    })
                  : t('navigation.removeWorkspace')}
              </AlertDialogTitle>
              <AlertDialogDescription>
                {remoteRemovalBinding
                  ? t('navigation.detachWorkspaceDescription')
                  : removeWorkspaceState?.inspection
                    ? t('navigation.removeWorkspace')
                    : t('navigation.inspectingRemoval')}
              </AlertDialogDescription>
            </AlertDialogHeader>
            {remoteRemovalBinding ? (
              <p className="break-all text-muted-foreground">
                {remoteRemovalBinding.label} · {removeWorkspaceState?.workspace.path}
              </p>
            ) : removeWorkspaceState?.inspection ? (
              <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-sm">
                <dt className="text-muted-foreground">{t('navigation.workspacePath')}</dt>
                <dd className="truncate" title={removeWorkspaceState.inspection.path}>
                  {removeWorkspaceState.inspection.path}
                </dd>
                <dt className="text-muted-foreground">{t('navigation.branchName')}</dt>
                <dd className="truncate">{removeWorkspaceState.inspection.branch ?? '—'}</dd>
                <dt className="text-muted-foreground">{t('navigation.defaultBase')}</dt>
                <dd className="truncate">
                  {removeWorkspaceState.inspection.defaultBaseRef ?? '—'}
                </dd>
                <dt className="text-muted-foreground">{t('navigation.mergeStatus')}</dt>
                <dd>{removeWorkspaceState.inspection.mergeStatus}</dd>
              </dl>
            ) : null}
            {!remoteRemovalBinding && removeWorkspaceState?.inspection?.branch ? (
              <label className="flex items-center gap-2">
                <Checkbox
                  checked={deleteBranch}
                  onCheckedChange={(checked) => setDeleteBranch(checked === true)}
                />
                <span>{t('navigation.deleteLocalBranch')}</span>
              </label>
            ) : null}
            {!remoteRemovalBinding &&
            deleteBranch &&
            removeWorkspaceState?.inspection?.mergeStatus === 'unmerged' ? (
              <p className="text-destructive">{t('navigation.unmergedBranchWarning')}</p>
            ) : null}
            {remoteRemovalBinding && !managementBusy ? (
              <Button
                variant="outline"
                onClick={() => void openWorkspaceRemove(removeWorkspaceState!.workspace)}
              >
                {t('common.refresh')}
              </Button>
            ) : null}
            {workspaceRemovalBlockers.length ? (
              <p role="alert" className="text-destructive">
                {remoteRemovalBinding
                  ? t('navigation.detachWorkspaceBlocked')
                  : t('navigation.removalBlocked', {
                      blockers: workspaceRemovalBlockers.join(', '),
                    })}
              </p>
            ) : null}
            {managementError ? (
              <p role="alert" className="text-destructive">
                {managementError}
              </p>
            ) : null}
            <AlertDialogFooter>
              <AlertDialogCancel disabled={managementBusy}>{t('common.cancel')}</AlertDialogCancel>
              <AlertDialogAction
                variant="destructive"
                disabled={
                  !removeWorkspaceState?.inspection ||
                  workspaceRemovalBlockers.length > 0 ||
                  managementBusy
                }
                onClick={(event) => {
                  event.preventDefault();
                  if (!removeWorkspaceState) return;
                  const removedWorkspace = removeWorkspaceState.workspace;
                  setManagementBusy(true);
                  const operation =
                    remoteRemovalBinding?.host.kind === 'ssh'
                      ? withSshAuthentication(remoteRemovalBinding.host.connectionProfileId, () =>
                          window.hearth.detachWorkspace(removedWorkspace.id),
                        )
                      : window.hearth.removeWorkspace({
                          workspaceId: removedWorkspace.id,
                          deleteBranch,
                        });
                  void operation
                    .then(async (result) => {
                      await activateRemovalFallback(
                        result.projects,
                        removedWorkspace.projectId,
                        removedWorkspace.id,
                      );
                      releaseRemovedWorkspaceStates([removedWorkspace.id], result.projects);
                      if (remoteRemovalBinding)
                        toast.success(
                          t('navigation.workspaceDetached', {
                            name:
                              removedWorkspace.displayName ??
                              removedWorkspace.branch ??
                              t('navigation.detachWorkspace'),
                          }),
                        );
                      if (result.preservedBranch)
                        toast.warning(
                          t('navigation.branchPreservedWarning', {
                            branch: result.preservedBranch.branchName,
                          }),
                        );
                    })
                    .then(() => {
                      workspaceRemovalRequest.current += 1;
                      setRemoveWorkspaceState(undefined);
                    })
                    .catch((error) => {
                      if (remoteRemovalBinding)
                        toast.error(userErrorMessage(error, 'userErrors.project'));
                      else setManagementError(userErrorMessage(error, 'userErrors.project'));
                    })
                    .finally(() => setManagementBusy(false));
                }}
              >
                {t(
                  remoteRemovalBinding
                    ? 'navigation.detachWorkspace'
                    : 'navigation.removeWorkspace',
                )}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
        <SidebarFooter>
          <ProviderUpdatesNotice />
          <SidebarMenu>
            <SidebarMenuItem>
              <Button
                className="w-full justify-start font-normal hover:bg-sidebar-hover dark:hover:bg-sidebar-hover"
                variant="ghost"
                size="default"
                onClick={() => {
                  setOpenAgentCardKey(undefined);
                  onOpenSettings();
                }}
              >
                <HugeiconsIcon icon={Settings02Icon} data-icon="inline-start" aria-hidden="true" />
                <span>{t('navigation.settings')}</span>
              </Button>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarFooter>
        <SidebarFxLayer />
      </Sidebar>
    </AgentSidebarContext.Provider>
  );
}

/** Resolves the localized label shared by activity icons and assistive text. */
function agentActivityLabel(activity: AgentActivity, t: TFunction): string {
  const keys = {
    idle: 'navigation.agentActivity.idle',
    connecting: 'navigation.agentActivity.connecting',
    working: 'navigation.agentActivity.working',
    'waiting-permission': 'navigation.agentActivity.waiting-permission',
    'waiting-input': 'navigation.agentActivity.waiting-input',
    'plan-ready': 'navigation.agentActivity.plan-ready',
    done: 'navigation.agentActivity.done',
    interrupted: 'navigation.agentActivity.interrupted',
    failed: 'navigation.agentActivity.failed',
    unknown: 'navigation.agentActivity.unknown',
  } as const;
  return t(keys[activity]);
}
