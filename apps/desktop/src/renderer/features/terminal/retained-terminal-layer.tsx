import { TabSurface } from '../detached-tabs/tab-surface';
import { useDetachedTabs } from '../detached-tabs/detached-tab-state';
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  type ProjectWithWorkspaces,
  type TerminalTab,
  type WorkspaceId,
  type WorkspaceSession,
} from '@hearth/contracts';

import { TerminalTabSurface } from './terminal-tab-surface';
import {
  selectTerminalParking,
  type TerminalRetentionClock,
  type TerminalRetentionClocks,
  type TerminalRetentionView,
} from './terminal-view-retention';
import { visibleWorkspaceTabIds } from '../shell/workspace-tab-surfaces';
import { useAppStore } from '../../store/app-store';
import { terminalViewKey } from '../resources/terminated-terminal-tabs';
export { terminalViewKey } from '../resources/terminated-terminal-tabs';

export interface RetainedTerminalView {
  key: string;
  workspaceId: WorkspaceId;
  workspacePath: string;
  tab: TerminalTab;
}

interface RetainedTerminalLayerProps {
  projects: readonly ProjectWithWorkspaces[];
  currentSession?: WorkspaceSession;
  hiddenTabIds?: ReadonlySet<string>;
  foregroundActive: boolean;
  workbenchVisible: boolean;
  onDefaultTitleResolved: (workspaceId: WorkspaceId, tabId: string, title: string) => void;
  onTitleChange: (workspaceId: WorkspaceId, tabId: string, title: string) => Promise<void>;
}

/** Narrows recoverable Workspace entries to concrete Terminal tabs. */
function terminalTabs(session: WorkspaceSession): TerminalTab[] {
  return session.tabs.filter(
    (candidate): candidate is TerminalTab =>
      candidate.kind === 'terminal' && !('status' in candidate),
  );
}

/** Compares the identities and current snapshots consumed by mounted Terminal views. */
function retainedViewsEqual(
  left: ReadonlyMap<string, RetainedTerminalView>,
  right: ReadonlyMap<string, RetainedTerminalView>,
): boolean {
  if (left.size !== right.size) return false;
  for (const [key, leftView] of left) {
    const rightView = right.get(key);
    if (
      !rightView ||
      leftView.tab !== rightView.tab ||
      leftView.workspacePath !== rightView.workspacePath
    ) {
      return false;
    }
  }
  return true;
}

/** Synchronizes the active Workspace snapshot without pre-mounting unopened Terminal tabs. */
export function projectRetainedTerminalViews(
  retained: ReadonlyMap<string, RetainedTerminalView>,
  projects: readonly ProjectWithWorkspaces[],
  currentSession: WorkspaceSession | undefined,
  visibleTabIds: readonly string[],
  closingTabIds: ReadonlySet<string> = new Set(),
  closedTabIds: ReadonlySet<string> = new Set(),
  closedViewKeys: Readonly<Record<string, true>> = {},
): Map<string, RetainedTerminalView> {
  const workspacePaths = new Map<WorkspaceId, string>();
  for (const project of projects) {
    for (const workspace of project.workspaces) workspacePaths.set(workspace.id, workspace.path);
  }

  const next = new Map(
    [...retained].filter(
      ([key, view]) =>
        workspacePaths.has(view.workspaceId) &&
        !closedTabIds.has(view.tab.id) &&
        !closedViewKeys[key],
    ),
  );
  if (!currentSession) return next;

  const currentTabs = terminalTabs(currentSession);
  const currentTabsById = new Map<string, TerminalTab>(currentTabs.map((tab) => [tab.id, tab]));
  const workspacePath = workspacePaths.get(currentSession.workspaceId);
  for (const [key, view] of next) {
    if (view.workspaceId !== currentSession.workspaceId) continue;
    const currentTab = currentTabsById.get(view.tab.id);
    if ((!currentTab && !closingTabIds.has(view.tab.id)) || !workspacePath) {
      next.delete(key);
      continue;
    }
    next.set(key, { ...view, workspacePath, tab: currentTab ?? view.tab });
  }

  if (!workspacePath) return next;
  for (const tabId of visibleTabIds) {
    const tab = currentTabsById.get(tabId);
    if (!tab) continue;
    const key = terminalViewKey(currentSession.workspaceId, tab.id);
    if (closedViewKeys[key]) continue;
    next.set(key, {
      key,
      workspaceId: currentSession.workspaceId,
      workspacePath,
      tab,
    });
  }
  return next;
}

