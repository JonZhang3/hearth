import {
  ApplicationSessionSchema,
  TerminalPaneIdSchema,
  TerminalTabIdSchema,
  WorkspaceTabGroupIdSchema,
  WorkspaceSessionSchema,
  type ApplicationSession,
  type ProviderInstanceId,
  type TerminalLayoutNode,
  type TerminalTab,
  type WorkspaceTabGroup,
  type WorkspaceTabGroupId,
  type WorkspaceTabGroupLayoutNode,
  type WorkspaceTab,
  type WorkspaceId,
  type WorkspaceSession,
  type WorkspaceSessionInput,
  type WorkspaceSidebarTool,
} from '@hearth/contracts';

export const DEFAULT_WORKSPACE_SIDEBAR_WIDTH = 320;
export const MAX_WORKSPACE_TAB_GROUPS = 4;
export const MAX_WORKSPACE_LAYOUT_DEPTH = 2;

/** Creates the stable root Group identity for a Workspace without relying on Renderer randomness. */
export function workspaceRootGroupId(workspaceId: WorkspaceId): WorkspaceTabGroupId {
  return WorkspaceTabGroupIdSchema.parse(`${workspaceId}:root`);
}

/** Creates the empty, recoverable shell state for a newly discovered Workspace. */
export function createWorkspaceSession(workspaceId: WorkspaceId): WorkspaceSession {
  const rootGroupId = workspaceRootGroupId(workspaceId);
  return WorkspaceSessionSchema.parse({
    schemaVersion: 1,
    workspaceId,
    tabs: [],
    activeTabId: null,
    tabGroups: [{ id: rootGroupId, tabIds: [], activeTabId: null, previewTabId: null }],
    mainLayout: { kind: 'leaf', groupId: rootGroupId },
    focusedGroupId: rootGroupId,
    browser: { pendingReferences: [], recentEntries: [] },
    sidebar: {
      visible: false,
      width: DEFAULT_WORKSPACE_SIDEBAR_WIDTH,
      openTools: [],
      activeTool: null,
      tabIds: [],
      activeTabId: null,
      sourceControl: {
        viewMode: 'tree',
        historyViewMode: 'tree',
        collapsedSections: ['commits', 'branches', 'remotes'],
        collapsedChangeAreas: [],
        sectionHeights: { commits: null, branches: null, remotes: null },
        targetBranch: null,
        historyFollowComparison: true,
        historyRefFilter: { mode: 'auto' },
        collapsedBranchPaths: [],
      },
    },
    updatedAt: new Date().toISOString(),
  });
}

interface CreateTerminalTabInput {
  id: string;
  paneId: string;
  providerInstanceId?: ProviderInstanceId;
  title?: string;
  createdAt?: string;
}

/** Creates the only Terminal layout supported by the first implementation: one stable leaf. */
export function createTerminalTab(input: CreateTerminalTabInput): TerminalTab {
  const createdAt = input.createdAt ?? new Date().toISOString();
  const paneId = TerminalPaneIdSchema.parse(input.paneId);
  return {
    id: TerminalTabIdSchema.parse(input.id),
    kind: 'terminal',
    title: input.title ?? 'Terminal',
    customTitle: null,
    createdAt,
    activePaneId: paneId,
    layout: { kind: 'leaf', paneId },
    panes: [
      {
        id: paneId,
        target: { kind: 'local' },
        cwd: { kind: 'workspace' },
        createdAt,
        ...(input.providerInstanceId ? { providerInstanceId: input.providerInstanceId } : {}),
      },
    ],
  };
}

function collectLeafIds(node: TerminalLayoutNode, result: string[] = []): string[] {
  if (node.kind === 'leaf') result.push(node.paneId);
  else {
    collectLeafIds(node.first, result);
    collectLeafIds(node.second, result);
  }
  return result;
}

function isTerminalTab(tab: WorkspaceSession['tabs'][number]): tab is TerminalTab {
  return tab.kind === 'terminal' && 'panes' in tab && Array.isArray(tab.panes);
}

/** Returns layout leaf identities in stable visual order. */
export function collectWorkspaceTabGroupIds(
  node: WorkspaceTabGroupLayoutNode,
): WorkspaceTabGroupId[] {
  return node.kind === 'leaf'
    ? [node.groupId]
    : [...collectWorkspaceTabGroupIds(node.first), ...collectWorkspaceTabGroupIds(node.second)];
}

