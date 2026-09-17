import { ChatWriterNotice } from './chat-writer-notice';
import { isChatWriterConflict } from '@hearth/core';
import { ChatComposerTransition } from './chat-composer-transition';
import { ChatQuestionHistory } from './chat-question-history';
import { toolAwaitsApproval } from './chat-interaction-state';
import { TEXT_SHIMMER_CLASS_NAME, TEXT_SHIMMER_KEYFRAMES, textShimmerStyle } from '@hearth/ui/lib/text-shimmer';
import { useChatDisclosureIds } from './chat-disclosure';
import { useVirtualizer } from '@tanstack/react-virtual';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, ArrowDown01Icon, ArrowRight01Icon, Attachment01Icon, CancelCircleIcon, CheckmarkCircle02Icon, ComputerTerminal01Icon, Copy01Icon, Edit02Icon, EllipsisIcon, File01Icon, MinusSignIcon, PencilLineIcon, Search01Icon, ShieldCheckIcon, ShieldQuestionMarkIcon, Task01Icon, Tick02Icon, Wrench01Icon } from '@hugeicons/core-free-icons';
import type { BrowserPendingReference, ChatActivity, ChatContext, ChatMessage, ChatMessageId, ChatTab, ChatTurnFileSummary, ModelSelection, ProjectWithWorkspaces, TurnId, Workspace, WorkspaceId } from '@hearth/contracts';
import type { RuntimeMode } from '@hearth/contracts';
import { splitProposedPlan, splitStreamingProposedPlan, extractProposedPlan, getReasoningEffort, normalizeModelSelection, REASONING_EFFORT_OPTION_ID } from '@hearth/core';
import { Button } from '@hearth/ui/components/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@hearth/ui/components/dropdown-menu';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@hearth/ui/components/motion/select';
import { MorphPopover, MorphPopoverContent, MorphPopoverHighlight, MorphPopoverHighlightItem, MorphPopoverTrigger } from '@hearth/ui/components/motion/popover-morph';
import { Message, MessageBubble, MessageBubbleCollapsible, MessageBubbleContent, MessageContent, MessageFooter } from '@hearth/ui/components/agents/message';
import { ThinkingShimmer } from '@hearth/ui/components/agents/loading-states/thinking-shimmer';
import { TodoList } from '@hearth/ui/components/agents/todo-list';
import { ChatComposer as PromptInput, ChatImagePreview } from './chat-composer';
import { cn } from '@hearth/ui/lib/utils';
import 'katex/dist/katex.min.css';
import { memo, type ReactNode, useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Trans, useTranslation } from 'react-i18next';

import { ProviderModelPicker } from '../providers/provider-model-picker';
import { ProviderReasoningEffortSelect } from '../providers/provider-reasoning-effort-select';
import { selectWorkspaceBrowserReferences, useAppStore } from '../../store/app-store';
import { chatComposerLayout } from './chat-composer-layout';
import { chatPermissionOptions, normalizeChatRuntimeMode } from './chat-permissions';
import { buildChatTimeline, formatChatDuration, type ChatToolGroupSummary } from './chat-timeline';
import { ChatMarkdown } from './chat-markdown';
import { CHAT_ANCHOR_OFFSET, chatAnchorScrollTop, chatEndPadding, chatFollowOutputAfterScroll, chatShouldFollowOutput, chatShouldPinToBottom } from './chat-scroll';
import { ChatRevertButton } from './chat-revert-button';
import { ChatToolDetails, DiffStats } from './chat-tool-details';
import { ChatInteractionPanel } from './chat-interaction-panel';
import { ChatContextMeter } from './chat-context-meter';
import { ChatPlanCard } from './chat-plan-card';
import { ChatPlanActions } from './chat-plan-actions';
import { ChatTaskPlan } from './chat-task-plan';
import { resolveChatToolPresentation } from './chat-tool-presentation';
import { ChatComposerBanner } from './chat-composer-banner';
import { ChatComposerSurface } from './chat-composer-surface';
import { ChatChangedFilesCard } from './chat-changed-files-card';
import { ChatDisclosureMotion } from './chat-disclosure-motion';
import { resolveChatToolFileChanges, summarizeChatDiff } from './chat-tool-diff';
import { chatCommandActionKind, resolveChatCommandActions, type ChatCommandAction } from './chat-tool-command';
import { resolveChatFileLink } from './chat-file-links';
import { TimelineMinimap, updateTimelineMinimap } from './chat-timeline-minimap';
import { resolveInlineRanges } from './chat-composer-document';
import { FileTypeIcon } from '../../components/file-type-icon';

/** Matches the fixed height reserved by the load-earlier Timeline header. */
const CHAT_LOAD_EARLIER_HEIGHT = 40;
/** Covers the disclosure transition and the following virtual-row measurement frame. */
const CHAT_ANCHOR_RESTORE_WINDOW_MS = 320;
  /** Keeps virtual row position transitions active only while a completed Turn changes projection. */
const CHAT_TIMELINE_DISCLOSURE_MOTION_MS = 360;
/** Lets expanded Turn rows finish their exit before removing them from the virtual projection. */
const CHAT_TIMELINE_DISCLOSURE_EXIT_MS = 140;

type PlanExpandedChange = (disclosureId: string, expanded: boolean, anchor: HTMLElement) => void;

function workspaceDisplayName(workspace: Workspace): string {
  return workspace.displayName
    ?? workspace.branch
    ?? workspace.path.replace(/[\\/]+$/, '').split(/[\\/]/).at(-1)
    ?? workspace.path;
}

interface ChatWorkspaceTitleProps {
  projects: ProjectWithWorkspaces[];
  project: ProjectWithWorkspaces;
  workspace: Workspace;
  interactive: boolean;
  disabled: boolean;
  disabledReason?: string;
  onMove(workspaceId: WorkspaceId): void;
}

/** Keeps the empty-state title typographic while reusing the shared morphing popover surface. */
function ChatWorkspaceTitle({ projects, project, workspace, interactive, disabled, disabledReason, onMove }: ChatWorkspaceTitleProps) {
  const { t } = useTranslation();
  const [projectOpen, setProjectOpen] = useState(false);
  const [workspaceOpen, setWorkspaceOpen] = useState(false);
  const [pendingProjectId, setPendingProjectId] = useState<string>();
  const openingWorkspaceRef = useRef(false);
  const openFramesRef = useRef<number[]>([]);
  const availableProjects = projects.filter(({ workspaces }) => workspaces.some(({ availability }) => availability === 'available'));
  const pendingProject = projects.find(({ project: candidate }) => candidate.id === pendingProjectId) ?? project;
  const availableWorkspaces = pendingProject.workspaces.filter(({ availability }) => availability === 'available');
  const selectedWorkspaceValue = availableWorkspaces.some(({ id }) => id === workspace.id) ? workspace.id : '';

  useEffect(() => () => {
    for (const frame of openFramesRef.current) cancelAnimationFrame(frame);
    openFramesRef.current = [];
  }, []);

  const openWorkspaceAfterProject = (projectId: string) => {
    openingWorkspaceRef.current = true;
    setPendingProjectId(projectId);
    setProjectOpen(false);
    const first = requestAnimationFrame(() => {
      const second = requestAnimationFrame(() => {
        openingWorkspaceRef.current = false;
        setWorkspaceOpen(true);
      });
      openFramesRef.current.push(second);
    });
    openFramesRef.current.push(first);
  };

  const titleTriggerClass = 'pointer-events-auto min-w-0 border-b border-dotted border-muted-foreground bg-transparent p-0 font-normal tracking-inherit hover:border-foreground focus-visible:border-foreground focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring disabled:pointer-events-none';
  const titlePart = (children: ReactNode) => <span className="border-b border-dotted border-muted-foreground">{children}</span>;
  const projectPart = interactive ? (
    <MorphPopover
      className="pointer-events-auto inline-flex max-w-[min(18rem,40vw)] align-baseline"
      open={projectOpen}
      onOpenChange={(open) => {
        setProjectOpen(open);
        if (!open && !openingWorkspaceRef.current && !workspaceOpen) setPendingProjectId(undefined);
      }}
    >
      <MorphPopoverTrigger>
        <button type="button" disabled={disabled} className={titleTriggerClass} aria-label={t('chat.chooseProject')} title={disabledReason}>
          <span className="block truncate">{project.project.name}</span>
        </button>
      </MorphPopoverTrigger>
      <MorphPopoverContent side="bottom" align="start" sideOffset={8} radius={12} className="w-56 max-w-[calc(100vw-2rem)] bg-popover p-1 text-left font-normal tracking-normal text-popover-foreground">
        <MorphPopoverHighlight className="w-full">
          <div role="listbox" aria-label={t('chat.chooseProject')}>
            {availableProjects.map((entry) => {
              const selected = entry.project.id === project.project.id;
              return <MorphPopoverHighlightItem key={entry.project.id} highlighted={selected}>
                <button type="button" role="option" aria-selected={selected} className="relative z-10 flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-[length:var(--ui-font-size)] outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={() => openWorkspaceAfterProject(entry.project.id)}>
                  <span className="min-w-0 flex-1 truncate">{entry.project.name}</span>
                  <HugeiconsIcon icon={Tick02Icon} className={cn('size-4 shrink-0', !selected && 'opacity-0')} aria-hidden="true" />
                </button>
              </MorphPopoverHighlightItem>;
            })}
          </div>
        </MorphPopoverHighlight>
      </MorphPopoverContent>
    </MorphPopover>
  ) : titlePart(project.project.name);
  const workspacePart = interactive ? (
    <MorphPopover
      className="pointer-events-auto inline-flex max-w-[min(18rem,40vw)] align-baseline"
      open={workspaceOpen}
      onOpenChange={(open) => {
        setWorkspaceOpen(open);
        if (open) setPendingProjectId((current) => current ?? project.project.id);
        else setPendingProjectId(undefined);
      }}
    >
      <MorphPopoverTrigger>
        <button type="button" disabled={disabled} className={titleTriggerClass} aria-label={t('chat.chooseWorkspace')} title={disabledReason}>
          <span className="block truncate">{workspaceDisplayName(workspace)}</span>
        </button>
      </MorphPopoverTrigger>
      <MorphPopoverContent side="bottom" align="start" sideOffset={8} radius={12} className="w-56 max-w-[calc(100vw-2rem)] bg-popover p-1 text-left font-normal tracking-normal text-popover-foreground">
        <MorphPopoverHighlight className="w-full">
          <div role="listbox" aria-label={t('chat.chooseWorkspace')}>
            {availableWorkspaces.map((candidate) => {
              const selected = candidate.id === selectedWorkspaceValue;
              return <MorphPopoverHighlightItem key={candidate.id} highlighted={selected}>
                <button type="button" role="option" aria-selected={selected} className="relative z-10 flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-[length:var(--ui-font-size)] outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={() => {
                  setWorkspaceOpen(false);
                  setPendingProjectId(undefined);
                  onMove(candidate.id);
                }}>
                  <span className="min-w-0 flex-1 truncate">{workspaceDisplayName(candidate)}</span>
                  <HugeiconsIcon icon={Tick02Icon} className={cn('size-4 shrink-0', !selected && 'opacity-0')} aria-hidden="true" />
                </button>
              </MorphPopoverHighlightItem>;
            })}
          </div>
        </MorphPopoverHighlight>
      </MorphPopoverContent>
    </MorphPopover>
  ) : titlePart(workspaceDisplayName(workspace));

  return <div role="heading" aria-level={1} className="flex max-w-3xl flex-wrap items-baseline justify-center gap-x-2 text-center text-3xl font-normal tracking-tight text-foreground">
    <Trans
      i18nKey="chat.emptyTitle"
      components={{ project: projectPart, workspace: workspacePart }}
    />
  </div>;
}

