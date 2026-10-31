import { ChatDetailsLayout } from './chat-details-panel';
import { useHostVisibility } from '@hearth/ui/hooks/use-host-visibility';
import { navigateWorkspace } from '../detached-tabs/workspace-navigation';
import { useHostEnvironment } from '@hearth/ui/lib/host-environment';
import { turnHasProgress, activeChatTaskPlans } from './chat-timeline';
import { ChatTurnChanges } from './chat-turn-changes';
import { WebSearchTarget } from './chat-tool-details';
import { userErrorMessage } from '../../user-error-message';
import { toast } from '@hearth/ui/components/toast';
import { ChatMessageActions, ChatMessageEditor } from './chat-message-actions';
import { createChatTimelineProjector } from './chat-timeline-projector';
import { ChatForegroundContext, useChatForeground } from './chat-foreground';
import { AgentCodeActivityContext } from '@hearth/ui/components/agents/agent-code';
import { hasChatDraftContent } from '@hearth/core/chat-draft';
import { ChatPendingMessages } from './chat-message-queue';
import { chatUserContent, type UserMentionedFile } from './chat-user-content';
import { ChatWriterNotice } from './chat-writer-notice';
import { isChatWriterConflict } from '@hearth/core';
import { ChatComposerTransition, chatComposerSurfaceKey } from './chat-composer-transition';
import { ChatQuestionHistory } from './chat-question-history';
import { toolAwaitsApproval } from './chat-interaction-state';
import {
  TEXT_SHIMMER_CLASS_NAME,
  TEXT_SHIMMER_KEYFRAMES,
  textShimmerStyle,
} from '@hearth/ui/lib/text-shimmer';
import { ChatToolContext, useChatToolWorkspace } from './chat-tool-context';
import { useChatWorkScroll, useChatDisclosureIds } from './chat-disclosure';
import { CHAT_TOOL_PREVIEW_CLOSE_DELAY_MS, useChatToolPreview } from './chat-tool-preview';
import {
  useVirtualizer,
  type ScrollToOptions as VirtualScrollToOptions,
  type VirtualItem,
  type Virtualizer,
} from '@tanstack/react-virtual';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  Attachment01Icon,
  Cancel01Icon,
  CancelCircleIcon,
  CheckmarkCircle02Icon,
  Tick02Icon,
  ComputerTerminal01Icon,
  File01Icon,
  Loading03Icon,
  MinusSignIcon,
  PencilLineIcon,
  Search01Icon,
  ShrinkIcon,
  ShieldCheckIcon,
  ShieldOffIcon,
  ShieldPlusIcon,
  ShieldQuestionMarkIcon,
  Task01Icon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';