/** Maintains hidden timestamps and activation order across tab and Workspace switches. */
function synchronizeClocks(input: {
  views: readonly RetainedTerminalView[];
  activeKey?: string;
  visibleKeys: ReadonlySet<string>;
  activeWorkspaceId?: WorkspaceId;
  nowMs: number;
  sequenceRef: { current: number };
  previousActiveKeyRef: { current?: string };
  previousActiveWorkspaceRef: { current?: WorkspaceId };
  tabActivationSequences: Map<string, number>;
  workspaceActivationSequences: Map<string, number>;
  tabClocks: Map<string, TerminalRetentionClock>;
  workspaceClocks: Map<string, TerminalRetentionClock>;
}): void {
  const {
    views,
    activeKey,
    visibleKeys,
    activeWorkspaceId,
    nowMs,
    sequenceRef,
    previousActiveKeyRef,
    previousActiveWorkspaceRef,
    tabActivationSequences,
    workspaceActivationSequences,
    tabClocks,
    workspaceClocks,
  } = input;
  const currentKeys = new Set(views.map((view) => view.key));
  const currentWorkspaceIds = new Set(views.map((view) => view.workspaceId));

  for (const key of [...tabClocks.keys()]) {
    if (!currentKeys.has(key)) tabClocks.delete(key);
  }
  for (const key of [...tabActivationSequences.keys()]) {
    if (!currentKeys.has(key)) tabActivationSequences.delete(key);
  }
  for (const workspaceId of [...workspaceClocks.keys()]) {
    if (!currentWorkspaceIds.has(workspaceId as WorkspaceId)) workspaceClocks.delete(workspaceId);
  }
  for (const workspaceId of [...workspaceActivationSequences.keys()]) {
    if (!currentWorkspaceIds.has(workspaceId as WorkspaceId)) {
      workspaceActivationSequences.delete(workspaceId);
    }
  }

  if (activeKey && activeKey !== previousActiveKeyRef.current) {
    sequenceRef.current += 1;
    tabActivationSequences.set(activeKey, sequenceRef.current);
  }
  for (const view of views) {
    if (visibleKeys.has(view.key)) {
      tabClocks.delete(view.key);
    } else if (!tabClocks.has(view.key)) {
      tabClocks.set(view.key, {
        hiddenSinceMs: nowMs,
        lastActivatedSequence: tabActivationSequences.get(view.key) ?? 0,
      });
    }
  }
  previousActiveKeyRef.current = activeKey;

  if (activeWorkspaceId && activeWorkspaceId !== previousActiveWorkspaceRef.current) {
    sequenceRef.current += 1;
    workspaceActivationSequences.set(activeWorkspaceId, sequenceRef.current);
  }
  for (const workspaceId of currentWorkspaceIds) {
    if (workspaceId === activeWorkspaceId) {
      workspaceClocks.delete(workspaceId);
    } else if (!workspaceClocks.has(workspaceId)) {
      workspaceClocks.set(workspaceId, {
        hiddenSinceMs: nowMs,
        lastActivatedSequence: workspaceActivationSequences.get(workspaceId) ?? 0,
      });
    }
  }
  previousActiveWorkspaceRef.current = activeWorkspaceId;
}