/** Renders one durable Thread while keeping Workspace resources outside the Chat lifecycle. */
export function ChatView({ tab }: { tab: ChatTab }) {
  const { t } = useTranslation();
  const timelineViewportId = useId();
  const providerEntries = useAppStore((state) => state.providerEntries);
  const chatState = useAppStore((state) => state.chatThreads[tab.threadId]);
  const loadChatThread = useAppStore((state) => state.loadChatThread);
  const syncProviderHistory = useAppStore((state) => state.syncProviderHistory);
  const loadEarlierChatTurns = useAppStore((state) => state.loadEarlierChatTurns);
  const configureChatThread = useAppStore((state) => state.configureChatThread);
  const setChatDraft = useAppStore((state) => state.setChatDraft);
  const sendChatMessage = useAppStore((state) => state.sendChatMessage);
  const interruptChatThread = useAppStore((state) => state.interruptChatThread);
  const respondChatApproval = useAppStore((state) => state.respondChatApproval);
  const respondChatUserInput = useAppStore((state) => state.respondChatUserInput);
  const setChatScroll = useAppStore((state) => state.setChatScroll);
  const moveEmptyChatThread = useAppStore((state) => state.moveEmptyChatThread);
  const projects = useAppStore((state) => state.projects);
  const openFile = useAppStore((state) => state.openFile);
  const pendingBrowserReferences = useAppStore((state) =>
    selectWorkspaceBrowserReferences(state, tab.workspaceId));
  const removeBrowserReference = useAppStore((state) => state.removeBrowserReference);
  const snapshot = chatState?.snapshot;
  const showLoadEarlier = Boolean(snapshot?.page?.hasMore || snapshot?.page?.beforeActivityCursor);
  const loadEarlierOffset = showLoadEarlier ? CHAT_LOAD_EARLIER_HEIGHT : 0;
  const pendingRequests = (snapshot?.pendingInteractions ?? snapshot?.activities ?? []).filter((activity) => (activity.kind === 'approval' || activity.kind === 'user-input') && activity.status === 'pending').sort((a, b) => Number(b.kind === 'approval') - Number(a.kind === 'approval') || a.ordinal - b.ordinal);
  const pendingRequest = pendingRequests[0];
  const activePlan = snapshot?.activePlan;
  const actionablePlan = activePlan
    && !snapshot?.thread.dismissedPlanMessageIds?.includes(activePlan.id)
    && !snapshot?.thread.implementedPlans?.some((plan) => plan.messageId === activePlan.id)
    ? activePlan
    : undefined;
  const visibleActionablePlan = actionablePlan?.id === chatState?.dismissedPlanMessageId ? undefined : actionablePlan;
  const activeTurnId = snapshot?.thread.activeTurnId ?? (snapshot?.thread.latestTurn?.state === 'running' ? snapshot.thread.latestTurn.turnId : undefined);
  const activeTaskPlan = snapshot?.thread.status === 'running' ? snapshot.activities.findLast((activity) => activity.kind === 'plan' && activity.turnId === activeTurnId && Boolean(activity.steps?.length)) : undefined;
  const draft = chatState?.draft ?? '';
  const error = chatState?.error;
  const historySync = snapshot?.providerHistorySync;
  const historySyncing = chatState?.mutation === 'history-sync';
  const historyBlocked = historySyncing || historySync?.status === 'stale';
  const writerBlocked = snapshot?.thread.composerBlock === 'active-writer' || isChatWriterConflict(error);
  const submitting = chatState?.mutation === 'send';
  const moving = chatState?.mutation === 'move';
  const configurationPending = chatState?.mutation === 'configuration';
  const pendingConfigurationFields = chatState?.configurationPendingFields;
  const providerPending = pendingConfigurationFields?.includes('provider') ?? false;
  const modelPending = providerPending || (pendingConfigurationFields?.includes('model') ?? false);
  const effortPending = providerPending || modelPending || (pendingConfigurationFields?.includes('effort') ?? false);
  const interactionModePending = providerPending || (pendingConfigurationFields?.includes('interactionMode') ?? false);
  const runtimeModePending = providerPending || (pendingConfigurationFields?.includes('runtimeMode') ?? false);
  const [composerWidth, setComposerWidth] = useState<number | null>(null);
  const [composerHeight, setComposerHeight] = useState(0);
  const [expandedItems, setExpandedItems] = useChatDisclosureIds(tab.threadId);
  const expandedToolGroups = expandedItems;
  const expandedTurns = expandedItems as Set<TurnId>;
  const turnFileChanges = useMemo(() => new Map(snapshot?.turnFileChanges?.map((summary) => [summary.turnId, summary]) ?? []), [snapshot?.turnFileChanges]);
  const [showScrollToBottom, setShowScrollToBottom] = useState(false);
  const [timelineDisclosureMotion, setTimelineDisclosureMotion] = useState(false);
  const [collapsingTurns, setCollapsingTurns] = useState<Set<TurnId>>(() => new Set());
  const [endPadding, setEndPadding] = useState(CHAT_ANCHOR_OFFSET);
  const [viewportHeight, setViewportHeight] = useState(0);
  const scrollButtonTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const timelineDisclosureMotionTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const turnCollapseTimers = useRef(new Map<TurnId, ReturnType<typeof setTimeout>>());
  const positioningCleanup = useRef<(() => void) | undefined>(undefined);
  const requestedHistorySyncRef = useRef<string | null>(null);
  const retainedSendAnchor = useRef<ChatMessageId | null>(null);
  const chatViewRef = useRef<HTMLElement | null>(null);
  const composerRef = useRef<HTMLDivElement>(null);
  const viewportRef = useRef<HTMLDivElement>(null);
  const minimapThumbRef = useRef<HTMLDivElement>(null);
  const minimapTrackRef = useRef<HTMLDivElement>(null);
  const followOutputRef = useRef(useAppStore.getState().chatScrollByThread[tab.threadId]?.followOutput ?? true);
  const previousScrollTopRef = useRef(0);
  const restoredScrollRef = useRef(false);
  const historyAnchorRef = useRef<{ id: string; offset: number } | null>(null);
  const positionedSendAnchorRef = useRef<ChatMessageId | null>(null);
  const restoreFrames = useRef(new Set<number>());
  /** Tracks deferred restoration work so closing a view cannot scroll a detached conversation. */
  const queueRestoreFrame = useCallback((callback: () => void) => {
    const frame = requestAnimationFrame(() => { restoreFrames.current.delete(frame); callback(); });
    restoreFrames.current.add(frame);
  }, []);
  const onOpenChatFile = useCallback((relativePath: string, line?: number, column?: number) => {
    void openFile(relativePath, relativePath.split('/').at(-1) ?? relativePath, line ? { line, ...(column ? { column } : {}) } : undefined);
  }, [openFile]);

  useEffect(() => {
    void loadChatThread(tab.threadId);
  }, [loadChatThread, tab.threadId]);

  /** Refreshes a restored native transcript once its persisted binding becomes available. */
  useEffect(() => {
    if (!historySync || historySyncing) return;
    const requestKey = `${tab.threadId}:${historySync.status}:${historySync.synchronizedAt ?? ''}`;
    if (requestedHistorySyncRef.current === requestKey) return;
    requestedHistorySyncRef.current = requestKey;
    void syncProviderHistory(tab.threadId);
  }, [historySync, historySyncing, syncProviderHistory, tab.threadId]);

  /** Tracks Composer geometry after the asynchronous Thread snapshot mounts its surface. */
  useLayoutEffect(() => {
    const composer = composerRef.current;
    if (!composer) return;
    const measure = () => {
      setComposerWidth(composer.clientWidth);
      setComposerHeight(composer.clientHeight);
    };
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    observer.observe(composer);
    return () => observer.disconnect();
  }, [snapshot?.thread.id]);
  const rows = useMemo(() => snapshot ? buildChatTimeline(snapshot, {
    ...(chatState?.optimisticMessage ? { optimisticMessage: chatState.optimisticMessage } : {}),
    ...(chatState?.sendStartedAt ? { sendStartedAt: chatState.sendStartedAt } : {}),
    expandedTurnIds: expandedTurns,
    ...(activeTaskPlan ? { activePlanActivityId: activeTaskPlan.id } : {}),
  }) : [], [activeTaskPlan, chatState?.optimisticMessage, chatState?.sendStartedAt, expandedTurns, snapshot]);
  const revealedTurnRowIds = useMemo(() => new Set(rows.flatMap((row) => row.type === 'turn-fold' && expandedTurns.has(row.turnId)
    ? row.hidden.map(({ id }) => id)
    : [])), [expandedTurns, rows]);
  const collapsingTurnRowIds = useMemo(() => new Set(rows.flatMap((row) => row.type === 'turn-fold' && collapsingTurns.has(row.turnId)
    ? row.hidden.map(({ id }) => id)
    : [])), [collapsingTurns, rows]);
  const workspaceOwner = useMemo(() => projects.find(({ workspaces }) => workspaces.some(({ id }) => id === tab.workspaceId)), [projects, tab.workspaceId]);
  const workspace = useMemo(() => workspaceOwner?.workspaces.find(({ id }) => id === tab.workspaceId), [tab.workspaceId, workspaceOwner]);
  const workspacePath = workspace?.path;
  const virtualizer = useVirtualizer({
    useFlushSync: false,
    count: rows.length,
    getScrollElement: () => viewportRef.current,
    estimateSize: (index) => rows[index]?.type === 'message' ? 92 : 76,
    getItemKey: (index) => rows[index]?.id ?? index,
    overscan: 8,
    paddingStart: CHAT_ANCHOR_OFFSET,
    scrollPaddingStart: CHAT_ANCHOR_OFFSET,
    paddingEnd: endPadding + composerHeight,
    scrollMargin: loadEarlierOffset,
  });
  // Preserve the reading position when already-passed rows resize, including during backward scrolling.
  virtualizer.shouldAdjustScrollPositionOnItemSizeChange = (item) => item.end <= (viewportRef.current?.scrollTop ?? 0);

  /** Activates bounded position transitions while virtual rows enter, leave, or move. */
  const beginTimelineDisclosureMotion = useCallback(() => {
    clearTimeout(timelineDisclosureMotionTimer.current);
    setTimelineDisclosureMotion(true);
    timelineDisclosureMotionTimer.current = setTimeout(() => {
      timelineDisclosureMotionTimer.current = undefined;
      setTimelineDisclosureMotion(false);
    }, CHAT_TIMELINE_DISCLOSURE_MOTION_MS);
  }, []);

  /** Saves the selected Timeline anchor before one discrete disclosure projection change. */
  const setTimelineDisclosureExpanded = useCallback<PlanExpandedChange>((disclosureId, expanded, anchor) => {
    positioningCleanup.current?.();
    followOutputRef.current = false;
    const disclosureRow = rows.find((row) => row.type === 'turn-fold' && row.turnId === disclosureId);
    const turnFold = disclosureRow?.type === 'turn-fold' ? disclosureRow : undefined;
    const viewport = viewportRef.current;
    const rowId = anchor.closest<HTMLElement>('[data-chat-row]')?.dataset.chatRow;
    const index = rows.findIndex(({ id }) => id === rowId);
    const item = index >= 0 ? virtualizer.measurementsCache[index] : undefined;
    setChatScroll(tab.threadId, {
      followOutput: false,
      ...(viewport && item ? { anchorId: rowId, anchorOffset: viewport.scrollTop - item.start } : {}),
    });
    if (!turnFold) {
      setExpandedItems((current) => {
        const next = new Set(current);
        if (expanded) next.add(disclosureId); else next.delete(disclosureId);
        return next;
      });
      return;
    }
    const turnId = turnFold.turnId;
    const pendingCollapse = turnCollapseTimers.current.get(turnId);
    if (pendingCollapse) {
      clearTimeout(pendingCollapse);
      turnCollapseTimers.current.delete(turnId);
    }
    beginTimelineDisclosureMotion();
    if (expanded) {
      setCollapsingTurns((current) => {
        const next = new Set(current);
        next.delete(turnId);
        return next;
      });
      setExpandedItems((current) => new Set(current).add(turnId));
      return;
    }
    setCollapsingTurns((current) => new Set(current).add(turnId));
    const timer = setTimeout(() => {
      turnCollapseTimers.current.delete(turnId);
      setExpandedItems((current) => {
        const next = new Set(current);
        next.delete(turnId);
        return next;
      });
      setCollapsingTurns((current) => {
        const next = new Set(current);
        next.delete(turnId);
        return next;
      });
      beginTimelineDisclosureMotion();
    }, CHAT_TIMELINE_DISCLOSURE_EXIT_MS);
    turnCollapseTimers.current.set(turnId, timer);
  }, [beginTimelineDisclosureMotion, rows, setChatScroll, setExpandedItems, tab.threadId, virtualizer.measurementsCache]);

  /** Measures the actual viewport after panel resizing and Composer height changes. */
  useLayoutEffect(() => {
    const viewport = viewportRef.current;
    if (!viewport) return;
    const observer = new ResizeObserver(() => setViewportHeight(viewport.clientHeight));
    setViewportHeight(viewport.clientHeight);
    observer.observe(viewport);
    return () => observer.disconnect();
  }, [Boolean(snapshot)]);

  /** Retains the send anchor while a Turn is active and releases its synthetic space after completion. */
  useLayoutEffect(() => {
    if (chatState?.sendAnchorMessageId) retainedSendAnchor.current = chatState.sendAnchorMessageId;
    const measurements = virtualizer.measurementsCache;
    const index = rows.findIndex(({ id }) => id === `message:${retainedSendAnchor.current}`);
    const anchor = measurements[index];
    const end = measurements.at(-1)?.end ?? 0;
    const padding = anchor ? chatEndPadding(viewportHeight, anchor.start, end, Boolean(chatState?.sendAnchorMessageId)) : CHAT_ANCHOR_OFFSET;
    if (!chatState?.sendAnchorMessageId) retainedSendAnchor.current = null;
    if (padding !== endPadding) setEndPadding(padding);
  });

  /** Resets restoration before StrictMode replays layout effects or the Chat view unmounts. */
  useLayoutEffect(() => () => {
    positioningCleanup.current?.();
    clearTimeout(scrollButtonTimer.current);
    clearTimeout(timelineDisclosureMotionTimer.current);
    for (const timer of turnCollapseTimers.current.values()) clearTimeout(timer);
    turnCollapseTimers.current.clear();
    for (const frame of restoreFrames.current) cancelAnimationFrame(frame);
    restoreFrames.current.clear();
    restoredScrollRef.current = false;
  }, [tab.threadId]);

  /** Restores a semantic Timeline anchor after the virtual list has measured its rows. */
  useLayoutEffect(() => {
    if (restoredScrollRef.current || rows.length === 0 || chatState?.sendAnchorMessageId) return;
    restoredScrollRef.current = true;
    const saved = useAppStore.getState().chatScrollByThread[tab.threadId] ?? { followOutput: true };
    followOutputRef.current = saved.followOutput;
    queueRestoreFrame(() => {
      if (saved.followOutput) {
        virtualizer.scrollToIndex(rows.length - 1, { align: 'end' });
        return;
      }
      const anchorIndex = saved.anchorId ? rows.findIndex(({ id }) => id === saved.anchorId) : -1;
      if (anchorIndex < 0) {
        followOutputRef.current = true;
        setChatScroll(tab.threadId, { followOutput: true });
        virtualizer.scrollToIndex(rows.length - 1, { align: 'end' });
        return;
      }
      virtualizer.scrollToIndex(anchorIndex, { align: 'start' });
      queueRestoreFrame(() => {
        let stopped = false;
        const expiresAt = performance.now() + CHAT_ANCHOR_RESTORE_WINDOW_MS;
        /** Keeps the semantic offset stable while restored disclosures regain their measured height. */
        const settle = () => {
          if (stopped) return;
          const viewport = viewportRef.current;
          const anchor = virtualizer.measurementsCache[anchorIndex];
          if (viewport && anchor) {
            viewport.scrollTop = anchor.start + (saved.anchorOffset ?? 0);
            previousScrollTopRef.current = viewport.scrollTop;
          }
          if (performance.now() < expiresAt) queueRestoreFrame(settle);
          else stop();
        };
        const stop = () => {
          stopped = true;
          if (positioningCleanup.current === stop) positioningCleanup.current = undefined;
        };
        positioningCleanup.current?.();
        positioningCleanup.current = stop;
        settle();
      });
    });
  }, [queueRestoreFrame, rows, setChatScroll, tab.threadId, virtualizer]);

  /** Restores the first visible row after older Turn rows are prepended. */
  useLayoutEffect(() => {
    const anchor = historyAnchorRef.current;
    if (!anchor || chatState?.loading) return;
    const index = rows.findIndex(({ id }) => id === anchor.id);
    // Loading earlier history is an explicit reading action and must win over bottom following.
    followOutputRef.current = false;
    historyAnchorRef.current = null;
    if (index < 0) return;
    virtualizer.scrollToIndex(index, { align: 'start' });
    queueRestoreFrame(() => {
      const viewport = viewportRef.current;
      const item = virtualizer.getVirtualItems().find((candidate) => candidate.index === index);
      if (viewport && item) viewport.scrollTop = item.start + anchor.offset;
    });
  }, [chatState?.loading, queueRestoreFrame, rows, virtualizer]);

  /** Positions each submitted user message once and then leaves scrolling under user control. */
  useLayoutEffect(() => {
    const messageId = chatState?.sendAnchorMessageId;
    if (!messageId || positionedSendAnchorRef.current === messageId) return;
    const index = rows.findIndex(({ id }) => id === `message:${messageId}`);
    if (index < 0) return;
    const item = virtualizer.measurementsCache[index];
    if (!item || endPadding !== chatEndPadding(viewportHeight, item.start, virtualizer.measurementsCache.at(-1)?.end ?? 0)) return;
    positionedSendAnchorRef.current = messageId;
    restoredScrollRef.current = true;
    followOutputRef.current = false;
    setChatScroll(tab.threadId, { followOutput: false, anchorId: `message:${messageId}`, anchorOffset: -CHAT_ANCHOR_OFFSET });
    positioningCleanup.current?.();
    const viewport = viewportRef.current;
    if (!viewport) return;
    let frame = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const finish = (align = false) => {
      cancelAnimationFrame(frame);
      clearTimeout(timer);
      viewport.removeEventListener('scrollend', complete);
      virtualizer.scrollToOffset(viewport.scrollTop, { behavior: 'auto' });
      if (align) {
        const measured = virtualizer.measurementsCache[index];
        if (measured) virtualizer.scrollToOffset(chatAnchorScrollTop(measured.start), { behavior: 'auto' });
        setChatScroll(tab.threadId, { followOutput: false, anchorId: `message:${messageId}`, anchorOffset: -CHAT_ANCHOR_OFFSET });
      }
      positioningCleanup.current = undefined;
    };
    const complete = () => finish(true);
    positioningCleanup.current = () => finish(false);
    frame = requestAnimationFrame(() => {
      frame = requestAnimationFrame(() => {
        const measured = virtualizer.measurementsCache[index];
        if (!measured) return;
        viewport.addEventListener('scrollend', complete, { once: true });
        timer = setTimeout(complete, 750);
        virtualizer.scrollToIndex(index, { align: 'start', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
      });
    });
  }, [chatState?.sendAnchorMessageId, endPadding, rows, setChatScroll, tab.threadId, viewportHeight, virtualizer]);

  /** Updates the affordance when streamed output grows without a physical scroll event. */
  useLayoutEffect(() => {
    const viewport = viewportRef.current;
    if (!viewport) return;
    if (chatShouldPinToBottom(followOutputRef.current, historyAnchorRef.current !== null)) {
      // Dynamic Timeline measurements can change the total height after the first restoration frame.
      viewport.scrollTop = Math.max(0, viewport.scrollHeight - viewport.clientHeight);
      previousScrollTopRef.current = viewport.scrollTop;
    }
    const atBottom = chatShouldFollowOutput(viewport.scrollHeight, viewport.scrollTop, viewport.clientHeight);
    updateTimelineMinimap(viewport, minimapThumbRef.current, minimapTrackRef.current);
    if (atBottom) {
      clearTimeout(scrollButtonTimer.current);
      scrollButtonTimer.current = undefined;
      setShowScrollToBottom(false);
    } else if (!scrollButtonTimer.current && !showScrollToBottom) {
      scrollButtonTimer.current = setTimeout(() => { setShowScrollToBottom(true); scrollButtonTimer.current = undefined; }, 150);
    }
  });

  const selected: ModelSelection | null = snapshot?.thread.providerInstanceId && snapshot.thread.modelId
    ? {
        instanceId: snapshot.thread.providerInstanceId,
        model: snapshot.thread.modelId,
        ...(Object.keys(snapshot.thread.modelOptions).length > 0 ? { options: snapshot.thread.modelOptions } : {}),
      }
    : null;
  const selectedEntry = selected ? providerEntries.find((entry) => entry.config.instanceId === selected.instanceId) : undefined;
  const selectedModel = selectedEntry?.snapshot?.models.find((model) => model.id === selected?.model && model.availability !== 'unavailable');
  const effectiveSelection = selected && selectedModel ? normalizeModelSelection(selected, selectedModel) : selected;
  const reasoningEffort = getReasoningEffort(effectiveSelection);
  const providerKind = selectedEntry?.config.kind;
  const permissionOptions = providerKind ? chatPermissionOptions(providerKind) : [];
  const persistedRuntimeMode = snapshot?.thread.runtimeMode ?? 'approval-required';
  const runtimeMode = providerKind
    ? normalizeChatRuntimeMode(providerKind, persistedRuntimeMode)
    : persistedRuntimeMode;
  const locked = snapshot?.thread.configurationLocked ?? false;
  const running = (chatState?.status ?? snapshot?.thread.status) === 'running';
  const showingPlanDecision = Boolean(!error && visibleActionablePlan && !running && !pendingRequest && !writerBlocked);
  const draftHero = rows.length === 0 && !running && !pendingRequest && !writerBlocked;
  const draftDocument = chatState?.draftDocument ?? snapshot?.thread.draftDocument;
  const workspaceContextBound = Boolean(draftDocument && (
    draftDocument.contexts.length > 0
    || (draftDocument.inlineReferences?.ranges.length ?? 0) > 0
    || draftDocument.sourcePlan
    || draftDocument.nativeCommand
    || Object.keys(draftDocument.interactions ?? {}).length > 0
  ));
  const workspaceSelectionAvailable = Boolean(snapshot
    && snapshot.thread.messageCount === 0
    && !snapshot.thread.configurationLocked
    && snapshot.thread.status === 'idle'
    && !snapshot.thread.activeTurnId
    && !snapshot.thread.latestTurn
    && !snapshot.providerHistorySync
    && snapshot.messages.length === 0
    && snapshot.activities.length === 0);
  const { compactControls: compactComposer, compactModelPicker } = chatComposerLayout(composerWidth);

  /** Saves a new selection against the latest Thread revision before the first Message exists. */
  const selectModel = (selection: ModelSelection) => {
    if (!snapshot || running || modelPending || (locked && selection.instanceId !== selected?.instanceId)) return;
    const nextEntry = providerEntries.find((entry) => entry.config.instanceId === selection.instanceId);
    const nextRuntimeMode = nextEntry
      ? normalizeChatRuntimeMode(nextEntry.config.kind, snapshot.thread.runtimeMode)
      : snapshot.thread.runtimeMode;
    void configureChatThread(tab.threadId, {
      field: selection.instanceId === selected?.instanceId ? 'model' : 'provider',
      selection,
      runtimeMode: nextRuntimeMode,
    });
  };

  /** Saves one supported effort as part of the unlocked model selection. */
  const selectEffort = (selection: ModelSelection) => {
    if (!snapshot || running || effortPending) return;
    void configureChatThread(tab.threadId, { field: 'effort', selection });
  };

  /** Persists modes independently from the Provider and model lock. */
  const updateModes = (patch: { interactionMode?: 'default' | 'plan'; runtimeMode?: RuntimeMode }) => {
    if (!snapshot || !selected || running || providerPending) return;
    if (patch.interactionMode && !interactionModePending) {
      void configureChatThread(tab.threadId, { field: 'interactionMode', value: patch.interactionMode });
    }
    if (patch.runtimeMode && !runtimeModePending) {
      void configureChatThread(tab.threadId, { field: 'runtimeMode', value: patch.runtimeMode });
    }
  };

  /** Debounces durable draft writes without treating draft content as a Message. */
  const changeDraft = (value: string) => {
    setChatDraft(tab.threadId, value);
  };

  /** Adds an explicitly selected browser element to the draft and consumes its pending reference. */
  const attachBrowserReference = (reference: BrowserPendingReference) => {
    const text = reference.text ? `\nText: ${reference.text}` : '';
    const block = `Browser element:\nURL: ${reference.url}\nSelector: ${reference.selector}${text}`;
    const context = { id: crypto.randomUUID(), kind: 'browser' as const, label: reference.selector, text: block };
    setChatDraft(tab.threadId, draft ? `${draft}\n@${context.label}` : `@${context.label}`, {
      ...chatState?.draftDocument, version: 1, images: chatState?.draftDocument?.images ?? [], contexts: [...(chatState?.draftDocument?.contexts ?? []), context],
    });
    void removeBrowserReference(reference.id);
  };

  /** Flushes the draft revision before sending so Runtime can enforce optimistic concurrency. */
  const send = () => {
    void sendChatMessage(tab.threadId);
  };

  if (!snapshot) {
    return <div className="grid min-h-0 flex-1 place-items-center text-sm text-muted-foreground">{error ?? t('chat.loading')}</div>;
  }

  return (
    <section ref={chatViewRef} data-chat-thread={tab.threadId} className="relative flex min-h-0 flex-1 flex-col overflow-hidden bg-background">
      <div className="relative min-h-0 flex-1">
        <div
        ref={viewportRef}
        id={timelineViewportId}
        className="app-scrollbar h-full overflow-auto"
        style={{ overflowAnchor: 'none' }}
        onWheel={() => positioningCleanup.current?.()}
        onTouchStart={() => positioningCleanup.current?.()}
        onPointerDown={() => positioningCleanup.current?.()}
        onKeyDown={(event) => { if (['ArrowUp', 'ArrowDown', 'PageUp', 'PageDown', 'Home', 'End', ' '].includes(event.key)) positioningCleanup.current?.(); }}
        onScroll={(event) => {
          const viewport = event.currentTarget;
          updateTimelineMinimap(viewport, minimapThumbRef.current, minimapTrackRef.current);
          const followOutput = chatFollowOutputAfterScroll(
            followOutputRef.current,
            previousScrollTopRef.current,
            viewport.scrollHeight,
            viewport.scrollTop,
            viewport.clientHeight,
          );
          previousScrollTopRef.current = viewport.scrollTop;
          followOutputRef.current = followOutput;
          if (followOutput) {
            clearTimeout(scrollButtonTimer.current);
            scrollButtonTimer.current = undefined;
            setShowScrollToBottom(false);
          } else if (!scrollButtonTimer.current) {
            scrollButtonTimer.current = setTimeout(() => { setShowScrollToBottom(true); scrollButtonTimer.current = undefined; }, 150);
          }
          if (positioningCleanup.current) return;
          if (followOutput) {
            setChatScroll(tab.threadId, { followOutput: true });
            return;
          }
          const anchor = virtualizer.getVirtualItems().find(({ end }) => end >= viewport.scrollTop);
          setChatScroll(tab.threadId, {
            followOutput: false,
            ...(anchor ? { anchorId: rows[anchor.index]?.id, anchorOffset: viewport.scrollTop - anchor.start } : {}),
          });
        }}
      >
        {showLoadEarlier ? <div className="flex h-10 items-center justify-center">
          <Button type="button" variant="ghost" size="sm" disabled={chatState?.loading} onClick={() => {
            const viewport = viewportRef.current;
            const first = virtualizer.getVirtualItems().find(({ end }) => end >= (viewport?.scrollTop ?? 0));
            const row = first ? rows[first.index] : undefined;
            if (viewport && first && row) historyAnchorRef.current = { id: row.id, offset: viewport.scrollTop - first.start };
            void loadEarlierChatTurns(tab.threadId);
          }}>{t('chat.loadEarlier')}</Button>
        </div> : null}
        {rows.length === 0 ? null : (
          <div className="mx-auto w-full max-w-3xl px-5" style={{
            height: virtualizer.getTotalSize(),
            // Keep the anchor's scroll range valid during the commit that removes transient rows.
            minHeight: retainedSendAnchor.current ? `calc(100% + ${(virtualizer.measurementsCache.find((item) => item.key === `message:${retainedSendAnchor.current}`)?.start ?? 0) - CHAT_ANCHOR_OFFSET - loadEarlierOffset}px)` : undefined,
            position: 'relative',
          }}>
            {virtualizer.getVirtualItems().map((item) => {
              const row = rows[item.index];
              if (!row) return null;
              const revealedTurnRow = revealedTurnRowIds.has(row.id);
              const collapsingTurnRow = collapsingTurnRowIds.has(row.id);
              const targetY = item.start - loadEarlierOffset;
              const content = row.type === 'message'
                ? <ChatMessageRow message={row.value} terminal={row.terminal} turnFileSummary={row.terminal && row.value.turnId ? turnFileChanges.get(row.value.turnId) : undefined} latestFileTurnId={snapshot?.turnFileChanges?.at(-1)?.turnId} revertMessage={row.value.turnId ? snapshot?.messages.find((message) => message.role === 'user' && message.turnId === row.value.turnId) : undefined} workspaceId={tab.workspaceId} workspacePath={workspacePath} onOpenFile={onOpenChatFile} onPlanExpandedChange={setTimelineDisclosureExpanded} />
                : row.type === 'working'
                  ? <WorkingRow startedAt={row.startedAt} />
                  : row.type === 'thinking'
                    ? <div className="flex h-8 items-center text-sm text-muted-foreground"><ThinkingShimmer>{t('chat.thinking')}</ThinkingShimmer></div>
                    : row.type === 'turn-fold'
                      ? <TurnFoldRow durationMs={row.durationMs} expandable={row.hidden.length > 0} expanded={expandedTurns.has(row.turnId) && !collapsingTurns.has(row.turnId)} onExpandedChange={(expanded, trigger) => setTimelineDisclosureExpanded(row.turnId, expanded, trigger)} />
                      : row.type === 'tool-group'
                        ? <ToolActivityGroup activities={row.values} summary={row.summary} expanded={expandedToolGroups.has(row.id)} onExpandedChange={(expanded) => setExpandedItems((current) => {
                            const next = new Set(current);
                            if (expanded) next.add(row.id); else next.delete(row.id);
                            return next;
                          })} />
                        : <ChatActivityRow activity={row.value} workspaceId={tab.workspaceId} workspacePath={workspacePath} onOpenFile={onOpenChatFile} onPlanExpandedChange={setTimelineDisclosureExpanded} />;
              return (
                <div
                  key={row.id}
                  ref={virtualizer.measureElement}
                  data-index={item.index}
                  data-chat-row={row.id}
                  className={cn(
                    'absolute left-5 right-5',
                    row.type === 'working' || row.type === 'thinking' || row.type === 'turn-fold' || row.type === 'tool-group' ? 'pb-2' : 'pb-4',
                    timelineDisclosureMotion && 'chat-timeline-row-motion',
                  )}
                  style={{ transform: `translateY(${targetY}px)` }}
                >
                  {revealedTurnRow
                    ? <div className={cn('chat-turn-disclosure-content', collapsingTurnRow && 'is-collapsing')}>{content}</div>
                    : content}
                </div>
              );
            })}
          </div>
        )}
        </div>
        {draftHero ? <div className="pointer-events-none absolute inset-0 flex items-center justify-center px-5">
          {workspaceOwner && workspace ? <ChatWorkspaceTitle
            projects={projects}
            project={workspaceOwner}
            workspace={workspace}
            interactive={workspaceSelectionAvailable}
            disabled={Boolean(chatState?.mutation || chatState?.draftSaving || workspaceContextBound)}
            disabledReason={workspaceContextBound ? t('chat.workspaceMoveBlocked') : undefined}
            onMove={(workspaceId) => void moveEmptyChatThread(tab.threadId, workspaceId)}
          /> : null}
        </div> : null}
        {showScrollToBottom ? <Button type="button" variant="secondary" size="icon-sm" className="absolute bottom-3 left-1/2 z-10 -translate-x-1/2 rounded-full shadow-sm" aria-label={t('chat.scrollToBottom')} onClick={() => {
          positioningCleanup.current?.();
          clearTimeout(scrollButtonTimer.current);
          scrollButtonTimer.current = undefined;
          followOutputRef.current = true;
          setShowScrollToBottom(false);
          setChatScroll(tab.threadId, { followOutput: true });
          virtualizer.scrollToIndex(rows.length - 1, { align: 'end' });
        }}><HugeiconsIcon icon={ArrowDown01Icon} className="size-4" aria-hidden="true" /></Button> : null}
        {rows.length >= 24 ? <TimelineMinimap
          rows={rows}
          viewportRef={viewportRef}
          thumbRef={minimapThumbRef}
          trackRef={minimapTrackRef}
          viewportId={timelineViewportId}
          bottomInset={Math.max(96, composerHeight + 16)}
          onInteractionStart={() => positioningCleanup.current?.()}
          onSelectRow={(index) => virtualizer.scrollToIndex(index, { align: 'start', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' })}
        /> : null}
      </div>

      <div className="pointer-events-none absolute bottom-0 left-0 right-[var(--scrollbar-track-size)] z-20 bg-gradient-to-t from-background via-background/95 to-transparent px-3 pb-4 pt-10 sm:px-5">
        <div ref={composerRef} className="pointer-events-auto mx-auto w-full max-w-3xl">
          <ChatComposerSurface.Shell className={showingPlanDecision ? 'before:hidden' : undefined}>
          <ChatComposerTransition surfaceKey={`${tab.threadId}:${writerBlocked ? 'writer-blocked' : pendingRequest?.id ?? visibleActionablePlan?.id ?? 'composer'}`}>
          {writerBlocked ? <ChatWriterNotice threadId={tab.threadId} /> : null}
          {!writerBlocked && pendingRequest ? <ChatInteractionPanel key={pendingRequest.id} activity={pendingRequest} count={pendingRequests.length} busy={Boolean(chatState?.mutation)} error={error} onApproval={(requestId, decision) => void respondChatApproval(tab.threadId, requestId, decision)} onAnswer={(requestId, answers, answerDetails) => void respondChatUserInput({ threadId: tab.threadId, requestId, answers, answerDetails })} onStop={() => void interruptChatThread(tab.threadId)} /> : null}
          {!pendingRequest && !writerBlocked && (historySyncing || historySync?.status === 'stale') ? (
            <ChatComposerBanner.Root variant={historySync?.status === 'stale' ? 'error' : 'default'}>
              <ChatComposerBanner.Row>
                <ChatComposerBanner.Icon><HugeiconsIcon icon={AlertCircleIcon} /></ChatComposerBanner.Icon>
                <ChatComposerBanner.Content className={historySync?.status === 'stale' ? 'text-destructive' : undefined}>
                  <span>{historySyncing ? t('providerHistory.importing') : historySync?.error}</span>
                </ChatComposerBanner.Content>
                {historySync?.status === 'stale' ? <button type="button" className="shrink-0 rounded-md px-2 py-1 text-xs font-medium hover:bg-muted" onClick={() => void syncProviderHistory(tab.threadId)}>{t('providerHistory.retry')}</button> : null}
              </ChatComposerBanner.Row>
            </ChatComposerBanner.Root>
          ) : null}
          {error && !pendingRequest && !writerBlocked ? (
            <ChatComposerBanner.Root variant="error"><ChatComposerBanner.Row><ChatComposerBanner.Icon><HugeiconsIcon icon={AlertCircleIcon} /></ChatComposerBanner.Icon><ChatComposerBanner.Content className="text-destructive"><span>{error}</span></ChatComposerBanner.Content></ChatComposerBanner.Row></ChatComposerBanner.Root>
          ) : null}
          {!pendingRequest && !writerBlocked ? <>
          {!error && activeTaskPlan ? <ChatTaskPlan activity={activeTaskPlan} /> : null}
          {showingPlanDecision && visibleActionablePlan ? <ChatPlanActions
            threadId={tab.threadId}
            messageId={visibleActionablePlan.id}
            content={visibleActionablePlan.proposedPlan ? visibleActionablePlan.content : extractProposedPlan(visibleActionablePlan.content)!}
            modelControls={<div className="flex min-w-0 items-center gap-1">
              <ProviderModelPicker entries={providerEntries.filter((entry) => entry.config.instanceId === selected?.instanceId)} value={selected} ariaLabel={t('chat.model')} disabled={modelPending} presentation="composer" compact={compactModelPicker} collisionBoundaryRef={chatViewRef} onChange={(value) => void selectModel(value)} />
              {selectedModel && selectedModel.reasoningEfforts.length > 0 ? <ProviderReasoningEffortSelect entries={providerEntries} value={effectiveSelection} ariaLabel={t('settings.reasoningEffort')} disabled={effortPending} presentation="composer" onChange={selectEffort} /> : null}
            </div>}
            onDismiss={() => void useAppStore.getState().dismissChatPlan(tab.threadId, visibleActionablePlan.id)}
          /> : <ChatComposerSurface.Host>
          <PromptInput
            threadId={tab.threadId}
            workspaceId={tab.workspaceId}
            value={draft}
            onValueChange={changeDraft}
            onSubmit={() => send()}
            loading={running}
            onStop={() => void interruptChatThread(tab.threadId)}
            submitDisabled={!selected || submitting || moving || configurationPending || historyBlocked}
            readOnly={submitting || moving}
            placeholder={t('chat.placeholder')}
            aria-label={t('chat.placeholder')}
            submitLabel={t('chat.send')}
            stopLabel={t('chat.stop')}
            minRows={3}
            maxRows={9}
            className="rounded-[22px] border-0 bg-transparent shadow-none"
            trailingAction={snapshot.thread.usage && (!snapshot.thread.usage.modelId || snapshot.thread.usage.modelId === snapshot.thread.modelId) ? <ChatContextMeter usage={snapshot.thread.usage} /> : null}
            leadingAction={<div className="flex min-w-0 flex-1 items-center gap-1">
              {pendingBrowserReferences.length ? <DropdownMenu>
                <DropdownMenuTrigger asChild><Button variant="ghost" size="icon-sm" disabled={submitting || moving} title={t('chatComposer.addContext')} aria-label={t('chatComposer.addContext')}><HugeiconsIcon icon={Attachment01Icon} className="size-4" aria-hidden="true" /></Button></DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="w-80"><DropdownMenuLabel>{t('chatComposer.addContext')}</DropdownMenuLabel><DropdownMenuGroup>{pendingBrowserReferences.map((reference) => <DropdownMenuItem key={reference.id} onSelect={() => attachBrowserReference(reference)} className="items-start"><span className="flex min-w-0 flex-col"><span className="truncate font-mono text-xs">{reference.selector}</span><span className="truncate text-xs text-muted-foreground">{reference.url}</span></span></DropdownMenuItem>)}</DropdownMenuGroup></DropdownMenuContent>
              </DropdownMenu> : null}
              <ProviderModelPicker entries={locked ? providerEntries.filter((entry) => entry.config.instanceId === selected?.instanceId) : providerEntries} value={selected} ariaLabel={t('chat.model')} disabled={running || modelPending} presentation="composer" compact={compactModelPicker} collisionBoundaryRef={chatViewRef} onChange={(value) => void selectModel(value)} />
              {!compactComposer ? <ProviderReasoningEffortSelect entries={providerEntries} value={effectiveSelection} ariaLabel={t('settings.reasoningEffort')} disabled={running || effortPending} presentation="composer" onChange={selectEffort} /> : null}
              {!compactComposer ? <Select
                value={snapshot.thread.interactionMode}
                disabled={running || interactionModePending}
                onValueChange={(value) => {
                  void updateModes({ interactionMode: value as 'default' | 'plan' });
                }}
              >
                <SelectTrigger className="h-8 min-w-20 rounded-lg border-0 bg-transparent px-2 py-0 text-[length:var(--ui-font-size)] text-muted-foreground hover:bg-muted hover:text-foreground aria-expanded:bg-muted focus-visible:ring-2 focus-visible:ring-foreground/20 dark:bg-transparent dark:hover:bg-muted dark:aria-expanded:bg-muted [&>span:last-child_svg]:size-3.5">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className="w-32">
                  <SelectItem value="default" textValue={t('chat.buildMode')} label={<><HugeiconsIcon icon={Wrench01Icon} className="size-3.5 shrink-0" aria-hidden="true" /><span>{t('chat.buildMode')}</span></>}><HugeiconsIcon icon={Wrench01Icon} className="size-3.5 shrink-0" aria-hidden="true" /><span>{t('chat.buildMode')}</span></SelectItem>
                  <SelectItem value="plan" textValue={t('chat.planMode')} label={<><HugeiconsIcon icon={Task01Icon} className="size-3.5 shrink-0" aria-hidden="true" /><span>{t('chat.planMode')}</span></>}><HugeiconsIcon icon={Task01Icon} className="size-3.5 shrink-0" aria-hidden="true" /><span>{t('chat.planMode')}</span></SelectItem>
                </SelectContent>
              </Select> : null}
              {!compactComposer ? <Select
                value={runtimeMode}
                disabled={!providerKind || running || runtimeModePending}
                onValueChange={(value) => {
                  void updateModes({ runtimeMode: value as RuntimeMode });
                }}
                className="z-20"
              >
                <SelectTrigger
                  className={cn(
                    'h-8 w-auto max-w-48 rounded-lg border-0 bg-transparent px-2.5 py-0 text-[length:var(--ui-font-size)] shadow-none hover:bg-muted aria-expanded:bg-muted focus-visible:ring-2 focus-visible:ring-foreground/20 dark:bg-transparent dark:hover:bg-muted dark:aria-expanded:bg-muted [&>span:last-child_svg]:size-3.5',
                    runtimeMode === 'full-access' && 'text-orange-500 hover:bg-orange-500/15 hover:text-orange-500 dark:hover:bg-orange-500/15',
                  )}
                  aria-label={t('chat.runtimeMode')}
                >
                  <SelectValue placeholder={t('chat.runtimeMode')} className={runtimeMode === 'full-access' ? 'text-orange-500' : undefined} />
                </SelectTrigger>
                <SelectContent className="w-[min(360px,calc(100vw-2rem))]">
                  {permissionOptions.map((option) => {
                    const fullAccess = option.value === 'full-access';
                    const triggerLabel = option.value === 'full-access' ? t('chat.fullAccess') : t(option.labelKey);
                    return (
                      <SelectItem
                        key={option.value}
                        value={option.value}
                        textValue={t(option.labelKey)}
                        label={<><HugeiconsIcon icon={permissionIcon(option.value)} className="size-3.5 shrink-0" aria-hidden="true" /><span>{triggerLabel}</span></>}
                        className={cn(
                          'items-start px-3 py-2.5',
                          fullAccess && 'text-orange-500 focus:text-orange-500',
                        )}
                      >
                        <span className="flex min-w-0 items-start gap-2.5">
                          <HugeiconsIcon icon={permissionIcon(option.value)} className={cn('mt-0.5 size-4.5 shrink-0', fullAccess && 'text-orange-500')} aria-hidden="true" />
                          <span className="min-w-0">
                            <span className={cn('block text-[length:var(--ui-font-size)] text-foreground', fullAccess && 'text-orange-500')}>
                              {t(option.labelKey)}
                            </span>
                            <span className={cn('mt-0.5 block text-[length:var(--ui-font-size)] leading-4 text-muted-foreground', fullAccess && 'text-orange-500/80')}>
                              {t(option.descriptionKey)}
                            </span>
                          </span>
                        </span>
                      </SelectItem>
                    );
                  })}
                </SelectContent>
              </Select> : null}
              {compactComposer ? (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button variant="ghost" size="icon-sm" className="shrink-0" disabled={!providerKind || running || interactionModePending || runtimeModePending || effortPending} aria-label={t('chat.moreControls')}>
                      <HugeiconsIcon icon={EllipsisIcon} className="size-4" aria-hidden="true" />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent side="top" align="start" className="w-64">
                    {selectedModel && selectedModel.reasoningEfforts.length > 0 && reasoningEffort ? (
                      <>
                        <DropdownMenuLabel>{t('settings.reasoningEffort')}</DropdownMenuLabel>
                        <DropdownMenuRadioGroup value={reasoningEffort} onValueChange={(value) => selectEffort(normalizeModelSelection({
                          ...effectiveSelection!,
                          options: { ...(effectiveSelection?.options ?? {}), [REASONING_EFFORT_OPTION_ID]: value },
                        }, selectedModel))}>
                          {selectedModel.reasoningEfforts.map((option) => (
                            <DropdownMenuRadioItem key={option} value={option}>
                              {t(`settings.reasoningEffortLevels.${option}`, { defaultValue: option })}
                            </DropdownMenuRadioItem>
                          ))}
                        </DropdownMenuRadioGroup>
                        <DropdownMenuSeparator />
                      </>
                    ) : null}
                    <DropdownMenuLabel>{t('chat.mode')}</DropdownMenuLabel>
                    <DropdownMenuRadioGroup value={snapshot.thread.interactionMode} onValueChange={(value) => void updateModes({ interactionMode: value as 'default' | 'plan' })}>
                      <DropdownMenuRadioItem value="default"><HugeiconsIcon icon={Wrench01Icon} className="size-3.5" aria-hidden="true" />{t('chat.buildMode')}</DropdownMenuRadioItem>
                      <DropdownMenuRadioItem value="plan"><HugeiconsIcon icon={Task01Icon} className="size-3.5" aria-hidden="true" />{t('chat.planMode')}</DropdownMenuRadioItem>
                    </DropdownMenuRadioGroup>
                    <DropdownMenuSeparator />
                    <DropdownMenuLabel>{t('chat.runtimeMode')}</DropdownMenuLabel>
                    <DropdownMenuRadioGroup value={runtimeMode} onValueChange={(value) => void updateModes({ runtimeMode: value as RuntimeMode })}>
                      {permissionOptions.map((option) => (
                        <DropdownMenuRadioItem key={option.value} value={option.value} className={option.value === 'full-access' ? 'text-orange-500 focus:text-orange-500' : undefined}>
                          <HugeiconsIcon icon={permissionIcon(option.value)} className="size-3.5" aria-hidden="true" />
                          {option.value === 'full-access' ? t('chat.fullAccess') : t(option.labelKey)}
                        </DropdownMenuRadioItem>
                      ))}
                    </DropdownMenuRadioGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
              ) : null}
            </div>}
          />
          </ChatComposerSurface.Host>}
          </> : null}
          </ChatComposerTransition>
          </ChatComposerSurface.Shell>
        </div>
      </div>
    </section>
  );
}

/** Returns the semantic Hugeicon used for a runtime access level. */
function permissionIcon(mode: RuntimeMode) {
  if (mode === 'full-access') return ShieldCheckIcon;
  if (mode === 'auto-accept-edits') return Edit02Icon;
  return ShieldQuestionMarkIcon;
}

/** Displays active Turn elapsed time without causing the virtual Timeline to re-render each second. */
function WorkingRow({ startedAt }: { startedAt: string }) {
  const { t } = useTranslation();
  const textRef = useRef<HTMLSpanElement>(null);
  const label = () => t('chat.workingFor', { duration: formatChatDuration(Math.max(0, Date.now() - Date.parse(startedAt))) });
  useEffect(() => {
    const update = () => { if (textRef.current) textRef.current.textContent = label(); };
    update();
    const timer = globalThis.setInterval(update, 1_000);
    return () => globalThis.clearInterval(timer);
  }, [startedAt, t]);
  return <div className="flex h-8 items-center text-sm text-muted-foreground"><span ref={textRef} className="tabular-nums">{label()}</span></div>;
}

/** Toggles the intermediate output of one completed Turn. */
function TurnFoldRow({ durationMs, expandable, expanded, onExpandedChange }: { durationMs: number | null; expandable: boolean; expanded: boolean; onExpandedChange: (expanded: boolean, trigger: HTMLButtonElement) => void }) {
  const { t } = useTranslation();
  const label = durationMs === null ? t('chat.worked') : t('chat.workedFor', { duration: formatChatDuration(durationMs) });
  if (!expandable) return <div className="flex h-7 w-full items-center text-sm text-muted-foreground tabular-nums">{label}</div>;
  return <button type="button" className="flex h-8 w-full items-center gap-1.5 border-b border-border/60 text-left text-sm text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-expanded={expanded} onClick={(event) => onExpandedChange(!expanded, event.currentTarget)}>
    <span>{label}</span>
    <HugeiconsIcon icon={ArrowRight01Icon} className={cn('t-acc-chevron size-4', expanded && 'rotate-90')} aria-hidden="true" />
  </button>;
}

const ChatMessageRow = memo(function ChatMessageRow({ message, terminal, turnFileSummary, latestFileTurnId, revertMessage, workspaceId, workspacePath, onOpenFile, onPlanExpandedChange }: { message: ChatMessage; terminal: boolean; turnFileSummary?: ChatTurnFileSummary; latestFileTurnId?: TurnId; revertMessage?: ChatMessage; workspaceId: WorkspaceId; workspacePath?: string; onOpenFile: (relativePath: string, line?: number, column?: number) => void; onPlanExpandedChange: PlanExpandedChange }) {
  const { t, i18n } = useTranslation();
  if (message.stream === 'reasoning') {
    return <ReasoningMessage message={message} />;
  }
  const user = message.role === 'user';
  const collapsible = user && (message.content.length > 420 || message.content.split('\n').length > 6);
  const completedParts = !user && !message.proposedPlan ? splitProposedPlan(message.content) : undefined;
  const streamingParts = !user && !message.proposedPlan && message.status === 'streaming' ? splitStreamingProposedPlan(message.content) : undefined;
  const parts = completedParts ?? streamingParts;
  const plan = !user && message.proposedPlan ? message.content.trim() : parts?.plan;
  const showFooter = user || terminal && message.status === 'done' && message.content.trim().length > 0;
  const supplemental = <>
    {message.interrupted ? <p className="text-muted-foreground">{t('chatResponse.interrupted')}</p> : null}
    {!user && message.document?.images.length ? <div className="my-2 flex flex-wrap gap-2">{message.document.images.map((image) => <ChatImagePreview key={image.id} threadId={message.threadId} image={image} variant="message" />)}</div> : null}
    {!user ? message.document?.contexts.map((context) => <details key={context.id} className="my-1 text-xs"><summary className="cursor-pointer">{context.label}</summary><pre className="whitespace-pre-wrap">{context.text}</pre></details>) : null}
  </>;
  if (plan !== undefined) return <div className="group/message min-w-0 space-y-3 px-1">
    {parts?.before ? <ChatMarkdown content={parts.before} streaming={false} threadId={message.threadId} codeBlockStateKey={`${message.id}:before`} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} /> : null}
    <ChatPlanCard message={message} content={plan} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} onExpandedChange={(expanded, anchor) => onPlanExpandedChange(message.id, expanded, anchor)} />
    {parts?.after ? <ChatMarkdown content={parts.after} streaming={message.status === 'streaming'} threadId={message.threadId} codeBlockStateKey={`${message.id}:after`} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} /> : null}
    {supplemental}
    {turnFileSummary ? <ChatChangedFilesCard summary={turnFileSummary} threadId={message.threadId} revertMessage={revertMessage} defaultExpanded={turnFileSummary.turnId === latestFileTurnId} /> : null}
    {showFooter ? <MessageFooter className="opacity-100 transition-opacity duration-150 [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover/message:opacity-100 [@media(hover:hover)]:group-focus-within/message:opacity-100">
      <MessageTimestamp value={message.updatedAt} locale={i18n.resolvedLanguage} />
      <CopyMessageButton content={message.content} label={t('chat.copyMessage')} />
    </MessageFooter> : null}
  </div>;
  const body = <>{parts?.before ? <ChatMarkdown content={parts.before} streaming={false} threadId={message.threadId} codeBlockStateKey={`${message.id}:before`} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} /> : null}{plan !== undefined ? <ChatPlanCard message={message} content={plan} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} onExpandedChange={(expanded, anchor) => onPlanExpandedChange(message.id, expanded, anchor)} /> : <ChatMarkdown content={message.content} streaming={message.status === 'streaming'} threadId={message.threadId} codeBlockStateKey={`${message.id}:body`} workspaceId={workspaceId} workspacePath={workspacePath} document={user ? message.document : undefined} onOpenFile={onOpenFile} />}
    {parts?.after ? <ChatMarkdown content={parts.after} streaming={message.status === 'streaming'} threadId={message.threadId} codeBlockStateKey={`${message.id}:after`} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} /> : null}
    {supplemental}
  </>;
  return (
    <Message from={message.role} animateIn={message.status === 'pending'} className="group/message">
      <MessageContent>
        {user ? <UserMessageAttachments message={message} /> : null}
        <MessageBubble variant={user ? 'soft' : 'ghost'}>
          <MessageBubbleContent className={cn(!user && 'w-full max-w-none', message.status === 'failed' && 'text-destructive')}>
            {collapsible ? <MessageBubbleCollapsible collapsedLines={6} moreLabel={t('chat.showFullMessage')} lessLabel={t('chat.showLess')}>{body}</MessageBubbleCollapsible> : body}
          </MessageBubbleContent>
        </MessageBubble>
        {turnFileSummary ? <ChatChangedFilesCard summary={turnFileSummary} threadId={message.threadId} revertMessage={revertMessage} defaultExpanded={turnFileSummary.turnId === latestFileTurnId} /> : null}
        {showFooter ? <MessageFooter className="opacity-100 transition-opacity duration-150 [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover/message:opacity-100 [@media(hover:hover)]:group-focus-within/message:opacity-100">
          <MessageTimestamp value={user ? message.createdAt : message.updatedAt} locale={i18n.resolvedLanguage} />
          <CopyMessageButton content={message.content} label={t('chat.copyMessage')} />
          {user && message.canRevert ? <ChatRevertButton message={message} /> : null}
        </MessageFooter> : null}
      </MessageContent>
    </Message>
  );
});

