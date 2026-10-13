import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import {
  ChatActivitySchema,
  ChatMessageSchema,
  ThreadIdSchema,
  TurnIdSchema,
  WorkspaceIdSchema,
} from '@hearth/contracts';
import { ChatDisclosureScope } from '../src/renderer/features/chat/chat-disclosure';
import { ReadOnlyChatTimeline } from '../src/renderer/features/chat/chat-view';
import { desktopI18n } from '../src/renderer/i18n';
import { useAppStore } from '../src/renderer/store/app-store';
import { mountResponseFixture, disposeResponseFixture } from './chat-response.browser-test';

const parentId = ThreadIdSchema.parse('fixture-chat');
const childId = ThreadIdSchema.parse('unregistered-child');
const workspaceId = WorkspaceIdSchema.parse('fixture-workspace');
const at = '2026-10-05T00:00:00.000Z';
const wait = (ms = 300) => new Promise((resolve) => setTimeout(resolve, ms));
const checks: string[] = [];
function check(name: string, value: unknown) {
  if (!value) throw new Error(name);
  checks.push(name);
}
async function run() {
  await mountResponseFixture();
  disposeResponseFixture();
  const host = document.createElement('div');
  document.body.append(host);
  host.style.cssText = 'height:680px;width:760px;overflow:auto';
  const root = createRoot(host);
  const opened: string[] = [];
  let activities = Array.from({ length: 24 }, (_, index) =>
    ChatActivitySchema.parse({
      id: `tool-${index}`,
      threadId: childId,
      turnId: 'child-turn',
      ordinal: index + 1,
      kind: 'tool',
      eventType: 'item.updated',
      status: 'running',
      title: 'Read',
      detail: `Output ${index}\n${'long output\n'.repeat(8)}`,
      payload: {
        toolName: 'read',
        itemType: 'file-read',
        action: 'read',
        status: 'inProgress',
        target: `src/file-${index}.ts`,
      },
      createdAt: at,
      updatedAt: at,
    }),
  );
  let messages: ReturnType<typeof ChatMessageSchema.parse>[] = [];
  let running = true;
  const render = (agent = 'a') =>
    flushSync(() =>
      root.render(
        <TooltipProvider>
          <ChatDisclosureScope.Provider value={{ threadId: parentId, prefix: `agent:${agent}:` }}>
            <ReadOnlyChatTimeline
              threadId={parentId}
              messages={messages}
              activities={activities}
              running={running}
              workspaceId={workspaceId}
              workspacePath="/project"
              onOpenFile={(path) => opened.push(path)}
            />
          </ChatDisclosureScope.Provider>
        </TooltipProvider>,
      ),
    );
  const header = () => host.querySelector<HTMLButtonElement>('.chat-tool-tree-header button')!;
  const list = () => host.querySelector<HTMLDivElement>('.chat-tool-tree-scroll .app-scrollbar')!;
  render();
  check('automatic preview waits before opening', !list());
  await wait(80);
  activities = activities.map((activity) => ({ ...activity, status: 'done' }));
  render();
  await wait();
  check('fast calls never mount the preview body', !host.querySelector('.chat-tool-tree-scroll'));
  header().click();
  await wait(30);
  check(
    'manual expansion bypasses the preview delay',
    host.querySelectorAll('[data-work-member]').length === 24,
  );
  header().click();
  await wait();
  useAppStore.setState((state) => ({
    chatThreads: {
      ...state.chatThreads,
      [parentId]: {
        ...state.chatThreads[parentId]!,
        expandedItems: [],
      },
    },
  }));
  activities = activities.map((activity) => ({ ...activity, status: 'running' }));
  render();
  await wait();
  check('child has no main Chat state', !useAppStore.getState().chatThreads[childId]);
  check(
    'automatic preview contains running tools',
    host.querySelectorAll('[data-work-member]').length === 24,
  );
  check('automatic preview starts at bottom', list().scrollTop > 0);
  check(
    'live summary does not claim every call is complete',
    header().textContent?.includes(
      desktopI18n.t('chatResponse.toolSummaryActive.read', { count: 24 }),
    ),
  );
  check(
    'automatic preview leaves full history collapsed',
    header().getAttribute('aria-expanded') === 'false' &&
      document.getElementById(header().getAttribute('aria-controls')!) === list(),
  );
  activities = activities.map((activity, index) =>
    index === 0 ? { ...activity, status: 'done' } : activity,
  );
  render();
  await wait();
  check(
    'completed calls leave the automatic preview while other calls run',
    !host.querySelector('[data-work-member="activity:tool-0"]') &&
      host.querySelectorAll('[data-work-member]').length === 23,
  );
  header().click();
  await wait();
  check(
    'expanding a live preview reveals completed history',
    header().getAttribute('aria-expanded') === 'true' &&
      host.querySelectorAll('[data-work-member]').length === 24,
  );
  header().click();
  await wait();
  check(
    'collapsing live history preserves only unfinished calls',
    header().getAttribute('aria-expanded') === 'false' &&
      !host.querySelector('[data-work-member="activity:tool-0"]') &&
      host.querySelectorAll('[data-work-member]').length === 23,
  );
  activities = activities.map((activity, index) =>
    index === 1 ? { ...activity, status: 'pending' } : activity,
  );
  render();
  await wait();
  check(
    'updates keep pending and running calls visible after collapse',
    !!host.querySelector('[data-work-member="activity:tool-1"]') &&
      host.querySelectorAll('[data-work-member]').length === 23,
  );
  flushSync(() => root.render(null));
  render();
  check(
    'remount preserves unfinished calls in manually collapsed history',
    host.querySelectorAll('[data-work-member]').length === 23,
  );
  activities = [
    ...activities,
    { ...activities[1]!, id: 'pending-after-collapse', ordinal: 25, status: 'pending' },
  ];
  render();
  check(
    'new pending calls appear immediately in collapsed history',
    !!host.querySelector('[data-work-member="activity:pending-after-collapse"]'),
  );
  activities = activities.slice(0, -1);
  render();
  // Restore automatic mode for the preview shell lifecycle checks.
  useAppStore.setState((state) => ({
    chatThreads: {
      ...state.chatThreads,
      [parentId]: { ...state.chatThreads[parentId]!, expandedItems: [] },
    },
  }));
  await wait();
  const previewBody = host.querySelector('.chat-tool-tree-scroll');
  activities = activities.map((activity) => ({ ...activity, status: 'done' }));
  render();
  check('completion removes running rows immediately', !host.querySelector('[data-work-member]'));
  check(
    'idle preview keeps only its empty shell',
    host.querySelector('.chat-tool-tree-scroll') === previewBody,
  );
  await wait(80);
  activities = activities.map((activity, index) =>
    index === 0 ? { ...activity, status: 'running' } : activity,
  );
  render();
  await wait();
  check(
    'a following call reuses the preview shell',
    host.querySelector('.chat-tool-tree-scroll') === previewBody,
  );
  check(
    'automatic preview has no fade or slide animation',
    (previewBody as HTMLElement).style.opacity === '1' &&
      (previewBody as HTMLElement).style.transform === 'none',
  );
  activities = activities.map((activity) => ({ ...activity, status: 'done' }));
  render();
  await wait();
  check(
    'all completed calls collapse before prose or turn completion',
    !list() && header().getAttribute('aria-expanded') === 'false',
  );
  header().click();
  await wait();
  check(
    'manual expansion reveals completed history',
    host.querySelectorAll('[data-work-member]').length === 24,
  );
  activities = activities.map((activity) => ({
    ...activity,
    detail: activity.detail + '\nupdate',
  }));
  render();
  await wait();
  check(
    'updates preserve manually expanded history',
    host.querySelectorAll('[data-work-member]').length === 24,
  );
  header().click();
  await wait();
  // Restore automatic mode for the reading and following checks.
  useAppStore.setState((state) => ({
    chatThreads: {
      ...state.chatThreads,
      [parentId]: {
        ...state.chatThreads[parentId]!,
        expandedItems: [],
      },
    },
  }));
  activities = activities.map((activity) => ({ ...activity, status: 'running' }));
  render();
  await wait();

  list().dispatchEvent(new WheelEvent('wheel', { deltaY: -150, bubbles: true }));
  list().scrollTop = 35;
  list().dispatchEvent(new Event('scroll', { bubbles: true }));
  await wait();
  const previousTop = list().scrollTop;
  activities = [...activities, { ...activities[0]!, id: 'later', ordinal: 25, status: 'running' }];
  render();
  await wait();
  check(
    'streaming does not interrupt upward reading',
    Math.abs(list().scrollTop - previousTop) < 2,
  );
  list().scrollTop = list().scrollHeight;
  list().dispatchEvent(new Event('scroll', { bubbles: true }));
  await wait();
  activities = [
    ...activities,
    { ...activities[0]!, id: 'resumed', ordinal: 26, status: 'running' },
  ];
  render();
  await wait();
  check(
    'returning to bottom resumes preview following',
    list().scrollHeight - list().clientHeight - list().scrollTop < 2,
  );
  list().scrollTop = previousTop;
  list().dispatchEvent(new Event('scroll', { bubbles: true }));
  await wait();
  header().click();
  await wait();
  header().click();
  await wait();
  check(
    'collapsing live history keeps the preview open',
    !!list() && header().getAttribute('aria-expanded') === 'false',
  );
  activities = activities.map((activity) => ({
    ...activity,
    detail: activity.detail + '\nupdate',
  }));
  render();
  await wait();
  check(
    'updates respect collapsed history while retaining running calls',
    !!list() && header().getAttribute('aria-expanded') === 'false',
  );
  header().click();
  await wait();
  check(
    'reopening live history reveals every member',
    host.querySelectorAll('[data-work-member]').length === 26,
  );
  activities = activities.map((activity) =>
    activity.id === 'resumed'
      ? {
          ...activity,
          detail: 'long output\n'.repeat(150),
          payload: {
            ...activity.payload,
            toolName: 'commandExecution',
            itemType: 'command',
            action: 'run',
            target: 'cat output.log',
          },
        }
      : activity,
  );
  render();
  host.querySelector<HTMLElement>('[data-work-member="activity:resumed"] [role="button"]')!.click();
  await wait();
  const output = host.querySelector<HTMLElement>(
    '[data-work-member="activity:resumed"] .max-h-96',
  )!;
  check(
    'command output and tool group both overflow independently',
    output.scrollHeight > output.clientHeight && list().scrollHeight > list().clientHeight,
  );
  output.scrollTop = output.scrollHeight;
  for (let attempt = 0; attempt < 3; attempt++) {
    list().scrollTop = list().scrollHeight;
    await wait(50);
    list().scrollTop -= 60;
    const targetTop = list().scrollTop;
    const outputTop = output.scrollTop;
    // Native scroll events arrive later. A render in this gap must honor the live DOM position.
    activities = activities.map((activity) =>
      activity.id === 'resumed' ? { ...activity, detail: activity.detail + '\nupdate' } : activity,
    );
    render();
    check(
      `update before scroll event preserves upward movement ${attempt}`,
      Math.abs(list().scrollTop - targetTop) < 2,
    );
    await wait(50);
    check(
      `scroll stays stable after update ${attempt}`,
      Math.abs(list().scrollTop - targetTop) < 2 && Math.abs(output.scrollTop - outputTop) < 2,
    );
  }
  list().scrollTop = 30;
  await wait(50);
  const retainedTop = list().scrollTop;
  flushSync(() => root.render(null));
  render();
  await wait();
  check(
    'remount still restores the outer group position',
    Math.abs(list().scrollTop - retainedTop) < 2,
  );
  const file = host.querySelector<HTMLButtonElement>('.group\\/path button')!;
  file.click();
  await wait();
  check('child paths use explicit workspace and callback', opened[0] === 'src/file-0.ts');
  const detail = host.querySelector<HTMLElement>(
    '[data-work-member="activity:tool-0"] [role="button"]',
  )!;
  detail.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  await wait();
  check(
    'child detail opens without a registered child thread',
    detail.getAttribute('aria-expanded') === 'true',
  );
  header().click();
  await wait();
  check(
    'closing a child group clears the stored tool detail',
    !useAppStore.getState().chatThreads[parentId]!.expandedItems?.includes('agent:a:tool-0'),
  );
  header().click();
  await wait();
  const reopenedDetail = host.querySelector<HTMLElement>(
    '[data-work-member="activity:tool-0"] [role="button"]',
  )!;
  check(
    'reopening a child group starts with closed tool details',
    reopenedDetail.getAttribute('aria-expanded') === 'false',
  );
  header().click();
  await wait();
  for (const id of ['tool-0', 'tool-1']) {
    host.querySelector<HTMLElement>(`[data-work-member="activity:${id}"] [role="button"]`)!.click();
    await wait();
  }
  check(
    'details can reopen without expanding collapsed history',
    header().ariaExpanded === 'false' &&
      useAppStore
        .getState()
        .chatThreads[parentId]!.expandedItems?.includes('agent:a:collapsed:tool-group:tool-0'),
  );
  activities = activities.map((activity, index) => ({
    ...activity,
    status: index === 1 ? 'failed' : 'done',
  }));
  messages = [
    ChatMessageSchema.parse({
      id: 'answer',
      threadId: childId,
      turnId: 'child-turn',
      ordinal: 27,
      role: 'assistant',
      content: 'Answer begins',
      status: 'streaming',
      createdAt: at,
      updatedAt: at,
    }),
  ];
  render();
  await wait();
  check(
    'opened detail remains visible after completion and prose',
    !!host.querySelector('[data-work-member="activity:tool-0"]'),
  );
  check(
    'opened failed detail remains visible while other history stays hidden',
    !!host.querySelector('[data-work-member="activity:tool-1"]') &&
      host.querySelectorAll('[data-work-member]').length === 2,
  );
  host.querySelector<HTMLElement>('[data-work-member="activity:tool-1"] [role="button"]')!.click();
  await wait();
  check(
    'closing a settled detail hides only that member',
    !host.querySelector('[data-work-member="activity:tool-1"]') &&
      !!host.querySelector('[data-work-member="activity:tool-0"]'),
  );
  running = false;
  messages = messages.map((message) => ({ ...message, status: 'done' }));
  render();
  await wait();
  check(
    'opened detail survives turn completion',
    !!host.querySelector('[data-work-member="activity:tool-0"]'),
  );
  check(
    'settled child response has exactly one footer',
    host.querySelectorAll('[data-chat-response-footer="answer"]').length === 1,
  );
  render('b');
  await wait();
  check('other agent has independent closed history', !header());
  const turn = host.querySelector<HTMLButtonElement>('button[aria-expanded="false"]')!;
  turn.click();
  await wait();
  check('completed child work can be revealed', !!header());
  header().click();
  await wait();
  check(
    'completed child tool history can be opened',
    host.querySelectorAll('[data-work-member]').length === 26,
  );
  render('a');
  await wait();
  check(
    'switching agent restores inspected detail',
    host
      .querySelector('[data-work-member="activity:tool-0"] [role="button"]')
      ?.getAttribute('aria-expanded') === 'true',
  );
  flushSync(() => root.render(null));
  render('a');
  await wait();
  check(
    'remount restores scoped disclosure',
    host
      .querySelector('[data-work-member="activity:tool-0"] [role="button"]')
      ?.getAttribute('aria-expanded') === 'true',
  );
  const retainedActivities = activities;
  const retainedMessages = messages;
  activities = [];
  messages = [
    ChatMessageSchema.parse({
      id: 'legacy-answer',
      threadId: childId,
      ordinal: 0,
      role: 'assistant',
      content: 'Legacy answer',
      status: 'done',
      createdAt: at,
      updatedAt: at,
    }),
    ChatMessageSchema.parse({
      id: 'legacy-reasoning',
      threadId: childId,
      ordinal: 1,
      role: 'assistant',
      stream: 'reasoning',
      content: 'Later reasoning',
      status: 'done',
      createdAt: at,
      updatedAt: at,
    }),
  ];
  render('legacy');
  await wait();
  check(
    'legacy child reasoning retains the preceding response footer',
    host.querySelectorAll('[data-chat-response-footer="legacy-answer"]').length === 1,
  );
  activities = retainedActivities;
  messages = retainedMessages;
  root.unmount();
  host.remove();

  await mountResponseFixture();
  const mainHost = document.body.lastElementChild as HTMLElement;
  mainHost.style.cssText = 'height:680px;width:760px;overflow:hidden';
  const user = ChatMessageSchema.parse({
    id: 'work-user',
    threadId: parentId,
    turnId: 'child-turn',
    ordinal: 0,
    role: 'user',
    content: 'Inspect',
    status: 'done',
    createdAt: at,
    updatedAt: at,
  });
  const publish = (answer: boolean, settled = false) =>
    useAppStore.setState((state) => {
      const current = state.chatThreads[parentId]!;
      return {
        chatThreads: {
          ...state.chatThreads,
          [parentId]: {
            ...current,
            snapshot: {
              ...current.snapshot!,
              pendingInteractions: [],
              thread: {
                ...current.snapshot!.thread,
                status: settled ? 'idle' : 'running',
                activeTurnId: settled ? null : TurnIdSchema.parse('child-turn'),
                latestTurn: {
                  turnId: TurnIdSchema.parse('child-turn'),
                  state: settled ? 'done' : 'running',
                  requestedAt: at,
                  startedAt: at,
                  completedAt: settled ? at : null,
                  assistantMessageId: null,
                },
              },
              activities: [
                { ...activities[0]!, threadId: parentId, status: answer ? 'done' : 'running' },
              ],
              messages: answer
                ? [
                    user,
                    { ...messages[0]!, threadId: parentId, status: settled ? 'done' : 'streaming' },
                  ]
                : [user],
            },
          },
        },
      };
    });
  publish(false);
  await wait();
  const rowSelector = '[data-chat-row="turn-fold:child-turn"]';
  const liveHeader = mainHost.querySelector(rowSelector);
  check('main timeline begins with one working row', !!liveHeader);
  const mainGroupHeader = () =>
    mainHost.querySelector<HTMLButtonElement>('.chat-tool-tree-header button')!;
  mainGroupHeader().click();
  await wait();
  check('main timeline expands live tool history', mainGroupHeader().ariaExpanded === 'true');
  mainGroupHeader().click();
  await wait();
  check(
    'main timeline collapse preserves the running tool',
    mainGroupHeader().ariaExpanded === 'false' &&
      !!mainHost.querySelector('[data-work-member="activity:tool-0"]'),
  );
  publish(false);
  await wait();
  check(
    'main timeline updates preserve the running tool after collapse',
    !!mainHost.querySelector('[data-work-member="activity:tool-0"]'),
  );
  mainHost
    .querySelector<HTMLElement>('[data-work-member="activity:tool-0"] [role="button"]')!
    .click();
  await wait();
  publish(true);
  await wait();
  useAppStore.setState((state) => {
    const current = state.chatThreads[parentId]!;
    return {
      chatThreads: {
        ...state.chatThreads,
        [parentId]: {
          ...current,
          snapshot: {
            ...current.snapshot!,
            messages: current.snapshot!.messages.map((message) => ({ ...message, status: 'done' })),
          },
        },
      },
    };
  });
  await wait();
  check(
    'completed text has no response footer while the main Turn runs',
    !mainHost.querySelector('[data-chat-response-footer]'),
  );
  check(
    'main timeline retains a reopened detail after completion and prose',
    mainHost
      .querySelector('[data-work-member="activity:tool-0"] [role="button"]')
      ?.getAttribute('aria-expanded') === 'true',
  );
  mainHost
    .querySelector<HTMLElement>('[data-work-member="activity:tool-0"] [role="button"]')!
    .click();
  await wait();
  check(
    'closing the last inspected detail folds completed work in the main timeline',
    !mainHost.querySelector('.chat-tool-tree-header'),
  );
  check(
    'live fold preserves working row identity',
    mainHost.querySelector(rowSelector) === liveHeader,
  );
  const foldButton = () => mainHost.querySelector<HTMLButtonElement>(`${rowSelector} button`)!;
  foldButton().click();
  await wait();
  check('live work can be manually revealed', !!mainHost.querySelector('.chat-tool-tree-header'));
  publish(true);
  await wait();
  check(
    'streaming respects manual turn expansion',
    !!mainHost.querySelector('.chat-tool-tree-header'),
  );
  foldButton().click();
  await wait();
  check('live turn can be explicitly collapsed', !mainHost.querySelector('.chat-tool-tree-header'));
  publish(true, true);
  await wait();
  check(
    'settled main response has exactly one footer',
    mainHost.querySelectorAll('[data-chat-response-footer="answer"]').length === 1,
  );
  check(
    'settling keeps the same fold row and closed choice',
    mainHost.querySelector(rowSelector) === liveHeader &&
      foldButton().getAttribute('aria-expanded') === 'false',
  );
  useAppStore.setState((state) => {
    const current = state.chatThreads[parentId]!;
    return {
      chatThreads: {
        ...state.chatThreads,
        [parentId]: {
          ...current,
          snapshot: {
            ...current.snapshot!,
            activities: [
              ...current.snapshot!.activities,
              {
                ...activities[0]!,
                id: 'late-tool',
                threadId: parentId,
                ordinal: 28,
                status: 'running',
              },
            ],
          },
        },
      },
    };
  });
  await wait();
  check(
    'response footer follows a trailing visible tool in the main timeline',
    mainHost.querySelectorAll('[data-chat-response-footer="answer"]').length === 1 &&
      !!mainHost.querySelector(
        '[data-chat-row="tool-group:late-tool"] [data-chat-response-footer="answer"]',
      ),
  );
  useAppStore.setState((state) => {
    const current = state.chatThreads[parentId]!;
    return {
      chatThreads: {
        ...state.chatThreads,
        [parentId]: {
          ...current,
          snapshot: {
            ...current.snapshot!,
            activities: [],
            messages: [
              ChatMessageSchema.parse({
                id: 'legacy-main-answer',
                threadId: parentId,
                ordinal: 0,
                role: 'assistant',
                content: 'Legacy main answer',
                status: 'done',
                createdAt: at,
                updatedAt: at,
              }),
              ChatMessageSchema.parse({
                id: 'legacy-main-reasoning',
                threadId: parentId,
                ordinal: 1,
                role: 'assistant',
                stream: 'reasoning',
                content: 'Later reasoning',
                status: 'done',
                createdAt: at,
                updatedAt: at,
              }),
            ],
          },
        },
      },
    };
  });
  await wait();
  check(
    'legacy main reasoning retains the preceding response footer',
    mainHost.querySelectorAll('[data-chat-response-footer="legacy-main-answer"]').length === 1,
  );
  disposeResponseFixture();
}
run()
  .then(() => console.log(`WORK_DISCLOSURE:PASS ${checks.length} checks`))
  .catch((error) => console.error(`WORK_DISCLOSURE:FAIL ${error.stack}`));
