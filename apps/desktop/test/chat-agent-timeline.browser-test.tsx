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
  detailsHost.style.cssText = 'height:400px;display:flex;';
  document.body.append(detailsHost);
  const detailsRoot = createRoot(detailsHost);
  let subscription = '';
  let receiveAgent: ((event: any) => void) | undefined;
  let unwatchCount = 0;
  let readCount = 0;
  let serverSequence = 1;
  const agentMessage = (id: string, ordinal: number, content: string) =>
    ChatMessageSchema.parse({
      id,
      threadId: agent.parentThreadId,
      ordinal,
      role: 'assistant',
      content,
      status: 'done',
      createdAt: at,
      updatedAt: at,
    });
  const liveMessage = agentMessage('live', 2, 'Live child output');
  const update = (sequence: number, baseSequence: number, messages: any[] = []) => ({
    type: 'chat.agent.updated',
    eventId: String(sequence),
    createdAt: at,
    workspaceId: agent.workspaceId,
    threadId: agent.parentThreadId,
    agentId: agent.id,
    subscriptionId: subscription,
    agent,
    sequence,
    baseSequence,
    messages,
  });
  window.hearth.chat.watchAgent = async (input) => {
    subscription = input.subscriptionId;
    if (serverSequence === 1) receiveAgent?.(update(2, 1, [liveMessage]));
    return null;
  };
  window.hearth.chat.unwatchAgent = async () => {
    unwatchCount++;
    return null;
  };
  window.hearth.chat.onAgentUpdated = (listener) => {
    receiveAgent = listener;
    return () => {
      receiveAgent = undefined;
    };
  };
  window.hearth.chat.readAgent = async (input) => {
    readCount++;
    if (input.direction === 'before')
      return {
        agent,
        snapshotSequence: serverSequence,
        messages: [agentMessage('older', 0, 'Earlier child output')],
        activities: [],
        page: { startCursor: 'first', endCursor: 'older', hasOlder: false, hasNewer: true },
      };
    return {
      agent,
      snapshotSequence: serverSequence,
      page: { startCursor: 'start', endCursor: 'end', hasOlder: true, hasNewer: false },
      messages: [
        ChatMessageSchema.parse({
          id: 'fallback-summary',
          threadId: agent.parentThreadId,
          ordinal: 1,
          role: 'assistant',
          source: 'agent-notification',
          stream: 'assistant',
          content: 'Child fallback result is visible' + '\n\nDetail paragraph.'.repeat(30),
          status: 'done',
          createdAt: at,
          updatedAt: at,
        }),
      ],
      activities: [],
    };
  };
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
  check(
    'watch-before-read retains a racing child update',
    detailsHost.textContent?.includes('Live child output'),
  );
  const initialReads = readCount;
  useAppStore.setState((state) => ({
    chatThreads: {
      ...state.chatThreads,
      [agent.parentThreadId]: { ...state.chatThreads[agent.parentThreadId], observedSequence: 99 },
    },
  }));
  await wait();
  check('parent updates do not reread child details', readCount === initialReads);
  receiveAgent?.({ ...update(3, 2), subscriptionId: 'another-child' });
  receiveAgent?.(update(2, 1, [liveMessage]));
  await wait();
  check('duplicates and unrelated subscriptions do not reread details', readCount === initialReads);
  serverSequence = 5;
  receiveAgent?.(update(5, 4));
  await wait();
  check('a revision gap refreshes the child snapshot', readCount === initialReads + 1);
  const olderButton = [...detailsHost.querySelectorAll('button')].find(
    (button) =>
      button.textContent?.includes('加载更早') || button.textContent?.includes('Load earlier'),
  );
  check('older page control is available', olderButton);
  const scroll = detailsHost.querySelector('.app-scrollbar') as HTMLElement;
  scroll.scrollTop = 80;
  scroll.dispatchEvent(new Event('scroll'));
  const previousHeight = scroll.scrollHeight;
  const previousTop = scroll.scrollTop;
  const readAgent = window.hearth.chat.readAgent;
  let releaseRefresh: (() => void) | undefined;
  window.hearth.chat.readAgent = async (input) => {
    const result = await readAgent(input);
    if (!input.direction)
      await new Promise<void>((resolve) => {
        releaseRefresh = resolve;
      });
    return result;
  };
  serverSequence = 6;
  receiveAgent?.({ ...update(6, 5), invalidate: true });
  await wait();
  check('detail refresh is pending before history loading', releaseRefresh);
  olderButton!.click();
  await wait();
  check(
    'older page merges into the current timeline',
    detailsHost.textContent?.includes('Earlier child output') &&
      detailsHost.textContent?.includes('Child fallback result is visible'),
  );
  check(
    'loading history preserves the viewport anchor',
    Math.abs(scroll.scrollTop - Math.max(0, previousTop + scroll.scrollHeight - previousHeight)) <
      3,
  );
  releaseRefresh!();
  await wait();
  check(
    'pending refresh preserves concurrently loaded history',
    detailsHost.textContent?.includes('Earlier child output'),
  );
  window.hearth.chat.readAgent = readAgent;
  scroll.scrollTop = 20;
  scroll.dispatchEvent(new Event('scroll'));
  receiveAgent?.(update(7, 6, [agentMessage('later', 3, 'Later live output')]));
  await wait();
  check(
    'live output does not move a reader away from history',
    Math.abs(scroll.scrollTop - 20) < 3,
  );
  serverSequence = 9;
  receiveAgent?.(update(9, 8));
  await wait();
  let releaseOldPage: (() => void) | undefined;
  window.hearth.chat.readAgent = async (input) => {
    const result = await readAgent(input);
    if (input.direction === 'before')
      await new Promise<void>((resolve) => {
        releaseOldPage = resolve;
      });
    return result;
  };
  const historyButton = [...detailsHost.querySelectorAll('button')].find(
    (button) =>
      button.textContent?.includes('加载更早') || button.textContent?.includes('Load earlier'),
  )!;
  historyButton.click();
  await wait();
  check('history request is pending before reset', releaseOldPage);
  serverSequence = 11;
  receiveAgent?.(update(11, 10));
  await wait();
  releaseOldPage!();
  await wait();
  check(
    'reset discards history responses from the previous window',
    !detailsHost.textContent?.includes('Earlier child output'),
  );
  check('discarded history does not leave pagination disabled', !historyButton.disabled);
  window.hearth.chat.readAgent = readAgent;
  historyButton.click();
  await wait();
  check(
    'history can be loaded from the reset window',
    detailsHost.textContent?.includes('Earlier child output'),
  );
  detailsRoot.unmount();
  await wait();
  check('closing child details releases its subscription', unwatchCount === 1 && !receiveAgent);

  detailsHost.remove();
  document.querySelector('#report')!.textContent = 'CHAT_AGENT_TIMELINE:PASS\n' + checks.join('\n');
}
run().catch((error) => {
  document.querySelector('#report')!.textContent =
    'CHAT_AGENT_TIMELINE:FAIL\n' + (error instanceof Error ? error.stack : String(error));
  console.error(error);
});