/** Keeps durable attachments above the user bubble while inline references remain in the message text. */
function UserMessageAttachments({ message }: { message: ChatMessage }) {
  const document = message.document;
  if (!document) return null;
  const inlineContextIds = new Set(resolveInlineRanges(message.content, document).map(({ contextId }) => contextId));
  const attachments = document.contexts.filter(({ id }) => !inlineContextIds.has(id));
  if (!document.images.length && !attachments.length) return null;
  return <div data-slot="chat-message-attachments" className="app-scrollbar flex max-w-[82%] items-end gap-2 overflow-x-auto pb-0.5">
    {document.images.map((image) => <ChatImagePreview key={image.id} threadId={message.threadId} image={image} variant="message" />)}
    {attachments.map((context) => <UserContextAttachment key={context.id} context={context} />)}
  </div>;
}

function UserContextAttachment({ context }: { context: ChatContext }) {
  return <span className="flex h-9 max-w-72 shrink-0 items-center gap-2 rounded-lg border border-border/70 bg-muted/45 px-3 text-xs text-foreground" title={context.label}>
    {context.kind === 'file'
      ? <FileTypeIcon path={context.label} directory={context.pathKind === 'directory'} className="size-4 shrink-0" />
      : <HugeiconsIcon icon={Attachment01Icon} className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />}
    <span className="truncate">{context.label}</span>
  </span>;
}

