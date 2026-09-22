import type {
  BrowserRecentEntry,
  BrowserTab,
  ProjectWithWorkspaces,
  WorkspaceId,
  WorkspaceSession,
} from '@hearth/contracts';
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import { BrowserTabView } from './browser-tab-view';
import { visibleWorkspaceTabIds } from '../shell/workspace-tab-surfaces';

const EMPTY_RECENT_ENTRIES: readonly BrowserRecentEntry[] = Object.freeze([]);
export const BROWSER_TAB_RETAIN_LIMIT = 4;
export const BROWSER_WORKSPACE_RETAIN_LIMIT = 2;
export const BROWSER_RETAIN_TTL_MS = 10 * 60_000;

export interface RetainedBrowserView {
  key: string;
  recentEntries: readonly BrowserRecentEntry[];
  tab: BrowserTab;
  workspaceId: WorkspaceId;
}

export interface BrowserRetentionClock {
  hiddenSinceMs: number;
  sequence: number;
}

interface RetainedBrowserLayerProps {
  projects: readonly ProjectWithWorkspaces[];
  currentSession?: WorkspaceSession;
  floatingTabId?: string;
  hiddenTabIds?: ReadonlySet<string>;
  workbenchVisible: boolean;
}

export function browserViewKey(workspaceId: WorkspaceId, tabId: string): string {
  return `${workspaceId}\0${tabId}`;
}

export function browserRetentionTabIds(
  visibleTabIds: readonly string[],
  floatingTabId?: string,
): readonly string[] {
  return floatingTabId && !visibleTabIds.includes(floatingTabId)
    ? [...visibleTabIds, floatingTabId]
    : visibleTabIds;
}

/** Projects the current visible Browser tabs into the retained set during render. */
export function projectRetainedBrowserViews(
  retained: ReadonlyMap<string, RetainedBrowserView>,
  validWorkspaceIds: ReadonlySet<WorkspaceId>,
  currentSession: WorkspaceSession | undefined,
  retainedTabIds: readonly string[],
  closingTabIds: ReadonlySet<string> = new Set(),
  closedTabIds: ReadonlySet<string> = new Set(),
): Map<string, RetainedBrowserView> {
  const next = new Map(
    [...retained].filter(
      ([, view]) => validWorkspaceIds.has(view.workspaceId) && !closedTabIds.has(view.tab.id),
    ),
  );
  if (!currentSession) return next;
  const browserTabs = new Map(
    currentSession.tabs
      .filter((tab): tab is BrowserTab => tab.kind === 'browser' && tab.status === 'ready')
      .map((tab) => [tab.id, tab]),
  );
  for (const [key, view] of next) {
    if (view.workspaceId !== currentSession.workspaceId) continue;
    const tab = browserTabs.get(view.tab.id);
    if (!tab && !closingTabIds.has(view.tab.id)) next.delete(key);
    else
      next.set(key, {
        ...view,
        tab: tab ?? view.tab,
        recentEntries: currentSession.browser.recentEntries,
      });
  }
  for (const tabId of retainedTabIds) {
    const tab = browserTabs.get(tabId);
    if (!tab) continue;
    const key = browserViewKey(currentSession.workspaceId, tab.id);
    next.set(key, {
      key,
      workspaceId: currentSession.workspaceId,
      tab,
      recentEntries: currentSession.browser.recentEntries,
    });
  }
  return next;
}

function retainedBrowserViewsEqual(
  left: ReadonlyMap<string, RetainedBrowserView>,
  right: ReadonlyMap<string, RetainedBrowserView>,
): boolean {
  if (left.size !== right.size) return false;
  for (const [key, leftView] of left) {
    const rightView = right.get(key);
    if (
      !rightView ||
      leftView.tab !== rightView.tab ||
      leftView.recentEntries !== rightView.recentEntries
    )
      return false;
  }
  return true;
}

/** Selects expired and least-recently-used hidden Browser guests without evicting visible views. */
export function selectBrowserEvictions(input: {
  clocks: ReadonlyMap<string, BrowserRetentionClock>;
  views: readonly RetainedBrowserView[];
  visibleKeys: ReadonlySet<string>;
  activeWorkspaceId?: WorkspaceId;
  nowMs: number;
}): { keys: ReadonlySet<string>; nextDeadlineMs?: number } {
  const { clocks, views, visibleKeys, activeWorkspaceId, nowMs } = input;
  const keys = new Set<string>();
  let nextDeadlineMs: number | undefined;
  const hidden = views
    .filter((view) => !visibleKeys.has(view.key))
    .map((view) => ({ view, clock: clocks.get(view.key) }))
    .filter((entry): entry is { view: RetainedBrowserView; clock: BrowserRetentionClock } =>
      Boolean(entry.clock),
    );
  for (const entry of hidden) {
    const deadline = entry.clock.hiddenSinceMs + BROWSER_RETAIN_TTL_MS;
    if (deadline <= nowMs) keys.add(entry.view.key);
    else
      nextDeadlineMs = nextDeadlineMs === undefined ? deadline : Math.min(nextDeadlineMs, deadline);
  }
  const remaining = hidden
    .filter(({ view }) => !keys.has(view.key))
    .sort((left, right) => right.clock.sequence - left.clock.sequence);
  const visibleCount = views.length - hidden.length;
  const hiddenBudget = Math.max(0, BROWSER_TAB_RETAIN_LIMIT - visibleCount);
  for (const entry of remaining.slice(hiddenBudget)) keys.add(entry.view.key);

  const workspaceRecency = new Map<WorkspaceId, number>();
  for (const { view, clock } of remaining)
    workspaceRecency.set(
      view.workspaceId,
      Math.max(workspaceRecency.get(view.workspaceId) ?? 0, clock.sequence),
    );
  if (activeWorkspaceId) workspaceRecency.set(activeWorkspaceId, Number.MAX_SAFE_INTEGER);
  const allowedWorkspaces = new Set(
    [...workspaceRecency]
      .sort((left, right) => right[1] - left[1])
      .slice(0, BROWSER_WORKSPACE_RETAIN_LIMIT)
      .map(([workspaceId]) => workspaceId),
  );
  for (const view of views)
    if (!visibleKeys.has(view.key) && !allowedWorkspaces.has(view.workspaceId)) keys.add(view.key);
  return { keys, nextDeadlineMs };
}

