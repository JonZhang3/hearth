import '../src/renderer/index.css';
import { createWorkspaceSession } from '@hearth/core';
import { createRoot } from 'react-dom/client';
import {
  ProjectIdSchema,
  WorkspaceIdSchema,
  GitHistoryContextSchema,
  type GitStatusResult,
  type GitBranch,
  type GitChangedEvent,
  type GitChangedOrigin,
} from '@hearth/contracts';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { initializeI18n } from '../src/renderer/i18n';
import { SourceControlPanel } from '../src/renderer/features/source-control/source-control-panel';
import {
  getSourceControlData,
  invalidateSourceControlData,
  invalidateInactiveSourceControlData,
} from '../src/renderer/features/source-control/source-control-data';
import { useAppStore } from '../src/renderer/store/app-store';

const workspaceId = WorkspaceIdSchema.parse('source-actions-workspace');
const projectId = ProjectIdSchema.parse('source-actions-project');
const status: GitStatusResult = {
  branch: 'main',
  head: 'abc',
  upstream: null,
  ahead: 0,
  behind: 0,
  operation: 'none',
  entries: [],
};
let branches: GitBranch[] = [
  {
    name: 'main',
    fullName: 'refs/heads/main',
    kind: 'local',
    current: true,
    target: 'abc',
    upstream: null,
    ahead: 0,
    behind: 0,
    subject: '',
    checkedOutWorkspaceId: null,
  },
];
const context = GitHistoryContextSchema.parse({
  scope: {
    mode: 'comparison',
    current: null,
    upstream: null,
    base: null,
    comparison: null,
    heads: [],
    refsDigest: null,
  },
  refs: [],
  divergence: null,
});
let remoteNames = ['team', 'backup'];
let failBranch = false;
let failRemote = false;
let compareFails = false;
let remotesFail = false;
let release: (() => void) | undefined;
const calls: unknown[] = [];
const gitListeners = new Set<(event: GitChangedEvent) => void>();
Object.assign(window, {
  hearth: {
    files: { onChanged: () => () => {} },
    system: { onResume: () => () => {} },
    git: {
      status: async () => ({ ...status }),
      branches: async () => branches,
      remotes: async () => {
        if (remotesFail) throw new Error('Git metadata read failed');
        return remoteNames.map((name) => ({
          name,
          fetchUrl: 'local',
          pushUrl: 'local',
          headBranch: 'main',
          branches: ['main'],
        }));
      },
      compare: async () => {
        if (compareFails) throw new Error('Comparison unavailable');
        return null;
      },
      historyContext: async () => context,
      historyCount: async () => ({ count: 0, snapshotScope: context.scope }),
      history: async () => ({ items: [], nextCursor: null, snapshotScope: context.scope }),
      branchDivergence: async () => [],
      onChanged: (listener: (event: GitChangedEvent) => void) => {
        gitListeners.add(listener);
        return () => gitListeners.delete(listener);
      },
      remote: async (input: unknown) => {
        calls.push(input);
        await new Promise<void>((resolve) => {
          release = resolve;
        });
        if (failRemote) throw new Error('Remote rejected');
        return { status: { ...status } };
      },
      branch: async (input: unknown) => {
        calls.push(input);
        if (failBranch) throw new Error('Branch failed');
        return null;
      },
    },
  },
});
window.hearth.git.remoteWithSummary = async (input) => {
  try {
    return { ok: true, result: await window.hearth.git.remote(input) };
  } catch (error) {
    return { ok: false, message: String(error) };
  }
};
await initializeI18n(['zh-CN']);
const session = createWorkspaceSession(workspaceId);
session.sidebar.sourceControl.targetBranch = 'main';
useAppStore.setState({
  workspaceSession: session,
  syncProject: async () => {},
  setSourceControlPreferences: async (patch) => {
    useAppStore.setState((state) => ({
      workspaceSession: {
        ...state.workspaceSession!,
        sidebar: {
          ...state.workspaceSession!.sidebar,
          sourceControl: { ...state.workspaceSession!.sidebar.sourceControl, ...patch },
        },
      },
    }));
  },
});
const selection = {
  targetBranch: 'main',
  historyFollowComparison: true,
  historyRefFilter: { mode: 'auto' as const },
};
const data = getSourceControlData(workspaceId, window.hearth.git);
Object.assign(window, {
  sourceActionsFixture: {
    calls,
    sharedFetchCompleted: () => {
      branches = [
        ...branches,
        {
          ...branches[0]!,
          name: 'team/new',
          fullName: 'refs/remotes/team/new',
          kind: 'remote',
          current: false,
        },
      ];
      status.upstream = 'team/main';
      status.behind = 2;
    },
    emitGitChanged: (origin: GitChangedOrigin) => {
      // Match bootstrap invalidation before mounted panels process their own event subscriptions.
      if (origin === 'mutation') invalidateInactiveSourceControlData(workspaceId, 'full');
      else invalidateSourceControlData(workspaceId, 'full');
      const event: GitChangedEvent = {
        eventId: crypto.randomUUID(),
        type: 'git.changed',
        workspaceId,
        createdAt: new Date().toISOString(),
        origin,
      };
      for (const listener of gitListeners) listener(event);
    },
    snapshot: () => data.getSnapshot(),
    release: () => release?.(),
    failRemote: (value: boolean) => {
      failRemote = value;
    },
    failBranch: (value: boolean) => {
      failBranch = value;
    },
    scenario: async (options: {
      remotes?: string[];
      upstream?: string | null;
      operation?: GitStatusResult['operation'];
      compareFails?: boolean;
      remotesFail?: boolean;
      head?: string | null;
      branch?: string | null;
      localBranchAlias?: string;
      branchIndicators?: { ahead: number; behind: number; inUse: boolean };
    }) => {
      if ('head' in options) status.head = options.head ?? null;
      if ('branch' in options) status.branch = options.branch ?? null;
      if (options.localBranchAlias)
        branches = branches.map((branch) =>
          branch.kind === 'local'
            ? { ...branch, name: options.localBranchAlias!, upstream: status.upstream }
            : branch,
        );
      if (options.branchIndicators) {
        const { ahead, behind, inUse } = options.branchIndicators;
        branches = branches.map((branch) =>
          branch.kind === 'local'
            ? {
                ...branch,
                ahead,
                behind,
                upstream: 'team/main',
                current: !inUse,
                checkedOutWorkspaceId: inUse ? WorkspaceIdSchema.parse('other-worktree') : null,
              }
            : branch,
        );
      }
      if (options.remotes) remoteNames = options.remotes;
      if ('upstream' in options) status.upstream = options.upstream ?? null;
      if (options.operation) status.operation = options.operation;
      if ('remotesFail' in options) remotesFail = options.remotesFail ?? false;
      if ('compareFails' in options) compareFails = options.compareFails ?? false;
      await data.refresh(selection);
    },
  },
});
createRoot(document.querySelector('#fixture')!).render(
  <TooltipProvider>
    <SourceControlPanel workspaceId={workspaceId} projectId={projectId} active />
  </TooltipProvider>,
);