import type {
  BrowserPendingReference,
  ChatActivity,
  ChatContext,
  ChatFile,
  ChatMessage,
  ChatMessageId,
  ChatTab,
  ChatThreadSnapshot,
  ThreadId,
  ModelSelection,
  TurnId,
  WorkspaceId,
} from '@hearth/contracts';
import type { RuntimeMode } from '@hearth/contracts';
import { splitProposedPlan, splitStreamingProposedPlan, extractProposedPlan } from '@hearth/core';
import { Button } from '@hearth/ui/components/button';
import { BubbleBurst } from '@hearth/ui/components/motion/bubble-burst';
import { CopyFeedbackButton } from '../../components/copy-feedback-button';
import { EASE_OUT, EASE_OUT_CSS, EASE_STANDARD_CSS, MOTION_MS } from '@hearth/ui/lib/ease';
import { AnimatePresence, animate, motion, useReducedMotion } from 'motion/react';
import { Alert, AlertDescription, AlertTitle } from '@hearth/ui/components/alert';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { ChatAccountPicker } from './chat-account-picker';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from '@hearth/ui/components/dropdown-menu';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import {
  Message,
  MessageBubble,
  MessageBubbleCollapsible,
  MessageBubbleContent,
  MessageContent,
  MessageFooter,
} from '@hearth/ui/components/agents/message';
import { ThinkingShimmer } from '@hearth/ui/components/agents/loading-states/thinking-shimmer';
import { ChatComposer as PromptInput, ChatImagePreview } from './chat-composer';
import { BrowserAnnotationAttachments } from './chat-browser-annotation-attachments';
import { cn } from '@hearth/ui/lib/utils';
import 'katex/dist/katex.min.css';
import {
  memo,
  type CSSProperties,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';

import { ProviderModelEffortPicker } from '../providers/provider-model-effort-picker';
import { WorkspaceTitle } from '../workspace/workspace-title';
import {
  selectWorkspaceBrowserReferences,
  isChatComposerSubmitting,
  useAppStore,
  type ChatConfigurationField,
  type ChatScrollState,
} from '../../store/app-store';
import { chatComposerLayout, observeComposerSize } from './chat-composer-layout';
import {
  MorphPopover,
  MorphPopoverTrigger,
  MorphPopoverContent,
} from '@hearth/ui/components/motion/popover-morph';
import { chatPermissionOptions, normalizeChatRuntimeMode } from './chat-permissions';
import {
  isTimelineMemberInspected,
  updateChatToolGroupDisclosure,
  type OrderedTimelineRow,
  formatChatDuration,
  chatStopDuration,
  formatWorkingDuration,
  workingTimerDelay,
  type ChatToolGroupSummary,
  type ChatTimelineRow,
} from './chat-timeline';
import { ChatMarkdown } from './chat-markdown';
import {
  CHAT_ANCHOR_OFFSET,
  canAnimateChatRowCollapse,
  chatClampScrollTop,
  chatDisclosureAnchorPlan,
  chatEndPadding,
  chatFollowStep,
  chatSendScrollStep,
  chatFollowOutputAfterScroll,
  chatInitialScrollOffset,
  chatShouldShowScrollToBottom,
  chatChildConsumesScroll,
  chatShouldPinToBottom,
} from './chat-scroll';
import { ChatToolDetails, DiffStats } from './chat-tool-details';
import { ChatInteractionPanel } from './chat-interaction-panel';
import { ChatContextMeter } from './chat-context-meter';
import { ChatPlanCard } from './chat-plan-card';
import { ChatPlanActions } from './chat-plan-actions';
import { ChatTaskPlan } from './chat-task-plan';
import { ChatTurnProgress } from './chat-turn-progress';
import {
  resolveChatToolPath,
  resolveChatToolPresentation,
  resolveChatToolSearch,
  type ChatToolPathPresentation,
} from './chat-tool-presentation';
import { ChatComposerBanner } from './chat-composer-banner';
import { ChatComposerSurface } from './chat-composer-surface';
import {
  CHAT_DISCLOSURE_ENTER_DURATION_MS,
  CHAT_DISCLOSURE_EXIT_DURATION_MS,
  ChatDisclosureMotion,
} from './chat-disclosure-motion';
import { resolveChatToolFileChanges, summarizeChatDiff } from './chat-tool-diff';
import {
  chatCommandActionKind,
  resolveChatCommandActions,
  type ChatCommandAction,
} from './chat-tool-command';
import { resolveChatFileLink } from './chat-file-links';
import { chatToolActionLabel, chatToolOutputLines } from './chat-tool-presentation';
import { TimelineMinimap, updateTimelineMinimap } from './chat-timeline-minimap';
import { resolveInlineRanges } from './chat-composer-document';
import { chatFileTypeLabel } from './chat-file-type-label';
import { useChatStreamingPresentation } from './chat-streaming-presentation';
import { chatResponseFooterHosts, type ChatResponseFooter } from './chat-response-footer';
import { FileTypeIcon } from '../../components/file-type-icon';
import { ChatAgentTimelineActivity } from './chat-agent-timeline-activity';

/** Fixed-height attachment chip shared by file, image, and fallback attachments. */
const ATTACHMENT_CHIP_CLASS =
  'flex h-12 max-w-72 shrink-0 items-center gap-2 rounded-lg border border-edge bg-sunken px-3 text-xs text-foreground';

/** Matches the fixed height reserved by the load-earlier Timeline header. */
const CHAT_LOAD_EARLIER_HEIGHT = 40;
const CHAT_HISTORY_PRELOAD_DISTANCE = 160;
/** Covers the disclosure transition and the following virtual-row measurement frame. */
const CHAT_ANCHOR_RESTORE_WINDOW_MS = 320;
/** Keeps virtual-row transitions active through the following measurement frame. */
const CHAT_TIMELINE_DISCLOSURE_MOTION_BUFFER_MS = 140;

const NOOP_PRESENTATION_CHANGE = () => undefined;
const NOOP_PLAN_EXPANDED_CHANGE: PlanExpandedChange = () => undefined;
const NOOP_PLAN_STREAMING_SETTLED = () => undefined;

type PlanExpandedChange = (disclosureId: string, expanded: boolean, anchor: HTMLElement) => void;

/** Matches the actual message/activity cursor pair passed by loadEarlierChatTurns. */
function historyPageCursor(page: ChatThreadSnapshot['page']): string {
  return JSON.stringify([
    page?.beforeActivityCursor ? page.activityPageBeforeCursor : page?.beforeCursor,
    page?.beforeActivityCursor,
  ]);
}

/** Reports whether a resized row sits entirely above the fold, so compensating for it preserves
 * the reading position rather than shifting it. See the call site for why this replaces the
 * virtualizer's own predicate. */
function shouldCompensateRowResize(
  item: VirtualItem,
  _delta: number,
  instance: Virtualizer<HTMLDivElement, Element>,
): boolean {
  return item.end <= (instance.scrollOffset ?? 0) + instance.scrollAdjustments;
}

/** Resolves how far a row sits above the viewport top, equivalent to `scrollTop - start`. Rows are
 * absolutely positioned and translated, so only the live rects carry this. The viewport's own
 * screen position is passed in rather than re-read: scrolling moves content inside the viewport,
 * not the viewport itself, so callers resolve it once per hold rather than once per frame. */
function chatRowOffset(row: HTMLElement, viewportTop: number): number {
  return viewportTop - row.getBoundingClientRect().top;
}

/** Resolves a disclosure's Timeline row and current measurement from its anchor element. */
function resolveDisclosureRow(
  rows: readonly ChatTimelineRow[],
  measurements: readonly { start: number; end: number }[],
  anchor: HTMLElement,
): { rowId: string; item: { start: number; end: number } } | undefined {
  const rowId = anchor.closest<HTMLElement>('[data-chat-row]')?.dataset.chatRow;
  const index = rowId ? rows.findIndex(({ id }) => id === rowId) : -1;
  const item = index >= 0 ? measurements[index] : undefined;
  return rowId && item ? { rowId, item } : undefined;
}

/** Precomputes positions below rows retained for a disclosure's exit animation. */
function disclosureCollapseOffsets(
  rows: readonly ChatTimelineRow[],
  measurements: readonly { start: number; end: number }[],
  collapsingTurnIds: ReadonlySet<TurnId>,
): Map<string, number> {
  if (collapsingTurnIds.size === 0) return new Map();
  const indexById = new Map(rows.map((row, index) => [row.id, index]));
  const turnRanges = rows.flatMap((row) => {
    if (row.type !== 'turn-fold' || !collapsingTurnIds.has(row.turnId)) return [];
    const hiddenIndexes = row.hidden.flatMap(({ id }) => {
      const index = indexById.get(id);
      return index === undefined ? [] : [index];
    });
    const firstIndex = hiddenIndexes.at(0);
    const lastIndex = hiddenIndexes.at(-1);
    if (firstIndex === undefined || lastIndex === undefined) return [];
    const first = measurements[firstIndex];
    const last = measurements[lastIndex];
    if (!first || !last) return [];
    return [{ lastIndex, height: Math.max(0, last.end - first.start) }];
  });
  const result = new Map<string, number>();
  rows.forEach((row, index) => {
    const offset = turnRanges.reduce(
      (total, range) => (index > range.lastIndex ? total + range.height : total),
      0,
    );
    if (offset > 0) result.set(row.id, offset);
  });
  return result;
}

/** Renders one durable Thread while keeping Workspace resources outside the Chat lifecycle. */
export function ChatView(props: {
  tab: ChatTab;
  onViewportReady?: () => void;
  foregroundActive?: boolean;
}) {
  const hostVisible = useHostVisibility();
  const active = (props.foregroundActive ?? true) && hostVisible;
  return (
    <ChatForegroundContext value={active}>
      <AgentCodeActivityContext value={active}>
        <ChatViewContent {...props} />
      </AgentCodeActivityContext>
    </ChatForegroundContext>
  );
}

function ChatViewContent({ tab, onViewportReady }: { tab: ChatTab; onViewportReady?: () => void }) {
  const foregroundActive = useChatForeground();
  const reduceMotion = useReducedMotion() ?? false;
  const { t } = useTranslation();
  const timelineViewportId = useId();
  const providerEntries = useAppStore(
    (state) => state.workspaceProviderEntries[tab.workspaceId] ?? state.providerEntries,
  );
  const providerAccountStates = useAppStore(
    (state) => state.workspaceProviderAccounts[tab.workspaceId] ?? state.providerAccountStates,
  );
  const presentedState = useRef(useAppStore.getState().chatThreads[tab.threadId]);
  const chatState = useAppStore(
    useCallback(
      (state) => (foregroundActive ? state.chatThreads[tab.threadId] : presentedState.current),
      [foregroundActive, tab.threadId],
    ),
  );
  if (foregroundActive) presentedState.current = chatState;
  useEffect(() => useAppStore.getState().acquireChatSnapshot(tab.threadId), [tab.threadId]);
  const loadChatThread = useAppStore((state) => state.loadChatThread);
  const inspectChatSessionAccess = useAppStore((state) => state.inspectChatSessionAccess);
  const loadEarlierChatTurns = useAppStore((state) => state.loadEarlierChatTurns);
  const configureChatThread = useAppStore((state) => state.configureChatThread);
  const setChatDraft = useAppStore((state) => state.setChatDraft);
  const sendChatMessage = useAppStore((state) => state.sendChatMessage);
  const interruptChatThread = useAppStore((state) => state.interruptChatThread);
  const respondChatApproval = useAppStore((state) => state.respondChatApproval);
  const respondChatUserInput = useAppStore((state) => state.respondChatUserInput);
  const setChatScroll = useAppStore((state) => state.setChatScroll);
  const hostEnvironment = useHostEnvironment();
  const moveEmptyChatThread = useAppStore((state) => state.moveEmptyChatThread);
  const projects = useAppStore((state) => state.projects);
  const openFile = useAppStore((state) => state.openFile);
  const pendingBrowserReferences = useAppStore((state) =>
    selectWorkspaceBrowserReferences(state, tab.workspaceId),
  );
  const removeBrowserReference = useAppStore((state) => state.removeBrowserReference);
  const snapshot = chatState?.snapshot;
  const showLoadEarlier = Boolean(snapshot?.page?.hasMore || snapshot?.page?.beforeActivityCursor);
  const loadEarlierOffset = showLoadEarlier ? CHAT_LOAD_EARLIER_HEIGHT : 0;
  const pendingRequests = useMemo(
    () =>
      (snapshot?.pendingInteractions ?? snapshot?.activities ?? [])
        .filter(
          (activity) =>
            (activity.kind === 'approval' || activity.kind === 'user-input') &&
            activity.status === 'pending',
        )
        .sort(
          (a, b) =>
            Number(b.kind === 'approval') - Number(a.kind === 'approval') || a.ordinal - b.ordinal,
        ),
    [snapshot?.pendingInteractions, snapshot?.activities],
  );
  const pendingRequest = pendingRequests[0];
  const activePlan = snapshot?.activePlan;
  const actionablePlan =
    activePlan &&
    snapshot?.thread.pendingPlanRequest?.messageId === activePlan.id &&
    !snapshot?.thread.dismissedPlanMessageIds?.includes(activePlan.id) &&
    !snapshot?.thread.implementedPlans?.some((plan) => plan.messageId === activePlan.id)
      ? activePlan
      : undefined;
  const visibleActionablePlan =
    actionablePlan?.id === chatState?.dismissedPlanMessageId ? undefined : actionablePlan;
  const draft = chatState?.draft ?? '';
  const error = chatState?.error;
  const inspectedWriterBlocked = chatState?.sessionAccess?.status === 'occupied';
  const accountMissing = chatState?.sessionAccess?.status === 'account_missing';
  const notificationError =
    error ??
    (chatState?.planSubmissionError
      ? chatState.planSubmissionError.message || t('planUi.implementationFailed')
      : undefined);
  const notifiedError = useRef<string | undefined>(undefined);
  const notifiedMissingAccount = useRef(false);
  useEffect(() => {
    if (!notificationError) {
      notifiedError.current = undefined;
      return;
    }
    if (!foregroundActive || !snapshot || notifiedError.current === notificationError) return;
    notifiedError.current = notificationError;
    toast.error(userErrorMessage(notificationError, 'userErrors.chat'), {
      id: `chat-error:${tab.threadId}`,
    });
  }, [foregroundActive, notificationError, Boolean(snapshot), tab.threadId]);
  useEffect(() => {
    if (!accountMissing) {
      notifiedMissingAccount.current = false;
      return;
    }
    if (!foregroundActive || notifiedMissingAccount.current) return;
    notifiedMissingAccount.current = true;
    toast.warning(t('chatResponse.accountRemoved'), { id: `chat-account:${tab.threadId}` });
  }, [accountMissing, foregroundActive, t, tab.threadId]);
  const writerBlocked =
    inspectedWriterBlocked ||
    snapshot?.thread.composerBlock === 'active-writer' ||
    isChatWriterConflict(error);
  const hasConversation = Boolean(
    snapshot && (snapshot.messages.length > 0 || snapshot.activities.length > 0),
  );
  const sessionAccessPending =
    !snapshot || (hasConversation && !chatState?.sessionAccess && !writerBlocked);
  const submitting =
    isChatComposerSubmitting(chatState) ||
    chatState?.mutation === 'send' ||
    Boolean(chatState?.planSubmission);
  const moving = chatState?.mutation === 'move';
  const configurationPending = chatState?.mutation === 'configuration';
  const pendingConfigurationFields = chatState?.configurationPendingFields;
  const providerPending = pendingConfigurationFields?.includes('provider') ?? false;
  const modelPending = providerPending || (pendingConfigurationFields?.includes('model') ?? false);
  /** Provider/model changes reset every model-selection option, so their fields are pending too. */
  const isModelOptionPending = (field: ChatConfigurationField) =>
    providerPending || modelPending || (pendingConfigurationFields?.includes(field) ?? false);
  const effortPending = isModelOptionPending('effort');
  const fastModePending = isModelOptionPending('fastMode');
  const reasoningAutoPending = isModelOptionPending('reasoningAuto');
  const variantPending = isModelOptionPending('variant');
  const interactionModePending =
    providerPending || (pendingConfigurationFields?.includes('interactionMode') ?? false);
  const runtimeModePending =
    providerPending || (pendingConfigurationFields?.includes('runtimeMode') ?? false);
  const autoAcceptPermissionsPending =
    providerPending || (pendingConfigurationFields?.includes('autoAcceptPermissions') ?? false);
  const [compactComposer, setCompactComposer] = useState(false);
  const [permissionMenuOpen, setPermissionMenuOpen] = useState(false);
  const [composerHeight, setComposerHeight] = useState(0);
  const [expandedItems, setExpandedItems] = useChatDisclosureIds(tab.threadId);
  const expandedTurns = expandedItems as Set<TurnId>;
  const [showScrollToBottom, setShowScrollToBottom] = useState(false);
  const [timelineDisclosureMotionDuration, setTimelineDisclosureMotionDuration] = useState<
    number | null
  >(null);
  const [collapsingTurns, setCollapsingTurns] = useState<Set<TurnId>>(() => new Set());
  const [endPadding, setEndPadding] = useState(CHAT_ANCHOR_OFFSET);
  const [viewportHeight, setViewportHeight] = useState(0);
  const availableTimelineHeight = Math.max(0, viewportHeight - composerHeight);
  const scrollButtonTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const timelineDisclosureMotionTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );
  const turnCollapseTimers = useRef(new Map<TurnId, ReturnType<typeof setTimeout>>());
  const positioningCleanup = useRef<(() => void) | undefined>(undefined);
  const retainedSendAnchor = useRef<ChatMessageId | null>(null);
  const releasedSendAnchor = useRef<ChatMessageId | null>(null);
  const chatViewRef = useRef<HTMLElement | null>(null);
  const composerRef = useRef<HTMLDivElement>(null);
  const viewportRef = useRef<HTMLDivElement>(null);
  const timelineContentRef = useRef<HTMLDivElement>(null);
  const minimapThumbRef = useRef<HTMLDivElement>(null);
  const minimapTrackRef = useRef<HTMLDivElement>(null);
  const followOutputRef = useRef(
    useAppStore.getState().chatScrollByThread[tab.threadId]?.followOutput ?? true,
  );
  const previousScrollTopRef = useRef(0);
  const restoredScrollRef = useRef(false);
  const historyAnchorRef = useRef<{ id: string; offset: number } | null>(null);
  const [historyLoadState, setHistoryLoadState] = useState<'idle' | 'loading' | 'error'>('idle');
  const historyPagination = useMemo(
    () => ({
      enabled: false,
      pending: false,
      blocked: false,
      mounted: true,
      cursors: new Set<string>(),
    }),
    [tab.threadId],
  );
  const requestEarlierRef = useRef<() => void>(() => {});
  useLayoutEffect(() => {
    historyPagination.mounted = true;
    setHistoryLoadState('idle');
    return () => {
      historyPagination.mounted = false;
    };
  }, [historyPagination]);
  const positionedSendAnchorRef = useRef<ChatMessageId | null>(null);
  const sendMotionCleanup = useRef<(() => void) | null>(null);
  // A restored send anchor is history, not a new send in this mounted view.
  const initialSendAnchor = useRef(chatState?.sendAnchorMessageId);
  const followScrollFrameRef = useRef<number | null>(null);
  const followTargetRef = useRef(0);
  const followFrameTimeRef = useRef<number | null>(null);
  const programmaticScrollRef = useRef<number | null>(null);
  const touchClientYRef = useRef<number | null>(null);
  const viewportReadyRef = useRef(false);
  const reportViewportReady = useCallback(() => {
    if (viewportReadyRef.current) return;
    viewportReadyRef.current = true;
    onViewportReady?.();
  }, [onViewportReady]);
  /** Retains the reading position a Plan was opened from, so collapsing it returns there. */
  const planDisclosureAnchors = useRef(
    new Map<string, { offset: number; wasFollowing: boolean }>(),
  );
  /** Lets code defined before the virtualizer exists still reach its current instance. */
  const virtualizerRef = useRef<Virtualizer<HTMLDivElement, Element> | null>(null);
  /** Records a scroll the virtualizer drove, for the next interruption to settle. */
  const virtualizerScrollPendingRef = useRef(false);
  const pendingScrollPersistenceRef = useRef<ChatScrollState | null>(null);
  const scrollPersistenceTimerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const restoreFrames = useRef(new Set<number>());
  /** Tracks deferred restoration work so closing a view cannot scroll a detached conversation. */
  const queueRestoreFrame = useCallback((callback: () => void) => {
    const frame = requestAnimationFrame(() => {
      restoreFrames.current.delete(frame);
      callback();
    });
    restoreFrames.current.add(frame);
  }, []);
  const onOpenChatFile = useCallback(
    (relativePath: string, line?: number, column?: number) => {
      void navigateWorkspace(tab.workspaceId, () =>
        openFile(
          relativePath,
          relativePath.split('/').at(-1) ?? relativePath,
          line ? { line, ...(column ? { column } : {}) } : undefined,
        ),
      );
    },
    [openFile, tab.workspaceId],
  );

  const flushScrollPersistence = useCallback(() => {
    clearTimeout(scrollPersistenceTimerRef.current);
    scrollPersistenceTimerRef.current = undefined;
    const pending = pendingScrollPersistenceRef.current;
    pendingScrollPersistenceRef.current = null;
    if (pending) setChatScroll(tab.threadId, pending);
  }, [setChatScroll, tab.threadId]);

  const persistScroll = useCallback(
    (scroll: ChatScrollState, immediate = false) => {
      pendingScrollPersistenceRef.current = scroll;
      if (immediate) {
        flushScrollPersistence();
        return;
      }
      if (scrollPersistenceTimerRef.current) return;
      scrollPersistenceTimerRef.current = setTimeout(flushScrollPersistence, 100);
    },
    [flushScrollPersistence],
  );

  const cancelFollowScroll = useCallback(() => {
    if (followScrollFrameRef.current !== null) cancelAnimationFrame(followScrollFrameRef.current);
    followScrollFrameRef.current = null;
    followFrameTimeRef.current = null;
  }, []);

  /** Writes `scrollTop` and marks the write as the component's own, so `onScroll` cannot read it
   * as the reader taking the viewport over — which would otherwise hand bottom-following back and
   * let this write and the follow loop fight over the same frame. */
  const writeScrollTop = useCallback((viewport: HTMLElement, value: number) => {
    viewport.scrollTop = value;
    previousScrollTopRef.current = viewport.scrollTop;
    programmaticScrollRef.current = viewport.scrollTop;
  }, []);

  const syncScrollButton = useCallback(() => {
    const viewport = viewportRef.current;
    if (!viewport) return;
    const shouldShow = chatShouldShowScrollToBottom(
      followOutputRef.current,
      viewport.scrollHeight,
      viewport.scrollTop,
      viewport.clientHeight,
    );
    if (!shouldShow) {
      clearTimeout(scrollButtonTimer.current);
      scrollButtonTimer.current = undefined;
      setShowScrollToBottom(false);
    } else if (!scrollButtonTimer.current) {
      scrollButtonTimer.current = setTimeout(() => {
        scrollButtonTimer.current = undefined;
        const current = viewportRef.current;
        if (current)
          setShowScrollToBottom(
            chatShouldShowScrollToBottom(
              followOutputRef.current,
              current.scrollHeight,
              current.scrollTop,
              current.clientHeight,
            ),
          );
      }, 150);
    }
  }, []);

  const scheduleFollowScroll = useCallback(() => {
    const element = viewportRef.current;
    if (!element || sendMotionCleanup.current) return;
    followTargetRef.current = Math.max(0, element.scrollHeight - element.clientHeight);
    if (followScrollFrameRef.current !== null) return;
    const tick = (now: number) => {
      followScrollFrameRef.current = null;
      const viewport = viewportRef.current;
      if (!viewport) return;
      if (chatShouldPinToBottom(followOutputRef.current, historyAnchorRef.current !== null)) {
        const elapsed =
          followFrameTimeRef.current === null ? 1000 / 60 : now - followFrameTimeRef.current;
        followFrameTimeRef.current = now;
        const target = followTargetRef.current;
        const next = matchMedia('(prefers-reduced-motion: reduce)').matches
          ? target
          : chatFollowStep(viewport.scrollTop, target, elapsed);
        writeScrollTop(viewport, next);
        if (Math.abs(viewport.scrollTop - target) > 0.5)
          followScrollFrameRef.current = requestAnimationFrame(tick);
        else followFrameTimeRef.current = null;
      }
      updateTimelineMinimap(viewport, minimapThumbRef.current, minimapTrackRef.current);
      syncScrollButton();
    };
    followScrollFrameRef.current = requestAnimationFrame(tick);
  }, [syncScrollButton, writeScrollTop]);

  const interruptAutomaticPositioning = useCallback(() => {
    sendMotionCleanup.current?.();
    cancelFollowScroll();
    programmaticScrollRef.current = null;
    positioningCleanup.current?.();
    // A prior scrollToIndex keeps re-asserting its target for several frames after the call
    // returns, which otherwise fights a scroll the user starts in that window (most noticeably
    // right after a Tab opens and jumps to the bottom). Re-targeting the virtualizer at the
    // viewport's current offset settles that reconciliation immediately.
    //
    // This only runs when the virtualizer actually has a target of its own to settle. Doing it
    // unconditionally — this is reached from every wheel event — re-entered its programmatic
    // scroll state on each one, and that state does not clear again until the offset holds
    // still, so it stayed live for the whole gesture. While it is live the virtualizer treats
    // the reader's scrolling as its own and keeps measuring rows synchronously as they mount,
    // which it otherwise defers to the async observer precisely to stay off the gesture.
    if (!virtualizerScrollPendingRef.current) return;
    virtualizerScrollPendingRef.current = false;
    const viewport = viewportRef.current;
    if (viewport) virtualizerRef.current?.scrollToOffset(viewport.scrollTop);
  }, [cancelFollowScroll]);

  /** Holds a row at a chosen reading offset while a disclosure animates its height.
   *
   * The offset is maintained as an invariant rather than written as an absolute position: content
   * above the row can still be growing while a Turn streams, the virtualizer compensates sizes on
   * its own, and the browser clamps whatever the collapsed document can no longer hold. The row
   * element and the viewport's own screen position are resolved once — scrolling moves content
   * inside the viewport, not the viewport itself, so re-querying either on every animation frame
   * would only repeat the same lookup and force the same layout read. */
  const holdDisclosureAnchor = useCallback(
    (rowId: string, offset: number, durationMs: number) => {
      const viewport = viewportRef.current;
      const row = viewport?.querySelector<HTMLElement>(`[data-chat-row="${CSS.escape(rowId)}"]`);
      if (!viewport || !row) return;
      const viewportTop = viewport.getBoundingClientRect().top;
      let stopped = false;
      const apply = (want: number) => {
        const current = chatRowOffset(row, viewportTop);
        writeScrollTop(
          viewport,
          chatClampScrollTop(
            viewport.scrollTop + (want - current),
            viewport.scrollHeight,
            viewport.clientHeight,
          ),
        );
      };
      let controls: { stop(): void } | undefined;
      const stop = () => {
        stopped = true;
        controls?.stop();
        if (positioningCleanup.current === stop) positioningCleanup.current = undefined;
      };
      // The virtualizer remeasures a frame behind the height animation, so the offset is held
      // through the buffer and only the position it actually lands on is persisted. Writing the
      // pre-collapse offset instead would send the next thread restore past the collapsed row.
      const settle = (expiresAt: number) => {
        if (stopped) return;
        apply(offset);
        if (performance.now() < expiresAt) {
          queueRestoreFrame(() => settle(expiresAt));
          return;
        }
        persistScroll(
          { followOutput: false, anchorId: rowId, anchorOffset: chatRowOffset(row, viewportTop) },
          true,
        );
        stop();
      };
      positioningCleanup.current?.();
      positioningCleanup.current = stop;
      if (durationMs <= 0) {
        // Applied before the disclosure commits: a resizing row keeps its own top, so this is
        // already the final position and the reader never sees an intermediate frame.
        settle(performance.now() + CHAT_TIMELINE_DISCLOSURE_MOTION_BUFFER_MS);
        return;
      }
      controls = animate(chatRowOffset(row, viewportTop), offset, {
        duration: durationMs / 1_000,
        ease: EASE_OUT,
        onUpdate: apply,
        onComplete: () => settle(performance.now() + CHAT_TIMELINE_DISCLOSURE_MOTION_BUFFER_MS),
      });
    },
    [persistScroll, queueRestoreFrame, writeScrollTop],
  );

  useEffect(() => {
    void loadChatThread(tab.threadId);
  }, [loadChatThread, tab.threadId]);

  /** Inspects native ownership once without acquiring the conversation writer. */
  useEffect(() => {
    if (chatState?.sessionAccess || chatState?.sessionAccessInspecting) return;
    void inspectChatSessionAccess(tab.threadId);
  }, [
    chatState?.sessionAccess,
    chatState?.sessionAccessInspecting,
    inspectChatSessionAccess,
    tab.threadId,
  ]);

  /** Tracks Composer geometry after the asynchronous Thread snapshot mounts its surface. */
  useLayoutEffect(() => {
    if (!foregroundActive) return;
    const composer = composerRef.current;
    if (!composer) return;
    return observeComposerSize(composer, (width, height) => {
      const compact = chatComposerLayout(width).compactControls;
      setCompactComposer(compact);
      if (!compact) setPermissionMenuOpen(false);
      setComposerHeight(height);
    });
  }, [foregroundActive, snapshot?.thread.id, hostEnvironment.window]);
  const [projectTimeline] = useState(createChatTimelineProjector);
  const rows = useMemo(() => {
    return snapshot
      ? projectTimeline(snapshot, {
          turnProgress: true,
          dockActiveTasks: true,
          ...(chatState?.optimisticMessage
            ? { optimisticMessage: chatState.optimisticMessage }
            : {}),
          ...(chatState?.sendStartedAt ? { sendStartedAt: chatState.sendStartedAt } : {}),
          expandedTurnIds: expandedTurns,
          disclosureIds: expandedItems,
        })
      : [];
  }, [chatState?.optimisticMessage, chatState?.sendStartedAt, expandedTurns, snapshot]);
  const dockedTasks = useMemo(() => (snapshot ? activeChatTaskPlans(snapshot) : []), [snapshot]);
  const seenTimelineRowsRef = useRef<Set<string> | null>(null);
  const responseFooters = useMemo(
    () =>
      snapshot ? chatResponseFooterHosts(rows, snapshot) : new Map<string, ChatResponseFooter>(),
    [rows, snapshot],
  );
  const arrivalTimerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const [arrivingRowIds, setArrivingRowIds] = useState<Set<string>>(() => new Set());
  useLayoutEffect(() => {
    const current = new Set(rows.map(({ id }) => id));
    const seen = seenTimelineRowsRef.current;
    seenTimelineRowsRef.current = current;
    if (!seen || snapshot?.thread.status !== 'running') return;
    const arriving = rows
      .filter(
        (row) =>
          !seen.has(row.id) &&
          !(
            row.type === 'message' &&
            (row.value.role === 'user' || row.value.status === 'failed')
          ) &&
          !(
            row.type === 'activity' &&
            (row.value.kind === 'approval' ||
              row.value.kind === 'user-input' ||
              row.value.kind === 'error')
          ),
      )
      .map(({ id }) => id);
    if (arriving.length === 0) return;
    clearTimeout(arrivalTimerRef.current);
    setArrivingRowIds(new Set(arriving));
    arrivalTimerRef.current = setTimeout(() => {
      arrivalTimerRef.current = undefined;
      setArrivingRowIds(new Set());
    }, 150);
  }, [rows, snapshot?.thread.status]);
  const revealedTurnRowIds = useMemo(
    () =>
      new Set(
        rows.flatMap((row) =>
          row.type === 'turn-fold' && row.expanded ? row.hidden.map(({ id }) => id) : [],
        ),
      ),
    [expandedTurns, rows],
  );
  const collapsingTurnRowIds = useMemo(
    () =>
      new Set(
        rows.flatMap((row) =>
          row.type === 'turn-fold' && collapsingTurns.has(row.turnId)
            ? row.hidden.map(({ id }) => id)
            : [],
        ),
      ),
    [collapsingTurns, rows],
  );
  const workspaceOwner = useMemo(
    () => projects.find(({ workspaces }) => workspaces.some(({ id }) => id === tab.workspaceId)),
    [projects, tab.workspaceId],
  );
  const workspace = useMemo(
    () => workspaceOwner?.workspaces.find(({ id }) => id === tab.workspaceId),
    [tab.workspaceId, workspaceOwner],
  );
  const workspacePath = workspace?.path;
  // `useFlushSync` stays at its default: the virtualizer writes `scrollTop` synchronously inside
  // its ResizeObserver callback to compensate a resize above the fold, and only a synchronous
  // re-render commits the rows' new positions in that same paint. Deferring it lets the browser
  // paint one frame pairing the new `scrollTop` with the old row positions, which the reader sees
  // as the viewport jumping by the resize delta and snapping back.
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => viewportRef.current,
    // All virtualizer corrections are programmatic, including ResizeObserver compensation.
    // Smooth output following is owned by our frame loop, so these writes stay immediate.
    scrollToFn: (offset, { adjustments = 0 }, instance) => {
      if (instance.scrollElement) writeScrollTop(instance.scrollElement, offset + adjustments);
    },
    // Start a following conversation at its estimated bottom. Waiting for the restoration frame
    // here would paint the first virtual range at offset zero before jumping to the latest rows.
    initialOffset: () => chatInitialScrollOffset(followOutputRef.current),
    estimateSize: (index) =>
      rows[index]?.type === 'message' ? 92 : rows[index]?.type === 'tool-group' ? 42 : 76,
    getItemKey: (index) => rows[index]?.id ?? index,
    overscan: 8,
    paddingStart: CHAT_ANCHOR_OFFSET,
    scrollPaddingStart: CHAT_ANCHOR_OFFSET,
    paddingEnd: endPadding + composerHeight,
    scrollMargin: loadEarlierOffset,
    // A virtualizer-driven scroll has landed once it stops reporting motion, so the target an
    // interruption would have had to settle is gone with it.
    onChange: (instance) => {
      if (!instance.isScrolling) virtualizerScrollPendingRef.current = false;
    },
  });
  // Compensates a row resizing entirely above the fold, so the reading position survives it.
  //
  // Deliberately narrower than the virtualizer's own predicate on a first measurement, and wider
  // on later ones. A row that merely *spans* the fold grows below the reader's anchor, so
  // shifting by its delta would drag the viewport down — that holds whether the row is being
  // measured for the first time or the hundredth, and the default only guards the latter case.
  // The default also skips re-measurements entirely while a backward scroll is in flight, which
  // assumes row heights are stable once measured. Timeline rows are not: images resolve, KaTeX
  // and highlighting land, a Plan settles from its clamp. Leaving those uncompensated is exactly
  // what makes the Timeline drift under the reader — down as a row above grows, up as one
  // shrinks — so the compensation stays direction-agnostic here.
  //
  // The fold is read off the instance rather than the DOM: consecutive rows resizing in one
  // observer callback each compensate in turn, and only `scrollAdjustments` carries the writes
  // that have not reached `scrollTop` yet.
  virtualizer.shouldAdjustScrollPositionOnItemSizeChange = shouldCompensateRowResize;
  virtualizerRef.current = virtualizer;

  /** Scrolls the Timeline and records the target for the next interruption to settle. */
  const scrollTimelineToIndex = useCallback(
    (index: number, options: VirtualScrollToOptions) => {
      virtualizerScrollPendingRef.current = true;
      virtualizer.scrollToIndex(index, options);
    },
    [virtualizer],
  );

  const collapsingTurnOffsets = useMemo(
    () => disclosureCollapseOffsets(rows, virtualizer.measurementsCache, collapsingTurns),
    [collapsingTurns, rows, virtualizer.measurementsCache],
  );

  const disclosureContextRef = useRef({ rows, virtualizer, collapsingTurns });
  disclosureContextRef.current = { rows, virtualizer, collapsingTurns };

  /** Activates bounded position transitions while virtual rows enter, leave, or move. */
  const beginTimelineDisclosureMotion = useCallback((duration: number) => {
    clearTimeout(timelineDisclosureMotionTimer.current);
    setTimelineDisclosureMotionDuration(duration);
    timelineDisclosureMotionTimer.current = setTimeout(() => {
      timelineDisclosureMotionTimer.current = undefined;
      setTimelineDisclosureMotionDuration(null);
    }, duration + CHAT_TIMELINE_DISCLOSURE_MOTION_BUFFER_MS);
  }, []);

  /** Resolves a collapsing inline disclosure's reconciliation plan and, when the reader's chosen
   * offset is still reachable, holds the row there through the shrink. Shared by the reader's own
   * collapse click and the Plan closing itself once its streamed write settles. */
  const settleInlineDisclosure = useCallback(
    (rowId: string, item: { start: number; end: number }, savedOffset?: number) => {
      const viewport = viewportRef.current;
      if (!viewport) return undefined;
      const plan = chatDisclosureAnchorPlan({
        rowStart: item.start,
        rowEnd: item.end,
        scrollTop: viewport.scrollTop,
        clientHeight: viewport.clientHeight,
        ...(savedOffset === undefined ? {} : { savedOffset }),
      });
      if (plan.kind !== 'none')
        holdDisclosureAnchor(
          rowId,
          plan.offset,
          plan.kind === 'jump' ? 0 : CHAT_DISCLOSURE_EXIT_DURATION_MS,
        );
      return plan;
    },
    [holdDisclosureAnchor],
  );

  /** Reconciles the viewport with an inline disclosure — a Plan document — resizing in place.
   *
   * Unlike a Turn fold, nothing mounts or unmounts here: one row animates its own height while the
   * rows below it are remeasured every frame. Opening therefore needs no repositioning, because the
   * growth happens below the reader; it only has to stop bottom-following, which would otherwise
   * drag them to the end of a document they just asked to see the start of.
   *
   * Collapsing is only reachable while the row is still in view — the button lives inside the card
   * — so any scrolling that happened while it was open was the reader working through the document,
   * never a decision to abandon their place. The saved position is therefore always honoured; there
   * is no "the reader moved on" case for this control to defer to. */
  const applyInlineDisclosureScroll = useCallback(
    (
      disclosureId: string,
      expanded: boolean,
      rowId?: string,
      item?: { start: number; end: number },
    ) => {
      const viewport = viewportRef.current;
      if (!viewport || !rowId || !item) return;
      const offset = viewport.scrollTop - item.start;
      if (expanded) {
        planDisclosureAnchors.current.set(disclosureId, {
          offset,
          wasFollowing: followOutputRef.current,
        });
        followOutputRef.current = false;
        persistScroll({ followOutput: false, anchorId: rowId, anchorOffset: offset }, true);
        return;
      }
      const saved = planDisclosureAnchors.current.get(disclosureId);
      planDisclosureAnchors.current.delete(disclosureId);
      // Restoring the saved pixel offset would chase a stale target if new messages arrived below
      // while the Plan was open, so being at the live edge before opening it takes priority instead.
      if (saved?.wasFollowing) {
        followOutputRef.current = true;
        persistScroll({ followOutput: true }, true);
        return;
      }
      followOutputRef.current = false;
      const plan = settleInlineDisclosure(rowId, item, saved?.offset);
      if (!plan || plan.kind === 'none')
        persistScroll({ followOutput: false, anchorId: rowId, anchorOffset: offset }, true);
    },
    [persistScroll, settleInlineDisclosure],
  );

  /** Returns the viewport to the conversation once a streamed Plan closes itself. */
  const onPlanStreamingSettled = useCallback(
    (anchor: HTMLElement) => {
      const viewport = viewportRef.current;
      // Bottom-following already glides to the shrinking end of the document, frame by frame.
      if (!viewport || followOutputRef.current) return;
      const { rows, virtualizer } = disclosureContextRef.current;
      const resolved = resolveDisclosureRow(rows, virtualizer.measurementsCache, anchor);
      if (!resolved) return;
      cancelFollowScroll();
      positioningCleanup.current?.();
      settleInlineDisclosure(resolved.rowId, resolved.item);
    },
    [cancelFollowScroll, settleInlineDisclosure],
  );

  /** Saves the selected Timeline anchor before one discrete disclosure projection change. */
  const setTimelineDisclosureExpanded = useCallback<PlanExpandedChange>(
    (disclosureId, expanded, anchor) => {
      const { rows, virtualizer } = disclosureContextRef.current;
      cancelFollowScroll();
      flushScrollPersistence();
      positioningCleanup.current?.();
      const disclosureRow = rows.find(
        (row) => row.type === 'turn-fold' && row.turnId === disclosureId,
      );
      const turnFold = disclosureRow?.type === 'turn-fold' ? disclosureRow : undefined;
      const viewport = viewportRef.current;
      const resolved = resolveDisclosureRow(rows, virtualizer.measurementsCache, anchor);
      if (!turnFold) {
        applyInlineDisclosureScroll(disclosureId, expanded, resolved?.rowId, resolved?.item);
        setExpandedItems((current) => {
          const next = new Set(current);
          if (expanded) next.add(disclosureId);
          else next.delete(disclosureId);
          return next;
        });
        return;
      }
      followOutputRef.current = false;
      setChatScroll(tab.threadId, {
        followOutput: false,
        ...(viewport && resolved
          ? { anchorId: resolved.rowId, anchorOffset: viewport.scrollTop - resolved.item.start }
          : {}),
      });
      const turnId = turnFold.turnId;
      const pendingCollapse = turnCollapseTimers.current.get(turnId);
      if (pendingCollapse) {
        clearTimeout(pendingCollapse);
        turnCollapseTimers.current.delete(turnId);
      }
      const removedIds = new Set(
        rows.flatMap((row) =>
          row.type === 'turn-fold' &&
          (row.turnId === turnId || disclosureContextRef.current.collapsingTurns.has(row.turnId))
            ? row.hidden.map(({ id }) => id)
            : [],
        ),
      );
      if (
        !expanded &&
        (reduceMotion ||
          !viewport ||
          !canAnimateChatRowCollapse(
            rows,
            virtualizer.measurementsCache,
            removedIds,
            new Set(virtualizer.getVirtualItems().map((item) => rows[item.index]!.id)),
            {
              scrollTop: viewport.scrollTop,
              height: viewport.clientHeight,
              totalHeight: virtualizer.getTotalSize() + virtualizer.options.scrollMargin,
            },
          ))
      ) {
        // Commit the final range before paint; fading only mounted rows would leave a temporary gap.
        clearTimeout(timelineDisclosureMotionTimer.current);
        setTimelineDisclosureMotionDuration(null);
        setCollapsingTurns((current) => {
          const next = new Set(current);
          next.delete(turnId);
          return next;
        });
        setExpandedItems((current) => {
          const next = new Set(current);
          next.delete(turnId);
          next.add(`collapsed:${turnId}`);
          return next;
        });
        return;
      }
      beginTimelineDisclosureMotion(
        expanded ? CHAT_DISCLOSURE_ENTER_DURATION_MS : CHAT_DISCLOSURE_EXIT_DURATION_MS,
      );
      if (expanded) {
        setCollapsingTurns((current) => {
          const next = new Set(current);
          next.delete(turnId);
          return next;
        });
        setExpandedItems((current) => {
          const next = new Set(current).add(turnId);
          next.delete(`collapsed:${turnId}`);
          return next;
        });
        return;
      }
      setCollapsingTurns((current) => new Set(current).add(turnId));
      const timer = setTimeout(
        () => {
          turnCollapseTimers.current.delete(turnId);
          setExpandedItems((current) => {
            const next = new Set(current);
            next.delete(turnId);
            next.add(`collapsed:${turnId}`);
            return next;
          });
          setCollapsingTurns((current) => {
            const next = new Set(current);
            next.delete(turnId);
            return next;
          });
        },
        reduceMotion ? 0 : CHAT_DISCLOSURE_EXIT_DURATION_MS,
      );
      turnCollapseTimers.current.set(turnId, timer);
    },
    [
      applyInlineDisclosureScroll,
      beginTimelineDisclosureMotion,
      cancelFollowScroll,
      flushScrollPersistence,
      setChatScroll,
      setExpandedItems,
      tab.threadId,
      reduceMotion,
    ],
  );

  /** Applies explicit group choices after anchoring the Timeline at the clicked header. */
  const setToolGroupExpanded = useCallback(
    (groupId: string, expanded: boolean, anchor: HTMLElement) => {
      const { rows, virtualizer } = disclosureContextRef.current;
      const group = rows.find((row) => row.id === groupId);
      if (group?.type !== 'tool-group') return;
      const viewport = viewportRef.current;
      const resolved = resolveDisclosureRow(rows, virtualizer.measurementsCache, anchor);
      cancelFollowScroll();
      flushScrollPersistence();
      positioningCleanup.current?.();
      followOutputRef.current = false;
      setChatScroll(tab.threadId, {
        followOutput: false,
        ...(viewport && resolved
          ? { anchorId: resolved.rowId, anchorOffset: viewport.scrollTop - resolved.item.start }
          : {}),
      });
      beginTimelineDisclosureMotion(
        expanded ? CHAT_DISCLOSURE_ENTER_DURATION_MS : CHAT_DISCLOSURE_EXIT_DURATION_MS,
      );
      setExpandedItems((current) => updateChatToolGroupDisclosure(current, group, expanded));
    },
    [
      beginTimelineDisclosureMotion,
      cancelFollowScroll,
      flushScrollPersistence,
      setChatScroll,
      setExpandedItems,
      tab.threadId,
    ],
  );

  /** Measures the actual viewport after panel resizing and Composer height changes. */
  useLayoutEffect(() => {
    if (!foregroundActive) return;
    const viewport = viewportRef.current;
    if (!viewport) return;
    const observer = new ResizeObserver(() => setViewportHeight(viewport.clientHeight));
    setViewportHeight(viewport.clientHeight);
    observer.observe(viewport);
    return () => observer.disconnect();
  }, [foregroundActive, Boolean(snapshot)]);

  /** Lets response content consume send-anchor space without a discontinuity when tools arrive. */
  useLayoutEffect(() => {
    const messageId = chatState?.sendAnchorMessageId;
    if (messageId && releasedSendAnchor.current !== messageId)
      retainedSendAnchor.current = messageId;
    const measurements = virtualizer.measurementsCache;
    const index = rows.findIndex(({ id }) => id === `message:${retainedSendAnchor.current}`);
    const anchor = measurements[index];
    const end = measurements.at(-1)?.end ?? 0;
    const padding = anchor
      ? chatEndPadding(
          availableTimelineHeight,
          anchor.start,
          end,
          retainedSendAnchor.current !== null,
        )
      : CHAT_ANCHOR_OFFSET;
    if (padding !== endPadding) setEndPadding(padding);
  });

  /** Resets restoration before StrictMode replays layout effects or the Chat view unmounts. */
  useLayoutEffect(
    () => () => {
      sendMotionCleanup.current?.();
      positioningCleanup.current?.();
      clearTimeout(scrollButtonTimer.current);
      clearTimeout(timelineDisclosureMotionTimer.current);
      clearTimeout(arrivalTimerRef.current);
      for (const timer of turnCollapseTimers.current.values()) clearTimeout(timer);
      turnCollapseTimers.current.clear();
      for (const frame of restoreFrames.current) cancelAnimationFrame(frame);
      restoreFrames.current.clear();
      cancelFollowScroll();
      flushScrollPersistence();
      restoredScrollRef.current = false;
    },
    [cancelFollowScroll, flushScrollPersistence, tab.threadId],
  );

  /** Restores a semantic Timeline anchor after the virtual list has measured its rows. */
  useLayoutEffect(() => {
    const saved = useAppStore.getState().chatScrollByThread[tab.threadId] ?? { followOutput: true };
    if (!snapshot || rows.length === 0) {
      if (snapshot || error) reportViewportReady();
      return;
    }
    if (restoredScrollRef.current || (chatState?.sendAnchorMessageId && saved.followOutput)) return;
    restoredScrollRef.current = true;
    followOutputRef.current = saved.followOutput;
    queueRestoreFrame(() => {
      if (saved.followOutput) {
        scrollTimelineToIndex(rows.length - 1, { align: 'end' });
        queueRestoreFrame(reportViewportReady);
        return;
      }
      const anchorIndex = saved.anchorId ? rows.findIndex(({ id }) => id === saved.anchorId) : -1;
      if (anchorIndex < 0) {
        followOutputRef.current = true;
        setChatScroll(tab.threadId, { followOutput: true });
        scrollTimelineToIndex(rows.length - 1, { align: 'end' });
        queueRestoreFrame(reportViewportReady);
        return;
      }
      scrollTimelineToIndex(anchorIndex, { align: 'start' });
      queueRestoreFrame(() => {
        let stopped = false;
        const expiresAt = performance.now() + CHAT_ANCHOR_RESTORE_WINDOW_MS;
        /** Keeps the semantic offset stable while restored disclosures regain their measured height. */
        const settle = () => {
          if (stopped) return;
          const viewport = viewportRef.current;
          const anchor = virtualizer.measurementsCache[anchorIndex];
          if (viewport && anchor) {
            writeScrollTop(viewport, anchor.start + (saved.anchorOffset ?? 0));
            reportViewportReady();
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
  }, [
    queueRestoreFrame,
    error,
    reportViewportReady,
    rows,
    scrollTimelineToIndex,
    setChatScroll,
    tab.threadId,
    virtualizer,
    writeScrollTop,
    snapshot,
  ]);

  const captureHistoryAnchor = useCallback(() => {
    const viewport = viewportRef.current;
    const first = virtualizer
      .getVirtualItems()
      .find(({ end }) => end >= (viewport?.scrollTop ?? 0));
    const row = first ? rows[first.index] : undefined;
    historyAnchorRef.current =
      viewport && first && row ? { id: row.id, offset: viewport.scrollTop - first.start } : null;
  }, [rows, virtualizer]);

  const requestEarlier = useCallback(() => {
    const viewport = viewportRef.current;
    const current = useAppStore.getState().chatThreads[tab.threadId];
    const page = current?.snapshot?.page;
    if (
      !foregroundActive ||
      !historyPagination.mounted ||
      !historyPagination.enabled ||
      historyPagination.pending ||
      historyPagination.blocked ||
      current?.loading ||
      !viewportReadyRef.current ||
      !viewport ||
      viewport.closest('[inert]') ||
      hostEnvironment.document.hidden ||
      viewport.scrollTop > CHAT_HISTORY_PRELOAD_DISTANCE ||
      positioningCleanup.current ||
      (!page?.hasMore && !page?.beforeActivityCursor) ||
      (!page?.beforeCursor && !page?.beforeActivityCursor)
    )
      return;
    const cursor = historyPageCursor(page);
    if (historyPagination.cursors.has(cursor)) {
      historyPagination.blocked = true;
      setHistoryLoadState('error');
      return;
    }
    historyPagination.cursors.add(cursor);
    historyPagination.pending = true;
    setHistoryLoadState('loading');
    captureHistoryAnchor();
    void loadEarlierChatTurns(tab.threadId).then(() => {
      if (!historyPagination.mounted) return;
      const next = useAppStore.getState().chatThreads[tab.threadId]?.snapshot?.page;
      const nextCursor = historyPageCursor(next);
      if (!next?.hasMore && !next?.beforeActivityCursor) historyPagination.enabled = false;
      historyPagination.blocked =
        Boolean(next?.hasMore || next?.beforeActivityCursor) && cursor === nextCursor;
      setHistoryLoadState(historyPagination.blocked ? 'error' : 'idle');
      // Let the prepend anchor and measured rows settle before filling a still-short viewport.
      queueRestoreFrame(() =>
        queueRestoreFrame(() => {
          historyPagination.pending = false;
          requestEarlierRef.current();
        }),
      );
    });
  }, [
    foregroundActive,
    historyPagination,
    tab.threadId,
    captureHistoryAnchor,
    loadEarlierChatTurns,
    queueRestoreFrame,
  ]);
  useLayoutEffect(() => {
    requestEarlierRef.current = requestEarlier;
  }, [requestEarlier]);

  const navigateHistory = (upward: boolean) => {
    historyPagination.enabled = upward;
    if (upward) requestEarlier();
  };

  /** Restores the first visible row after older Turn rows are prepended. */
  useLayoutEffect(() => {
    const anchor = historyAnchorRef.current;
    if (!anchor || chatState?.loading) return;
    const index = rows.findIndex(({ id }) => id === anchor.id);
    // Loading earlier history is an explicit reading action and must win over bottom following.
    followOutputRef.current = false;
    historyAnchorRef.current = null;
    if (index < 0) return;
    scrollTimelineToIndex(index, { align: 'start' });
    queueRestoreFrame(() => {
      const viewport = viewportRef.current;
      const item = virtualizer.getVirtualItems().find((candidate) => candidate.index === index);
      if (viewport && item) writeScrollTop(viewport, item.start + anchor.offset);
    });
  }, [
    chatState?.loading,
    queueRestoreFrame,
    rows,
    scrollTimelineToIndex,
    virtualizer,
    writeScrollTop,
  ]);

  /** Positions each submitted user message once while retaining live follow until user navigation. */
  useLayoutEffect(() => {
    const messageId = chatState?.sendAnchorMessageId;
    const following = useAppStore.getState().chatScrollByThread[tab.threadId]?.followOutput ?? true;
    if (
      !messageId ||
      !following ||
      releasedSendAnchor.current === messageId ||
      positionedSendAnchorRef.current === messageId
    )
      return;
    const index = rows.findIndex(({ id }) => id === `message:${messageId}`);
    if (index < 0) return;
    const item = virtualizer.measurementsCache[index];
    if (
      !item ||
      endPadding !==
        chatEndPadding(
          availableTimelineHeight,
          item.start,
          virtualizer.measurementsCache.at(-1)?.end ?? 0,
        )
    )
      return;
    positionedSendAnchorRef.current = messageId;
    restoredScrollRef.current = true;
    followOutputRef.current = true;
    setChatScroll(tab.threadId, { followOutput: true });
    positioningCleanup.current?.();
    const viewport = viewportRef.current;
    if (!viewport) return;
    cancelFollowScroll();
    sendMotionCleanup.current?.();
    const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;
    const target = () => {
      const anchor = virtualizer.measurementsCache.find(
        (row) => row.key === `message:${messageId}`,
      );
      return Math.min(
        Math.max(0, viewport.scrollHeight - viewport.clientHeight),
        Math.max(0, (anchor?.start ?? 0) - CHAT_ANCHOR_OFFSET),
      );
    };
    if (reduced || initialSendAnchor.current === messageId || !viewportReadyRef.current) {
      writeScrollTop(viewport, target());
      reportViewportReady();
      return;
    }
    const start = viewport.scrollTop;
    const startedAt = performance.now();
    let frame = 0;
    let entrance: Animation | undefined;
    let revealed = false;
    const cleanup = () => {
      cancelAnimationFrame(frame);
      entrance?.cancel();
      sendMotionCleanup.current = null;
    };
    sendMotionCleanup.current = cleanup;
    const tick = (now: number) => {
      if (viewport.closest('[inert]') || hostEnvironment.document.hidden) {
        cleanup();
        return;
      }
      writeScrollTop(viewport, chatSendScrollStep(start, target(), now - startedAt));
      // Animate inside the measured row; transforms must not affect virtual row geometry.
      const row = viewport.querySelector<HTMLElement>(`[data-chat-row="message:${messageId}"]`);
      if (
        !revealed &&
        row &&
        row.getBoundingClientRect().top < viewport.getBoundingClientRect().bottom
      ) {
        revealed = true;
        entrance = row.querySelector<HTMLElement>('[data-slot="message"]')?.animate(
          [
            { opacity: 0, transform: 'translateY(8px)' },
            { opacity: 1, transform: 'translateY(0)' },
          ],
          { duration: MOTION_MS.slow, easing: EASE_STANDARD_CSS },
        );
      }
      updateTimelineMinimap(viewport, minimapThumbRef.current, minimapTrackRef.current);
      if (now - startedAt < 300) frame = requestAnimationFrame(tick);
      else {
        sendMotionCleanup.current = null;
        scheduleFollowScroll();
      }
    };
    frame = requestAnimationFrame(tick);
  }, [
    cancelFollowScroll,
    scheduleFollowScroll,
    availableTimelineHeight,
    chatState?.sendAnchorMessageId,
    endPadding,
    reportViewportReady,
    rows,
    setChatScroll,
    tab.threadId,
    virtualizer,
    writeScrollTop,
  ]);

  /** Coalesces Timeline growth into at most one bottom-follow write per animation frame. */
  useLayoutEffect(() => {
    if (!foregroundActive) {
      cancelFollowScroll();
      return;
    }
    const content = timelineContentRef.current;
    if (!content || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(scheduleFollowScroll);
    observer.observe(content);
    scheduleFollowScroll();
    return () => observer.disconnect();
  }, [foregroundActive, cancelFollowScroll, rows.length, scheduleFollowScroll]);

  useLayoutEffect(() => {
    if (!foregroundActive) return;
    scheduleFollowScroll();
  }, [foregroundActive, composerHeight, endPadding, rows, scheduleFollowScroll]);

  const selected: ModelSelection | null =
    snapshot?.thread.providerInstanceId && snapshot.thread.modelId
      ? {
          instanceId: snapshot.thread.providerInstanceId,
          model: snapshot.thread.modelId,
          ...(Object.keys(snapshot.thread.modelOptions).length > 0
            ? { options: snapshot.thread.modelOptions }
            : {}),
        }
      : null;
  const selectedEntry = selected
    ? providerEntries.find((entry) => entry.config.instanceId === selected.instanceId)
    : undefined;
  const providerKind = selectedEntry?.config.kind;
  const supportsAutoAcceptPermissions =
    selectedEntry?.snapshot?.supportsAutoAcceptPermissions === true;
  const permissionOptions = providerKind
    ? chatPermissionOptions(providerKind, selectedEntry?.snapshot?.runtimeModes)
    : [];
  const persistedRuntimeMode = snapshot?.thread.runtimeMode ?? 'provider-default';
  const runtimeMode = providerKind
    ? normalizeChatRuntimeMode(
        persistedRuntimeMode,
        selectedEntry?.snapshot?.runtimeModes,
        selectedEntry?.snapshot?.defaultRuntimeMode,
      )
    : persistedRuntimeMode;
  const locked = snapshot?.thread.configurationLocked ?? false;
  const running = (chatState?.status ?? snapshot?.thread.status) === 'running';
  const providerSelectionLocked = locked && (running || !accountMissing);
  const compactingContext = Boolean(
    snapshot?.activities.some(
      (activity) =>
        activity.kind === 'compaction' &&
        activity.status === 'running' &&
        activity.payload.trigger === 'manual' &&
        !activity.turnId,
    ),
  );
  const showingPlanDecision = Boolean(
    visibleActionablePlan &&
    !chatState?.planSubmission &&
    !running &&
    !pendingRequest &&
    !writerBlocked,
  );
  const draftHero = rows.length === 0 && !running && !pendingRequest && !writerBlocked;
  const draftDocument = chatState?.draftDocument ?? snapshot?.thread.draftDocument;
  const workspaceContextBound = Boolean(
    draftDocument &&
    (draftDocument.contexts.length > 0 ||
      (draftDocument.inlineReferences?.ranges.length ?? 0) > 0 ||
      draftDocument.sourcePlan ||
      draftDocument.nativeCommand ||
      Object.keys(draftDocument.interactions ?? {}).length > 0),
  );
  const workspaceSelectionAvailable = Boolean(
    snapshot &&
    snapshot.thread.messageCount === 0 &&
    !snapshot.thread.configurationLocked &&
    snapshot.thread.status === 'idle' &&
    !snapshot.thread.activeTurnId &&
    !snapshot.thread.latestTurn &&
    snapshot.messages.length === 0 &&
    snapshot.activities.length === 0,
  );

  /** Saves the next turn selection while preserving the conversation's Provider binding. */
  const selectModel = (selection: ModelSelection) => {
    if (
      !snapshot ||
      modelPending ||
      (providerSelectionLocked && selection.instanceId !== selected?.instanceId)
    )
      return;
    const nextEntry = providerEntries.find(
      (entry) => entry.config.instanceId === selection.instanceId,
    );
    const nextRuntimeMode = nextEntry
      ? normalizeChatRuntimeMode(
          snapshot.thread.runtimeMode,
          nextEntry.snapshot?.runtimeModes,
          nextEntry.snapshot?.defaultRuntimeMode,
        )
      : snapshot.thread.runtimeMode;
    void configureChatThread(tab.threadId, {
      field: selection.instanceId === selected?.instanceId ? 'model' : 'provider',
      selection,
      runtimeMode: nextRuntimeMode,
      interactionMode:
        nextEntry?.snapshot?.supportsPlan === true ? snapshot.thread.interactionMode : 'default',
      autoAcceptPermissions:
        nextEntry?.snapshot?.supportsAutoAcceptPermissions === true
          ? snapshot.thread.autoAcceptPermissions
          : false,
    });
  };

  /** Builds a guarded setter for one model-selection option field — effort, fast mode, and the
   * Auto flag all save the same way, just onto a different field. */
  const selectModelOption =
    (field: 'effort' | 'fastMode' | 'reasoningAuto' | 'variant', pending: boolean) =>
    (selection: ModelSelection) => {
      if (!snapshot || pending) return;
      void configureChatThread(tab.threadId, { field, selection });
    };
  const selectEffort = selectModelOption('effort', effortPending);
  const selectFastMode = selectModelOption('fastMode', fastModePending);
  const selectReasoningAuto = selectModelOption('reasoningAuto', reasoningAutoPending);
  const selectVariant = selectModelOption('variant', variantPending);

  /** Persists modes independently from the Provider and model lock. */
  const updateModes = (patch: {
    interactionMode?: 'default' | 'plan';
    runtimeMode?: RuntimeMode;
    autoAcceptPermissions?: boolean;
  }) => {
    if (!snapshot || !selected || providerPending) return;
    if (patch.interactionMode && !interactionModePending) {
      void configureChatThread(tab.threadId, {
        field: 'interactionMode',
        value: patch.interactionMode,
      });
    }
    if (patch.runtimeMode && !runtimeModePending) {
      void configureChatThread(tab.threadId, { field: 'runtimeMode', value: patch.runtimeMode });
    }
    if (patch.autoAcceptPermissions !== undefined && !autoAcceptPermissionsPending) {
      void configureChatThread(tab.threadId, {
        field: 'autoAcceptPermissions',
        value: patch.autoAcceptPermissions,
      });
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
    const context = {
      id: crypto.randomUUID(),
      kind: 'browser' as const,
      label: reference.selector,
      text: block,
    };
    setChatDraft(tab.threadId, draft ? `${draft}\n@${context.label}` : `@${context.label}`, {
      ...chatState?.draftDocument,
      version: 1,
      images: chatState?.draftDocument?.images ?? [],
      contexts: [...(chatState?.draftDocument?.contexts ?? []), context],
    });
    void removeBrowserReference(reference.id);
  };

  /** Captures the Timeline viewport before optimistically submitting the Composer draft. */
  const send = () => {
    flushScrollPersistence();
    void sendChatMessage(tab.threadId);
  };

  if (!snapshot) {
    return (
      <div className="grid min-h-0 flex-1 place-items-center text-sm text-muted-foreground">
        {error ? userErrorMessage(error, 'userErrors.chat', t) : t('chat.loading')}
      </div>
    );
  }

  return (
    <ChatDetailsLayout
      tab={tab}
      active={foregroundActive}
      ref={chatViewRef}
      data-workspace-tab-anchor={tab.id}
      data-chat-thread={tab.threadId}
      data-chat-foreground={foregroundActive}
      className="@container/chat-view relative flex min-h-0 flex-1 flex-col overflow-hidden bg-background"
    >
      <div className="chat-timeline-frame relative min-h-0 min-w-0">
        <div
          ref={viewportRef}
          id={timelineViewportId}
          data-chat-viewport
          className="chat-timeline-viewport app-scrollbar h-full min-w-0 overflow-auto"
          style={{ overflowAnchor: 'none' }}
          onWheel={(event) => {
            if (
              !event.deltaY ||
              chatChildConsumesScroll(event.target, event.currentTarget, event.deltaY)
            )
              return;
            interruptAutomaticPositioning();
            navigateHistory(event.deltaY < 0);
            if (event.deltaY < 0) {
              followOutputRef.current = false;
              persistScroll({ followOutput: false }, true);
              syncScrollButton();
            }
          }}
          onTouchStart={(event) => {
            touchClientYRef.current = event.touches[0]?.clientY ?? null;
          }}
          onTouchMove={(event) => {
            const clientY = event.touches[0]?.clientY;
            const previousClientY = touchClientYRef.current;
            touchClientYRef.current = clientY ?? null;
            if (clientY === undefined || previousClientY === null) return;
            const deltaY = previousClientY - clientY;
            if (!deltaY || chatChildConsumesScroll(event.target, event.currentTarget, deltaY))
              return;
            interruptAutomaticPositioning();
            navigateHistory(deltaY < 0);
            if (deltaY < 0) {
              followOutputRef.current = false;
              persistScroll({ followOutput: false }, true);
              syncScrollButton();
            }
          }}
          onTouchEnd={() => {
            touchClientYRef.current = null;
          }}
          onTouchCancel={() => {
            touchClientYRef.current = null;
          }}
          onPointerDown={(event) => {
            if (!chatChildConsumesScroll(event.target, event.currentTarget))
              interruptAutomaticPositioning();
          }}
          onKeyDown={(event) => {
            if (
              'closest' in event.target &&
              (event.target as Element).closest('input, textarea, [contenteditable="true"]')
            )
              return;
            const direction =
              ['ArrowUp', 'PageUp', 'Home'].includes(event.key) ||
              (event.key === ' ' && event.shiftKey)
                ? -1
                : 1;
            if (chatChildConsumesScroll(event.target, event.currentTarget, direction)) return;
            if (
              ['ArrowUp', 'ArrowDown', 'PageUp', 'PageDown', 'Home', 'End', ' '].includes(event.key)
            ) {
              interruptAutomaticPositioning();
              navigateHistory(direction < 0);
            }
            if (
              ['ArrowUp', 'PageUp', 'Home'].includes(event.key) ||
              (event.key === ' ' && event.shiftKey)
            ) {
              followOutputRef.current = false;
              persistScroll({ followOutput: false }, true);
              syncScrollButton();
            }
          }}
          onScroll={(event) => {
            const viewport = event.currentTarget;
            updateTimelineMinimap(viewport, minimapThumbRef.current, minimapTrackRef.current);
            if (
              programmaticScrollRef.current !== null &&
              Math.abs(viewport.scrollTop - programmaticScrollRef.current) <= 1
            )
              return;
            programmaticScrollRef.current = null;
            const wasFollowing = followOutputRef.current;
            const followOutput = chatFollowOutputAfterScroll(
              wasFollowing,
              previousScrollTopRef.current,
              viewport.scrollHeight,
              viewport.scrollTop,
              viewport.clientHeight,
            );
            const upward = viewport.scrollTop < previousScrollTopRef.current;
            const clamped =
              previousScrollTopRef.current >
              Math.max(0, viewport.scrollHeight - viewport.clientHeight);
            previousScrollTopRef.current = viewport.scrollTop;
            followOutputRef.current = followOutput;
            if (historyPagination.pending && historyAnchorRef.current) captureHistoryAnchor();
            // Browser clamping after content shrinks is not an upward reading gesture.
            if (!clamped) navigateHistory(upward);
            syncScrollButton();
            if (positioningCleanup.current) return;
            if (followOutput) {
              historyAnchorRef.current = null;
              persistScroll({ followOutput: true }, wasFollowing !== followOutput);
              return;
            }
            const anchor = virtualizer
              .getVirtualItems()
              .find(({ end }) => end >= viewport.scrollTop);
            persistScroll(
              {
                followOutput: false,
                ...(anchor
                  ? {
                      anchorId: rows[anchor.index]?.id,
                      anchorOffset: viewport.scrollTop - anchor.start,
                    }
                  : {}),
              },
              wasFollowing !== followOutput,
            );
          }}
          // Explicit minimap navigation also uses programmatic writes; check once it has landed.
          onScrollEnd={requestEarlier}
        >
          {showLoadEarlier ? (
            <div className="col-start-1 flex h-10 items-center justify-center">
              {historyLoadState === 'loading' ? (
                <span role="status" className="flex items-center gap-1.5 text-muted-foreground">
                  <HugeiconsIcon
                    icon={Loading03Icon}
                    className="size-4 animate-spin motion-reduce:animate-none"
                    aria-hidden="true"
                  />
                  {t('chat.loadingEarlier')}
                </span>
              ) : historyLoadState === 'error' ? (
                <div className="flex items-center gap-1.5 text-muted-foreground">
                  <span role="status">{t('chat.loadEarlierFailed')}</span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="font-normal"
                    onClick={() => {
                      historyPagination.blocked = false;
                      historyPagination.cursors.clear();
                      historyPagination.enabled = true;
                      requestEarlier();
                    }}
                  >
                    {t('chat.retryEarlier')}
                  </Button>
                </div>
              ) : null}
            </div>
          ) : null}
          {rows.length === 0 ? null : (
            <div
              ref={timelineContentRef}
              className="col-start-1 mx-auto w-full min-w-0 max-w-3xl px-5"
              style={{
                height: virtualizer.getTotalSize(),
                // Use the viewport height, since a grid item's percentage resolves against its content track.
                // Keep the anchor's scroll range valid when transient rows are removed.
                minHeight: retainedSendAnchor.current
                  ? `${viewportHeight + (virtualizer.measurementsCache.find((item) => item.key === `message:${retainedSendAnchor.current}`)?.start ?? 0) - CHAT_ANCHOR_OFFSET - loadEarlierOffset}px`
                  : undefined,
                position: 'relative',
              }}
            >
              {virtualizer.getVirtualItems().map((item) => {
                const row = rows[item.index];
                if (!row) return null;
                const revealedTurnRow = revealedTurnRowIds.has(row.id);
                const collapsingTurnRow = collapsingTurnRowIds.has(row.id);
                const targetY =
                  item.start - loadEarlierOffset - (collapsingTurnOffsets.get(row.id) ?? 0);
                const content =
                  row.type === 'message' ? (
                    <ChatMessageRow
                      onPresentationChange={NOOP_PRESENTATION_CHANGE}
                      message={row.value}
                      suppressInterruption={row.suppressInterruption}
                      messageActions
                      terminal={row.terminal}
                      showTurnChanges={
                        !turnHasProgress(rows, row.value.logicalTurnId ?? row.value.turnId)
                      }
                      responseFooter={responseFooters.get(row.id)}
                      workspaceId={tab.workspaceId}
                      workspacePath={workspacePath}
                      onOpenFile={onOpenChatFile}
                      onPlanExpandedChange={setTimelineDisclosureExpanded}
                      onPlanStreamingSettled={onPlanStreamingSettled}
                    />
                  ) : row.type === 'turn-progress' ? (
                    <ChatTurnProgress
                      row={row}
                      workspaceId={tab.workspaceId}
                      onExpandedChange={setTimelineDisclosureExpanded}
                    />
                  ) : row.type === 'worked' ? (
                    <TurnFoldRow
                      durationMs={row.durationMs}
                      expandable={false}
                      expanded={false}
                      onExpandedChange={() => {}}
                    />
                  ) : row.type === 'working' ? (
                    <WorkingRow startedAt={row.startedAt} />
                  ) : row.type === 'thinking' ? (
                    <div className="flex h-8 items-center text-sm text-muted-foreground">
                      <ThinkingShimmer className="font-normal">
                        {t(`chat.${row.status}`)}
                      </ThinkingShimmer>
                    </div>
                  ) : row.type === 'turn-fold' ? (
                    <>
                      <TurnFoldRow
                        durationMs={row.durationMs}
                        expandable={row.hidden.length > 0}
                        expanded={!!row.expanded && !collapsingTurns.has(row.turnId)}
                        startedAt={row.startedAt}
                        onExpandedChange={(expanded, trigger) =>
                          setTimelineDisclosureExpanded(row.turnId, expanded, trigger)
                        }
                      />
                      {!row.startedAt &&
                        !turnHasProgress(rows, row.turnId) &&
                        !rows.some(
                          (candidate) =>
                            candidate.type === 'message' &&
                            candidate.terminal &&
                            candidate.value.role === 'assistant' &&
                            (candidate.value.logicalTurnId ?? candidate.value.turnId) ===
                              row.turnId,
                        ) && (
                          <ChatTurnChanges
                            workspaceId={tab.workspaceId}
                            threadId={tab.threadId}
                            turnId={row.turnId}
                          />
                        )}
                    </>
                  ) : row.type === 'tool-group' ? (
                    <ToolActivityGroup
                      groupId={row.id}
                      threadId={tab.threadId}
                      members={row.members}
                      live={row.live}
                      previewActivities={row.previewValues}
                      summary={row.summary}
                      expanded={expandedItems.has(row.id)}
                      onExpandedChange={(expanded, trigger) =>
                        setToolGroupExpanded(row.id, expanded, trigger)
                      }
                    />
                  ) : (
                    <ChatActivityRow
                      activity={row.value}
                      workspaceId={tab.workspaceId}
                      workspacePath={workspacePath}
                      onOpenFile={onOpenChatFile}
                      onPlanExpandedChange={setTimelineDisclosureExpanded}
                      onPlanStreamingSettled={onPlanStreamingSettled}
                    />
                  );
                return (
                  <div
                    key={row.id}
                    ref={virtualizer.measureElement}
                    data-index={item.index}
                    data-chat-row={row.id}
                    className={cn(
                      'absolute left-5 right-5',
                      row.type === 'working' ||
                        row.type === 'worked' ||
                        row.type === 'thinking' ||
                        row.type === 'turn-fold' ||
                        row.type === 'tool-group'
                        ? 'pb-2'
                        : 'pb-4',
                      timelineDisclosureMotionDuration !== null && 'chat-timeline-row-motion',
                    )}
                    style={
                      {
                        // Positioned with `top` rather than `translateY`: a transformed ancestor
                        // silently disables `position: sticky` in every descendant, which is what the
                        // Plan card's floating collapse trigger relies on.
                        top: targetY,
                        ...(timelineDisclosureMotionDuration !== null
                          ? {
                              '--chat-disclosure-duration': `${timelineDisclosureMotionDuration}ms`,
                              '--chat-disclosure-ease': EASE_OUT_CSS,
                            }
                          : {}),
                      } as CSSProperties
                    }
                  >
                    <div
                      className={cn(
                        'chat-timeline-row-content group/message',
                        arrivingRowIds.has(row.id) && 'is-arriving',
                      )}
                    >
                      {revealedTurnRow ? (
                        <div
                          className={cn(
                            'chat-turn-disclosure-content',
                            collapsingTurnRow && 'is-collapsing',
                          )}
                          inert={collapsingTurnRow}
                          aria-hidden={collapsingTurnRow || undefined}
                        >
                          {content}
                        </div>
                      ) : (
                        content
                      )}
                      {row.type !== 'message' && responseFooters.has(row.id) ? (
                        <AssistantResponseFooter
                          footer={responseFooters.get(row.id)!}
                          messageActions
                        />
                      ) : null}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
        {draftHero ? (
          <div className="pointer-events-none col-start-1 row-start-1 flex min-w-0 items-center justify-center px-5">
            {workspaceOwner && workspace ? (
              <div className="flex -translate-y-12 flex-col items-center gap-6">
                <img src="./assets/logo-animated.svg" alt="" className="h-auto w-[72px]" />
                <WorkspaceTitle
                  projects={projects}
                  project={workspaceOwner}
                  workspace={workspace}
                  interactive={workspaceSelectionAvailable}
                  disabled={Boolean(
                    chatState?.mutation || chatState?.draftSaving || workspaceContextBound,
                  )}
                  disabledReason={
                    workspaceContextBound ? t('chat.workspaceMoveBlocked') : undefined
                  }
                  onMove={(workspaceId) => void moveEmptyChatThread(tab.threadId, workspaceId)}
                />
              </div>
            ) : null}
          </div>
        ) : null}
        {showScrollToBottom ? (
          <Button
            type="button"
            variant="secondary"
            size="icon-sm"
            className="relative col-start-1 row-start-1 z-10 mb-3 self-end justify-self-center rounded-full shadow-raised"
            aria-label={t('chat.scrollToBottom')}
            onClick={() => {
              cancelFollowScroll();
              historyPagination.enabled = false;
              historyAnchorRef.current = null;
              flushScrollPersistence();
              positioningCleanup.current?.();
              clearTimeout(scrollButtonTimer.current);
              scrollButtonTimer.current = undefined;
              followOutputRef.current = true;
              if (retainedSendAnchor.current)
                releasedSendAnchor.current = retainedSendAnchor.current;
              retainedSendAnchor.current = null;
              setEndPadding(CHAT_ANCHOR_OFFSET);
              setShowScrollToBottom(false);
              setChatScroll(tab.threadId, { followOutput: true });
              scrollTimelineToIndex(rows.length - 1, { align: 'end' });
            }}
          >
            <HugeiconsIcon icon={ArrowDown01Icon} className="size-4" aria-hidden="true" />
          </Button>
        ) : null}
        {rows.length > 0 ? (
          <TimelineMinimap
            rows={rows}
            measurements={virtualizer.measurementsCache}
            contentRef={timelineContentRef}
            viewportRef={viewportRef}
            thumbRef={minimapThumbRef}
            trackRef={minimapTrackRef}
            viewportId={timelineViewportId}
            bottomInset={Math.max(96, composerHeight + 16)}
            onInteractionStart={() => {
              interruptAutomaticPositioning();
              followOutputRef.current = false;
              persistScroll({ followOutput: false }, true);
              syncScrollButton();
            }}
            onScrollToOffset={(offset) => {
              const previousTop = viewportRef.current?.scrollTop ?? offset;
              // Replace the virtualizer's reconciliation target as well as the DOM offset.
              virtualizerScrollPendingRef.current = true;
              virtualizer.scrollToOffset(offset, { behavior: 'auto' });
              const viewport = viewportRef.current;
              if (historyPagination.pending) captureHistoryAnchor();
              navigateHistory(offset < previousTop);
              const anchor = virtualizer.measurementsCache.find(
                (item) => item.end >= (viewport?.scrollTop ?? offset),
              );
              persistScroll({
                followOutput: false,
                ...(anchor
                  ? {
                      anchorId: rows[anchor.index]?.id,
                      anchorOffset: (viewport?.scrollTop ?? offset) - anchor.start,
                    }
                  : {}),
              });
              syncScrollButton();
            }}
            onSelectRow={(index, behavior = 'smooth') => {
              historyPagination.enabled = true;
              // A new explicit destination supersedes the reading position saved by a pending page.
              if (historyPagination.pending && rows[index])
                historyAnchorRef.current = { id: rows[index].id, offset: 0 };
              persistScroll(
                { followOutput: false, anchorId: rows[index]?.id, anchorOffset: 0 },
                true,
              );
              scrollTimelineToIndex(index, {
                align: 'start',
                behavior: matchMedia('(prefers-reduced-motion: reduce)').matches
                  ? 'auto'
                  : behavior,
              });
              const target = virtualizer.getOffsetForIndex(index, 'start')?.[0];
              if (
                target !== undefined &&
                Math.abs((viewportRef.current?.scrollTop ?? -1) - target) <= 1
              )
                // Selecting a row already at its destination produces no scrollend event.
                queueRestoreFrame(() => requestEarlierRef.current());
            }}
          />
        ) : null}
      </div>

      <div className="chat-composer-lane pointer-events-none relative col-start-1 row-start-1 z-20 min-w-0 self-end bg-gradient-to-t from-background via-background/95 to-transparent px-3 pb-4 pt-10 sm:px-5">
        <div ref={composerRef} className="pointer-events-auto mx-auto w-full max-w-3xl">
          <ChatComposerSurface.Shell
            className={cn((showingPlanDecision || sessionAccessPending) && 'before:hidden')}
          >
            {sessionAccessPending ? (
              <div className="min-h-32" aria-hidden="true" />
            ) : (
              <>
                <ChatComposerTransition
                  surfaceKey={chatComposerSurfaceKey({
                    threadId: tab.threadId,
                    writerBlocked,
                    pendingRequestId: pendingRequest?.id,
                    actionablePlanId: visibleActionablePlan?.id,
                    showingPlanDecision,
                  })}
                >
                  {writerBlocked ? (
                    <ChatWriterNotice
                      threadId={tab.threadId}
                      inspectionOnly={
                        inspectedWriterBlocked && snapshot?.thread.composerBlock !== 'active-writer'
                      }
                    />
                  ) : null}
                  {!writerBlocked && pendingRequest ? (
                    <ChatInteractionPanel
                      key={pendingRequest.id}
                      activity={pendingRequest}
                      count={pendingRequests.length}
                      busy={Boolean(chatState?.mutation)}
                      onApproval={(requestId, decision) =>
                        void respondChatApproval(tab.threadId, requestId, decision)
                      }
                      onAnswer={(requestId, answers, answerDetails) =>
                        void respondChatUserInput({
                          threadId: tab.threadId,
                          requestId,
                          answers,
                          answerDetails,
                        })
                      }
                      onStop={() => void interruptChatThread(tab.threadId)}
                    />
                  ) : null}
                  {!pendingRequest && !writerBlocked ? (
                    <>
                      {showingPlanDecision && visibleActionablePlan ? (
                        <ChatPlanActions
                          threadId={tab.threadId}
                          messageId={visibleActionablePlan.id}
                          content={
                            visibleActionablePlan.proposedPlan
                              ? visibleActionablePlan.content
                              : extractProposedPlan(visibleActionablePlan.content)!
                          }
                          modelControls={
                            <div className="flex min-w-0 items-center gap-1">
                              <ProviderModelEffortPicker
                                entries={providerEntries.filter(
                                  (entry) => entry.config.instanceId === selected?.instanceId,
                                )}
                                value={selected}
                                ariaLabel={t('chat.model')}
                                disabled={effortPending}
                                collisionBoundaryRef={chatViewRef}
                                onSelectModel={(value) => void selectModel(value)}
                                onSelectEffort={selectEffort}
                                onSelectFastMode={selectFastMode}
                                onSelectAuto={selectReasoningAuto}
                                onSelectVariant={selectVariant}
                              />
                            </div>
                          }
                          onDismiss={() =>
                            void useAppStore
                              .getState()
                              .dismissChatPlan(tab.threadId, visibleActionablePlan.id)
                          }
                        />
                      ) : (
                        <>
                          {dockedTasks.length > 0 && (
                            <div
                              data-chat-task-dock
                              className="relative z-0 mx-[var(--chat-composer-inset)] -mb-4"
                            >
                              {dockedTasks.map((activity) => (
                                <ChatTaskPlan
                                  key={activity.id}
                                  activity={activity}
                                  presentation="docked"
                                  onExpandedChange={() => {}}
                                />
                              ))}
                            </div>
                          )}
                          <ChatComposerBanner.Presence
                            present={Boolean(snapshot.thread.messageQueue?.items.length)}
                          >
                            {snapshot.thread.messageQueue?.items.length ? (
                              <ChatPendingMessages
                                queue={snapshot.thread.messageQueue}
                                busy={Boolean(chatState?.mutation)}
                                editDisabled={hasChatDraftContent(draft, chatState?.draftDocument)}
                                onAction={(action, messageId) => {
                                  void useAppStore
                                    .getState()
                                    .manageChatMessageQueue({
                                      threadId: tab.threadId,
                                      action,
                                      messageId,
                                    })
                                    .then(() => {
                                      if (action === 'edit')
                                        composerRef.current
                                          ?.querySelector<HTMLElement>('[contenteditable="true"]')
                                          ?.focus();
                                    });
                                }}
                              />
                            ) : null}
                          </ChatComposerBanner.Presence>
                          <ChatComposerSurface.Host>
                            <PromptInput
                              threadId={tab.threadId}
                              workspaceId={tab.workspaceId}
                              value={draft}
                              onValueChange={changeDraft}
                              onSubmit={() => send()}
                              loading={running || compactingContext || submitting}
                              allowQueue
                              onStop={() => void interruptChatThread(tab.threadId)}
                              submitDisabled={
                                !selected ||
                                Boolean(snapshot.thread.editDraft) ||
                                chatState?.mutation === 'branch' ||
                                submitting ||
                                moving ||
                                chatState?.mutation === 'compaction' ||
                                configurationPending ||
                                accountMissing
                              }
                              readOnly={submitting || moving || chatState?.mutation === 'queue'}
                              placeholder={t('chat.placeholder')}
                              aria-label={t('chat.placeholder')}
                              submitLabel={t('chat.send')}
                              stopLabel={t('chat.stop')}
                              minRows={2}
                              maxRows={9}
                              className="rounded-[22px] border-0 bg-transparent shadow-none"
                              trailingAction={
                                snapshot.thread.usage &&
                                (!snapshot.thread.usage.modelId ||
                                  snapshot.thread.usage.modelId === snapshot.thread.modelId) ? (
                                  <ChatContextMeter
                                    threadId={tab.threadId}
                                    usage={snapshot.thread.usage}
                                    canCompact={snapshot.capabilities?.compact === true}
                                    compactDisabled={
                                      running ||
                                      compactingContext ||
                                      Boolean(
                                        snapshot.thread.activeTurnId || snapshot.thread.agentTurn,
                                      ) ||
                                      submitting ||
                                      moving ||
                                      Boolean(chatState?.mutation)
                                    }
                                  />
                                ) : null
                              }
                              leadingAction={
                                <div className="flex min-w-0 flex-1 items-center gap-1">
                                  {pendingBrowserReferences.length ? (
                                    <DropdownMenu>
                                      <DropdownMenuTrigger asChild>
                                        <Button
                                          variant="ghost"
                                          size="icon-sm"
                                          disabled={submitting || moving}
                                          title={t('chatComposer.addContext')}
                                          aria-label={t('chatComposer.addContext')}
                                        >
                                          <HugeiconsIcon
                                            icon={Attachment01Icon}
                                            className="size-4"
                                            aria-hidden="true"
                                          />
                                        </Button>
                                      </DropdownMenuTrigger>
                                      <DropdownMenuContent align="start" className="w-80">
                                        <DropdownMenuLabel>
                                          {t('chatComposer.addContext')}
                                        </DropdownMenuLabel>
                                        <DropdownMenuGroup>
                                          {pendingBrowserReferences.map((reference) => (
                                            <DropdownMenuItem
                                              key={reference.id}
                                              onSelect={() => attachBrowserReference(reference)}
                                              className="items-start"
                                            >
                                              <span className="flex min-w-0 flex-col">
                                                <span className="truncate font-mono text-xs">
                                                  {reference.selector}
                                                </span>
                                                <span className="truncate text-xs text-muted-foreground">
                                                  {reference.url}
                                                </span>
                                              </span>
                                            </DropdownMenuItem>
                                          ))}
                                        </DropdownMenuGroup>
                                      </DropdownMenuContent>
                                    </DropdownMenu>
                                  ) : null}
                                  <ProviderModelEffortPicker
                                    entries={
                                      providerSelectionLocked
                                        ? providerEntries.filter(
                                            (entry) =>
                                              entry.config.instanceId === selected?.instanceId,
                                          )
                                        : providerEntries
                                    }
                                    value={selected}
                                    ariaLabel={t('chat.model')}
                                    disabled={effortPending}
                                    collisionBoundaryRef={chatViewRef}
                                    onSelectModel={(value) => void selectModel(value)}
                                    onSelectEffort={selectEffort}
                                    onSelectFastMode={selectFastMode}
                                    onSelectAuto={selectReasoningAuto}
                                    onSelectVariant={selectVariant}
                                  />
                                  <ChatAccountPicker
                                    state={providerAccountStates.find(
                                      ({ providerInstanceId }) =>
                                        providerInstanceId === selected?.instanceId,
                                    )}
                                    value={snapshot.thread.providerAccountId}
                                    locked={locked}
                                    accountMissing={accountMissing}
                                    disabled={running || configurationPending}
                                    onSelect={(value) =>
                                      void configureChatThread(tab.threadId, {
                                        field: 'providerAccount',
                                        value,
                                      })
                                    }
                                  />
                                  {snapshot.thread.interactionMode === 'plan' ? (
                                    <BubbleBurst
                                      animateEnter
                                      className="text-blue-600 dark:text-blue-400"
                                      disabled={interactionModePending}
                                      onBurst={() =>
                                        configureChatThread(tab.threadId, {
                                          field: 'interactionMode',
                                          value: 'default',
                                        })
                                      }
                                    >
                                      {({ burst, bursting }) => (
                                        <Tooltip>
                                          <TooltipTrigger asChild>
                                            <Button
                                              variant="secondary"
                                              size="icon-sm"
                                              className="relative rounded-full bg-muted text-current hover:text-current"
                                              disabled={interactionModePending || bursting}
                                              onClick={burst}
                                              aria-label={t('chatComposer.exitPlanModeLabel')}
                                              aria-pressed="true"
                                            >
                                              <HugeiconsIcon
                                                icon={Task01Icon}
                                                className="size-4"
                                                aria-hidden="true"
                                              />
                                              <span
                                                className="pointer-events-none absolute inset-0 flex items-center justify-center rounded-full bg-background text-foreground opacity-0 transition-opacity duration-150 group-hover/button:opacity-100 group-focus-visible/button:opacity-100 motion-reduce:transition-none"
                                                style={{ transitionTimingFunction: EASE_OUT_CSS }}
                                                aria-hidden="true"
                                              >
                                                <HugeiconsIcon icon={Cancel01Icon} />
                                              </span>
                                            </Button>
                                          </TooltipTrigger>
                                          <TooltipContent side="top">
                                            {t('chatComposer.exitPlanMode')}
                                          </TooltipContent>
                                        </Tooltip>
                                      )}
                                    </BubbleBurst>
                                  ) : null}
                                  {supportsAutoAcceptPermissions ? (
                                    <Tooltip>
                                      <TooltipTrigger asChild>
                                        <Button
                                          variant="ghost"
                                          size="icon-sm"
                                          className={cn(
                                            'shrink-0 rounded-full text-muted-foreground',
                                            snapshot.thread.autoAcceptPermissions &&
                                              'bg-muted text-emerald-600 hover:text-emerald-600 dark:text-emerald-400 dark:hover:text-emerald-400',
                                          )}
                                          disabled={autoAcceptPermissionsPending}
                                          aria-label={t('chat.autoAcceptPermissions')}
                                          aria-pressed={snapshot.thread.autoAcceptPermissions}
                                          onClick={() =>
                                            void updateModes({
                                              autoAcceptPermissions:
                                                !snapshot.thread.autoAcceptPermissions,
                                            })
                                          }
                                        >
                                          <HugeiconsIcon
                                            icon={ShieldCheckIcon}
                                            className="size-4"
                                            aria-hidden="true"
                                          />
                                        </Button>
                                      </TooltipTrigger>
                                      <TooltipContent side="top">
                                        {t('chat.autoAcceptPermissions')}
                                      </TooltipContent>
                                    </Tooltip>
                                  ) : null}
                                  {!compactComposer && permissionOptions.length > 0 ? (
                                    <Select
                                      value={runtimeMode}
                                      disabled={!providerKind || runtimeModePending}
                                      onValueChange={(value) => {
                                        void updateModes({ runtimeMode: value as RuntimeMode });
                                      }}
                                      className="z-20"
                                    >
                                      <SelectTrigger
                                        variant="ghost"
                                        className={cn(
                                          'h-8 w-auto max-w-48 select-none px-2.5 py-0 text-[length:var(--ui-font-size)] [&>span:last-child_svg]:size-3.5',
                                          runtimeMode === 'codex-full-access' ||
                                            runtimeMode === 'claude-bypass'
                                            ? 'text-orange-500 hover:bg-orange-500/15 hover:text-orange-500'
                                            : undefined,
                                        )}
                                        aria-label={t('chat.runtimeMode')}
                                      >
                                        <SelectValue
                                          placeholder={t('chat.runtimeMode')}
                                          className={
                                            runtimeMode === 'codex-full-access' ||
                                            runtimeMode === 'claude-bypass'
                                              ? 'text-orange-500'
                                              : undefined
                                          }
                                        />
                                      </SelectTrigger>
                                      <SelectContent className="w-[min(360px,calc(100vw-2rem))] select-none">
                                        {permissionOptions.map((option) => {
                                          const fullAccess =
                                            option.value === 'codex-full-access' ||
                                            option.value === 'claude-bypass';
                                          return (
                                            <SelectItem
                                              key={option.value}
                                              value={option.value}
                                              textValue={t(option.labelKey)}
                                              label={
                                                <>
                                                  <HugeiconsIcon
                                                    icon={permissionIcon(option.value)}
                                                    className="size-3.5 shrink-0"
                                                    aria-hidden="true"
                                                  />
                                                  <span>{t(option.labelKey)}</span>
                                                </>
                                              }
                                              className={cn(
                                                'items-start px-3 py-2.5',
                                                fullAccess &&
                                                  'text-orange-500 focus:text-orange-500',
                                              )}
                                            >
                                              <span className="flex min-w-0 items-start gap-2.5">
                                                <HugeiconsIcon
                                                  icon={permissionIcon(option.value)}
                                                  className={cn(
                                                    'mt-0.5 size-4.5 shrink-0',
                                                    fullAccess && 'text-orange-500',
                                                  )}
                                                  aria-hidden="true"
                                                />
                                                <span className="min-w-0">
                                                  <span
                                                    className={cn(
                                                      'block text-[length:var(--ui-font-size)] text-foreground',
                                                      fullAccess && 'text-orange-500',
                                                    )}
                                                  >
                                                    {t(option.labelKey)}
                                                  </span>
                                                  <span
                                                    className={cn(
                                                      'mt-0.5 block text-[length:var(--ui-font-size)] leading-4 text-muted-foreground',
                                                      fullAccess && 'text-orange-500/80',
                                                    )}
                                                  >
                                                    {t(option.descriptionKey)}
                                                  </span>
                                                </span>
                                              </span>
                                            </SelectItem>
                                          );
                                        })}
                                      </SelectContent>
                                    </Select>
                                  ) : null}
                                  {compactComposer && permissionOptions.length > 0 ? (
                                    <MorphPopover
                                      open={permissionMenuOpen}
                                      onOpenChange={setPermissionMenuOpen}
                                      className="shrink-0"
                                    >
                                      <MorphPopoverTrigger>
                                        <Button
                                          variant="ghost"
                                          size="icon-sm"
                                          disabled={!providerKind || runtimeModePending}
                                          aria-label={t('chat.runtimeMode')}
                                          title={t(
                                            permissionOptions.find(
                                              (option) => option.value === runtimeMode,
                                            )?.labelKey ?? 'chat.runtimeMode',
                                          )}
                                          className={cn(
                                            (runtimeMode === 'codex-full-access' ||
                                              runtimeMode === 'claude-bypass') &&
                                              'text-orange-500 hover:text-orange-500',
                                          )}
                                        >
                                          <HugeiconsIcon
                                            icon={permissionIcon(runtimeMode)}
                                            className="size-4"
                                            aria-hidden="true"
                                          />
                                        </Button>
                                      </MorphPopoverTrigger>
                                      <MorphPopoverContent
                                        align="start"
                                        side="top"
                                        sideOffset={8}
                                        radius={16}
                                        collisionPadding={12}
                                        collisionBoundaryRef={chatViewRef}
                                        aria-label={t('chat.runtimeMode')}
                                        className="w-64 bg-popover p-1.5 text-popover-foreground select-none"
                                      >
                                        <div className="px-2.5 py-2 text-[length:var(--ui-font-size)] text-muted-foreground">
                                          {t('chat.runtimeMode')}
                                        </div>
                                        <div
                                          role="group"
                                          aria-label={t('chat.runtimeMode')}
                                          className="flex flex-col gap-0.5"
                                        >
                                          {permissionOptions.map((option) => (
                                            <Button
                                              key={option.value}
                                              variant="ghost"
                                              disabled={!providerKind || runtimeModePending}
                                              aria-pressed={runtimeMode === option.value}
                                              className={cn(
                                                'h-auto w-full justify-start gap-2.5 px-2.5 py-2 text-[length:var(--ui-font-size)] font-normal',
                                                runtimeMode === option.value && 'bg-state-selected',
                                                (option.value === 'codex-full-access' ||
                                                  option.value === 'claude-bypass') &&
                                                  'text-orange-500 hover:text-orange-500',
                                              )}
                                              onClick={() => {
                                                setPermissionMenuOpen(false);
                                                void updateModes({
                                                  runtimeMode: option.value as RuntimeMode,
                                                });
                                              }}
                                            >
                                              <HugeiconsIcon
                                                icon={permissionIcon(option.value)}
                                                className="size-4 shrink-0"
                                                aria-hidden="true"
                                              />
                                              <span className="min-w-0 flex-1 text-left">
                                                {t(option.labelKey)}
                                              </span>
                                              {runtimeMode === option.value ? (
                                                <HugeiconsIcon
                                                  icon={Tick02Icon}
                                                  className="size-4 shrink-0"
                                                  aria-hidden="true"
                                                />
                                              ) : null}
                                            </Button>
                                          ))}
                                        </div>
                                      </MorphPopoverContent>
                                    </MorphPopover>
                                  ) : null}
                                </div>
                              }
                            />
                          </ChatComposerSurface.Host>
                        </>
                      )}
                    </>
                  ) : null}
                </ChatComposerTransition>
              </>
            )}
          </ChatComposerSurface.Shell>
        </div>
      </div>
    </ChatDetailsLayout>
  );
}

/** Returns the semantic Hugeicon used for a runtime access level. */
function permissionIcon(mode: RuntimeMode) {
  if (mode === 'codex-full-access' || mode === 'claude-bypass') return ShieldOffIcon;
  if (mode === 'codex-auto-review' || mode === 'claude-auto') return ShieldCheckIcon;
  if (mode === 'claude-accept-edits') return ShieldPlusIcon;
  return ShieldQuestionMarkIcon;
}

/** Displays active Turn elapsed time without causing the virtual Timeline to re-render each second. */
function WorkingRow({ startedAt, inline = false }: { startedAt: string; inline?: boolean }) {
  const foregroundActive = useChatForeground();
  const { t } = useTranslation();
  const textRef = useRef<HTMLSpanElement>(null);
  const label = (now = Date.now()) =>
    t('chat.workingFor', { duration: formatWorkingDuration(now - Date.parse(startedAt)) });
  useEffect(() => {
    if (!foregroundActive) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const update = () => {
      const elapsed = Date.now() - Date.parse(startedAt);
      if (textRef.current) textRef.current.textContent = label();
      timer = globalThis.setTimeout(update, workingTimerDelay(elapsed));
    };
    update();
    return () => globalThis.clearTimeout(timer);
  }, [foregroundActive, startedAt, t]);
  if (inline)
    return (
      <span ref={textRef} className="tabular-nums">
        {label()}
      </span>
    );
  return (
    <div className="flex h-8 items-center gap-3 text-sm text-muted-foreground before:h-px before:flex-1 before:bg-edge after:h-px after:flex-1 after:bg-edge">
      <span ref={textRef} className="tabular-nums">
        {label()}
      </span>
    </div>
  );
}

/** Toggles the intermediate output of one completed Turn. */
function TurnFoldRow({
  startedAt,
  durationMs,
  expandable,
  expanded,
  onExpandedChange,
}: {
  startedAt?: string;
  durationMs: number | null;
  expandable: boolean;
  expanded: boolean;
  onExpandedChange: (expanded: boolean, trigger: HTMLButtonElement) => void;
}) {
  const { t } = useTranslation();
  const label = startedAt ? (
    <WorkingRow startedAt={startedAt} inline />
  ) : durationMs === null ? (
    t('chat.worked')
  ) : (
    t('chat.workedFor', { duration: formatChatDuration(durationMs) })
  );
  if (!expandable)
    return (
      <div className="flex h-8 w-full select-none items-center justify-center gap-3 text-sm text-muted-foreground tabular-nums before:h-px before:flex-1 before:bg-edge after:h-px after:flex-1 after:bg-edge">
        {label}
      </div>
    );
  return (
    <button
      type="button"
      className="flex h-8 w-full select-none items-center justify-center gap-1.5 text-sm text-muted-foreground before:mr-2 before:h-px before:flex-1 before:bg-edge after:ml-2 after:h-px after:flex-1 after:bg-edge transition-colors hover:text-foreground focus-ring-inset"
      aria-expanded={expanded}
      onClick={(event) => onExpandedChange(!expanded, event.currentTarget)}
    >
      <span>{label}</span>
      <HugeiconsIcon
        icon={ArrowRight01Icon}
        className={cn('t-acc-chevron size-4', expanded && 'rotate-90')}
        aria-hidden="true"
      />
    </button>
  );
}

const ChatMessageRow = memo(function ChatMessageRow({
  onPresentationChange,
  message,
  terminal,
  responseFooter,
  workspaceId,
  workspacePath,
  onOpenFile,
  onPlanExpandedChange,
  onPlanStreamingSettled,
  unframedAgentNotifications = false,
  showTurnChanges = true,
  messageActions = false,
  suppressInterruption = false,
}: {
  onPresentationChange: (
    messageId: string,
    turnId: TurnId | null | undefined,
    pending: boolean,
  ) => void;
  message: ChatMessage;
  terminal: boolean;
  responseFooter?: ChatResponseFooter;
  workspaceId: WorkspaceId;
  workspacePath?: string;
  onOpenFile: (relativePath: string, line?: number, column?: number) => void;
  onPlanExpandedChange: PlanExpandedChange;
  onPlanStreamingSettled: (anchor: HTMLElement) => void;
  unframedAgentNotifications?: boolean;
  showTurnChanges?: boolean;
  messageActions?: boolean;
  suppressInterruption?: boolean;
}) {
  const { t, i18n } = useTranslation();
  const editDraft = useAppStore((state) =>
    messageActions ? state.chatThreads[message.threadId]?.snapshot?.thread.editDraft : undefined,
  );
  const editing = editDraft?.messageId === message.id;
  const user = message.role === 'user';
  const agentNotification = message.source === 'agent-notification';
  const presentation = useChatStreamingPresentation(
    message.id,
    message.content,
    !user && message.stream !== 'reasoning' && message.status === 'streaming',
    user ||
      message.stream === 'reasoning' ||
      message.status === 'failed' ||
      Boolean(message.interrupted),
  );
  useLayoutEffect(() => {
    onPresentationChange(message.id, message.turnId, !presentation.settled);
    return () => onPresentationChange(message.id, message.turnId, false);
  }, [message.id, message.turnId, onPresentationChange, presentation.settled]);
  const presentedMessage = useMemo(
    () =>
      presentation.content === message.content && presentation.settled
        ? message
        : { ...message, content: presentation.content, status: 'streaming' as const },
    [message, presentation.content, presentation.settled],
  );
  const userPresentation = useMemo(
    () => (user ? chatUserContent(presentedMessage.content) : undefined),
    [user, presentedMessage.content],
  );
  if (message.stream === 'reasoning') {
    return (
      <>
        <ReasoningMessage message={message} />
        {responseFooter ? (
          <AssistantResponseFooter footer={responseFooter} messageActions={messageActions} />
        ) : null}
      </>
    );
  }
  const displayContent = userPresentation?.content ?? presentedMessage.content;
  const showMessageBubble = !editing && (!user || displayContent.trim().length > 0);
  const collapsible =
    user && (displayContent.length > 420 || displayContent.split('\n').length > 6);
  const completedParts =
    !user && !presentedMessage.proposedPlan
      ? splitProposedPlan(presentedMessage.content)
      : undefined;
  const streamingParts =
    !user && !presentedMessage.proposedPlan && presentedMessage.status === 'streaming'
      ? splitStreamingProposedPlan(presentedMessage.content)
      : undefined;
  const parts = completedParts ?? streamingParts;
  const plan =
    !user && presentedMessage.proposedPlan ? presentedMessage.content.trim() : parts?.plan;
  const showFooter = user || Boolean(responseFooter && presentation.settled);
  const supplemental = (
    <>
      {message.interrupted && !suppressInterruption ? (
        <p className="text-muted-foreground">{t('chatResponse.interrupted')}</p>
      ) : null}
      {!user && message.document?.images.length ? (
        <div className="my-2 flex flex-wrap gap-2">
          {message.document.images.map((image) => (
            <ChatImagePreview
              key={image.id}
              threadId={message.threadId}
              image={image}
              variant="message"
            />
          ))}
        </div>
      ) : null}
      {!user
        ? message.document?.contexts.map((context) => (
            <details key={context.id} className="my-1 text-xs">
              <summary>{context.label}</summary>
              <pre className="whitespace-pre-wrap">{context.text}</pre>
            </details>
          ))
        : null}
    </>
  );
  if (plan !== undefined)
    return (
      <div className="group/message min-w-0 space-y-3 px-1">
        {parts?.before ? (
          <ChatMarkdown
            content={parts.before}
            streaming={false}
            threadId={message.threadId}
            codeBlockStateKey={`${message.id}:before`}
            workspaceId={workspaceId}
            workspacePath={workspacePath}
            onOpenFile={onOpenFile}
          />
        ) : null}
        <ChatPlanCard
          message={presentedMessage}
          content={plan}
          workspaceId={workspaceId}
          workspacePath={workspacePath}
          onOpenFile={onOpenFile}
          onExpandedChange={(expanded, anchor) =>
            onPlanExpandedChange(message.id, expanded, anchor)
          }
          onStreamingSettled={onPlanStreamingSettled}
        />
        {parts?.after ? (
          <ChatMarkdown
            content={parts.after}
            streaming={presentedMessage.status === 'streaming'}
            threadId={message.threadId}
            codeBlockStateKey={`${message.id}:after`}
            workspaceId={workspaceId}
            workspacePath={workspacePath}
            onOpenFile={onOpenFile}
          />
        ) : null}
        {supplemental}
        {showFooter && responseFooter ? (
          <AssistantResponseFooter footer={responseFooter} messageActions={messageActions} />
        ) : null}
      </div>
    );
  const body = (
    <>
      {agentNotification ? (
        <div className="mb-1 flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
          <HugeiconsIcon icon={Task01Icon} className="size-3.5" aria-hidden="true" />
          {t('chat.agents.notification')}
        </div>
      ) : null}
      {parts?.before ? (
        <ChatMarkdown
          content={parts.before}
          streaming={false}
          threadId={message.threadId}
          codeBlockStateKey={`${message.id}:before`}
          workspaceId={workspaceId}
          workspacePath={workspacePath}
          onOpenFile={onOpenFile}
        />
      ) : null}
      {plan !== undefined ? (
        <ChatPlanCard
          message={presentedMessage}
          content={plan}
          workspaceId={workspaceId}
          workspacePath={workspacePath}
          onOpenFile={onOpenFile}
          onExpandedChange={(expanded, anchor) =>
            onPlanExpandedChange(message.id, expanded, anchor)
          }
          onStreamingSettled={onPlanStreamingSettled}
        />
      ) : (
        <ChatMarkdown
          content={displayContent}
          codeBlockVariant={user ? 'compact' : 'default'}
          streaming={presentedMessage.status === 'streaming'}
          threadId={message.threadId}
          codeBlockStateKey={`${message.id}:body`}
          workspaceId={workspaceId}
          workspacePath={workspacePath}
          document={user && !userPresentation?.wrapped ? message.document : undefined}
          onOpenFile={onOpenFile}
        />
      )}
      {parts?.after ? (
        <ChatMarkdown
          content={parts.after}
          streaming={presentedMessage.status === 'streaming'}
          threadId={message.threadId}
          codeBlockStateKey={`${message.id}:after`}
          workspaceId={workspaceId}
          workspacePath={workspacePath}
          onOpenFile={onOpenFile}
        />
      ) : null}
      {supplemental}
    </>
  );
  return (
    <Message
      from={agentNotification ? 'assistant' : message.role}
      animateIn={false}
      className="group/message"
    >
      <MessageContent>
        {editing ? <ChatMessageEditor key={message.id} message={message} /> : null}
        {user && !editing ? (
          <UserMessageAttachments
            message={message}
            mentionedFiles={userPresentation?.mentionedFiles}
          />
        ) : null}
        {showMessageBubble ? (
          <MessageBubble
            variant={user && !agentNotification ? 'soft' : 'ghost'}
            className={cn(
              agentNotification && !unframedAgentNotifications && 'border border-edge bg-well',
            )}
          >
            <MessageBubbleContent
              className={cn(
                !user && 'w-full max-w-none',
                message.status === 'failed' && 'text-destructive',
              )}
            >
              {collapsible ? (
                <MessageBubbleCollapsible
                  collapsedLines={4}
                  moreLabel={t('chat.showFullMessage')}
                  lessLabel={t('chat.showLess')}
                >
                  {body}
                </MessageBubbleCollapsible>
              ) : (
                body
              )}
            </MessageBubbleContent>
          </MessageBubble>
        ) : null}
        {!user && terminal && showTurnChanges && (message.logicalTurnId ?? message.turnId) && (
          <ChatTurnChanges
            workspaceId={workspaceId}
            threadId={message.threadId}
            turnId={(message.logicalTurnId ?? message.turnId)!}
          />
        )}
        {showFooter ? (
          <MessageFooter
            data-chat-response-footer={user ? undefined : message.id}
            className="opacity-100 transition-opacity duration-150 [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover/message:opacity-100 [@media(hover:hover)]:group-focus-within/message:opacity-100"
          >
            <MessageTimestamp
              value={user ? message.createdAt : (responseFooter?.completedAt ?? message.updatedAt)}
              locale={i18n.resolvedLanguage}
            />
            {showMessageBubble ? (
              <CopyMessageButton
                content={user ? displayContent : message.content}
                label={t('chat.copyMessage')}
              />
            ) : null}
            {messageActions ? <ChatMessageActions message={message} terminal={terminal} /> : null}
          </MessageFooter>
        ) : null}
      </MessageContent>
    </Message>
  );
});

/** Response actions belong to the settled response tail, including trailing tool rows. */
function AssistantResponseFooter({
  footer,
  messageActions = false,
}: {
  footer: ChatResponseFooter;
  messageActions?: boolean;
}) {
  const { t, i18n } = useTranslation();
  return (
    <MessageFooter
      data-chat-response-footer={footer.message.id}
      className="opacity-100 transition-opacity duration-150 [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover/message:opacity-100 [@media(hover:hover)]:group-focus-within/message:opacity-100"
    >
      <MessageTimestamp value={footer.completedAt} locale={i18n.resolvedLanguage} />
      <CopyMessageButton content={footer.message.content} label={t('chat.copyMessage')} />
      {messageActions ? <ChatMessageActions message={footer.message} terminal /> : null}
    </MessageFooter>
  );
}

/** Keeps durable attachments above the user bubble while inline references remain in the message text. */
function UserMessageAttachments({
  message,
  mentionedFiles = [],
}: {
  message: ChatMessage;
  mentionedFiles?: UserMentionedFile[];
}) {
  const document = message.document ?? { version: 1, contexts: [], images: [] };
  const existingNames = new Set([
    ...document.images.map((image) => image.name),
    ...(document.files ?? []).map((file) => file.name),
  ]);
  const fallbackFiles = mentionedFiles.filter((file) => !existingNames.has(file.name));
  const inlineContextIds = new Set(
    resolveInlineRanges(message.content, document).map(({ contextId }) => contextId),
  );
  const attachments = document.contexts.filter(({ id }) => !inlineContextIds.has(id));
  const browserAnnotations = attachments.filter((context) => Boolean(context.browserAnnotation));
  const browserAnnotationImageIds = new Set(
    browserAnnotations.map((context) => context.browserAnnotation?.imageId).filter(Boolean),
  );
  if (
    !document.images.length &&
    !document.files?.length &&
    !attachments.length &&
    !fallbackFiles.length
  )
    return null;
  return (
    <div
      data-slot="chat-message-attachments"
      className="app-scrollbar flex max-w-[82%] items-end gap-2 overflow-x-auto pb-0.5"
    >
      {fallbackFiles.map((file) => (
        <span key={file.name} className={ATTACHMENT_CHIP_CLASS} title={file.name}>
          <FileTypeIcon path={file.name} className="size-4 shrink-0" />
          <span className="truncate">{file.name}</span>
        </span>
      ))}
      {document.images
        .filter((image) => !browserAnnotationImageIds.has(image.id))
        .map((image) => (
          <ChatImagePreview
            key={image.id}
            threadId={message.threadId}
            image={image}
            variant="user-message"
          />
        ))}
      {browserAnnotations.length ? (
        <BrowserAnnotationAttachments
          threadId={message.threadId}
          contexts={browserAnnotations}
          images={document.images}
          variant="message"
        />
      ) : null}
      {document.files?.map((file) => (
        <UserFileAttachment key={file.id} file={file} />
      ))}
      {attachments
        .filter((context) => !context.browserAnnotation)
        .map((context) => (
          <UserContextAttachment key={context.id} context={context} />
        ))}
    </div>
  );
}

function UserFileAttachment({ file }: { file: ChatFile }) {
  return (
    <span className={ATTACHMENT_CHIP_CLASS} title={file.name}>
      <FileTypeIcon path={file.name} className="size-4 shrink-0" />
      <span className="flex min-w-0 flex-col gap-1">
        <span className="truncate">{file.name}</span>
        <span className="leading-none text-muted-foreground">{chatFileTypeLabel(file)}</span>
      </span>
    </span>
  );
}

function UserContextAttachment({ context }: { context: ChatContext }) {
  return (
    <span className={ATTACHMENT_CHIP_CLASS} title={context.label}>
      {context.kind === 'file' ? (
        <FileTypeIcon
          path={context.label}
          directory={context.pathKind === 'directory'}
          className="size-4 shrink-0"
        />
      ) : (
        <HugeiconsIcon
          icon={Attachment01Icon}
          className="size-4 shrink-0 text-muted-foreground"
          aria-hidden="true"
        />
      )}
      <span className="truncate">{context.label}</span>
    </span>
  );
}

/** Keeps completed reasoning compact while retaining its full text in an animated disclosure. */
function ReasoningMessage({ message }: { message: ChatMessage }) {
  const { t } = useTranslation();
  const [expandedItems, setExpandedItems] = useChatDisclosureIds(message.threadId);
  const disclosureId = `reasoning:${message.id}`;
  const expanded = expandedItems.has(disclosureId);
  if (!message.content.trim()) return null;
  return (
    <div className="text-muted-foreground">
      <button
        type="button"
        className="flex min-h-7 items-center gap-1.5 rounded-md py-1 pr-2 text-left hover:text-foreground focus-ring-inset"
        aria-expanded={expanded}
        onClick={() =>
          setExpandedItems((current) => {
            const next = new Set(current);
            if (expanded) next.delete(disclosureId);
            else next.add(disclosureId);
            return next;
          })
        }
      >
        {message.status === 'streaming' ? (
          <ThinkingShimmer className="font-normal">{t('chat.thinking')}</ThinkingShimmer>
        ) : (
          <span className="font-normal">{t('chatResponse.thought')}</span>
        )}
        <HugeiconsIcon
          icon={ArrowRight01Icon}
          className={cn('t-acc-chevron size-3.5', expanded && 'rotate-90')}
          aria-hidden="true"
        />
      </button>
      <ChatDisclosureMotion open={expanded}>
        <div className="app-scrollbar max-h-52 overflow-auto whitespace-pre-wrap py-2">
          {message.content}
        </div>
      </ChatDisclosureMotion>
    </div>
  );
}

/** Shows a compact timestamp with the full local date available on hover or focus. */
function MessageTimestamp({ value, locale }: { value: string; locale?: string }) {
  const date = new Date(value);
  const short = new Intl.DateTimeFormat(locale, { hour: 'numeric', minute: '2-digit' }).format(
    date,
  );
  const full = new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'medium' }).format(
    date,
  );
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <time dateTime={value} className="tabular-nums">
          {short}
        </time>
      </TooltipTrigger>
      <TooltipContent side="top">{full}</TooltipContent>
    </Tooltip>
  );
}

/** Copies the source message through the narrow desktop Clipboard bridge. */
function CopyMessageButton({ content, label }: { content: string; label: string }) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <CopyFeedbackButton
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label={label}
          onCopy={() => window.hearth.clipboard.writeText(content)}
        />
      </TooltipTrigger>
      <TooltipContent side="top">{label}</TooltipContent>
    </Tooltip>
  );
}

/** Retains one formatter per language: constructing an `Intl` formatter carries ICU setup cost,
 * and Tool group rows format their summary on every render the Timeline commits while scrolling. */
const toolSummaryFormatters = new Map<string, Intl.ListFormat>();
function toolSummaryFormatter(language: string | undefined): Intl.ListFormat {
  const key = language ?? '';
  const retained = toolSummaryFormatters.get(key);
  if (retained) return retained;
  const formatter = new Intl.ListFormat(language, { style: 'short', type: 'conjunction' });
  toolSummaryFormatters.set(key, formatter);
  return formatter;
}

/** Keeps the live work phase in a bounded window while honoring explicit disclosure choices. */
function ToolActivityGroup({
  groupId,
  threadId,
  members,
  live,
  previewActivities,
  summary,
  expanded,
  onExpandedChange,
}: {
  groupId: string;
  threadId: ThreadId;
  members: OrderedTimelineRow[];
  live: boolean;
  previewActivities: ChatActivity[];
  summary: ChatToolGroupSummary;
  expanded: boolean;
  onExpandedChange: (expanded: boolean, trigger: HTMLElement) => void;
}) {
  const { t, i18n } = useTranslation();
  const detailsId = useId();
  const reduceMotion = useReducedMotion() ?? false;
  const [ids, setIds] = useChatDisclosureIds(threadId);
  const scrollPosition = useChatWorkScroll(threadId, groupId);
  const collapsed = ids.has(`collapsed:${groupId}`);
  const previewIds = useChatToolPreview(threadId, groupId, previewActivities);
  // Collapsing hides history, never unfinished work. Explicit choices also bypass the
  // preview delay so a recently revealed running call stays visible after collapse or remount.
  const visibleMembers = expanded
    ? members
    : members.filter(
        (member) =>
          (member.type === 'activity' &&
            (collapsed || previewIds.has(member.value.id)) &&
            (member.value.status === 'pending' || member.value.status === 'running')) ||
          (member.type === 'message' && member.value.status === 'streaming') ||
          isTimelineMemberInspected(member, ids) ||
          (!collapsed && ids.has(`held:${groupId}:${member.id}`)),
      );
  const onReadingChange = useCallback(
    (reading: boolean) =>
      setIds((current) => {
        const key = `reading:${groupId}`;
        if (current.has(key) === reading) return current;
        const next = new Set(current);
        if (reading) {
          next.add(key);
          for (const member of visibleMembers) next.add(`held:${groupId}:${member.id}`);
        } else {
          next.delete(key);
          for (const id of next) if (id.startsWith(`held:${groupId}:`)) next.delete(id);
        }
        return next;
      }),
    [groupId, setIds, visibleMembers],
  );
  const hasMembers = visibleMembers.length > 0;
  const [presence, setPresence] = useState({ scope: scrollPosition, open: false });
  const bodyRef = useRef<HTMLDivElement>(null);
  const bodyHeight = useRef(0);
  const awaitingPreview = previewActivities.length > 0;
  useLayoutEffect(() => {
    if (hasMembers) {
      bodyHeight.current = bodyRef.current?.offsetHeight ?? 0;
      setPresence((current) =>
        current.scope === scrollPosition && current.open
          ? current
          : { scope: scrollPosition, open: true },
      );
      const observer = new ResizeObserver(() => {
        bodyHeight.current = bodyRef.current?.offsetHeight ?? 0;
      });
      if (bodyRef.current) observer.observe(bodyRef.current);
      return () => observer.disconnect();
    }
    if (collapsed || presence.scope !== scrollPosition) {
      setPresence({ scope: scrollPosition, open: false });
      return;
    }
    if (!presence.open || awaitingPreview) return;
    // Hold only the empty shell between calls; completed tools never retain a running label.
    const timer = setTimeout(
      () => setPresence({ scope: scrollPosition, open: false }),
      CHAT_TOOL_PREVIEW_CLOSE_DELAY_MS,
    );
    return () => clearTimeout(timer);
  }, [hasMembers, collapsed, scrollPosition, presence.open, presence.scope, awaitingPreview]);
  const open = hasMembers || (!collapsed && presence.scope === scrollPosition && presence.open);
  const active =
    live ||
    previewActivities.some(
      (activity) => activity.status === 'pending' || activity.status === 'running',
    );
  const soleAction = summary.actions.length === 1 ? summary.actions[0] : undefined;
  const icon =
    soleAction?.action === 'read'
      ? File01Icon
      : soleAction?.action === 'edit'
        ? PencilLineIcon
        : soleAction?.action === 'run'
          ? ComputerTerminal01Icon
          : soleAction?.action === 'search'
            ? Search01Icon
            : Wrench01Icon;
  const labels = summary.actions.map(({ action, count }) =>
    t(`chatResponse.${active ? 'toolSummaryActive' : 'toolSummary'}.${action}`, { count }),
  );
  const label = toolSummaryFormatter(i18n.resolvedLanguage).format(labels);
  return (
    <div className="relative text-sm">
      <div className="chat-tool-tree-header" data-tree-visible={open || undefined}>
        <button
          type="button"
          className="flex min-h-6 w-full items-center gap-1.5 rounded-lg px-0.5 py-0.5 text-left text-muted-foreground transition-colors duration-150 hover:bg-state-hover hover:text-foreground focus-ring-inset"
          aria-controls={open ? detailsId : undefined}
          aria-expanded={expanded}
          aria-label={summary.failed ? `${label}, ${t('chatResponse.failed')}` : label}
          onClick={(event) => onExpandedChange(!expanded, event.currentTarget)}
        >
          <span className="flex size-6 shrink-0 items-center justify-center">
            <HugeiconsIcon
              icon={icon}
              className="size-4 text-muted-foreground"
              aria-hidden="true"
            />
          </span>
          <style>{TEXT_SHIMMER_KEYFRAMES}</style>
          <span
            className={cn('min-w-0 flex-1 truncate', active && TEXT_SHIMMER_CLASS_NAME)}
            style={active ? textShimmerStyle(1.8) : undefined}
          >
            {label}
          </span>
          {summary.failed ? (
            <HugeiconsIcon
              icon={CancelCircleIcon}
              className="size-3.5 shrink-0 text-destructive"
              aria-hidden="true"
            />
          ) : null}
          <HugeiconsIcon
            icon={ArrowRight01Icon}
            className={cn('t-acc-chevron mr-1 size-3.5 shrink-0', expanded && 'rotate-90')}
            aria-hidden="true"
          />
        </button>
      </div>
      <AnimatePresence initial={false} mode="popLayout" custom={collapsed && !reduceMotion}>
        {open ? (
          <motion.div
            ref={bodyRef}
            key="work-body"
            className="chat-tool-tree-scroll relative z-[1] w-full"
            initial={
              reduceMotion || !expanded
                ? false
                : { clipPath: 'inset(0 0 100% 0)', opacity: 0, y: -2 }
            }
            animate={{ clipPath: 'inset(0 0 0% 0)', opacity: 1, y: 0 }}
            exit="closed"
            variants={{
              closed: (manual: boolean) =>
                manual
                  ? {
                      clipPath: 'inset(0 0 100% 0)',
                      opacity: 0,
                      y: -2,
                      transition: {
                        duration: CHAT_DISCLOSURE_EXIT_DURATION_MS / 1_000,
                        ease: EASE_OUT,
                      },
                    }
                  : { opacity: 0, transition: { duration: 0 } },
            }}
            transition={
              reduceMotion || !expanded
                ? { duration: 0 }
                : {
                    duration: CHAT_DISCLOSURE_ENTER_DURATION_MS / 1_000,
                    ease: EASE_OUT,
                  }
            }
          >
            {hasMembers ? (
              <ToolActivityList
                members={visibleMembers}
                scrollPosition={scrollPosition}
                following={
                  !expanded &&
                  !ids.has(`reading:${groupId}`) &&
                  !visibleMembers.some((member) => isTimelineMemberInspected(member, ids))
                }
                onReadingChange={onReadingChange}
                detailsId={detailsId}
                label={label}
              />
            ) : (
              <div
                id={detailsId}
                role="region"
                aria-label={label}
                style={{ height: bodyHeight.current }}
              />
            )}
          </motion.div>
        ) : null}
      </AnimatePresence>
    </div>
  );
}

function ToolActivityList({
  members,
  following,
  onReadingChange,
  scrollPosition,
  detailsId,
  label,
}: {
  members: OrderedTimelineRow[];
  following: boolean;
  scrollPosition: ReturnType<typeof useChatWorkScroll>;
  onReadingChange(reading: boolean): void;
  detailsId: string;
  label: string;
}) {
  const detailsRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const restoredPositionRef = useRef<typeof scrollPosition | null>(null);
  const [scrollHints, setScrollHints] = useState({ above: false, below: false });
  const syncScrollHints = useCallback(() => {
    const details = detailsRef.current;
    if (!details) return;
    const above = details.scrollTop > 1;
    const below = details.scrollTop + details.clientHeight < details.scrollHeight - 1;
    setScrollHints((current) =>
      current.above === above && current.below === below ? current : { above, below },
    );
  }, []);

  const savePosition = useCallback(() => {
    const el = detailsRef.current;
    if (!el) return;
    const top = el.getBoundingClientRect().top;
    const first = [...(contentRef.current?.children ?? [])].find(
      (child) => child.getBoundingClientRect().bottom > top,
    );
    scrollPosition.top = el.scrollTop;
    scrollPosition.anchor = (first as HTMLElement | undefined)?.dataset.workMember;
    scrollPosition.offset = first ? first.getBoundingClientRect().top - top : 0;
  }, [scrollPosition]);
  useLayoutEffect(() => {
    const details = detailsRef.current;
    if (!details) return;
    if (following) details.scrollTop = details.scrollHeight;
    else if (restoredPositionRef.current !== scrollPosition) {
      // Restore once per mounted group scope. Content updates can commit before the native
      // scroll event saves a user's movement, so restoring again would overwrite the live position.
      const anchor = [...(contentRef.current?.children ?? [])].find(
        (child) => (child as HTMLElement).dataset.workMember === scrollPosition.anchor,
      );
      if (anchor)
        details.scrollTop +=
          anchor.getBoundingClientRect().top -
          details.getBoundingClientRect().top -
          scrollPosition.offset;
      else details.scrollTop = scrollPosition.top;
    }
    restoredPositionRef.current = scrollPosition;
    savePosition();
    syncScrollHints();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => {
      if (following) details.scrollTop = details.scrollHeight;
      syncScrollHints();
      savePosition();
    });
    observer.observe(details);
    if (contentRef.current) observer.observe(contentRef.current);
    return () => observer.disconnect();
  }, [members, following, syncScrollHints, savePosition, scrollPosition]);

  return (
    <>
      <div
        ref={detailsRef}
        id={detailsId}
        role="region"
        aria-label={label}
        tabIndex={0}
        onWheel={(event) => {
          if (event.deltaY < 0) onReadingChange(true);
        }}
        onKeyDown={(event) => {
          if (['ArrowUp', 'PageUp', 'Home'].includes(event.key)) onReadingChange(true);
        }}
        onScroll={(event) => {
          syncScrollHints();
          savePosition();
          const el = event.currentTarget;
          onReadingChange(el.scrollTop + el.clientHeight < el.scrollHeight - 2);
        }}
        className="app-scrollbar max-h-[min(24rem,40vh)] overflow-y-auto overscroll-y-auto focus-ring-inset [scrollbar-gutter:stable]"
      >
        <div ref={contentRef}>
          {members.map((member, index) => (
            <div key={member.id} data-work-member={member.id} className="pb-2 last:pb-0">
              {member.type === 'activity' ? (
                <ToolActivityRow activity={member.value} treeLast={index === members.length - 1} />
              ) : (
                <ReasoningMessage message={member.value} />
              )}
            </div>
          ))}
        </div>
      </div>
      <div
        aria-hidden="true"
        className="chat-tool-tree-scroll-fade chat-tool-tree-scroll-fade-top"
        data-visible={scrollHints.above || undefined}
      />
      <div
        aria-hidden="true"
        className="chat-tool-tree-scroll-fade chat-tool-tree-scroll-fade-bottom"
        data-visible={scrollHints.below || undefined}
      />
    </>
  );
}

/** Keeps file navigation and disclosure as separate controls with a complete copyable path. */
function ToolPathChip({ path, threadId }: { path: ChatToolPathPresentation; threadId: ThreadId }) {
  const { t } = useTranslation();
  const { workspaceId, onOpenFile } = useChatToolWorkspace(threadId);
  const external = !path.relativePath && /^(?:\/|[A-Za-z]:[\\/])/.test(path.fullPath);
  const canOpen = !path.directory && Boolean(path.relativePath || (workspaceId && external));
  const content = (
    <>
      <FileTypeIcon
        path={path.displayPath}
        directory={path.directory}
        className="size-4 shrink-0"
      />
      <span className="min-w-0 truncate font-mono" title={path.fullPath}>
        {path.displayPath}
      </span>
    </>
  );
  return (
    <span className="group/path flex min-w-0 max-w-full items-center gap-0.5">
      {canOpen ? (
        <button
          type="button"
          className="flex min-w-0 items-center gap-1 rounded-md bg-sunken px-1.5 py-0.5 text-left text-foreground hover:bg-state-hover hover:text-foreground focus-ring-inset"
          title={path.fullPath}
          aria-label={t('chatResponse.openFilePath', { path: path.displayPath })}
          onClick={(event) => {
            event.stopPropagation();
            onOpenFile(path.relativePath ?? path.fullPath);
          }}
          onKeyDown={(event) => event.stopPropagation()}
        >
          {content}
        </button>
      ) : (
        <span
          className="flex min-w-0 items-center gap-1 rounded-md bg-sunken px-1.5 py-0.5 text-foreground"
          title={path.fullPath}
        >
          {content}
        </span>
      )}
      <CopyFeedbackButton
        type="button"
        variant="ghost"
        size="icon-xs"
        className="size-auto shrink-0 rounded p-0.5 text-muted-foreground opacity-0 transition-opacity group-hover/path:opacity-100 focus-visible:opacity-100"
        aria-label={t('chatResponse.copyFilePath', { path: path.fullPath })}
        onClick={(event) => event.stopPropagation()}
        onCopy={() => window.hearth.clipboard.writeText(path.fullPath)}
        onKeyDown={(event) => event.stopPropagation()}
      />
    </span>
  );
}

/** Renders normalized and legacy tool Activities with the same compact visual vocabulary. */
const ToolActivityRow = memo(function ToolActivityRow({
  activity,
  treeLast,
}: {
  activity: ChatActivity;
  treeLast?: boolean;
}) {
  const { t } = useTranslation();
  const [expandedItems, setExpandedItems] = useChatDisclosureIds(activity.threadId);
  const expanded = expandedItems.has(activity.id);
  const setExpanded = (update: (value: boolean) => boolean) =>
    setExpandedItems((items) => {
      const next = new Set(items);
      if (update(items.has(activity.id))) next.add(activity.id);
      else next.delete(activity.id);
      return next;
    });
  const waiting = useAppStore((state) => {
    const snapshot = state.chatThreads[activity.threadId]?.snapshot;
    return toolAwaitsApproval(
      activity,
      snapshot?.pendingInteractions ?? snapshot?.activities ?? [],
    );
  });
  const shimmering = waiting || activity.status === 'running';
  const tool = resolveChatToolPresentation(activity);
  const { workspacePath } = useChatToolWorkspace(activity.threadId);
  const commandActions = tool?.itemType === 'command' ? resolveChatCommandActions(tool) : [];
  const action = tool?.action ?? 'tool';
  const outputLines = chatToolOutputLines(activity, tool);
  const fileChanges =
    tool?.itemType === 'file-change' ? resolveChatToolFileChanges(activity, tool) : [];
  const fileStats = fileChanges.reduce(
    (total, change) => {
      const stats = summarizeChatDiff(change.diff);
      return {
        additions: total.additions + stats.additions,
        deletions: total.deletions + stats.deletions,
      };
    },
    { additions: 0, deletions: 0 },
  );
  const toolPath = resolveChatToolPath(
    tool?.itemType === 'file-change'
      ? fileChanges.length === 1
        ? fileChanges[0]?.path
        : tool.changedFiles?.length === 1
          ? tool.changedFiles[0]
          : undefined
      : tool?.itemType === 'file-read' ||
          tool?.itemType === 'image-view' ||
          (tool?.action === 'read' && tool.itemType !== 'command')
        ? tool.target
        : undefined,
    workspacePath,
    Boolean(tool?.itemType === 'file-read' && /^(?:list|ls)/i.test(tool.toolName)),
  );
  const search = resolveChatToolSearch(tool);
  const web = tool?.webSearch;
  const webTarget = web?.url ?? web?.pattern ?? web?.queries.join(' · ');
  const target =
    tool?.itemType === 'file-change'
      ? fileChanges.length === 1
        ? fileChanges[0]!.path
        : fileChanges.length > 1
          ? t('chatResponse.changedFileCount', { count: fileChanges.length })
          : tool.target
      : (tool?.target ?? activity.detail);
  const actionTitle = web
    ? t(
        `chatResponse.webActions.${web.operation}.${activity.status === 'running' ? 'active' : activity.status === 'done' ? 'complete' : 'idle'}`,
      )
    : action === 'tool'
      ? (tool?.title ??
        (activity.title === 'Tool' ? tool?.toolName : activity.title) ??
        activity.title)
      : t(chatToolActionLabel(action, activity.status));
  const icon =
    action === 'read'
      ? File01Icon
      : action === 'edit'
        ? PencilLineIcon
        : action === 'run'
          ? ComputerTerminal01Icon
          : action === 'search'
            ? Search01Icon
            : Wrench01Icon;
  const detail = [
    activity.detail || tool?.detail,
    typeof tool?.exitCode === 'number'
      ? `${t('chatResponse.exitCode')}: ${tool.exitCode}`
      : undefined,
    tool?.changedFiles?.join('\n'),
  ]
    .filter(Boolean)
    .join('\n');
  const expandable = Boolean(
    detail ||
    (web && (web.queries.length > 0 || web.url || web.pattern || web.results.length > 0)) ||
    tool?.result ||
    tool?.input ||
    tool?.itemType === 'image-view' ||
    fileChanges.length > 0,
  );
  const compactLifecycle = tool?.itemType === 'command' || tool?.itemType === 'file-change';
  const stateIcon =
    activity.status === 'done' && compactLifecycle
      ? undefined
      : activity.status === 'done'
        ? CheckmarkCircle02Icon
        : activity.status === 'failed'
          ? CancelCircleIcon
          : activity.status === 'resolved'
            ? MinusSignIcon
            : undefined;
  if (tool?.itemType === 'command' && commandActions.length > 0)
    return (
      <CommandActivityRows
        activity={activity}
        actions={commandActions}
        treeLast={treeLast}
        detail={detail}
        expandedItems={expandedItems}
        shimmering={shimmering}
        setExpandedItems={setExpandedItems}
      />
    );
  return (
    <div
      className={cn('min-w-0', treeLast !== undefined && 'chat-tool-tree-step')}
      data-last={treeLast || undefined}
    >
      <div
        role={expandable ? 'button' : undefined}
        tabIndex={expandable ? 0 : undefined}
        aria-label={
          expandable ? t('chatResponse.toggleToolDetails', { tool: actionTitle }) : undefined
        }
        aria-expanded={expandable ? expanded : undefined}
        onClick={expandable ? () => setExpanded((value) => !value) : undefined}
        onKeyDown={
          expandable
            ? (event) => {
                if (event.target !== event.currentTarget) return;
                if (event.key !== 'Enter' && event.key !== ' ') return;
                event.preventDefault();
                setExpanded((value) => !value);
              }
            : undefined
        }
        className={cn(
          'flex min-h-7 w-full min-w-0 items-center gap-1.5 rounded-lg px-0.5 py-0.5 text-left leading-5',
          expandable && 'cursor-pointer hover:bg-state-hover focus-ring-inset',
        )}
      >
        <span className="flex shrink-0 items-center gap-1.5 rounded-md text-left">
          <span className="flex size-6 shrink-0 items-center justify-center">
            <HugeiconsIcon
              icon={icon}
              className="size-4 text-muted-foreground"
              aria-hidden="true"
            />
          </span>
          <style>{TEXT_SHIMMER_KEYFRAMES}</style>
          <span
            data-approval-shimmer={waiting || undefined}
            data-tool-running={activity.status === 'running' || undefined}
            className={cn(
              'shrink-0 font-normal',
              shimmering ? TEXT_SHIMMER_CLASS_NAME : 'text-muted-foreground',
            )}
            style={shimmering ? textShimmerStyle(1.8) : undefined}
          >
            {actionTitle}
          </span>
        </span>
        {webTarget ? (
          <span className="min-w-0 flex-1 truncate text-muted-foreground" title={webTarget}>
            {web && !web.url && web.queries.length > 1 ? (
              webTarget
            ) : (
              <WebSearchTarget value={webTarget} />
            )}
          </span>
        ) : web?.operation === 'unknown' && activity.status === 'running' ? (
          <span className="min-w-0 flex-1 truncate text-muted-foreground">
            {t('toolDetails.waitingForWebDetails')}
          </span>
        ) : toolPath ? (
          <ToolPathChip path={toolPath} threadId={activity.threadId} />
        ) : search ? (
          <span
            className="min-w-0 flex-1 truncate text-muted-foreground"
            title={[search.query, search.scope].filter(Boolean).join(' · ')}
          >
            {search.query}
            {search.scope ? ` · ${search.scope}` : ''}
          </span>
        ) : target ? (
          <span className="min-w-0 flex-1 truncate text-muted-foreground" title={target}>
            {target}
          </span>
        ) : null}
        {tool?.itemType === 'file-change' ? (
          <DiffStats additions={fileStats.additions} deletions={fileStats.deletions} />
        ) : outputLines ? (
          <span className="ml-auto shrink-0 text-muted-foreground tabular-nums">
            {t(
              outputLines.truncated ? 'chatResponse.shownOutputLines' : 'chatResponse.outputLines',
              { count: outputLines.count },
            )}
          </span>
        ) : null}
        <span className="sr-only">
          {t(`chatResponse.${waiting ? 'approval' : activity.status}`)}
        </span>
        {stateIcon ? (
          <HugeiconsIcon
            icon={stateIcon}
            className={cn(
              'size-4 shrink-0',
              activity.status === 'failed' ? 'text-destructive' : 'text-muted-foreground',
            )}
            aria-label={t(
              `chatResponse.${activity.payload.status === 'declined' ? 'decline' : activity.status}`,
            )}
          />
        ) : null}
        {expandable ? (
          <span
            className={cn(
              'shrink-0 rounded p-0.5 text-muted-foreground',
              !outputLines && tool?.itemType !== 'file-change' && 'ml-auto',
            )}
          >
            <HugeiconsIcon
              icon={ArrowRight01Icon}
              className={cn('t-acc-chevron size-3.5', expanded && 'rotate-90')}
              aria-hidden="true"
            />
          </span>
        ) : null}
      </div>
      <ChatDisclosureMotion open={expanded}>
        <ChatToolDetails activity={activity} detail={detail} />
      </ChatDisclosureMotion>
    </div>
  );
});

/** Renders Provider-parsed reads and searches while retaining Shell details for unknown commands. */
function CommandActivityRows({
  activity,
  actions,
  treeLast,
  detail,
  expandedItems,
  shimmering,
  setExpandedItems,
}: {
  activity: ChatActivity;
  actions: ChatCommandAction[];
  treeLast?: boolean;
  detail: string;
  expandedItems: ReadonlySet<string>;
  shimmering: boolean;
  setExpandedItems: (update: (current: Set<string>) => Set<string>) => void;
}) {
  const { t } = useTranslation();
  const { workspacePath } = useChatToolWorkspace(activity.threadId);
  // Structured actions describe a command; they do not carry individual execution results.
  const compound = actions.length > 1;
  const actionStatus = compound ? 'pending' : activity.status;
  const actionShimmering = !compound && shimmering;
  const outputLines = chatToolOutputLines(activity, resolveChatToolPresentation(activity));
  const disclosureIds = actions.map((_, index) => `${activity.id}:command-action:${index}`);
  const toggleAction = (disclosureId: string) =>
    setExpandedItems((items) => {
      const next = new Set(items);
      const closing = items.has(disclosureId);
      // One command has one result. Keep it attached to the selected parsed action instead of
      // duplicating the result or leaving it below the final action regardless of the click target.
      for (const id of disclosureIds) next.delete(id);
      next.delete(activity.id);
      if (!closing) next.add(disclosureId);
      return next;
    });
  return (
    <div className="min-w-0">
      <style>{TEXT_SHIMMER_KEYFRAMES}</style>
      {/* Successful commands are already represented by their parsed actions. Keep the
          aggregate row only while its execution state still needs attention. */}
      {compound && activity.status !== 'done' ? (
        <div
          className="flex min-h-7 items-center gap-1.5 px-0.5 text-muted-foreground"
          data-command-summary
        >
          <span>{t('toolDetails.command')}</span>
          <span
            data-tool-running={activity.status === 'running' || undefined}
            className={cn(
              activity.status === 'failed' && 'text-destructive',
              shimmering && TEXT_SHIMMER_CLASS_NAME,
            )}
            style={shimmering ? textShimmerStyle(1.8) : undefined}
          >
            {t(`chatResponse.${activity.status}`)}
          </span>
          {outputLines ? (
            <span className="ml-auto shrink-0 whitespace-nowrap tabular-nums">
              {t(
                outputLines.truncated
                  ? 'chatResponse.shownOutputLines'
                  : 'chatResponse.outputLines',
                { count: outputLines.count },
              )}
            </span>
          ) : null}
        </div>
      ) : null}
      {actions.map((action, index) => {
        const disclosureId = disclosureIds[index]!;
        const expanded = expandedItems.has(disclosureId);
        const path =
          action.kind === 'read' || action.kind === 'list-files'
            ? resolveChatToolPath(
                action.path ?? action.target,
                workspacePath,
                action.kind === 'list-files',
              )
            : undefined;
        const target =
          action.kind === 'search'
            ? [action.query, action.path].filter(Boolean).join(' · ')
            : (action.target ?? action.command);
        const kind = chatCommandActionKind(action);
        const icon =
          kind === 'read' ? File01Icon : kind === 'search' ? Search01Icon : ComputerTerminal01Icon;
        return (
          <div
            key={disclosureId}
            className={cn('min-w-0', treeLast !== undefined && 'chat-tool-tree-step')}
            data-last={(treeLast && index === actions.length - 1) || undefined}
          >
            <div
              role="button"
              tabIndex={0}
              aria-expanded={expanded}
              aria-label={t('chatResponse.toggleToolDetails', {
                tool: t(chatToolActionLabel(action.kind, actionStatus)),
              })}
              onClick={() => toggleAction(disclosureId)}
              onKeyDown={(event) => {
                if (event.target !== event.currentTarget) return;
                if (event.key !== 'Enter' && event.key !== ' ') return;
                event.preventDefault();
                toggleAction(disclosureId);
              }}
              className="flex min-h-7 w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-lg px-0.5 py-0.5 text-left hover:bg-state-hover focus-ring-inset"
            >
              <span className="flex shrink-0 items-center gap-1.5 rounded-md text-left">
                <span className="flex size-6 shrink-0 items-center justify-center">
                  <HugeiconsIcon
                    icon={icon}
                    className="size-4 text-muted-foreground"
                    aria-hidden="true"
                  />
                </span>
                <span
                  data-tool-running={actionStatus === 'running' || undefined}
                  className={cn(
                    'shrink-0 font-normal',
                    actionShimmering ? TEXT_SHIMMER_CLASS_NAME : 'text-muted-foreground',
                  )}
                  style={actionShimmering ? textShimmerStyle(1.8) : undefined}
                >
                  {t(chatToolActionLabel(action.kind, actionStatus))}
                </span>
              </span>
              {path ? (
                <ToolPathChip path={path} threadId={activity.threadId} />
              ) : (
                <span className="min-w-0 flex-1 truncate text-muted-foreground" title={target}>
                  {target}
                </span>
              )}
              {!compound && outputLines ? (
                <span className="ml-auto shrink-0 whitespace-nowrap text-muted-foreground tabular-nums">
                  {t(
                    outputLines.truncated
                      ? 'chatResponse.shownOutputLines'
                      : 'chatResponse.outputLines',
                    { count: outputLines.count },
                  )}
                </span>
              ) : null}
              {!compound ? (
                <span className="sr-only">{t(`chatResponse.${activity.status}`)}</span>
              ) : null}
              {!compound && activity.status === 'failed' ? (
                <HugeiconsIcon
                  icon={CancelCircleIcon}
                  className="size-4 shrink-0 text-destructive"
                  aria-label={t('chatResponse.failed')}
                />
              ) : null}
              <span
                className={cn(
                  'shrink-0 rounded p-0.5 text-muted-foreground',
                  (compound || !outputLines) && 'ml-auto',
                )}
              >
                <HugeiconsIcon
                  icon={ArrowRight01Icon}
                  className={cn('t-acc-chevron size-3.5', expanded && 'rotate-90')}
                  aria-hidden="true"
                />
              </span>
            </div>
            <ChatDisclosureMotion open={expanded} className="command-action-details">
              <ChatToolDetails activity={activity} detail={detail} />
            </ChatDisclosureMotion>
          </div>
        );
      })}
    </div>
  );
}

/** Keeps interaction history read-only; only the Composer can submit responses. */
function ChatActivityRow({
  activity,
  workspaceId,
  workspacePath,
  onOpenFile,
  onPlanExpandedChange,
  onPlanStreamingSettled,
}: {
  activity: ChatActivity;
  workspaceId: WorkspaceId;
  workspacePath?: string;
  onOpenFile(relativePath: string, line?: number, column?: number): void;
  onPlanExpandedChange: PlanExpandedChange;
  onPlanStreamingSettled: (anchor: HTMLElement) => void;
}) {
  const { t } = useTranslation();
  const [expandedItems, setExpandedItems] = useChatDisclosureIds(activity.threadId);
  if (activity.eventType === 'chat.turn.stopped') {
    const duration = formatChatDuration(chatStopDuration(activity));
    return (
      <p role="status" className="text-muted-foreground tabular-nums">
        {t('chat.stoppedAfter', { duration })}
      </p>
    );
  }
  if (activity.eventType === 'chat.agent.execution' || activity.eventType === 'chat.agent.summary')
    return <ChatAgentTimelineActivity activity={activity} workspaceId={workspaceId} />;
  if (activity.kind === 'compaction') return <ChatCompactionRow activity={activity} />;
  if (activity.kind === 'approval') return null;
  if (activity.kind === 'user-input') return <ChatQuestionHistory activity={activity} />;
  if (activity.kind === 'plan' && activity.steps?.length)
    return (
      <ChatTaskPlan
        activity={activity}
        onExpandedChange={(expanded, anchor) => onPlanExpandedChange(activity.id, expanded, anchor)}
      />
    );
  if (activity.kind === 'plan' && activity.detail?.trim())
    return (
      <ChatPlanCard
        message={activity}
        content={activity.detail}
        workspaceId={workspaceId}
        workspacePath={workspacePath}
        onOpenFile={onOpenFile}
        onExpandedChange={(expanded, anchor) => onPlanExpandedChange(activity.id, expanded, anchor)}
        onStreamingSettled={onPlanStreamingSettled}
      />
    );
  if (activity.kind === 'error')
    return (
      <pre className="app-scrollbar max-h-64 min-w-0 overflow-auto whitespace-pre-wrap break-words py-1 font-[inherit] text-[length:var(--ui-font-size)] text-destructive">
        {activity.interaction?.description ?? activity.detail ?? activity.title}
      </pre>
    );
  const title = activity.kind === 'warning' ? t('chatResponse.warning') : activity.title;
  const warningDetail = activity.interaction?.description ?? activity.detail;
  if (activity.kind === 'warning')
    return (
      <Alert variant="warning" className="min-w-0 text-[length:var(--ui-font-size)]">
        <HugeiconsIcon icon={AlertCircleIcon} aria-hidden="true" />
        <AlertTitle>{title}</AlertTitle>
        {warningDetail ? (
          <AlertDescription className="whitespace-pre-wrap break-words text-[length:var(--ui-font-size)]">
            {warningDetail}
          </AlertDescription>
        ) : null}
      </Alert>
    );
  const detail =
    activity.interaction?.description ??
    (activity.detail?.trim().startsWith('{') ? undefined : activity.detail);
  const disclosureId = `activity:${activity.id}`;
  const expanded = expandedItems.has(disclosureId);
  return (
    <div className="min-w-0 text-[length:var(--ui-font-size)] text-muted-foreground">
      <button
        type="button"
        disabled={!detail}
        className="flex min-h-7 items-center gap-1.5 rounded-md py-1 pr-2 text-left enabled:hover:text-foreground focus-ring-inset"
        aria-expanded={detail ? expanded : undefined}
        onClick={() =>
          setExpandedItems((current) => {
            const next = new Set(current);
            if (expanded) next.delete(disclosureId);
            else next.add(disclosureId);
            return next;
          })
        }
      >
        <span>{title}</span>
        {detail ? (
          <HugeiconsIcon
            icon={ArrowRight01Icon}
            className={cn('t-acc-chevron size-3.5', expanded && 'rotate-90')}
            aria-hidden="true"
          />
        ) : null}
      </button>
      <ChatDisclosureMotion open={Boolean(detail && expanded)}>
        <pre className="app-scrollbar max-h-64 overflow-auto whitespace-pre-wrap break-words py-1 font-[inherit]">
          {detail}
        </pre>
      </ChatDisclosureMotion>
    </div>
  );
}

function ChatCompactionRow({ activity }: { activity: ChatActivity }) {
  const { t } = useTranslation();
  const label =
    activity.status === 'running'
      ? t('chatComposer.compactingContext')
      : activity.status === 'done'
        ? t('chatComposer.contextCompacted')
        : activity.status === 'resolved'
          ? t('chatComposer.contextCompactionStopped')
          : t('chatComposer.contextCompactionFailed');
  return (
    <div
      className={cn(
        'flex min-h-8 items-center gap-2 py-1 text-[length:var(--ui-font-size)] text-muted-foreground',
        activity.status === 'failed' && 'text-destructive',
      )}
      role="status"
    >
      <HugeiconsIcon
        icon={activity.status === 'failed' ? AlertCircleIcon : ShrinkIcon}
        className={cn('size-4 shrink-0', activity.status === 'running' && 'animate-pulse')}
        aria-hidden="true"
      />
      {activity.status === 'running' ? (
        <ThinkingShimmer className="font-normal">{label}</ThinkingShimmer>
      ) : (
        <span>{label}</span>
      )}
      {activity.status === 'failed' && activity.detail ? (
        <span className="truncate text-muted-foreground">{activity.detail}</span>
      ) : null}
    </div>
  );
}

/** Reuses the Chat presentation vocabulary for a read-only child execution timeline. */
export function ReadOnlyChatTimeline({
  threadId,
  messages,
  activities,
  running,
  workspaceId,
  workspacePath,
  onOpenFile,
}: {
  threadId: ThreadId;
  messages: ChatMessage[];
  activities: ChatActivity[];
  running: boolean;
  workspaceId: WorkspaceId;
  workspacePath?: string;
  onOpenFile(relativePath: string, line?: number, column?: number): void;
}) {
  const { t } = useTranslation();
  const [expandedToolGroups, setExpandedToolGroups] = useChatDisclosureIds(threadId);
  const [project] = useState(createChatTimelineProjector);
  const activeTurnId = [...messages, ...activities].reduce<{ ordinal: number; turnId?: TurnId }>(
    (latest, value) => {
      const turnId = value.logicalTurnId ?? value.turnId;
      return turnId && value.ordinal >= latest.ordinal
        ? { ordinal: value.ordinal, turnId }
        : latest;
    },
    { ordinal: -1 },
  ).turnId;
  const source = useMemo(
    () =>
      ({
        thread: { status: running ? 'running' : 'idle', activeTurnId: activeTurnId ?? null },
        messages,
        activities,
      }) as ChatThreadSnapshot,
    [activeTurnId, activities, messages, running],
  );
  const rows = useMemo(
    () =>
      project(source, {
        turnProgress: true,
        includeAgentNotifications: true,
        expandedTurnIds: expandedToolGroups as Set<TurnId>,
        disclosureIds: expandedToolGroups,
      }),
    [source, expandedToolGroups, project],
  );
  const responseFooters = useMemo(() => chatResponseFooterHosts(rows, source), [rows, source]);

  if (rows.length === 0)
    return (
      <p className="py-12 text-center text-sm text-muted-foreground">
        {t('chat.agents.noDetails')}
      </p>
    );

  return (
    <ChatToolContext.Provider value={{ workspaceId, workspacePath, onOpenFile }}>
      <div className="mx-auto w-full max-w-3xl px-5 py-5">
        {rows.map((row) => {
          const content =
            row.type === 'message' ? (
              <ChatMessageRow
                onPresentationChange={NOOP_PRESENTATION_CHANGE}
                message={row.value}
                suppressInterruption={row.suppressInterruption}
                terminal={row.terminal}
                showTurnChanges={
                  !turnHasProgress(rows, row.value.logicalTurnId ?? row.value.turnId)
                }
                responseFooter={responseFooters.get(row.id)}
                workspaceId={workspaceId}
                workspacePath={workspacePath}
                onOpenFile={onOpenFile}
                onPlanExpandedChange={NOOP_PLAN_EXPANDED_CHANGE}
                onPlanStreamingSettled={NOOP_PLAN_STREAMING_SETTLED}
                unframedAgentNotifications
              />
            ) : row.type === 'turn-progress' ? (
              <ChatTurnProgress row={row} workspaceId={workspaceId} onExpandedChange={() => {}} />
            ) : row.type === 'worked' ? (
              <TurnFoldRow
                durationMs={row.durationMs}
                expandable={false}
                expanded={false}
                onExpandedChange={() => {}}
              />
            ) : row.type === 'working' ? (
              <WorkingRow startedAt={row.startedAt} />
            ) : row.type === 'thinking' ? (
              <div className="flex h-8 items-center text-sm text-muted-foreground">
                <ThinkingShimmer className="font-normal">{t(`chat.${row.status}`)}</ThinkingShimmer>
              </div>
            ) : row.type === 'turn-fold' ? (
              <>
                <TurnFoldRow
                  durationMs={row.durationMs}
                  startedAt={row.startedAt}
                  expandable={row.hidden.length > 0}
                  expanded={!!row.expanded}
                  onExpandedChange={(expanded) =>
                    setExpandedToolGroups((current) => {
                      const next = new Set(current);
                      if (expanded) {
                        next.add(row.turnId);
                        next.delete(`collapsed:${row.turnId}`);
                      } else {
                        next.delete(row.turnId);
                        next.add(`collapsed:${row.turnId}`);
                      }
                      return next;
                    })
                  }
                />
                {!row.startedAt &&
                  !turnHasProgress(rows, row.turnId) &&
                  !rows.some(
                    (candidate) =>
                      candidate.type === 'message' &&
                      candidate.terminal &&
                      candidate.value.role === 'assistant' &&
                      (candidate.value.logicalTurnId ?? candidate.value.turnId) === row.turnId,
                  ) && (
                    <ChatTurnChanges
                      workspaceId={workspaceId}
                      threadId={threadId}
                      turnId={row.turnId}
                    />
                  )}
              </>
            ) : row.type === 'tool-group' ? (
              <ToolActivityGroup
                groupId={row.id}
                threadId={threadId}
                members={row.members}
                live={row.live}
                previewActivities={row.previewValues}
                summary={row.summary}
                expanded={expandedToolGroups.has(row.id)}
                onExpandedChange={(expanded) =>
                  setExpandedToolGroups((current) =>
                    updateChatToolGroupDisclosure(current, row, expanded),
                  )
                }
              />
            ) : (
              <ChatActivityRow
                activity={row.value}
                workspaceId={workspaceId}
                workspacePath={workspacePath}
                onOpenFile={onOpenFile}
                onPlanExpandedChange={NOOP_PLAN_EXPANDED_CHANGE}
                onPlanStreamingSettled={NOOP_PLAN_STREAMING_SETTLED}
              />
            );
          return (
            <div
              key={row.id}
              className={cn(
                'group/message',
                row.type === 'working' ||
                  row.type === 'worked' ||
                  row.type === 'thinking' ||
                  row.type === 'turn-fold' ||
                  row.type === 'tool-group'
                  ? 'pb-2'
                  : 'pb-4',
              )}
            >
              {content}
              {row.type !== 'message' && responseFooters.has(row.id) ? (
                <AssistantResponseFooter footer={responseFooters.get(row.id)!} />
              ) : null}
            </div>
          );
        })}
      </div>
    </ChatToolContext.Provider>
  );
}
