import { ChatWriterNotice } from './chat-writer-notice';
import { isChatWriterConflict } from '@hearth/core';
import { ChatComposerTransition } from './chat-composer-transition';
import { ChatQuestionHistory } from './chat-question-history';
import { toolAwaitsApproval } from './chat-interaction-state';
import { TEXT_SHIMMER_CLASS_NAME, TEXT_SHIMMER_KEYFRAMES, textShimmerStyle } from '@hearth/ui/lib/text-shimmer';
import { useChatDisclosureIds } from './chat-disclosure';
import { useVirtualizer } from '@tanstack/react-virtual';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, ArrowDown01Icon, ArrowRight01Icon, Attachment01Icon, CancelCircleIcon, CheckmarkCircle02Icon, ComputerTerminal01Icon, Copy01Icon, Edit02Icon, EllipsisIcon, File01Icon, MinusSignIcon, PencilLineIcon, Search01Icon, ShieldCheckIcon, ShieldQuestionMarkIcon, Task01Icon, Wrench01Icon } from '@hugeicons/core-free-icons';
import type { BrowserPendingReference, ChatActivity, ChatMessage, ChatMessageId, ChatTab, ModelSelection, TurnId, WorkspaceId } from '@hearth/contracts';
import type { RuntimeMode } from '@hearth/contracts';
import { splitProposedPlan, extractProposedPlan, getReasoningEffort, normalizeModelSelection, REASONING_EFFORT_OPTION_ID } from '@hearth/core';
import { Button } from '@hearth/ui/components/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@hearth/ui/components/dropdown-menu';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@hearth/ui/components/motion/select';
import { Message, MessageBubble, MessageBubbleCollapsible, MessageBubbleContent, MessageContent, MessageFooter } from '@hearth/ui/components/agents/message';
import { ThinkingShimmer } from '@hearth/ui/components/agents/loading-states/thinking-shimmer';
import { TodoList } from '@hearth/ui/components/agents/todo-list';
import { ChatComposer as PromptInput, ChatImagePreview } from './chat-composer';
import { cn } from '@hearth/ui/lib/utils';
import 'katex/dist/katex.min.css';
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { ProviderModelPicker } from '../providers/provider-model-picker';
import { ProviderReasoningEffortSelect } from '../providers/provider-reasoning-effort-select';
import { selectWorkspaceBrowserReferences, useAppStore } from '../../store/app-store';
import { chatComposerLayout } from './chat-composer-layout';
import { chatPermissionOptions, normalizeChatRuntimeMode } from './chat-permissions';
import { buildChatTimeline, type ChatToolGroupSummary } from './chat-timeline';
import { ChatMarkdown } from './chat-markdown';
import { CHAT_ANCHOR_OFFSET, chatAnchorScrollTop, chatEndPadding, chatFollowOutputAfterScroll, chatShouldFollowOutput, chatShouldPinToBottom } from './chat-scroll';
import { ChatRevertButton } from './chat-revert-button';
import { ChatToolDetails } from './chat-tool-details';
import { ChatInteractionPanel } from './chat-interaction-panel';
import { ChatContextMeter } from './chat-context-meter';
import { ChatPlanCard } from './chat-plan-card';
import { ChatPlanActions } from './chat-plan-actions';
import { ChatTaskPlan } from './chat-task-plan';
import { resolveChatToolPresentation } from './chat-tool-presentation';

/** Matches the fixed height reserved by the load-earlier Timeline header. */
const CHAT_LOAD_EARLIER_HEIGHT = 40;