/** Replaces one Group leaf without mutating the persisted layout tree. */
function replaceWorkspaceGroupLeaf(
  node: WorkspaceTabGroupLayoutNode,
  groupId: WorkspaceTabGroupId,
  replacement: WorkspaceTabGroupLayoutNode,
): WorkspaceTabGroupLayoutNode {
  if (node.kind === 'leaf') return node.groupId === groupId ? replacement : node;
  return {
    ...node,
    first: replaceWorkspaceGroupLeaf(node.first, groupId, replacement),
    second: replaceWorkspaceGroupLeaf(node.second, groupId, replacement),
  };
}

/** Removes one Group leaf and promotes its sibling into the vacated layout position. */
function removeWorkspaceGroupLeaf(
  node: WorkspaceTabGroupLayoutNode,
  groupId: WorkspaceTabGroupId,
): WorkspaceTabGroupLayoutNode | null {
  if (node.kind === 'leaf') return node.groupId === groupId ? null : node;
  const first = removeWorkspaceGroupLeaf(node.first, groupId);
  const second = removeWorkspaceGroupLeaf(node.second, groupId);
  if (!first) return second;
  if (!second) return first;
  return { ...node, first, second };
}

/** Returns the maximum split nesting depth for one Workspace layout. */
export function workspaceLayoutDepth(node: WorkspaceTabGroupLayoutNode): number {
  return node.kind === 'leaf'
    ? 0
    : 1 + Math.max(workspaceLayoutDepth(node.first), workspaceLayoutDepth(node.second));
}

export type WorkspaceTabMoveTarget =
  | { kind: 'group'; groupId: WorkspaceTabGroupId; index?: number }
  | {
      kind: 'split';
      groupId: WorkspaceTabGroupId;
      direction: 'left' | 'right' | 'up' | 'down';
      groupIdHint: WorkspaceTabGroupId;
    }
  | { kind: 'sidebar'; index?: number };

/** Identifies resource kinds that can use the narrower Sidebar content surface. */
export function canPlaceWorkspaceTabInSidebar(tab: WorkspaceTab): boolean {
  return (
    tab.kind === 'terminal' ||
    tab.kind === 'browser' ||
    tab.kind === 'file' ||
    tab.kind === 'git-diff' ||
    tab.kind === 'subagent' ||
    tab.kind === 'simulator'
  );
}

/** Retains only live Group members, independently of their visual ordering. */
function groupActivationHistory(
  group: WorkspaceTabGroup,
  tabIds: readonly string[],
  activeTabId: string | null = group.activeTabId,
): string[] {
  return [...new Set([activeTabId, group.activeTabId, ...(group.activationHistory ?? [])])].filter(
    (id): id is string => id !== null && tabIds.includes(id),
  );
}

/** Inserts a newly created Tab into an existing main Group and focuses it. */
export function insertWorkspaceTab(
  session: WorkspaceSession,
  tab: WorkspaceTab,
  groupId: WorkspaceTabGroupId = session.focusedGroupId,
): WorkspaceSession {
  if (session.tabs.some((candidate) => candidate.id === tab.id)) return session;
  const group = session.tabGroups.find((candidate) => candidate.id === groupId);
  if (!group) return session;
  return WorkspaceSessionSchema.parse({
    ...session,
    tabs: [...session.tabs, tab],
    activeTabId: tab.id,
    focusedGroupId: groupId,
    tabGroups: session.tabGroups.map((candidate) =>
      candidate.id === groupId
        ? {
            ...candidate,
            tabIds: [...candidate.tabIds, tab.id],
            activeTabId: tab.id,
            activationHistory: groupActivationHistory(
              candidate,
              [...candidate.tabIds, tab.id],
              tab.id,
            ),
          }
        : candidate,
    ),
    updatedAt: new Date().toISOString(),
  });
}

/** Identifies the resource kinds that may occupy one replaceable main-Group preview slot. */
export function canPreviewWorkspaceTab(tab: WorkspaceTab): boolean {
  return (
    (tab.kind === 'file' ||
      tab.kind === 'chat' ||
      tab.kind === 'git-diff' ||
      tab.kind === 'subagent') &&
    'status' in tab &&
    tab.status === 'ready'
  );
}

