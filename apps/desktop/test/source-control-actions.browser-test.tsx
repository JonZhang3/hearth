import '../src/renderer/index.css';
import { createWorkspaceSession } from '@hearth/core';
import { createRoot } from 'react-dom/client';
import {
  ProjectIdSchema,
  WorkspaceIdSchema,
  GitHistoryContextSchema,
  type GitStatusResult,
} from '@hearth/contracts';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { initializeI18n } from '../src/renderer/i18n';
import { SourceControlPanel } from '../src/renderer/features/source-control/source-control-panel';
import { getSourceControlData } from '../src/renderer/features/source-control/source-control-data';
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
const branches = [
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
let compareFails = false;
let release: (() => void) | undefined;
const calls: unknown[] = [];
Object.assign(window, {
  hearth: {
    files: { onChanged: () => () => {} },
    system: { onResume: () => () => {} },
    git: {
      status: async () => ({ ...status }),
      branches: async () => branches,
      remotes: async () =>
        remoteNames.map((name) => ({
          name,
          fetchUrl: 'local',
          pushUrl: 'local',
          headBranch: 'main',
          branches: [],
        })),
      compare: async () => {
        if (compareFails) throw new Error('Comparison unavailable');
        return null;
      },
      historyContext: async () => context,
      historyCount: async () => ({ count: 0, snapshotScope: context.scope }),
      history: async () => ({ items: [], nextCursor: null, snapshotScope: context.scope }),
      branchDivergence: async () => [],
      onChanged: () => () => {},
      remote: async (input: unknown) => {
        calls.push(input);
        await new Promise<void>((resolve) => {
          release = resolve;
        });
        return null;
      },
      branch: async (input: unknown) => {
        calls.push(input);
        if (failBranch) throw new Error('Branch failed');
        return null;
      },
    },
  },
});
await initializeI18n(['zh-CN']);
const session = createWorkspaceSession(workspaceId);
session.sidebar.sourceControl.targetBranch = 'main';
useAppStore.setState({
  workspaceSession: session,
  syncProject: async () => {},
  setSourceControlPreferences: async (_id, patch) => {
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
    release: () => release?.(),
    failBranch: (value: boolean) => {
      failBranch = value;
    },
    scenario: async (options: {
      remotes?: string[];
      upstream?: string | null;
      operation?: GitStatusResult['operation'];
      compareFails?: boolean;
    }) => {
      if (options.remotes) remoteNames = options.remotes;
      if ('upstream' in options) status.upstream = options.upstream ?? null;
      if (options.operation) status.operation = options.operation;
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