/** Renders one durable Thread while keeping Workspace resources outside the Chat lifecycle. */
export function ChatView({ tab }: { tab: ChatTab }) {
  const { t } = useTranslation();
  const providerEntries = useAppStore((state) => state.providerEntries);
  const chatState = useAppStore((state) => state.chatThreads[tab.threadId]);
  const loadChatThread = useAppStore((state) => state.loadChatThread);
  const loadEarlierChatTurns = useAppStore((state) => state.loadEarlierChatTurns);
  const configureChatThread = useAppStore((state) => state.configureChatThread);
  const setChatDraft = useAppStore((state) => state.setChatDraft);
  const sendChatMessage = useAppStore((state) => state.sendChatMessage);
  const interruptChatThread = useAppStore((state) => state.interruptChatThread);
  const respondChatApproval = useAppStore((state) => state.respondChatApproval);
  const respondChatUserInput = useAppStore((state) => state.respondChatUserInput);
  const setChatScroll = useAppStore((state) => state.setChatScroll);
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
  const activePlan = snapshot?.activePlan ?? snapshot?.messages.findLast((message) => message.role === 'assistant' && message.status === 'done' && !message.interrupted && (message.proposedPlan ? message.content.trim() : extractProposedPlan(message.content)));
  const actionablePlan = activePlan && !snapshot?.thread.implementedPlans?.some((plan) => plan.messageId === activePlan.id) ? activePlan : undefined;
  const activeTurnId = snapshot?.thread.activeTurnId ?? (snapshot?.thread.latestTurn?.state === 'running' ? snapshot.thread.latestTurn.turnId : undefined);
  const activeTaskPlan = snapshot?.thread.status === 'running' ? snapshot.activities.findLast((activity) => activity.kind === 'plan' && activity.turnId === activeTurnId && Boolean(activity.steps?.length)) : undefined;
  const draft = chatState?.draft ?? '';
  const error = chatState?.error;
  const writerBlocked = snapshot?.thread.composerBlock === 'active-writer' || isChatWriterConflict(error);
  const submitting = chatState?.mutation === 'send';
  const configurationPending = chatState?.mutation === 'configuration';
  const pendingConfigurationFields = chatState?.configurationPendingFields;
  const providerPending = pendingConfigurationFields?.includes('provider') ?? false;
  const modelPending = providerPending || (pendingConfigurationFields?.includes('model') ?? false);
  const effortPending = providerPending || modelPending || (pendingConfigurationFields?.includes('effort') ?? false);
  const interactionModePending = providerPending || (pendingConfigurationFields?.includes('interactionMode') ?? false);
  const runtimeModePending = providerPending || (pendingConfigurationFields?.includes('runtimeMode') ?? false);
  const [composerWidth, setComposerWidth] = useState<number | null>(null);
  const [expandedItems, setExpandedItems] = useChatDisclosureIds(tab.threadId);
  const expandedToolGroups = expandedItems;
  const expandedTurns = expandedItems as Set<TurnId>;
  const [showScrollToBottom, setShowScrollToBottom] = useState(false);
  const [endPadding, setEndPadding] = useState(CHAT_ANCHOR_OFFSET);
  const [viewportHeight, setViewportHeight] = useState(0);
  const scrollButtonTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const positioningCleanup = useRef<(() => void) | undefined>(undefined);
  const retainedSendAnchor = useRef<ChatMessageId | null>(null);
  const chatViewRef = useRef<HTMLElement | null>(null);
  const composerRef = useRef<HTMLDivElement>(null);
  const viewportRef = useRef<HTMLDivElement>(null);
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

  /** Tracks the Composer's actual width so Sidebar changes use the correct compact layout. */
  useLayoutEffect(() => {
    const composer = composerRef.current;
    if (!composer) return;
    const measure = () => setComposerWidth(composer.clientWidth);
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    observer.observe(composer);
    return () => observer.disconnect();
  }, []);



  const rows = useMemo(() => snapshot ? buildChatTimeline(snapshot, {
    ...(chatState?.optimisticMessage ? { optimisticMessage: chatState.optimisticMessage } : {}),
    ...(chatState?.sendStartedAt ? { sendStartedAt: chatState.sendStartedAt } : {}),
    expandedTurnIds: expandedTurns,
    ...(activeTaskPlan ? { activePlanActivityId: activeTaskPlan.id } : {}),
  }) : [], [activeTaskPlan, chatState?.optimisticMessage, chatState?.sendStartedAt, expandedTurns, snapshot]);
  const workspacePath = useMemo(() => projects.flatMap(({ workspaces }) => workspaces).find(({ id }) => id === tab.workspaceId)?.path, [projects, tab.workspaceId]);
  const virtualizer = useVirtualizer({
    useFlushSync: false,
    count: rows.length,
    getScrollElement: () => viewportRef.current,
    estimateSize: (index) => rows[index]?.type === 'message' ? 92 : 76,
    getItemKey: (index) => rows[index]?.id ?? index,
    overscan: 8,
    paddingStart: CHAT_ANCHOR_OFFSET,
    scrollPaddingStart: CHAT_ANCHOR_OFFSET,
    paddingEnd: endPadding,
    scrollMargin: loadEarlierOffset,
  });
  // Preserve the reading position when already-passed rows resize, including during backward scrolling.
  virtualizer.shouldAdjustScrollPositionOnItemSizeChange = (item) => item.end <= (viewportRef.current?.scrollTop ?? 0);

  /** Measures the actual viewport after panel resizing and Composer height changes. */
  useLayoutEffect(() => {
    const viewport = viewportRef.current;
    if (!viewport) return;
    const observer = new ResizeObserver(() => setViewportHeight(viewport.clientHeight));
    setViewportHeight(viewport.clientHeight);
    observer.observe(viewport);
    return () => observer.disconnect();
  }, [Boolean(snapshot)]);

  /** Retains the send anchor after completion and lets output consume its remaining end space. */
  useLayoutEffect(() => {
    if (chatState?.sendAnchorMessageId) retainedSendAnchor.current = chatState.sendAnchorMessageId;
    const measurements = virtualizer.measurementsCache;
    const index = rows.findIndex(({ id }) => id === `message:${retainedSendAnchor.current}`);
    const anchor = measurements[index];
    const end = measurements.at(-1)?.end ?? 0;
    const padding = anchor ? chatEndPadding(viewportHeight, anchor.start, end) : CHAT_ANCHOR_OFFSET;
    if (padding !== endPadding) setEndPadding(padding);
  });

  /** Cancels delayed scrolling when the user changes conversations or closes this view. */
  useEffect(() => () => {
    positioningCleanup.current?.();
    clearTimeout(scrollButtonTimer.current);
    for (const frame of restoreFrames.current) cancelAnimationFrame(frame);
    restoreFrames.current.clear();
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
        const viewport = viewportRef.current;
        const anchor = virtualizer.getVirtualItems().find(({ index }) => index === anchorIndex);
        if (viewport && anchor) viewport.scrollTop = anchor.start + (saved.anchorOffset ?? 0);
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
    <section ref={chatViewRef} data-chat-thread={tab.threadId} className="flex min-h-0 flex-1 flex-col bg-background">
      <div className="relative min-h-0 flex-1">
        <div
        ref={viewportRef}
        className="app-scrollbar h-full overflow-auto"
        style={{ overflowAnchor: 'none' }}
        onWheel={() => positioningCleanup.current?.()}
        onTouchStart={() => positioningCleanup.current?.()}
        onPointerDown={() => positioningCleanup.current?.()}
        onKeyDown={(event) => { if (['ArrowUp', 'ArrowDown', 'PageUp', 'PageDown', 'Home', 'End', ' '].includes(event.key)) positioningCleanup.current?.(); }}
        onScroll={(event) => {
          const viewport = event.currentTarget;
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
        {rows.length === 0 ? (
          <div className="mx-auto flex h-full max-w-2xl flex-col items-center justify-center px-6 text-center">
            <div className="text-lg font-medium">{t('chat.emptyTitle')}</div>
            <p className="mt-2 max-w-md text-sm text-muted-foreground">{t('chat.emptyDescription')}</p>
          </div>
        ) : (
          <div className="mx-auto w-full max-w-3xl px-5" style={{
            height: virtualizer.getTotalSize(),
            // Keep the anchor's scroll range valid during the commit that removes transient rows.
            minHeight: retainedSendAnchor.current ? `calc(100% + ${(virtualizer.measurementsCache.find((item) => item.key === `message:${retainedSendAnchor.current}`)?.start ?? 0) - CHAT_ANCHOR_OFFSET - loadEarlierOffset}px)` : undefined,
            position: 'relative',
          }}>
            {virtualizer.getVirtualItems().map((item) => {
              const row = rows[item.index];
              if (!row) return null;
              return (
                <div
                  key={row.id}
                  ref={virtualizer.measureElement}
                  data-index={item.index}
                  data-chat-row={row.id}
                  className="absolute left-5 right-5 pb-5"
                  style={{ transform: `translateY(${item.start - loadEarlierOffset}px)` }}
                >
                  {row.type === 'message'
                    ? <ChatMessageRow message={row.value} terminal={row.terminal} workspaceId={tab.workspaceId} workspacePath={workspacePath} onOpenFile={onOpenChatFile} />
                    : row.type === 'working'
                      ? <WorkingRow startedAt={row.startedAt} />
                      : row.type === 'thinking'
                        ? <div className="flex h-8 items-center px-1 text-sm text-muted-foreground"><ThinkingShimmer>{t('chat.thinking')}</ThinkingShimmer></div>
                        : row.type === 'turn-fold'
                          ? <TurnFoldRow durationMs={row.durationMs} expandable={row.hidden.length > 0} expanded={expandedTurns.has(row.turnId)} onExpandedChange={(expanded) => setExpandedItems((current) => {
                              const next = new Set(current);
                              if (expanded) next.add(row.turnId); else next.delete(row.turnId);
                              return next;
                            })} />
                    : row.type === 'tool-group'
                      ? <ToolActivityGroup activities={row.values} summary={row.summary} expanded={expandedToolGroups.has(row.id)} onExpandedChange={(expanded) => setExpandedItems((current) => {
                          const next = new Set(current);
                          if (expanded) next.add(row.id); else next.delete(row.id);
                          return next;
                        })} />
                      : <ChatActivityRow activity={row.value} />}
                </div>
              );
            })}
          </div>
        )}
        </div>
        {showScrollToBottom ? <Button type="button" variant="secondary" size="icon-sm" className="absolute bottom-3 left-1/2 z-10 -translate-x-1/2 rounded-full shadow-sm" aria-label={t('chat.scrollToBottom')} onClick={() => {
          positioningCleanup.current?.();
          clearTimeout(scrollButtonTimer.current);
          scrollButtonTimer.current = undefined;
          followOutputRef.current = true;
          setShowScrollToBottom(false);
          setChatScroll(tab.threadId, { followOutput: true });
          virtualizer.scrollToIndex(rows.length - 1, { align: 'end' });
        }}><HugeiconsIcon icon={ArrowDown01Icon} className="size-4" aria-hidden="true" /></Button> : null}
      </div>

      <div className="shrink-0 px-4 pb-4">
        <div ref={composerRef} className="mx-auto max-w-3xl">
          <ChatComposerTransition surfaceKey={`${tab.threadId}:${writerBlocked ? 'writer-blocked' : pendingRequest?.id ?? 'composer'}`}>
          {writerBlocked ? <ChatWriterNotice threadId={tab.threadId} /> : null}
          {!writerBlocked && pendingRequest ? <ChatInteractionPanel key={pendingRequest.id} activity={pendingRequest} count={pendingRequests.length} busy={Boolean(chatState?.mutation)} error={error} onApproval={(requestId, decision) => void respondChatApproval(tab.threadId, requestId, decision)} onAnswer={(requestId, answers, answerDetails) => void respondChatUserInput({ threadId: tab.threadId, requestId, answers, answerDetails })} onStop={() => void interruptChatThread(tab.threadId)} /> : null}
          {error && !pendingRequest && !writerBlocked ? (
            <div className="flex items-start gap-2 rounded-t-2xl border border-b-0 bg-card px-3 py-2 text-xs text-destructive">
              <HugeiconsIcon icon={AlertCircleIcon} className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
              <span>{error}</span>
            </div>
          ) : null}
          {!pendingRequest && !writerBlocked ? <>
          {activeTaskPlan ? <ChatTaskPlan activity={activeTaskPlan} /> : null}
          {actionablePlan && !running ? <ChatPlanActions threadId={tab.threadId} messageId={actionablePlan.id} content={actionablePlan.proposedPlan ? actionablePlan.content : extractProposedPlan(actionablePlan.content)!} /> : null}
          <PromptInput
            threadId={tab.threadId}
            workspaceId={tab.workspaceId}
            value={draft}
            onValueChange={changeDraft}
            onSubmit={() => send()}
            loading={running}
            onStop={() => void interruptChatThread(tab.threadId)}
            submitDisabled={!selected || submitting || configurationPending}
            readOnly={submitting}
            placeholder={t('chat.placeholder')}
            aria-label={t('chat.placeholder')}
            submitLabel={t('chat.send')}
            stopLabel={t('chat.stop')}
            minRows={3}
            maxRows={9}
            className={cn('bg-card shadow-sm', error && 'rounded-t-none')}
            trailingAction={snapshot.thread.usage && (!snapshot.thread.usage.modelId || snapshot.thread.usage.modelId === snapshot.thread.modelId) ? <ChatContextMeter usage={snapshot.thread.usage} /> : undefined}
            leadingAction={<div className="flex min-w-0 flex-1 items-center gap-1">
              {pendingBrowserReferences.length ? <DropdownMenu>
                <DropdownMenuTrigger asChild><Button variant="ghost" size="icon-sm" disabled={submitting} title={t('chatComposer.addContext')} aria-label={t('chatComposer.addContext')}><HugeiconsIcon icon={Attachment01Icon} className="size-4" aria-hidden="true" /></Button></DropdownMenuTrigger>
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
          </> : null}
          </ChatComposerTransition>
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
  const [elapsed, setElapsed] = useState(() => Math.max(0, Date.now() - Date.parse(startedAt)));
  useEffect(() => {
    const update = () => setElapsed(Math.max(0, Date.now() - Date.parse(startedAt)));
    update();
    const timer = globalThis.setInterval(update, 1_000);
    return () => globalThis.clearInterval(timer);
  }, [startedAt]);
  return <div className="flex h-8 items-center border-b px-1 text-sm text-muted-foreground tabular-nums">{t('chat.workingFor', { duration: formatDuration(elapsed) })}</div>;
}

/** Toggles the intermediate output of one completed Turn. */
function TurnFoldRow({ durationMs, expandable, expanded, onExpandedChange }: { durationMs: number | null; expandable: boolean; expanded: boolean; onExpandedChange: (expanded: boolean) => void }) {
  const { t } = useTranslation();
  const label = durationMs === null ? t('chat.worked') : t('chat.workedFor', { duration: formatDuration(durationMs) });
  if (!expandable) return <div className="flex h-9 w-full items-center border-b px-1 text-sm text-muted-foreground tabular-nums">{label}</div>;
  return <button type="button" className="flex h-9 w-full items-center gap-1.5 border-b px-1 text-left text-sm text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-expanded={expanded} onClick={() => onExpandedChange(!expanded)}>
    <span>{label}</span>
    <HugeiconsIcon icon={ArrowRight01Icon} className={cn('size-4 transition-transform duration-150', expanded && 'rotate-90')} aria-hidden="true" />
  </button>;
}

/** Formats compact elapsed time using the same units in active and settled Turn rows. */
function formatDuration(milliseconds: number): string {
  const seconds = Math.max(0, Math.round(milliseconds / 1_000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  return `${minutes}m ${seconds % 60}s`;
}

const ChatMessageRow = memo(function ChatMessageRow({ message, terminal, workspaceId, workspacePath, onOpenFile }: { message: ChatMessage; terminal: boolean; workspaceId: WorkspaceId; workspacePath?: string; onOpenFile: (relativePath: string, line?: number, column?: number) => void }) {
  const { t, i18n } = useTranslation();
  if (message.stream === 'reasoning') {
    return <details open={message.status === 'streaming'} className="text-muted-foreground"><summary className="cursor-pointer py-1">{t('chatResponse.thinking')}</summary><div className="app-scrollbar max-h-52 overflow-auto whitespace-pre-wrap py-2">{message.content}</div></details>;
  }
  const user = message.role === 'user';
  const collapsible = user && (message.content.length > 420 || message.content.split('\n').length > 6);
  const parts = !user && !message.proposedPlan ? splitProposedPlan(message.content) : undefined;
  const plan = !user && message.proposedPlan ? message.content.trim() : parts?.plan;
  const showFooter = user || terminal && message.status === 'done' && message.content.trim().length > 0;
  const supplemental = <>
    {message.interrupted ? <p className="text-muted-foreground">{t('chatResponse.interrupted')}</p> : null}
    {message.document?.images.length ? <div className="my-2 flex flex-wrap gap-2">{message.document.images.map((image) => <ChatImagePreview key={image.id} threadId={message.threadId} image={image} />)}</div> : null}
    {message.document?.contexts.map((context) => <details key={context.id} className="my-1 text-xs"><summary className="cursor-pointer">{context.label}</summary><pre className="whitespace-pre-wrap">{context.text}</pre></details>)}
  </>;
  if (plan) return <div className="group/message min-w-0 space-y-3 px-1">
    {parts?.before ? <ChatMarkdown content={parts.before} streaming={false} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} /> : null}
    <ChatPlanCard message={message} content={plan} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} />
    {parts?.after ? <ChatMarkdown content={parts.after} streaming={message.status === 'streaming'} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} /> : null}
    {supplemental}
    {showFooter ? <MessageFooter className="opacity-100 transition-opacity duration-150 [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover/message:opacity-100 [@media(hover:hover)]:group-focus-within/message:opacity-100">
      <MessageTimestamp value={message.updatedAt} locale={i18n.resolvedLanguage} />
      <CopyMessageButton content={message.content} label={t('chat.copyMessage')} />
    </MessageFooter> : null}
  </div>;
  const body = <>{parts?.before ? <ChatMarkdown content={parts.before} streaming={false} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} /> : null}{plan ? <ChatPlanCard message={message} content={plan} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} /> : <ChatMarkdown content={message.content} streaming={message.status === 'streaming'} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} />}
    {parts?.after ? <ChatMarkdown content={parts.after} streaming={message.status === 'streaming'} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} /> : null}
    {supplemental}
  </>;
  return (
    <Message from={message.role} animateIn={message.status === 'pending'} className="group/message">
      <MessageContent>
        <MessageBubble variant={user ? 'soft' : 'ghost'}>
          <MessageBubbleContent className={cn(!user && 'w-full max-w-none', message.status === 'failed' && 'text-destructive')}>
            {collapsible ? <MessageBubbleCollapsible collapsedLines={6} moreLabel={t('chat.showFullMessage')} lessLabel={t('chat.showLess')}>{body}</MessageBubbleCollapsible> : body}
          </MessageBubbleContent>
        </MessageBubble>
        {showFooter ? <MessageFooter className="opacity-100 transition-opacity duration-150 [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover/message:opacity-100 [@media(hover:hover)]:group-focus-within/message:opacity-100">
          <MessageTimestamp value={user ? message.createdAt : message.updatedAt} locale={i18n.resolvedLanguage} />
          <CopyMessageButton content={message.content} label={t('chat.copyMessage')} />
          {user && message.canRevert ? <ChatRevertButton message={message} /> : null}
        </MessageFooter> : null}
      </MessageContent>
    </Message>
  );
});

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
  const { t } = useTranslation();
  if (activities.length === 1) return <ToolActivityRow activity={activities[0]!} />;
  const active = activities.findLast((activity) => activity.status === 'pending' || activity.status === 'running');
  if (active && !expanded) return <LiveToolGroupRow activity={active} onExpand={() => onExpandedChange(true)} />;
  const icon = summary.action === 'read' ? File01Icon : summary.action === 'edit' ? PencilLineIcon : summary.action === 'run' ? ComputerTerminal01Icon : summary.action === 'search' ? Search01Icon : Wrench01Icon;
  const label = t(`chatResponse.toolSummary.${summary.action}`, { count: summary.count });
  return <div className="space-y-1 text-sm">
    <button type="button" className="flex min-h-8 w-full items-center gap-2 rounded-md px-1.5 py-0.5 text-left text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-expanded={expanded} aria-label={summary.failed ? `${label}, ${t('chatResponse.failed')}` : label} onClick={() => onExpandedChange(!expanded)}>
      <HugeiconsIcon icon={icon} className="size-4 shrink-0 text-muted-foreground/70" aria-hidden="true" />
      <span className="min-w-0 flex-1 truncate font-medium">{label}</span>
      {summary.failed ? <HugeiconsIcon icon={CancelCircleIcon} className="size-4 shrink-0 text-destructive" aria-hidden="true" /> : null}
      <HugeiconsIcon icon={ArrowRight01Icon} className={cn('size-3.5 shrink-0 transition-transform', expanded && 'rotate-90')} aria-hidden="true" />
    </button>
    {expanded ? <div className="app-scrollbar max-h-[min(18rem,50vh)] overflow-y-auto rounded-md pl-1 pr-0.5">{activities.map((activity) => <ToolActivityRow key={activity.id} activity={activity} />)}</div> : null}
  </div>;
}