/** Inserts an eligible Tab into a Group's preview slot, replacing the previous preview in place. */
export function insertWorkspacePreviewTab(
  session: WorkspaceSession,
  tab: WorkspaceTab,
  groupId: WorkspaceTabGroupId = session.focusedGroupId,
): WorkspaceSession {
  if (!canPreviewWorkspaceTab(tab) || session.tabs.some((candidate) => candidate.id === tab.id))
    return session;
  const group = session.tabGroups.find((candidate) => candidate.id === groupId);
  if (!group) return session;
  const replacedId = group.previewTabId;
  const replacedIndex = replacedId ? group.tabIds.indexOf(replacedId) : -1;
  const nextTabIds = [...group.tabIds];
  if (replacedIndex >= 0) nextTabIds.splice(replacedIndex, 1, tab.id);
  else nextTabIds.push(tab.id);
  return WorkspaceSessionSchema.parse({
    ...session,
    tabs: [...session.tabs.filter((candidate) => candidate.id !== replacedId), tab],
    activeTabId: tab.id,
    focusedGroupId: groupId,
    tabGroups: session.tabGroups.map((candidate) =>
      candidate.id === groupId
        ? {
            ...candidate,
            tabIds: nextTabIds,
            activeTabId: tab.id,
            activationHistory: groupActivationHistory(candidate, nextTabIds, tab.id),
            previewTabId: tab.id,
          }
        : candidate,
    ),
    updatedAt: new Date().toISOString(),
  });
}

/** Converts one preview Tab into an ordinary persistent Tab without changing its placement. */
export function pinWorkspaceTab(session: WorkspaceSession, tabId: string): WorkspaceSession {
  if (!session.tabGroups.some((group) => group.previewTabId === tabId)) return session;
  return WorkspaceSessionSchema.parse({
    ...session,
    tabGroups: session.tabGroups.map((group) =>
      group.previewTabId === tabId ? { ...group, previewTabId: null } : group,
    ),
    updatedAt: new Date().toISOString(),
  });
}

/** Removes a Tab placement and collapses any empty non-root Group created by the removal. */
export function removeWorkspaceTabFromSession(
  session: WorkspaceSession,
  tabId: string,
): WorkspaceSession | undefined {
  if (!session.tabs.some((tab) => tab.id === tabId)) return undefined;
  let groups = session.tabGroups.map((group) => {
    const tabIds = group.tabIds.filter((id) => id !== tabId);
    const activationHistory = groupActivationHistory(group, tabIds);
    return {
      ...group,
      tabIds,
      activationHistory,
      activeTabId:
        group.activeTabId === tabId || !tabIds.includes(group.activeTabId ?? '')
          ? (activationHistory[0] ?? tabIds[0] ?? null)
          : group.activeTabId,
      previewTabId: group.previewTabId === tabId ? null : group.previewTabId,
    };
  });
  let layout = session.mainLayout;
  let focusedGroupId = session.focusedGroupId;
  for (const emptyGroup of groups.filter((group) => group.tabIds.length === 0)) {
    if (groups.length <= 1) break;
    groups = groups.filter((group) => group.id !== emptyGroup.id);
    layout = removeWorkspaceGroupLeaf(layout, emptyGroup.id) ?? layout;
    if (focusedGroupId === emptyGroup.id) focusedGroupId = groups[0]!.id;
  }
  const sidebarTabIds = session.sidebar.tabIds.filter((id) => id !== tabId);
  const sidebarOrder = session.sidebar.itemOrder.filter((id) => id !== tabId);
  const closedIndex = session.sidebar.itemOrder.indexOf(tabId);
  const neighbor = sidebarOrder[closedIndex] ?? sidebarOrder[closedIndex - 1];
  const activeTabId =
    session.activeTabId === tabId
      ? (groups.find((group) => group.id === focusedGroupId)?.activeTabId ??
        sidebarTabIds[0] ??
        null)
      : session.activeTabId;
  return WorkspaceSessionSchema.parse({
    ...session,
    tabs: session.tabs.filter((tab) => tab.id !== tabId),
    activeTabId,
    tabGroups: groups,
    mainLayout: layout,
    focusedGroupId,
    sidebar: {
      ...session.sidebar,
      tabIds: sidebarTabIds,
      activeTool:
        session.sidebar.activeTabId === tabId
          ? (session.sidebar.openTools.find((id) => id === neighbor) ?? null)
          : session.sidebar.activeTool,
      activeTabId:
        session.sidebar.activeTabId === tabId
          ? (sidebarTabIds.find((id) => id === neighbor) ?? null)
          : session.sidebar.activeTabId,
    },
    updatedAt: new Date().toISOString(),
  });
}

