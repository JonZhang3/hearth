import {
  ApplicationSessionSchema,
  PersistedWorkspaceSessionSchema,
  TerminalPaneIdSchema,
  TerminalTabIdSchema,
  WorkspaceSessionSchema,
  type ApplicationSession,
  type PersistedWorkspaceSession,
  type TerminalLayoutNode,
  type TerminalTab,
  type WorkspaceId,
  type WorkspaceSession,
} from '@hearth/contracts';

export const DEFAULT_WORKSPACE_SIDEBAR_WIDTH = 320;

/** Creates the empty, recoverable shell state for a newly discovered Workspace. */
export function createWorkspaceSession(workspaceId: WorkspaceId): WorkspaceSession {
  return WorkspaceSessionSchema.parse({
    schemaVersion: 2,
    workspaceId,
    tabs: [],
    activeTabId: null,
    browser: { pendingReferences: [], recentEntries: [] },
    sidebar: {
      visible: true,
      width: DEFAULT_WORKSPACE_SIDEBAR_WIDTH,
      activeTool: 'file-explorer',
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
    panes: [{ id: paneId, target: { kind: 'local' }, cwd: { kind: 'workspace' }, createdAt }],
  };
}

/** Converts early v1 Terminal placeholders into the canonical v1 pane model without starting runtime resources. */
export function migrateWorkspaceSession(input: PersistedWorkspaceSession): WorkspaceSession {
  const persisted = PersistedWorkspaceSessionSchema.parse(input);
  return WorkspaceSessionSchema.parse({
    ...persisted,
    schemaVersion: 2,
    tabs: persisted.tabs.map((tab) =>
      tab.kind === 'terminal' && !('panes' in tab)
        ? createTerminalTab({ id: tab.id, paneId: `${tab.id}:pane`, title: tab.title, createdAt: tab.createdAt })
        : tab,
    ),
  });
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

/** Validates stable identities and repairs active references without changing a valid layout. */
export function normalizeWorkspaceSession(input: PersistedWorkspaceSession): WorkspaceSession {
  const parsed = migrateWorkspaceSession(input);
  const ids = new Set<string>();
  for (const tab of parsed.tabs) {
    if (ids.has(tab.id)) throw new Error(`Workspace session contains duplicate tab ${tab.id}.`);
    ids.add(tab.id);
    if (!isTerminalTab(tab)) continue;
    const paneIds: string[] = tab.panes.map((pane) => pane.id);
    if (new Set(paneIds).size !== paneIds.length) throw new Error(`Terminal tab ${tab.id} contains duplicate pane ids.`);
    const leafIds = collectLeafIds(tab.layout);
    if (leafIds.length !== paneIds.length || new Set(leafIds).size !== leafIds.length || leafIds.some((id) => !paneIds.includes(id))) {
      throw new Error(`Terminal tab ${tab.id} layout does not match its panes.`);
    }
  }
  const tabs = parsed.tabs.map((tab) =>
    isTerminalTab(tab) && !tab.panes.some((pane) => pane.id === tab.activePaneId)
      ? { ...tab, activePaneId: tab.panes[0]!.id }
      : tab,
  );
  return ids.has(parsed.activeTabId ?? '')
    ? { ...parsed, tabs }
    : { ...parsed, tabs, activeTabId: tabs[0]?.id ?? null };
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
