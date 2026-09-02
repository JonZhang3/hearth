import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  TerminalTabSchema,
  type ProjectWithWorkspaces,
  type TerminalTab,
  type WorkspaceId,
  type WorkspaceSession,
} from "@hearth/contracts";

import { TerminalTabView } from "./terminal-tab-view";
import {
  selectTerminalParking,
  type TerminalRetentionClock,
  type TerminalRetentionClocks,
  type TerminalRetentionView,
} from "./terminal-view-retention";

export interface RetainedTerminalView {
  key: string;
  workspaceId: WorkspaceId;
  workspacePath: string;
  tab: TerminalTab;
}

interface RetainedTerminalLayerProps {
  projects: readonly ProjectWithWorkspaces[];
  currentSession?: WorkspaceSession;
  workbenchVisible: boolean;
  onDefaultTitleResolved: (
    workspaceId: WorkspaceId,
    tabId: string,
    title: string,
  ) => void;
  onTitleChange: (workspaceId: WorkspaceId, tabId: string, title: string) => Promise<void>;
}

/** Builds a collision-free Renderer identity without changing persisted tab identifiers. */
export function terminalViewKey(workspaceId: WorkspaceId, tabId: string): string {
  return `${workspaceId}\0${tabId}`;
}

/** Narrows recoverable Workspace entries to concrete Terminal tabs. */
function terminalTabs(session: WorkspaceSession): TerminalTab[] {
  return session.tabs.flatMap((candidate) => {
    const parsed = TerminalTabSchema.safeParse(candidate);
    return parsed.success ? [parsed.data] : [];
  });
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
  retainActiveTerminal: boolean,
): Map<string, RetainedTerminalView> {
  const workspacePaths = new Map<WorkspaceId, string>();
  for (const project of projects) {
    for (const workspace of project.workspaces) workspacePaths.set(workspace.id, workspace.path);
  }

  const next = new Map(
    [...retained].filter(([, view]) => workspacePaths.has(view.workspaceId)),
  );
  if (!currentSession) return next;

  const currentTabs = terminalTabs(currentSession);
  const currentTabsById = new Map<string, TerminalTab>(
    currentTabs.map((tab) => [tab.id, tab]),
  );
  const workspacePath = workspacePaths.get(currentSession.workspaceId);
  for (const [key, view] of next) {
    if (view.workspaceId !== currentSession.workspaceId) continue;
    const currentTab = currentTabsById.get(view.tab.id);
    if (!currentTab || !workspacePath) {
      next.delete(key);
      continue;
    }
    next.set(key, { ...view, workspacePath, tab: currentTab });
  }

  if (!retainActiveTerminal || !workspacePath || !currentSession.activeTabId) return next;
  const activeTab = currentTabsById.get(currentSession.activeTabId);
  if (!activeTab) return next;
  const key = terminalViewKey(currentSession.workspaceId, activeTab.id);
  next.set(key, {
    key,
    workspaceId: currentSession.workspaceId,
    workspacePath,
    tab: activeTab,
  });
  return next;
}

/** Maintains hidden timestamps and activation order across tab and Workspace switches. */
function synchronizeClocks(input: {
  views: readonly RetainedTerminalView[];
  activeKey?: string;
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
    if (view.key === activeKey) {
      tabClocks.delete(view.key);
    } else if (!tabClocks.has(view.key)) {
      tabClocks.set(view.key, {
        hiddenSinceMs: nowMs,
        lastActivatedSequence: tabActivationSequences.get(view.key) ?? 0,
      });
    }
  }
  previousActiveKeyRef.current = activeKey;

  if (
    activeWorkspaceId &&
    activeWorkspaceId !== previousActiveWorkspaceRef.current
  ) {
    sequenceRef.current += 1;
    workspaceActivationSequences.set(activeWorkspaceId, sequenceRef.current);
  }
  for (const workspaceId of currentWorkspaceIds) {
    if (workspaceId === activeWorkspaceId) {
      workspaceClocks.delete(workspaceId);
    } else if (!workspaceClocks.has(workspaceId)) {
      workspaceClocks.set(workspaceId, {
        hiddenSinceMs: nowMs,
        lastActivatedSequence:
          workspaceActivationSequences.get(workspaceId) ?? 0,
      });
    }
  }
  previousActiveWorkspaceRef.current = activeWorkspaceId;
}