/** Keeps activated Terminal views warm and schedules bounded cold parking without polling. */
function RetainedTerminalLayerComponent({
  projects,
  currentSession,
  hiddenTabIds,
  foregroundActive,
  workbenchVisible,
  onDefaultTitleResolved,
  onTitleChange,
}: RetainedTerminalLayerProps) {
  const detached = useDetachedTabs((state) => state.states);
  const sessions = useAppStore((state) => state.workspaceSessions);
  const closedViewKeys = useAppStore((state) => state.closedTerminalViewKeys);
  const [retained, setRetained] = useState<Map<string, RetainedTerminalView>>(() => new Map());
  const [parkReadyKeys, setParkReadyKeys] = useState<ReadonlySet<string>>(() => new Set());
  const [parkingRevision, setParkingRevision] = useState(0);
  const sequenceRef = useRef(0);
  const previousActiveKeyRef = useRef<string | undefined>(undefined);
  const previousActiveWorkspaceRef = useRef<WorkspaceId | undefined>(undefined);
  const tabClocksRef = useRef(new Map<string, TerminalRetentionClock>());
  const workspaceClocksRef = useRef(new Map<string, TerminalRetentionClock>());
  const tabActivationSequencesRef = useRef(new Map<string, number>());
  const workspaceActivationSequencesRef = useRef(new Map<string, number>());
  const previousHiddenTabIdsRef = useRef<ReadonlySet<string>>(new Set());
  const visibleTabIds = useMemo(
    () => visibleWorkspaceTabIds(currentSession, workbenchVisible, hiddenTabIds),
    [currentSession, hiddenTabIds, workbenchVisible],
  );
  const closedTabIds = useMemo(
    () =>
      new Set([...previousHiddenTabIdsRef.current].filter((tabId) => !hiddenTabIds?.has(tabId))),
    [hiddenTabIds],
  );
  const views = useMemo(() => {
    let next = projectRetainedTerminalViews(
      retained,
      projects,
      currentSession,
      visibleTabIds,
      hiddenTabIds,
      closedTabIds,
      closedViewKeys,
    );
    for (const session of Object.values(sessions)) {
      const floating = detached
        .filter((state) => state.workspaceId === session.workspaceId)
        .map((state) => state.tabId);
      if (floating.length || session.workspaceId !== currentSession?.workspaceId)
        next = projectRetainedTerminalViews(
          next,
          projects,
          session,
          floating,
          hiddenTabIds,
          closedTabIds,
          closedViewKeys,
        );
    }
    return next;
  }, [
    closedTabIds,
    closedViewKeys,
    currentSession,
    hiddenTabIds,
    projects,
    retained,
    visibleTabIds,
    sessions,
    detached,
  ]);
  const viewList = useMemo(() => [...views.values()], [views]);
  const activeWorkspaceId = workbenchVisible ? currentSession?.workspaceId : undefined;
  const activeKey = useMemo(() => {
    if (!workbenchVisible || !currentSession?.activeTabId) return undefined;
    const active = currentSession.tabs.find((tab) => tab.id === currentSession.activeTabId);
    return active?.kind === 'terminal'
      ? terminalViewKey(currentSession.workspaceId, active.id)
      : undefined;
  }, [currentSession, workbenchVisible]);
  const visibleKeys = useMemo(
    () =>
      new Set([
        ...(currentSession
          ? visibleTabIds.map((tabId) => terminalViewKey(currentSession.workspaceId, tabId))
          : []),
        ...detached
          .filter((state) => state.kind === 'terminal')
          .map((state) => terminalViewKey(state.workspaceId, state.tabId)),
      ]),
    [currentSession, visibleTabIds, detached],
  );

  useEffect(() => {
    if (!retainedViewsEqual(retained, views)) setRetained(views);
  }, [retained, views]);

  useEffect(() => {
    previousHiddenTabIdsRef.current = hiddenTabIds ?? new Set();
  }, [hiddenTabIds]);

  useEffect(() => {
    const validKeys = new Set(views.keys());
    setParkReadyKeys((current) => {
      const next = new Set([...current].filter((key) => validKeys.has(key)));
      return next.size === current.size ? current : next;
    });
  }, [views]);

  const viewIdentity = viewList.map((view) => view.key).join('\u0001');
  useLayoutEffect(() => {
    synchronizeClocks({
      views: viewList,
      activeKey,
      visibleKeys,
      activeWorkspaceId,
      nowMs: Date.now(),
      sequenceRef,
      previousActiveKeyRef,
      previousActiveWorkspaceRef,
      tabActivationSequences: tabActivationSequencesRef.current,
      workspaceActivationSequences: workspaceActivationSequencesRef.current,
      tabClocks: tabClocksRef.current,
      workspaceClocks: workspaceClocksRef.current,
    });
    for (const state of detached) workspaceClocksRef.current.delete(state.workspaceId);
    setParkingRevision((revision) => revision + 1);
  }, [activeKey, activeWorkspaceId, viewIdentity, visibleKeys, detached]);

  const retentionViews = useMemo<TerminalRetentionView[]>(
    () =>
      viewList.map((view) => ({
        key: view.key,
        workspaceId: view.workspaceId,
        parkReady: parkReadyKeys.has(view.key),
      })),
    [parkReadyKeys, viewList],
  );
  const clocks = useMemo<TerminalRetentionClocks>(
    () => ({
      tabs: tabClocksRef.current,
      workspaces: workspaceClocksRef.current,
    }),
    [parkingRevision],
  );
  const parking = selectTerminalParking({
    views: retentionViews,
    clocks,
    nowMs: Date.now(),
  });

  useEffect(() => {
    if (parking.nextDeadlineMs === undefined) return;
    const timer = window.setTimeout(
      () => setParkingRevision((revision) => revision + 1),
      Math.max(0, parking.nextDeadlineMs - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [parking.nextDeadlineMs]);

  const handleParkReadyChange = useCallback((key: string, ready: boolean) => {
    setParkReadyKeys((current) => {
      if (current.has(key) === ready) return current;
      const next = new Set(current);
      if (ready) next.add(key);
      else next.delete(key);
      return next;
    });
  }, []);

  return (
    <>
      {viewList.map((view) => {
        const floating = detached.some(
          (state) => state.workspaceId === view.workspaceId && state.tabId === view.tab.id,
        );
        const visible = floating || visibleKeys.has(view.key);
        const active = floating || (visible && foregroundActive);
        const workspaceParked =
          view.workspaceId !== activeWorkspaceId &&
          parking.parkedWorkspaceIds.has(view.workspaceId);
        const tabParked = !visible && parking.parkedTabKeys.has(view.key);
        if (!floating && (workspaceParked || tabParked)) return null;
        return (
          <TabSurface
            key={view.key}
            target={{ workspaceId: view.workspaceId, tabId: view.tab.id }}
            tab={view.tab}
            className="absolute top-0 left-0 min-h-0 min-w-0"
            style={{
              display: visible ? 'flex' : 'none',
              opacity: visible ? 1 : 0,
              pointerEvents: visible ? 'auto' : 'none',
            }}
            aria-hidden={!visible}
            inert={!visible}
            data-terminal-view-key={view.key}
            data-workspace-retained-surface={view.tab.id}
          >
            <TerminalTabSurface
              workspaceId={view.workspaceId}
              tab={view.tab}
              active={active}
              onDefaultTitleResolved={(tabId, title) =>
                onDefaultTitleResolved(view.workspaceId, tabId, title)
              }
              onTitleChange={(tabId, title) => onTitleChange(view.workspaceId, tabId, title)}
              onParkReadyChange={(ready) => handleParkReadyChange(view.key, ready)}
            />
          </TabSurface>
        );
      })}
    </>
  );
}

/** Isolates retained Terminal views from Sidebar tool and preference updates. */
export const RetainedTerminalLayer = memo(RetainedTerminalLayerComponent, (previous, next) => {
  const previousSession = previous.currentSession;
  const nextSession = next.currentSession;
  return (
    previous.projects === next.projects &&
    previous.foregroundActive === next.foregroundActive &&
    previous.hiddenTabIds === next.hiddenTabIds &&
    previous.workbenchVisible === next.workbenchVisible &&
    previous.onDefaultTitleResolved === next.onDefaultTitleResolved &&
    previous.onTitleChange === next.onTitleChange &&
    previousSession?.workspaceId === nextSession?.workspaceId &&
    previousSession?.tabs === nextSession?.tabs &&
    previousSession?.tabGroups === nextSession?.tabGroups &&
    previousSession?.activeTabId === nextSession?.activeTabId &&
    previousSession?.sidebar.visible === nextSession?.sidebar.visible &&
    previousSession?.sidebar.activeTabId === nextSession?.sidebar.activeTabId
  );
});