/** Keeps completed reasoning compact while retaining its full text in an animated disclosure. */
function ReasoningMessage({ message }: { message: ChatMessage }) {
  const { t } = useTranslation();
  const [expandedItems, setExpandedItems] = useChatDisclosureIds(message.threadId);
  const disclosureId = `reasoning:${message.id}`;
  const expanded = message.status === 'streaming' || expandedItems.has(disclosureId);
  return <div className="text-muted-foreground">
    <button type="button" className="flex min-h-7 items-center gap-1.5 rounded-md py-1 pr-2 text-left hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-expanded={expanded} onClick={() => setExpandedItems((current) => {
      const next = new Set(current);
      if (expanded) next.delete(disclosureId); else next.add(disclosureId);
      return next;
    })}>
      <span>{t('chatResponse.thinking')}</span>
      <HugeiconsIcon icon={ArrowRight01Icon} className={cn('t-acc-chevron size-3.5', expanded && 'rotate-90')} aria-hidden="true" />
    </button>
    <ChatDisclosureMotion open={expanded}>
      <div className="app-scrollbar max-h-52 overflow-auto whitespace-pre-wrap py-2">{message.content}</div>
    </ChatDisclosureMotion>
  </div>;
}

/** Shows a compact timestamp with the full local date available on hover or focus. */
function MessageTimestamp({ value, locale }: { value: string; locale?: string }) {
  const date = new Date(value);
  const short = new Intl.DateTimeFormat(locale, { hour: 'numeric', minute: '2-digit' }).format(date);
  const full = new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'medium' }).format(date);
  return <Tooltip><TooltipTrigger asChild><time dateTime={value} className="tabular-nums">{short}</time></TooltipTrigger><TooltipContent side="top">{full}</TooltipContent></Tooltip>;
}