/** Keeps activated Terminal views warm and schedules bounded cold parking without polling. */
export function RetainedTerminalLayer({
  projects,
  currentSession,
  workbenchVisible,
  onDefaultTitleResolved,
  onTitleChange,
}: RetainedTerminalLayerProps) {
  const [retained, setRetained] = useState<Map<string, RetainedTerminalView>>(
    () => new Map(),
  );
  const [parkReadyKeys, setParkReadyKeys] = useState<ReadonlySet<string>>(
    () => new Set(),
  );
  const [parkingRevision, setParkingRevision] = useState(0);
  const sequenceRef = useRef(0);
  const previousActiveKeyRef = useRef<string | undefined>(undefined);
  const previousActiveWorkspaceRef = useRef<WorkspaceId | undefined>(undefined);
  const tabClocksRef = useRef(new Map<string, TerminalRetentionClock>());
  const workspaceClocksRef = useRef(new Map<string, TerminalRetentionClock>());
  const tabActivationSequencesRef = useRef(new Map<string, number>());
  const workspaceActivationSequencesRef = useRef(new Map<string, number>());

  const views = useMemo(
    () =>
      projectRetainedTerminalViews(
        retained,
        projects,
        currentSession,
        workbenchVisible,
      ),
    [currentSession, projects, retained, workbenchVisible],
  );
  const viewList = useMemo(() => [...views.values()], [views]);
  const activeWorkspaceId = workbenchVisible ? currentSession?.workspaceId : undefined;
  const activeKey = useMemo(() => {
    if (!workbenchVisible || !currentSession?.activeTabId) return undefined;
    const active = TerminalTabSchema.safeParse(
      currentSession.tabs.find((tab) => tab.id === currentSession.activeTabId),
    );
    return active.success
      ? terminalViewKey(currentSession.workspaceId, active.data.id)
      : undefined;
  }, [currentSession, workbenchVisible]);

  useEffect(() => {
    if (!retainedViewsEqual(retained, views)) setRetained(views);
  }, [retained, views]);

  useEffect(() => {
    const validKeys = new Set(views.keys());
    setParkReadyKeys((current) => {
      const next = new Set([...current].filter((key) => validKeys.has(key)));
      return next.size === current.size ? current : next;
    });
  }, [views]);

  const viewIdentity = viewList.map((view) => view.key).join("\u0001");
  useLayoutEffect(() => {
    synchronizeClocks({
      views: viewList,
      activeKey,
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
    setParkingRevision((revision) => revision + 1);
  }, [activeKey, activeWorkspaceId, viewIdentity]);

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
        const visible = view.key === activeKey;
        const workspaceParked =
          view.workspaceId !== activeWorkspaceId &&
          parking.parkedWorkspaceIds.has(view.workspaceId);
        const tabParked = !visible && parking.parkedTabKeys.has(view.key);
        if (workspaceParked || tabParked) return null;
        return (
          <div
            key={view.key}
            className="absolute inset-0 z-10 min-h-0 min-w-0"
            style={{
              display: visible ? "flex" : "none",
              opacity: visible ? 1 : 0,
              pointerEvents: visible ? "auto" : "none",
            }}
            aria-hidden={!visible}
            inert={!visible}
            data-terminal-view-key={view.key}
          >
            <TerminalTabView
              workspaceId={view.workspaceId}
              tab={view.tab}
              active={visible}
              onDefaultTitleResolved={(tabId, title) =>
                onDefaultTitleResolved(view.workspaceId, tabId, title)
              }
              onTitleChange={(tabId, title) => onTitleChange(view.workspaceId, tabId, title)}
              onParkReadyChange={(ready) =>
                handleParkReadyChange(view.key, ready)
              }
            />
          </div>
        );
      })}
    </>
  );
}
