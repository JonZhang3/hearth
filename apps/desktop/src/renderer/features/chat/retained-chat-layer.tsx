import { TabSurface } from '../detached-tabs/tab-surface';
import { useAppStore } from '../../store/app-store';
import { useDetachedTabs } from '../detached-tabs/detached-tab-state';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ProjectWithWorkspaces, WorkspaceSession } from '@hearth/contracts';

import { ChatView } from './chat-view';
import {
  CHAT_RETAIN_TTL_MS,
  chatViewKey,
  projectRetainedChatViews,
  retainedChatViewsEqual,
  selectChatEvictions,
  type ChatRetentionClock,
  type RetainedChatView,
} from './chat-view-retention';
import { visibleWorkspaceTabIds } from '../shell/workspace-tab-surfaces';

interface RetainedChatLayerProps {
  projects: readonly ProjectWithWorkspaces[];
  currentSession?: WorkspaceSession;
  hiddenTabIds?: ReadonlySet<string>;
  workbenchVisible: boolean;
}

// Readiness belongs to the mounted Chat, which survives Workspace relocation.
const viewportKey = ({ tab }: RetainedChatView) => `${tab.id}\0${tab.threadId}`;

/** Keeps recently visible Chat DOM and virtualizer measurements alive across Workspace switches. */
function RetainedChatLayerComponent({
  projects,
  currentSession,
  hiddenTabIds,
  workbenchVisible,
}: RetainedChatLayerProps) {
  const detached = useDetachedTabs((state) => state.states);
  const sessions = useAppStore((state) => state.workspaceSessions);
  const pendingClosures = useAppStore((state) => state.pendingTabClosures);
  const [retained, setRetained] = useState<Map<string, RetainedChatView>>(() => new Map());
  const [readyKeys, setReadyKeys] = useState<ReadonlySet<string>>(() => new Set());
  const [, setRetentionRevision] = useState(0);
  const clocksRef = useRef(new Map<string, ChatRetentionClock>());
  const sequenceRef = useRef(0);
  const previousHiddenTabIdsRef = useRef<ReadonlySet<string>>(new Set());
  const validWorkspaceIds = useMemo(
    () => new Set(projects.flatMap(({ workspaces }) => workspaces.map(({ id }) => id))),
    [projects],
  );
  const visibleTabIds = useMemo(
    () => visibleWorkspaceTabIds(currentSession, workbenchVisible, hiddenTabIds),
    [currentSession, hiddenTabIds, workbenchVisible],
  );
  const visibleKeys = useMemo(
    () =>
      new Set([
        ...(currentSession
          ? visibleTabIds.map((tabId) => chatViewKey(currentSession.workspaceId, tabId))
          : []),
        ...detached
          .filter((state) => state.kind === 'chat')
          .map((state) => chatViewKey(state.workspaceId, state.tabId)),
      ]),
    [currentSession, visibleTabIds, detached],
  );
  const closedTabIds = useMemo(
    () =>
      new Set([...previousHiddenTabIdsRef.current].filter((tabId) => !hiddenTabIds?.has(tabId))),
    [hiddenTabIds],
  );
  const views = useMemo(() => {
    let next = projectRetainedChatViews(
      retained,
      validWorkspaceIds,
      currentSession,
      visibleTabIds,
      hiddenTabIds,
      closedTabIds,
    );
    for (const session of Object.values(sessions)) {
      const floating = detached
        .filter((state) => state.workspaceId === session.workspaceId)
        .map((state) => state.tabId);
      if (floating.length || session.workspaceId !== currentSession?.workspaceId)
        next = projectRetainedChatViews(
          next,
          validWorkspaceIds,
          session,
          floating,
          hiddenTabIds,
          closedTabIds,
        );
    }
    // A failed close must recover the same live surface, even after an optimistic Tab removal.
    for (const [key, view] of retained)
      if (pendingClosures[view.tab.id] && validWorkspaceIds.has(view.workspaceId))
        next.set(key, view);
    return next;
  }, [
    closedTabIds,
    currentSession,
    hiddenTabIds,
    retained,
    validWorkspaceIds,
    visibleTabIds,
    sessions,
    detached,
    pendingClosures,
  ]);

  useEffect(() => {
    if (!retainedChatViewsEqual(retained, views)) setRetained(views);
  }, [retained, views]);

  useEffect(() => {
    previousHiddenTabIdsRef.current = hiddenTabIds ?? new Set();
  }, [hiddenTabIds]);

  const retainedIdentity = [...views.keys()].join('\0');
  const visibleIdentity = [...visibleKeys].sort().join('\0');
  useEffect(() => {
    const now = Date.now();
    for (const key of [...clocksRef.current.keys()])
      if (!views.has(key)) clocksRef.current.delete(key);
    for (const view of views.values()) {
      if (visibleKeys.has(view.key)) {
        clocksRef.current.delete(view.key);
        sequenceRef.current += 1;
      } else if (!clocksRef.current.has(view.key)) {
        clocksRef.current.set(view.key, { hiddenSinceMs: now, sequence: sequenceRef.current });
      }
    }
    setRetentionRevision((revision) => revision + 1);
  }, [retainedIdentity, visibleIdentity, views, visibleKeys]);

  const evictedKeys = selectChatEvictions({
    activeWorkspaceId: workbenchVisible ? currentSession?.workspaceId : undefined,
    visibleKeys,
    clocks: clocksRef.current,
    nowMs: Date.now(),
    views: [...views.values()],
  });
  const evictionIdentity = [...evictedKeys].sort().join('\0');
  useEffect(() => {
    if (!evictionIdentity) return;
    setRetained((current) => new Map([...current].filter(([key]) => !evictedKeys.has(key))));
  }, [evictedKeys, evictionIdentity]);

  const nextExpiry = [...views.values()].reduce<number | undefined>((deadline, view) => {
    if (visibleKeys.has(view.key)) return deadline;
    const clock = clocksRef.current.get(view.key);
    if (!clock) return deadline;
    const candidate = clock.hiddenSinceMs + CHAT_RETAIN_TTL_MS;
    return candidate <= Date.now()
      ? deadline
      : deadline === undefined
        ? candidate
        : Math.min(deadline, candidate);
  }, undefined);
  useEffect(() => {
    if (nextExpiry === undefined) return;
    const timer = window.setTimeout(
      () => setRetentionRevision((revision) => revision + 1),
      Math.max(0, nextExpiry - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [nextExpiry]);

  useEffect(() => {
    const validKeys = new Set([...views.values()].map(viewportKey));
    setReadyKeys((current) => {
      const next = new Set([...current].filter((key) => validKeys.has(key)));
      return next.size === current.size ? current : next;
    });
  }, [views]);

  const markReady = useCallback((key: string) => {
    setReadyKeys((current) => (current.has(key) ? current : new Set(current).add(key)));
  }, []);

  return (
    <>
      {[...views.values()].map((view) => {
        const visible = visibleKeys.has(view.key);
        const ready = readyKeys.has(viewportKey(view));
        return (
          <TabSurface
            key={view.tab.id}
            target={{ workspaceId: view.workspaceId, tabId: view.tab.id }}
            tab={view.tab}
            className="absolute top-0 left-0 flex min-h-0 min-w-0"
            style={{
              visibility: visible && ready ? 'visible' : 'hidden',
              pointerEvents: visible && ready ? 'auto' : 'none',
            }}
            aria-hidden={!visible || !ready}
            inert={!visible || !ready}
            data-chat-view-key={view.key}
            data-workspace-retained-surface={view.tab.id}
          >
            <ChatView
              key={view.tab.threadId}
              tab={view.tab}
              foregroundActive={visible}
              onViewportReady={() => markReady(viewportKey(view))}
            />
          </TabSurface>
        );
      })}
    </>
  );
}

export const RetainedChatLayer = memo(RetainedChatLayerComponent);