/** Copies the source message through the narrow desktop Clipboard bridge. */
function CopyMessageButton({ content, label }: { content: string; label: string }) {
  return <Tooltip><TooltipTrigger asChild><Button type="button" variant="ghost" size="icon-xs" aria-label={label} onClick={() => void window.hearth.clipboard.writeText(content)}><HugeiconsIcon icon={Copy01Icon} className="size-3.5" aria-hidden="true" /></Button></TooltipTrigger><TooltipContent side="top">{label}</TooltipContent></Tooltip>;
}

/** Shows the newest tool call by default and reveals previous calls in chronological order. */
function ToolActivityGroup({ activities, summary, expanded, onExpandedChange }: { activities: ChatActivity[]; summary: ChatToolGroupSummary; expanded: boolean; onExpandedChange: (expanded: boolean) => void }) {
  const { t, i18n } = useTranslation();
  if (activities.length === 1) return <ToolActivityRow activity={activities[0]!} />;
  const active = activities.findLast((activity) => activity.status === 'pending' || activity.status === 'running');
  if (active && !expanded) return <LiveToolGroupRow activity={active} onExpand={() => onExpandedChange(true)} />;
  const soleAction = summary.actions.length === 1 ? summary.actions[0] : undefined;
  const icon = soleAction?.action === 'read' ? File01Icon : soleAction?.action === 'edit' ? PencilLineIcon : soleAction?.action === 'run' ? ComputerTerminal01Icon : soleAction?.action === 'search' ? Search01Icon : Wrench01Icon;
  const labels = summary.actions.map(({ action, count }) => t(`chatResponse.toolSummary.${action}`, { count }));
  const label = new Intl.ListFormat(i18n.resolvedLanguage, { style: 'short', type: 'conjunction' }).format(labels);
  return <div className="space-y-0.5 text-sm">
    <button type="button" className="flex min-h-6 w-full items-center gap-1.5 rounded-md px-0.5 py-0.5 text-left text-muted-foreground transition-colors duration-150 hover:bg-muted/30 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/70" aria-expanded={expanded} aria-label={summary.failed ? `${label}, ${t('chatResponse.failed')}` : label} onClick={() => onExpandedChange(!expanded)}>
      <span className="flex size-6 shrink-0 items-center justify-center"><HugeiconsIcon icon={icon} className="size-4 text-muted-foreground/70" aria-hidden="true" /></span>
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {summary.failed ? <HugeiconsIcon icon={CancelCircleIcon} className="mr-1 size-3.5 shrink-0 text-destructive" aria-hidden="true" /> : null}
    </button>
    <ChatDisclosureMotion open={expanded} className="rounded-md pl-1 pr-0.5">
      {activities.map((activity) => <ToolActivityRow key={activity.id} activity={activity} />)}
    </ChatDisclosureMotion>
  </div>;
}