/** Keeps the currently running tool visible while using the row itself to reveal its group. */
function LiveToolGroupRow({ activity, onExpand }: { activity: ChatActivity; onExpand: () => void }) {
  const { t } = useTranslation();
  const tool = resolveChatToolPresentation(activity);
  const action = tool?.action ?? 'tool';
  const target = tool?.target ?? activity.detail;
  const icon = action === 'read' ? File01Icon : action === 'edit' ? PencilLineIcon : action === 'run' ? ComputerTerminal01Icon : action === 'search' ? Search01Icon : Wrench01Icon;
  return <button type="button" className="flex min-h-8 w-full items-center gap-2 rounded-md px-1.5 py-0.5 text-left hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-expanded="false" onClick={onExpand}>
    <HugeiconsIcon icon={icon} className="size-4 shrink-0 text-muted-foreground/70" aria-hidden="true" />
    <span className="shrink-0 font-medium text-foreground/90">{t(`chatResponse.${action}`, { defaultValue: activity.title })}</span>
    {target ? <span className="min-w-0 flex-1 truncate font-mono code-font-size text-muted-foreground" title={target}>{target}</span> : <span className="flex-1" />}
    <span className="size-1.5 shrink-0 animate-pulse rounded-full bg-foreground/50" aria-label={t('chatResponse.running')} />
    <HugeiconsIcon icon={ArrowRight01Icon} className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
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
  const action = tool?.action ?? 'tool';
  const target = tool?.target ?? activity.detail;
  const icon = action === 'read' ? File01Icon : action === 'edit' ? PencilLineIcon : action === 'run' ? ComputerTerminal01Icon : action === 'search' ? Search01Icon : Wrench01Icon;
  const detail = [activity.detail || tool?.detail, typeof tool?.exitCode === 'number' ? `${t('chatResponse.exitCode')}: ${tool.exitCode}` : undefined, tool?.changedFiles?.join('\n')].filter(Boolean).join('\n');
  const expandable = Boolean(detail || tool?.result || tool?.input || tool?.itemType === 'image-view');
  const stateIcon = activity.status === 'done'
    ? CheckmarkCircle02Icon
    : activity.status === 'failed'
      ? CancelCircleIcon
      : activity.status === 'resolved'
        ? MinusSignIcon
        : undefined;
  return <div className="min-w-0">
    <button type="button" disabled={!expandable} aria-expanded={expandable ? expanded : undefined} onClick={() => setExpanded((value) => !value)} className="flex min-h-8 w-full min-w-0 items-center gap-2 rounded-md px-1.5 py-0.5 text-left leading-5 enabled:hover:bg-muted/50">
      <HugeiconsIcon icon={icon} className="size-4 shrink-0 text-muted-foreground/70" aria-hidden="true" />
      {waiting ? <style>{TEXT_SHIMMER_KEYFRAMES}</style> : null}
      <span data-approval-shimmer={waiting || undefined} className={cn('flex min-w-0 flex-1 items-center gap-2', waiting && TEXT_SHIMMER_CLASS_NAME)} style={waiting ? textShimmerStyle(1.8) : undefined}>
        <span className={cn('shrink-0 font-medium', !waiting && 'text-foreground/90')}>{t(`chatResponse.${action}`, { defaultValue: activity.title })}</span>
        {target ? <span className={cn('min-w-0 flex-1 truncate font-mono code-font-size', !waiting && 'text-muted-foreground')} title={target}>{target}</span> : <span className="flex-1" />}
      </span>
      {activity.status === 'running' || activity.status === 'pending' ? <span className={cn('size-1.5 shrink-0 rounded-full bg-foreground/50', !waiting && 'animate-pulse')} aria-label={t('chatResponse.running')} /> : null}
      {stateIcon ? <HugeiconsIcon icon={stateIcon} className={cn('size-4 shrink-0', activity.status === 'failed' ? 'text-destructive' : 'text-muted-foreground')} aria-label={t(`chatResponse.${activity.payload.status === 'declined' ? 'decline' : activity.status}`)} /> : null}
      {expandable ? <HugeiconsIcon icon={ArrowRight01Icon} className={cn('size-3.5 shrink-0 text-muted-foreground transition-transform', expanded && 'rotate-90')} aria-hidden="true" /> : null}
    </button>
    {expanded ? <ChatToolDetails activity={activity} detail={detail} /> : null}
  </div>;
}

/** Keeps interaction history read-only; only the Composer can submit responses. */
function ChatActivityRow({ activity }: { activity: ChatActivity }) {
  const { t } = useTranslation();
  if (activity.kind === 'approval') return null;
  if (activity.kind === 'user-input') return <ChatQuestionHistory activity={activity} />;
  if (activity.kind === 'plan' && activity.steps?.length) return <TodoList title={t('chatResponse.plan')} items={activity.steps} defaultOpen />;
  const title = activity.kind === 'warning' ? t('chatResponse.warning') : activity.kind === 'error' ? t('chatResponse.error') : activity.title;
  const detail = activity.interaction?.description ?? (activity.detail?.trim().startsWith('{') ? undefined : activity.detail);
  return <details className={cn('min-w-0 text-[length:var(--ui-font-size)]', activity.kind === 'error' ? 'text-destructive' : 'text-muted-foreground')} open={activity.kind === 'error' || activity.kind === 'warning'}>
    <summary className="cursor-pointer py-1">{title}</summary>
    {detail ? <pre className="app-scrollbar max-h-64 overflow-auto whitespace-pre-wrap break-words py-1 font-[inherit]">{detail}</pre> : null}
  </details>;
}