/** Keeps recently visible Browser guests mounted across Workspace and Tab switches. */
function RetainedBrowserLayerComponent({
  projects,
  currentSession,
  floatingTabId,
  hiddenTabIds,
  workbenchVisible,
}: RetainedBrowserLayerProps) {
  const [retained, setRetained] = useState<Map<string, RetainedBrowserView>>(() => new Map());
  const [revision, setRevision] = useState(0);
  const clocksRef = useRef(new Map<string, BrowserRetentionClock>());
  const sequenceRef = useRef(0);
  const previousHiddenTabIdsRef = useRef<ReadonlySet<string>>(new Set());
  const validWorkspaceIds = useMemo(
    () => new Set(projects.flatMap(({ workspaces }) => workspaces.map(({ id }) => id))),
    [projects],
  );
  const visibleTabIds = visibleWorkspaceTabIds(currentSession, workbenchVisible, hiddenTabIds);
  const retainedTabIds = browserRetentionTabIds(visibleTabIds, floatingTabId);
  const visibleKeys = new Set(
    currentSession
      ? retainedTabIds.map((tabId) => browserViewKey(currentSession.workspaceId, tabId))
      : [],
  );
  const visibleIdentity = [...visibleKeys].sort().join('\0');
  const retainedTabIdentity = retainedTabIds.join('\0');
  const closedTabIds = useMemo(
    () =>
      new Set([...previousHiddenTabIdsRef.current].filter((tabId) => !hiddenTabIds?.has(tabId))),
    [hiddenTabIds],
  );

  const views = useMemo(
    () =>
      projectRetainedBrowserViews(
        retained,
        validWorkspaceIds,
        currentSession,
        retainedTabIds,
        hiddenTabIds,
        closedTabIds,
      ),
    [closedTabIds, currentSession, hiddenTabIds, retained, retainedTabIdentity, validWorkspaceIds],
  );

  useEffect(() => {
    if (!retainedBrowserViewsEqual(retained, views)) setRetained(views);
  }, [retained, views]);

  useEffect(() => {
    previousHiddenTabIdsRef.current = hiddenTabIds ?? new Set();
  }, [hiddenTabIds]);

  const retainedIdentity = [...views.keys()].join('\0');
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
    setRevision((value) => value + 1);
  }, [retainedIdentity, visibleIdentity]);

  const selection = selectBrowserEvictions({
    clocks: clocksRef.current,
    views: [...views.values()],
    visibleKeys,
    activeWorkspaceId: workbenchVisible ? currentSession?.workspaceId : undefined,
    nowMs: Date.now(),
  });
  const evictionIdentity = [...selection.keys].sort().join('\0');
  useEffect(() => {
    if (!evictionIdentity) return;
    setRetained((current) => new Map([...current].filter(([key]) => !selection.keys.has(key))));
  }, [evictionIdentity]);

  useEffect(() => {
    if (selection.nextDeadlineMs === undefined) return;
    const timer = window.setTimeout(
      () => setRevision((value) => value + 1),
      Math.max(0, selection.nextDeadlineMs - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [selection.nextDeadlineMs, revision]);

  return (
    <>
      {[...views.values()].map((view) => {
        const visible = visibleKeys.has(view.key);
        return (
          <div
            key={view.key}
            className="absolute top-0 left-0 min-h-0 min-w-0"
            style={{ display: visible ? 'flex' : 'none', pointerEvents: visible ? 'auto' : 'none' }}
            aria-hidden={!visible}
            inert={!visible}
            data-browser-view-key={view.tab.id}
            data-workspace-retained-surface={view.tab.id}
          >
            <BrowserTabView
              tab={view.tab}
              visible={visible}
              recentEntries={
                visible && view.tab.url === 'about:blank'
                  ? view.recentEntries
                  : EMPTY_RECENT_ENTRIES
              }
            />
          </div>
        );
      })}
    </>
  );
}

export const RetainedBrowserLayer = memo(RetainedBrowserLayerComponent);