/** Keeps the currently running tool visible while using the row itself to reveal its group. */
function LiveToolGroupRow({ activity, onExpand }: { activity: ChatActivity; onExpand: () => void }) {
  const { t } = useTranslation();
  const tool = resolveChatToolPresentation(activity);
  const action = tool?.action ?? 'tool';
  const target = tool?.target ?? activity.detail;
  const icon = action === 'read' ? File01Icon : action === 'edit' ? PencilLineIcon : action === 'run' ? ComputerTerminal01Icon : action === 'search' ? Search01Icon : Wrench01Icon;
  return <button type="button" className="flex min-h-6 w-full items-center gap-1.5 rounded-md px-0.5 py-0.5 text-left hover:bg-muted/30 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-expanded="false" onClick={onExpand}>
    <span className="flex size-6 shrink-0 items-center justify-center"><HugeiconsIcon icon={icon} className="size-4 text-muted-foreground/70" aria-hidden="true" /></span>
    <span className="shrink-0 font-medium text-foreground/90">{t(`chatResponse.${action}`, { defaultValue: activity.title })}</span>
    {target ? <span className="min-w-0 flex-1 truncate font-mono code-font-size text-muted-foreground" title={target}>{target}</span> : <span className="flex-1" />}
    <span className="size-1.5 shrink-0 animate-pulse rounded-full bg-foreground/50" aria-label={t('chatResponse.running')} />
  </button>;
}

