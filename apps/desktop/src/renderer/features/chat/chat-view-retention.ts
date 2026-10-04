import type { ChatTab, WorkspaceId, WorkspaceSession } from '@hearth/contracts';

export const CHAT_WORKSPACE_RETAIN_LIMIT = 4;
export const CHAT_BACKGROUND_TAB_RETAIN_LIMIT = 8;
export const CHAT_RETAIN_TTL_MS = 10 * 60_000;

export interface RetainedChatView {
  key: string;
  tab: ChatTab;
  workspaceId: WorkspaceId;
}

export interface ChatRetentionClock {
  hiddenSinceMs: number;
  sequence: number;
}

/** Builds a Renderer identity that remains unique even if imported sessions reuse a Tab id. */
export function chatViewKey(workspaceId: WorkspaceId, tabId: string): string {
  return `${workspaceId}\0${tabId}`;
}

function readyChatTabs(session: WorkspaceSession): Map<string, ChatTab> {
  return new Map(
    session.tabs
      .filter(
        (tab): tab is ChatTab => tab.kind === 'chat' && 'status' in tab && tab.status === 'ready',
      )
      .map((tab) => [tab.id, tab]),
  );
}

/** Adds newly visible Chats while refreshing or removing retained views in the active Workspace. */
export function projectRetainedChatViews(
  retained: ReadonlyMap<string, RetainedChatView>,
  validWorkspaceIds: ReadonlySet<WorkspaceId>,
  currentSession: WorkspaceSession | undefined,
  visibleTabIds: readonly string[],
  closingTabIds: ReadonlySet<string> = new Set(),
  closedTabIds: ReadonlySet<string> = new Set(),
): Map<string, RetainedChatView> {
  const next = new Map(
    [...retained].filter(
      ([, view]) => validWorkspaceIds.has(view.workspaceId) && !closedTabIds.has(view.tab.id),
    ),
  );
  if (!currentSession) return next;

  const currentTabs = readyChatTabs(currentSession);
  for (const [key, view] of next) {
    if (view.workspaceId !== currentSession.workspaceId) continue;
    const current = currentTabs.get(view.tab.id);
    if (!current && !closingTabIds.has(view.tab.id)) next.delete(key);
    else if (current) next.set(key, { ...view, tab: current });
  }
  for (const tabId of visibleTabIds) {
    const tab = currentTabs.get(tabId);
    if (!tab) continue;
    const key = chatViewKey(currentSession.workspaceId, tab.id);
    next.set(key, { key, tab, workspaceId: currentSession.workspaceId });
  }
  return next;
}

/** Selects expired and least-recently-used background Chats while protecting visible surfaces. */
export function selectChatEvictions(input: {
  activeWorkspaceId?: WorkspaceId;
  visibleKeys?: ReadonlySet<string>;
  clocks: ReadonlyMap<string, ChatRetentionClock>;
  nowMs: number;
  views: readonly RetainedChatView[];
}): ReadonlySet<string> {
  const { activeWorkspaceId, clocks, nowMs, views } = input;
  const evicted = new Set<string>();
  const background = views.filter((view) =>
    input.visibleKeys ? !input.visibleKeys.has(view.key) : view.workspaceId !== activeWorkspaceId,
  );

  for (const view of background) {
    const clock = clocks.get(view.key);
    if (clock && nowMs - clock.hiddenSinceMs >= CHAT_RETAIN_TTL_MS) evicted.add(view.key);
  }

  const workspaceRecency = new Map<WorkspaceId, number>();
  for (const view of background) {
    if (evicted.has(view.key)) continue;
    if (view.workspaceId === activeWorkspaceId) continue;
    workspaceRecency.set(
      view.workspaceId,
      Math.max(workspaceRecency.get(view.workspaceId) ?? 0, clocks.get(view.key)?.sequence ?? 0),
    );
  }
  const backgroundWorkspaceLimit = Math.max(
    0,
    CHAT_WORKSPACE_RETAIN_LIMIT - (activeWorkspaceId ? 1 : 0),
  );
  const retainedWorkspaceIds = new Set(
    [...workspaceRecency]
      .sort((left, right) => right[1] - left[1] || String(left[0]).localeCompare(String(right[0])))
      .slice(0, backgroundWorkspaceLimit)
      .map(([workspaceId]) => workspaceId),
  );
  for (const view of background)
    if (view.workspaceId !== activeWorkspaceId && !retainedWorkspaceIds.has(view.workspaceId))
      evicted.add(view.key);

  const retainedBackground = background
    .filter((view) => !evicted.has(view.key))
    .sort(
      (left, right) =>
        (clocks.get(right.key)?.sequence ?? 0) - (clocks.get(left.key)?.sequence ?? 0) ||
        left.key.localeCompare(right.key),
    );
  for (const view of retainedBackground.slice(CHAT_BACKGROUND_TAB_RETAIN_LIMIT))
    evicted.add(view.key);
  return evicted;
}

export function retainedChatViewsEqual(
  left: ReadonlyMap<string, RetainedChatView>,
  right: ReadonlyMap<string, RetainedChatView>,
): boolean {
  if (left.size !== right.size) return false;
  for (const [key, view] of left) {
    const next = right.get(key);
    if (!next || next.tab !== view.tab || next.workspaceId !== view.workspaceId) return false;
  }
  return true;
}