/** Moves one Tab between Groups or the Sidebar while preserving a bounded valid layout. */
export function moveWorkspaceTab(
  session: WorkspaceSession,
  tabId: string,
  target: WorkspaceTabMoveTarget,
): WorkspaceSession {
  const tab = session.tabs.find((candidate) => candidate.id === tabId);
  if (!tab || (target.kind === 'sidebar' && !canPlaceWorkspaceTabInSidebar(tab))) return session;
  const sourceGroup = session.tabGroups.find((group) => group.tabIds.includes(tabId));
  const sourceIsSidebar = session.sidebar.tabIds.includes(tabId);
  if (!sourceGroup && !sourceIsSidebar) return session;

  let groups = session.tabGroups.map((group) => ({
    ...group,
    tabIds: group.tabIds.filter((id) => id !== tabId),
    activationHistory: groupActivationHistory(
      group,
      group.tabIds.filter((id) => id !== tabId),
    ),
    previewTabId: group.previewTabId === tabId ? null : group.previewTabId,
  }));
  let layout = session.mainLayout;
  let sidebarTabIds = session.sidebar.tabIds.filter((id) => id !== tabId);
  let focusedGroupId = session.focusedGroupId;

  if (target.kind === 'sidebar') {
    const index = Math.max(0, Math.min(target.index ?? sidebarTabIds.length, sidebarTabIds.length));
    sidebarTabIds.splice(index, 0, tabId);
  } else if (target.kind === 'group') {
    const targetGroup = groups.find((group) => group.id === target.groupId);
    if (!targetGroup) return session;
    const index = Math.max(
      0,
      Math.min(target.index ?? targetGroup.tabIds.length, targetGroup.tabIds.length),
    );
    targetGroup.tabIds.splice(index, 0, tabId);
    targetGroup.activationHistory = groupActivationHistory(targetGroup, targetGroup.tabIds, tabId);
    targetGroup.activeTabId = tabId;
    focusedGroupId = targetGroup.id;
  } else {
    const targetGroup = groups.find((group) => group.id === target.groupId);
    if (
      !targetGroup ||
      groups.some((group) => group.id === target.groupIdHint) ||
      groups.length >= MAX_WORKSPACE_TAB_GROUPS
    )
      return session;
    if (sourceGroup?.id === target.groupId && sourceGroup.tabIds.length === 1) return session;
    const newGroup = {
      id: target.groupIdHint,
      tabIds: [tabId],
      activeTabId: tabId,
      activationHistory: [tabId],
      previewTabId: null,
    };
    const direction =
      target.direction === 'left' || target.direction === 'right' ? 'horizontal' : 'vertical';
    const newFirst = target.direction === 'left' || target.direction === 'up';
    const replacement: WorkspaceTabGroupLayoutNode = {
      kind: 'split',
      direction,
      ratio: 0.5,
      first: newFirst
        ? { kind: 'leaf', groupId: newGroup.id }
        : { kind: 'leaf', groupId: targetGroup.id },
      second: newFirst
        ? { kind: 'leaf', groupId: targetGroup.id }
        : { kind: 'leaf', groupId: newGroup.id },
    };
    const candidateLayout = replaceWorkspaceGroupLeaf(layout, targetGroup.id, replacement);
    if (workspaceLayoutDepth(candidateLayout) > MAX_WORKSPACE_LAYOUT_DEPTH) return session;
    groups.push(newGroup);
    layout = candidateLayout;
    focusedGroupId = newGroup.id;
  }

  for (const group of groups) {
    if (!group.tabIds.includes(group.activeTabId ?? ''))
      group.activeTabId = group.activationHistory[0] ?? group.tabIds[0] ?? null;
  }
  if (sourceGroup) {
    const emptied = groups.find((group) => group.id === sourceGroup.id)?.tabIds.length === 0;
    if (emptied && groups.length > 1) {
      groups = groups.filter((group) => group.id !== sourceGroup.id);
      layout = removeWorkspaceGroupLeaf(layout, sourceGroup.id) ?? layout;
      if (focusedGroupId === sourceGroup.id) focusedGroupId = groups[0]!.id;
    }
  }

  const activeTabId =
    target.kind === 'sidebar'
      ? tabId
      : (groups.find((group) => group.id === focusedGroupId)?.activeTabId ?? null);
  return WorkspaceSessionSchema.parse({
    ...session,
    tabGroups: groups,
    mainLayout: layout,
    focusedGroupId,
    activeTabId,
    sidebar: {
      ...session.sidebar,
      visible: target.kind === 'sidebar' ? true : session.sidebar.visible,
      tabIds: sidebarTabIds,
      itemOrder: (() => {
        const order = session.sidebar.itemOrder.filter((id) => id !== tabId);
        if (target.kind !== 'sidebar') return order;
        const following = sidebarTabIds[sidebarTabIds.indexOf(tabId) + 1];
        const index = following ? order.indexOf(following) : order.length;
        order.splice(index < 0 ? order.length : index, 0, tabId);
        return order;
      })(),
      activeTabId:
        target.kind === 'sidebar'
          ? tabId
          : sidebarTabIds.includes(session.sidebar.activeTabId ?? '')
            ? session.sidebar.activeTabId
            : null,
    },
    updatedAt: new Date().toISOString(),
  });
}