/** Renders normalized and legacy tool Activities with the same compact visual vocabulary. */
function ToolActivityRow({ activity }: { activity: ChatActivity }) {
  const { t } = useTranslation();
  const [expandedItems, setExpandedItems] = useChatDisclosureIds(activity.threadId);
  const expanded = expandedItems.has(activity.id);
  const setExpanded = (update: (value: boolean) => boolean) => setExpandedItems((items) => { const next = new Set(items); if (update(items.has(activity.id))) next.add(activity.id); else next.delete(activity.id); return next; });
  const snapshot = useAppStore((state) => state.chatThreads[activity.threadId]?.snapshot);
  const waiting = toolAwaitsApproval(activity, snapshot?.pendingInteractions ?? snapshot?.activities ?? []);
  const tool = resolveChatToolPresentation(activity);
  const commandActions = tool?.itemType === 'command' ? resolveChatCommandActions(tool) : [];
  const action = tool?.action ?? 'tool';
  const fileChanges = tool?.itemType === 'file-change' ? resolveChatToolFileChanges(activity, tool) : [];
  const fileStats = fileChanges.reduce((total, change) => {
    const stats = summarizeChatDiff(change.diff);
    return { additions: total.additions + stats.additions, deletions: total.deletions + stats.deletions };
  }, { additions: 0, deletions: 0 });
  const target = tool?.itemType === 'file-change'
    ? fileChanges.length === 1
      ? fileChanges[0]!.path.split('/').at(-1) ?? fileChanges[0]!.path
      : fileChanges.length > 1
        ? t('chatResponse.changedFileCount', { count: fileChanges.length })
        : tool.target
    : tool?.target ?? activity.detail;
  const icon = action === 'read' ? File01Icon : action === 'edit' ? PencilLineIcon : action === 'run' ? ComputerTerminal01Icon : action === 'search' ? Search01Icon : Wrench01Icon;
  const detail = [activity.detail || tool?.detail, typeof tool?.exitCode === 'number' ? `${t('chatResponse.exitCode')}: ${tool.exitCode}` : undefined, tool?.changedFiles?.join('\n')].filter(Boolean).join('\n');
  const expandable = Boolean(detail || tool?.result || tool?.input || tool?.itemType === 'image-view' || fileChanges.length > 0);
  const compactLifecycle = tool?.itemType === 'command' || tool?.itemType === 'file-change';
  const stateIcon = activity.status === 'done' && compactLifecycle
    ? undefined
    : activity.status === 'done'
    ? CheckmarkCircle02Icon
    : activity.status === 'failed'
      ? CancelCircleIcon
      : activity.status === 'resolved'
        ? MinusSignIcon
        : undefined;
  if (tool?.itemType === 'command' && commandActions.length > 0) return <CommandActivityRows activity={activity} actions={commandActions} detail={detail} expanded={expanded} onExpandedChange={() => setExpanded((value) => !value)} />;
  return <div className="min-w-0">
    <button type="button" disabled={!expandable} aria-expanded={expandable ? expanded : undefined} onClick={() => setExpanded((value) => !value)} className="flex min-h-6 w-full min-w-0 items-center gap-1.5 rounded-md px-0.5 py-0.5 text-left leading-5 enabled:hover:bg-muted/30">
      <span className="flex size-6 shrink-0 items-center justify-center"><HugeiconsIcon icon={icon} className="size-4 text-muted-foreground/70" aria-hidden="true" /></span>
      {waiting ? <style>{TEXT_SHIMMER_KEYFRAMES}</style> : null}
      <span data-approval-shimmer={waiting || undefined} className={cn('flex min-w-0 flex-1 items-center gap-2', waiting && TEXT_SHIMMER_CLASS_NAME)} style={waiting ? textShimmerStyle(1.8) : undefined}>
        <span className={cn('shrink-0 font-medium', !waiting && 'text-foreground/90')}>{tool?.itemType === 'file-change'
          ? t('chatResponse.edited')
          : tool?.itemType === 'command' && activity.status === 'done'
            ? t('chatResponse.ran')
            : t(`chatResponse.${action}`, { defaultValue: activity.title })}</span>
        {target ? <span className={cn('min-w-0 flex-1 truncate font-mono code-font-size', !waiting && 'text-muted-foreground')} title={target}>{target}</span> : <span className="flex-1" />}
        {tool?.itemType === 'file-change' ? <DiffStats additions={fileStats.additions} deletions={fileStats.deletions} /> : null}
      </span>
      {activity.status === 'running' || activity.status === 'pending' ? <span className={cn('size-1.5 shrink-0 rounded-full bg-foreground/50', !waiting && 'animate-pulse')} aria-label={t('chatResponse.running')} /> : null}
      {stateIcon ? <HugeiconsIcon icon={stateIcon} className={cn('size-4 shrink-0', activity.status === 'failed' ? 'text-destructive' : 'text-muted-foreground')} aria-label={t(`chatResponse.${activity.payload.status === 'declined' ? 'decline' : activity.status}`)} /> : null}
      {expandable ? <HugeiconsIcon icon={ArrowRight01Icon} className={cn('size-3.5 shrink-0 text-muted-foreground transition-transform', expanded && 'rotate-90')} aria-hidden="true" /> : null}
    </button>
    <ChatDisclosureMotion open={expanded}><ChatToolDetails activity={activity} detail={detail} /></ChatDisclosureMotion>
  </div>;
}

