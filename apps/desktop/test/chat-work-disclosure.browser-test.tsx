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
    'automatic group exposes its actual open state',
    header().getAttribute('aria-expanded') === 'true' &&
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
  check(
    'one click closes an automatically open group',
    !list() && header().getAttribute('aria-expanded') === 'false',
  );
  activities = activities.map((activity) => ({
    ...activity,
    detail: activity.detail + '\nupdate',
  }));
  render();
  await wait();
  check('updates respect explicit collapse', !list());
  header().click();
  await wait();
  check(
    'reopening history restores the reading position',
    Math.abs(list().scrollTop - previousTop) < 2,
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
  reopenedDetail.click();
  await wait();
  // Clear only the group choice to exercise an inspected automatic preview.
  useAppStore.setState((state) => ({
    chatThreads: {
      ...state.chatThreads,
      [parentId]: {
        ...state.chatThreads[parentId]!,
        expandedItems: state.chatThreads[parentId]!.expandedItems?.filter(
          (id) =>
            id !== 'agent:a:tool-group:tool-0' &&
            !id.startsWith('agent:a:held:') &&
            !id.startsWith('agent:a:reading:'),
        ),
      },
    },
  }));
  activities = activities.map((activity) => ({ ...activity, status: 'done' }));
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
  running = false;
  messages = messages.map((message) => ({ ...message, status: 'done' }));
  render();
  await wait();
  check(
    'opened detail survives turn completion',
    !!host.querySelector('[data-work-member="activity:tool-0"]'),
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
  publish(true);
  await wait();
  check(
    'first prose folds completed work in the main timeline',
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
    'settling keeps the same fold row and closed choice',
    mainHost.querySelector(rowSelector) === liveHeader &&
      foldButton().getAttribute('aria-expanded') === 'false',
  );
  disposeResponseFixture();
}
run()
  .then(() => console.log(`WORK_DISCLOSURE:PASS ${checks.length} checks`))
  .catch((error) => console.error(`WORK_DISCLOSURE:FAIL ${error.stack}`));
