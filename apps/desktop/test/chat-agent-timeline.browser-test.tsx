import '../src/renderer/index.css';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import {
  ChatActivitySchema,
  ChatMessageSchema,
  ChatAgentDescriptorSchema,
  WorkspaceSchema,
  ProjectWithWorkspacesSchema,
} from '@hearth/contracts';
import { createWorkspaceSession } from '@hearth/core';
import { ChatAgentTimelineActivity } from '../src/renderer/features/chat/chat-agent-timeline-activity';
import { SubagentView } from '../src/renderer/features/chat/provider-agent-view';
import { useAppStore } from '../src/renderer/store/app-store';
import { mountResponseFixture, disposeResponseFixture } from './chat-response.browser-test';

const checks: string[] = [];
const wait = () => new Promise((resolve) => setTimeout(resolve, 80));
function check(name: string, value: unknown) {
  if (!value) throw new Error(name);
  checks.push(name);
}
function installTurnChanges() {
  window.hearth.git = {
    ...window.hearth.git,
    turnChanges: async ({ turnIds }) =>
      turnIds.map((turnId) => ({
        turnId,
        state: 'ready' as const,
        files: [{ path: 'summary.ts', state: 'text' as const, additions: 1, deletions: 0 }],
      })),
  };
}
async function run() {
  await mountResponseFixture();
  installTurnChanges();
  disposeResponseFixture();
  const at = '2026-10-12T00:00:00.000Z';
  const workspace = WorkspaceSchema.parse({
    id: 'fixture-workspace',
    projectId: 'project',
    path: '/tmp/project',
    branch: 'main',
    head: 'abc',
    isMainWorktree: true,
    availability: 'available',
  });
  const project = ProjectWithWorkspacesSchema.parse({
    project: {
      id: 'project',
      name: 'Project',
      rootPath: '/tmp/project',
      vcs: 'git',
      createdAt: at,
      updatedAt: at,
    },
    workspaces: [workspace],
  });
  Object.assign(window.hearth, { updateWorkspaceSession: async (session: unknown) => session });
  useAppStore.setState({
    projects: [project],
    workspaceSession: createWorkspaceSession(workspace.id),
  });
  const agent = ChatAgentDescriptorSchema.parse({
    id: 'native-a',
    kind: 'provider',
    workspaceId: workspace.id,
    parentThreadId: 'fixture-chat',
    originTurnId: 'turn-a',
    agentRunId: 'run-a',
    threadId: null,
    providerInstanceId: null,
    providerKind: 'claude',
    modelId: null,
    title: 'Inspect lifecycle',
    detailMode: 'provider-timeline',
    status: 'completed',
    createdAt: at,
    updatedAt: at,
  });
  const execution = { runId: 'run-a', agent, continued: false };
  const entry = ChatActivitySchema.parse({
    id: 'entry',
    threadId: 'fixture-chat',
    turnId: 'turn-a',
    ordinal: 1,
    kind: 'status',
    eventType: 'chat.agent.execution',
    status: 'done',
    title: agent.title,
    payload: execution,
    createdAt: at,
    updatedAt: at,
  });
  const summary = ChatActivitySchema.parse({
    ...entry,
    id: 'summary',
    ordinal: 3,
    eventType: 'chat.agent.summary',
    payload: {
      executions: [
        execution,
        {
          ...execution,
          runId: 'run-b',
          agent: { ...agent, id: 'native-b', title: 'Verify results', status: 'failed' },
        },
      ],
    },
  });
  const host = document.createElement('div');
  host.style.cssText = 'width:680px;margin:32px auto;padding:24px';
  document.body.append(host);
  const root = createRoot(host);
  const render = () =>
    flushSync(() =>
      root.render(
        <TooltipProvider>
          <div data-entry>
            <ChatAgentTimelineActivity activity={entry} workspaceId={workspace.id} />
          </div>
          <p style={{ margin: '28px 0' }}>已完成检查，以下是本轮子智能体。</p>
          <div data-summary>
            <ChatAgentTimelineActivity activity={summary} workspaceId={workspace.id} />
          </div>
        </TooltipProvider>,
      ),
    );
  render();
  await wait();
  const entryButton = host.querySelector<HTMLButtonElement>('[data-entry] button')!;
  entryButton.click();
  await wait();
  let session = useAppStore.getState().workspaceSession!;
  check(
    'creation entry opens right sidebar',
    session.sidebar.visible && session.sidebar.tabIds.length === 1,
  );
  const firstTab = session.sidebar.activeTabId;
  check(
    'entry targets the correct child',
    session.tabs.some(
      (tab) => tab.id === firstTab && tab.kind === 'subagent' && tab.agentId === 'native-a',
    ),
  );
  const rowButtons = () => [
    ...host.querySelectorAll<HTMLButtonElement>('[data-summary] .group > button'),
  ];
  check('finished list defaults to collapsed', rowButtons().length === 0);
  host.querySelector<HTMLButtonElement>('[data-summary] [data-slot=collapsible-trigger]')!.click();
  await wait();
  check('finished list expands on request', rowButtons().length === 2);
  rowButtons()[0]!.click();
  await wait();
  session = useAppStore.getState().workspaceSession!;
  check(
    'summary reuses the same right-side details tab',
    session.sidebar.activeTabId === firstTab && session.sidebar.tabIds.length === 1,
  );
  rowButtons()[1]!.click();
  await wait();
  session = useAppStore.getState().workspaceSession!;
  check(
    'another row opens the corresponding child',
    session.tabs.some(
      (tab) =>
        tab.id === session.sidebar.activeTabId &&
        tab.kind === 'subagent' &&
        tab.agentId === 'native-b',
    ),
  );
  root.unmount();
  const secondRoot = createRoot(host);
  flushSync(() =>
    secondRoot.render(
      <TooltipProvider>
        <ChatAgentTimelineActivity activity={summary} workspaceId={workspace.id} />
      </TooltipProvider>,
    ),
  );
  check(
    'remounted summary defaults to collapsed',
    host.querySelector('[data-slot=collapsible-trigger]')?.getAttribute('aria-expanded') ===
      'false',
  );
  check('no clear-finished control remains', !host.textContent?.includes('清理已完成'));
  secondRoot.unmount();
  host.remove();
  document.body.style.height = '900px';
  await mountResponseFixture();
  installTurnChanges();
  useAppStore.setState({ projects: [project] });
  const current = useAppStore.getState().chatThreads['fixture-chat']!;
  const initial = current.snapshot!;
  const liveEntry = ChatActivitySchema.parse({
    ...entry,
    turnId: 'turn',
    logicalTurnId: 'turn',
    status: 'running',
    payload: { ...execution, agent: { ...agent, status: 'running' } },
  });
  const setTimeline = (finished: boolean) =>
    flushSync(() =>
      useAppStore.setState({
        chatThreads: {
          'fixture-chat': {
            ...current,
            snapshot: {
              ...initial,
              thread: {
                ...initial.thread,
                status: finished ? 'idle' : 'running',
                activeTurnId: finished ? null : liveEntry.turnId,
              },
              activities: finished
                ? [
                    entry,
                    ChatActivitySchema.parse({
                      ...summary,
                      turnId: 'turn',
                      logicalTurnId: 'turn',
                      ordinal: 6,
                    }),
                  ]
                : [liveEntry],
            },
          },
        },
      }),
    );
  setTimeline(false);
  await wait();
  await wait();
  check(
    'full timeline shows creation while running',
    document.body.textContent?.includes('Inspect lifecycle'),
  );
  setTimeline(true);
  await wait();
  await wait();
  check(
    'full timeline defaults the finished list to collapsed',
    document
      .querySelector('[data-chat-agent-summary=turn] [data-slot=collapsible-trigger]')
      ?.getAttribute('aria-expanded') === 'false',
  );
  const summaryHost = document.querySelector('[data-chat-agent-summary=turn]')!;
  const changes = summaryHost.querySelector('[data-turn-changes=turn]');
  check(
    'turn changes follow the settled agent summary',
    changes &&
      summaryHost.querySelector('[data-slot=collapsible]')!.compareDocumentPosition(changes) &
        Node.DOCUMENT_POSITION_FOLLOWING,
  );
  check(
    'the turn changes card is not duplicated under the final response',
    document.querySelectorAll('[data-turn-changes=turn]').length === 1,
  );
  check(
    'composer has no global agent popover',
    !document.querySelector('button[aria-haspopup="dialog"]')?.textContent?.includes('子智能体'),
  );
  // Exercise the same read API and component used by Sidebar child tabs.
  const detailsHost = document.createElement('div');
  document.body.append(detailsHost);
  const detailsRoot = createRoot(detailsHost);
  window.hearth.chat.readAgent = async () => ({
    agent,
    snapshotSequence: 1,
    messages: [
      ChatMessageSchema.parse({
        id: 'fallback-summary',
        threadId: agent.parentThreadId,
        ordinal: 0,
        role: 'assistant',
        source: 'agent-notification',
        stream: 'assistant',
        content: 'Child fallback result is visible',
        status: 'done',
        createdAt: at,
        updatedAt: at,
      }),
    ],
    activities: [],
  });
  flushSync(() =>
    detailsRoot.render(
      <TooltipProvider>
        <SubagentView
          tab={{
            id: 'child-details',
            kind: 'subagent',
            workspaceId: workspace.id,
            parentThreadId: agent.parentThreadId,
            agentId: agent.id,
            title: agent.title,
          }}
          workspacePath={workspace.path}
        />
      </TooltipProvider>,
    ),
  );
  await wait();
  await wait();
  check(
    'Sidebar child details render a fallback summary',
    detailsHost.textContent?.includes('Child fallback result is visible'),
  );
  check(
    'Sidebar child details do not show the empty placeholder',
    !detailsHost.textContent?.includes('暂时没有可查看的详情') &&
      !detailsHost.textContent?.includes('No details are available yet'),
  );
  detailsRoot.unmount();
  detailsHost.remove();
  document.querySelector('#report')!.textContent = 'CHAT_AGENT_TIMELINE:PASS\n' + checks.join('\n');
}
run().catch((error) => {
  document.querySelector('#report')!.textContent =
    'CHAT_AGENT_TIMELINE:FAIL\n' + (error instanceof Error ? error.stack : String(error));
  console.error(error);
});