/** Renders Provider-parsed reads and searches while retaining Shell details for unknown commands. */
function CommandActivityRows({ activity, actions, detail, expanded, onExpandedChange }: { activity: ChatActivity; actions: ChatCommandAction[]; detail: string; expanded: boolean; onExpandedChange: () => void }) {
  const { t } = useTranslation();
  const thread = useAppStore((state) => state.chatThreads[activity.threadId]?.snapshot?.thread);
  const projects = useAppStore((state) => state.projects);
  const openFile = useAppStore((state) => state.openFile);
  const workspacePath = projects.flatMap((project) => project.workspaces).find((workspace) => workspace.id === thread?.workspaceId)?.path;
  const hasShellAction = actions.some((action) => action.kind === 'run');
  return <div className="min-w-0">
    {actions.map((commandAction, index) => {
      const action = chatCommandActionKind(commandAction);
      const icon = action === 'read' ? File01Icon : action === 'search' ? Search01Icon : ComputerTerminal01Icon;
      const target = commandAction.kind === 'search'
        ? [commandAction.path?.split('/').at(-1), commandAction.query].filter(Boolean).join(' · ')
        : commandAction.target;
      const fileLink = commandAction.kind === 'read' && commandAction.path && workspacePath ? resolveChatFileLink(commandAction.path, workspacePath) : undefined;
      const openable = Boolean(fileLink?.relativePath);
      const row = <>
        <span className="flex size-6 shrink-0 items-center justify-center"><HugeiconsIcon icon={icon} className="size-4 text-muted-foreground/70" aria-hidden="true" /></span>
        <span className="shrink-0 font-medium text-foreground/90">{action === 'run' && activity.status === 'done' ? t('chatResponse.ran') : t(`chatResponse.${action}`)}</span>
        {target ? openable ? <button type="button" className="min-w-0 flex-1 truncate text-left text-muted-foreground underline decoration-border underline-offset-4 hover:text-foreground" title={commandAction.path} onClick={(event) => {
          event.stopPropagation();
          void openFile(fileLink!.relativePath!, fileLink!.relativePath!.split('/').at(-1) ?? fileLink!.relativePath!);
        }}>{target}</button> : <span className="min-w-0 flex-1 truncate font-mono code-font-size text-muted-foreground" title={commandAction.path ?? target}>{target}</span> : <span className="flex-1" />}
        {activity.status === 'failed' ? <HugeiconsIcon icon={CancelCircleIcon} className="size-4 shrink-0 text-destructive" aria-label={t('chatResponse.failed')} /> : null}
        {action === 'run' ? <HugeiconsIcon icon={ArrowRight01Icon} className={cn('t-acc-chevron size-3.5 shrink-0 text-muted-foreground', expanded && 'rotate-90')} aria-hidden="true" /> : null}
      </>;
      return action === 'run'
        ? <button key={`${commandAction.kind}:${index}`} type="button" className="flex min-h-6 w-full min-w-0 items-center gap-1.5 rounded-md px-0.5 py-0.5 text-left leading-5 hover:bg-muted/30" aria-expanded={expanded} onClick={onExpandedChange}>{row}</button>
        : <div key={`${commandAction.kind}:${index}`} className="flex min-h-6 w-full min-w-0 items-center gap-1.5 px-0.5 py-0.5 leading-5">{row}</div>;
    })}
    {hasShellAction ? <ChatDisclosureMotion open={expanded}><ChatToolDetails activity={activity} detail={detail} /></ChatDisclosureMotion> : null}
  </div>;
}

/** Keeps interaction history read-only; only the Composer can submit responses. */
function ChatActivityRow({ activity, workspaceId, workspacePath, onOpenFile, onPlanExpandedChange }: {
  activity: ChatActivity;
  workspaceId: WorkspaceId;
  workspacePath?: string;
  onOpenFile(relativePath: string, line?: number, column?: number): void;
  onPlanExpandedChange: PlanExpandedChange;
}) {
  const { t } = useTranslation();
  const [expandedItems, setExpandedItems] = useChatDisclosureIds(activity.threadId);
  if (activity.kind === 'approval') return null;
  if (activity.kind === 'user-input') return <ChatQuestionHistory activity={activity} />;
  if (activity.kind === 'plan' && activity.steps?.length) return <TodoList title={t('planUi.label')} items={activity.steps} defaultOpen />;
  if (activity.kind === 'plan' && activity.detail?.trim()) return <ChatPlanCard message={activity} content={activity.detail} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} onExpandedChange={(expanded, anchor) => onPlanExpandedChange(activity.id, expanded, anchor)} />;
  const title = activity.kind === 'warning' ? t('chatResponse.warning') : activity.kind === 'error' ? t('chatResponse.error') : activity.title;
  const detail = activity.interaction?.description ?? (activity.detail?.trim().startsWith('{') ? undefined : activity.detail);
  const disclosureId = `activity:${activity.id}`;
  const expanded = activity.kind === 'error' || activity.kind === 'warning' || expandedItems.has(disclosureId);
  return <div className={cn('min-w-0 text-[length:var(--ui-font-size)]', activity.kind === 'error' ? 'text-destructive' : 'text-muted-foreground')}>
    <button type="button" disabled={!detail} className="flex min-h-7 items-center gap-1.5 rounded-md py-1 pr-2 text-left enabled:hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-expanded={detail ? expanded : undefined} onClick={() => setExpandedItems((current) => {
      const next = new Set(current);
      if (expanded) next.delete(disclosureId); else next.add(disclosureId);
      return next;
    })}>
      <span>{title}</span>
      {detail ? <HugeiconsIcon icon={ArrowRight01Icon} className={cn('t-acc-chevron size-3.5', expanded && 'rotate-90')} aria-hidden="true" /> : null}
    </button>
    <ChatDisclosureMotion open={Boolean(detail && expanded)}>
      <pre className="app-scrollbar max-h-64 overflow-auto whitespace-pre-wrap break-words py-1 font-[inherit]">{detail}</pre>
    </ChatDisclosureMotion>
  </div>;
}