/** Reorders Sidebar tools and content together while preserving resource identities. */
export function reorderWorkspaceSidebarTabs(
  session: WorkspaceSession,
  orderedIds: readonly string[],
): WorkspaceSession {
  const current = WorkspaceSessionSchema.parse(session).sidebar.itemOrder;
  const contentOnly =
    orderedIds.length === session.sidebar.tabIds.length &&
    orderedIds.every((id) => session.sidebar.tabIds.includes(id));
  const content = [...orderedIds];
  const order = contentOnly
    ? current.map((id) => (session.sidebar.tabIds.includes(id) ? content.shift()! : id))
    : [...orderedIds];
  if (
    order.length !== current.length ||
    new Set(order).size !== current.length ||
    order.some((id) => !current.includes(id)) ||
    order.every((id, index) => id === current[index])
  )
    return session;
  return WorkspaceSessionSchema.parse({
    ...session,
    sidebar: { ...session.sidebar, itemOrder: order },
    updatedAt: new Date().toISOString(),
  });
}

/** Reorders the Tabs owned by one Group without changing their resource identities. */
export function reorderWorkspaceGroupTabs(
  session: WorkspaceSession,
  groupId: WorkspaceTabGroupId,
  orderedIds: readonly string[],
  movedTabId?: string,
): WorkspaceSession {
  const group = session.tabGroups.find((candidate) => candidate.id === groupId);
  if (
    !group ||
    orderedIds.length !== group.tabIds.length ||
    new Set(orderedIds).size !== orderedIds.length ||
    orderedIds.some((id) => !group.tabIds.includes(id))
  )
    return session;
  return WorkspaceSessionSchema.parse({
    ...session,
    tabGroups: session.tabGroups.map((candidate) =>
      candidate.id === groupId
        ? {
            ...candidate,
            tabIds: [...orderedIds],
            previewTabId: candidate.previewTabId === movedTabId ? null : candidate.previewTabId,
          }
        : candidate,
    ),
    updatedAt: new Date().toISOString(),
  });
}

/** Updates one split ratio addressed by its stable path from the layout root. */
export function setWorkspaceSplitRatio(
  session: WorkspaceSession,
  path: readonly ('first' | 'second')[],
  ratio: number,
): WorkspaceSession {
  const update = (
    node: WorkspaceTabGroupLayoutNode,
    depth: number,
  ): WorkspaceTabGroupLayoutNode => {
    if (depth === path.length) {
      return node.kind === 'split'
        ? { ...node, ratio: Math.min(0.85, Math.max(0.15, ratio)) }
        : node;
    }
    if (node.kind === 'leaf') return node;
    const segment = path[depth]!;
    return segment === 'first'
      ? { ...node, first: update(node.first, depth + 1) }
      : { ...node, second: update(node.second, depth + 1) };
  };
  const mainLayout = update(session.mainLayout, 0);
  if (mainLayout === session.mainLayout) return session;
  return WorkspaceSessionSchema.parse({
    ...session,
    mainLayout,
    updatedAt: new Date().toISOString(),
  });
}

/** Activates a Tab in its current container and updates the focused main Group when applicable. */
export function activateWorkspaceTab(session: WorkspaceSession, tabId: string): WorkspaceSession {
  const group = session.tabGroups.find((candidate) => candidate.tabIds.includes(tabId));
  if (group) {
    return WorkspaceSessionSchema.parse({
      ...session,
      activeTabId: tabId,
      focusedGroupId: group.id,
      tabGroups: session.tabGroups.map((candidate) =>
        candidate.id === group.id
          ? {
              ...candidate,
              activeTabId: tabId,
              activationHistory: groupActivationHistory(candidate, candidate.tabIds, tabId),
            }
          : candidate,
      ),
      updatedAt: new Date().toISOString(),
    });
  }
  if (!session.sidebar.tabIds.includes(tabId)) return session;
  return WorkspaceSessionSchema.parse({
    ...session,
    activeTabId: tabId,
    sidebar: { ...session.sidebar, activeTabId: tabId },
    updatedAt: new Date().toISOString(),
  });
}

/** Validates stable identities and repairs active references without changing a valid layout. */
export function normalizeWorkspaceSession(input: WorkspaceSessionInput): WorkspaceSession {
  const parsed = WorkspaceSessionSchema.parse(input);
  // Migrate writable Diff drafts without changing tab identity or losing conflicting copies.
  parsed.tabs = parsed.tabs.map((tab) =>
    tab.kind === 'git-diff' && tab.status === 'ready' && tab.dirtyDraftContent !== undefined
      ? {
          id: tab.id,
          kind: 'file' as const,
          title: tab.title,
          status: 'ready' as const,
          workspaceId: tab.workspaceId,
          relativePath: tab.source.path,
          viewMode: 'source' as const,
          dirtyDraftContent: tab.dirtyDraftContent,
          diskBaseline: tab.diskBaseline,
          createdAt: tab.createdAt,
        }
      : tab,
  );
  for (const tab of parsed.tabs) {
    if (!isTerminalTab(tab)) continue;
    const paneIds: string[] = tab.panes.map((pane) => pane.id);
    if (new Set(paneIds).size !== paneIds.length)
      throw new Error(`Terminal tab ${tab.id} contains duplicate pane ids.`);
    const leafIds = collectLeafIds(tab.layout);
    if (
      leafIds.length !== paneIds.length ||
      new Set(leafIds).size !== leafIds.length ||
      leafIds.some((id) => !paneIds.includes(id))
    ) {
      throw new Error(`Terminal tab ${tab.id} layout does not match its panes.`);
    }
  }
  const tabs = parsed.tabs.map((tab) =>
    isTerminalTab(tab) && !tab.panes.some((pane) => pane.id === tab.activePaneId)
      ? { ...tab, activePaneId: tab.panes[0]!.id }
      : tab,
  );
  return WorkspaceSessionSchema.parse({ ...parsed, tabs });
}

/** Creates the application-level navigation snapshot without inventing resource entities. */
export function createApplicationSession(): ApplicationSession {
  return ApplicationSessionSchema.parse({
    schemaVersion: 1,
    currentProjectId: null,
    currentWorkspaceId: null,
    currentView: 'workspace',
    standaloneChatStatus: 'placeholder',
    updatedAt: new Date().toISOString(),
  });
}

/** Opens one singleton tool and reveals its owning Sidebar. */
export function openWorkspaceSidebarTool(
  session: WorkspaceSession,
  tool: WorkspaceSidebarTool,
): WorkspaceSession {
  return WorkspaceSessionSchema.parse({
    ...session,
    sidebar: {
      ...session.sidebar,
      openTools: session.sidebar.openTools.includes(tool)
        ? session.sidebar.openTools
        : [...session.sidebar.openTools, tool],
      activeTool: tool,
      activeTabId: null,
      visible: true,
    },
    updatedAt: new Date().toISOString(),
  });
}

/** Closes a tool, selecting its right neighbor before its left neighbor. */
export function closeWorkspaceSidebarTool(
  session: WorkspaceSession,
  tool: WorkspaceSidebarTool,
): WorkspaceSession {
  const index = session.sidebar.itemOrder.indexOf(tool);
  if (index < 0) return session;
  const openTools = session.sidebar.openTools.filter((value) => value !== tool);
  const active = session.sidebar.activeTabId === null && session.sidebar.activeTool === tool;
  const next = session.sidebar.itemOrder.filter((id) => id !== tool);
  const neighbor = next[index] ?? next[index - 1];
  return WorkspaceSessionSchema.parse({
    ...session,
    sidebar: {
      ...session.sidebar,
      openTools,
      activeTool: active
        ? (openTools.find((value) => value === neighbor) ?? null)
        : session.sidebar.activeTool,
      activeTabId: active
        ? (session.sidebar.tabIds.find((value) => value === neighbor) ?? null)
        : session.sidebar.activeTabId,
    },
    updatedAt: new Date().toISOString(),
  });
}
