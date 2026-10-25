import '../src/renderer/index.css';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { ChatTurnProgress } from '../src/renderer/features/chat/chat-turn-progress';
import {
  ChatActivitySchema,
  ChatAgentDescriptorSchema,
  ChatMessageSchema,
  ChatMessageQueueSchema,
  type ChatThreadSnapshot,
  ThreadIdSchema,
  TurnIdSchema,
  WorkspaceIdSchema,
} from '@hearth/contracts';
import { useAppStore } from '../src/renderer/store/app-store';
import { mountResponseFixture } from './chat-response.browser-test';

const threadId = ThreadIdSchema.parse('fixture-chat');
const at = new Date().toISOString();
const wait = () => new Promise((resolve) => setTimeout(resolve, 250));
const titles = [
  'Update backend stats: cost, paid, balance',
  'Wire new stats into iOS data model',
  'Pull latest Tourvia design',
  'Study Trip Detail v2 and Expense Analysis v2',
  'Add per-day/category cost to stats API',
  'Update overview and expenses overview cards',
  'Update expense analysis screen',
  'Build and verify in simulator',
];
const activity = ChatActivitySchema.parse({
  id: 'fixture-tasks',
  threadId,
  turnId: 'turn',
  ordinal: 2,
  kind: 'plan',
  eventType: 'claude.todo.updated',
  status: 'running',
  title: 'Tasks',
  payload: {},
  steps: titles.map((title, index) => ({
    id: String(index),
    title,
    status: index < 5 ? 'completed' : index === 5 ? 'in-progress' : 'pending',
  })),
  createdAt: at,
  updatedAt: at,
});
function update(steps = activity.steps!, running = true) {
  flushSync(() =>
    useAppStore.setState((state) => {
      const current = state.chatThreads[threadId]!;
      return {
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...current,
            snapshot: {
              ...current.snapshot!,
              thread: {
                ...current.snapshot!.thread,
                status: running ? 'running' : 'idle',
                activeTurnId: running ? TurnIdSchema.parse('turn') : null,
                latestTurn: {
                  turnId: TurnIdSchema.parse('turn'),
                  state: running ? 'running' : 'done',
                  requestedAt: at,
                  startedAt: at,
                  completedAt: running ? null : new Date().toISOString(),
                  assistantMessageId: null,
                },
              },
              messages: [
                ...current.snapshot!.messages.filter((message) => message.role === 'user'),
                ...(!running
                  ? [
                      ChatMessageSchema.parse({
                        id: 'fixture-task-answer',
                        threadId,
                        turnId: 'turn',
                        ordinal: 4,
                        role: 'assistant',
                        content: '已完成界面调整和验证。',
                        status: 'done',
                        createdAt: at,
                        updatedAt: at,
                      }),
                    ]
                  : []),
              ],
              activities: [
                { ...activity, steps, status: running ? 'running' : 'done' },
                ...(!running
                  ? [
                      ChatActivitySchema.parse({
                        ...activity,
                        id: 'fixture-agent-summary',
                        ordinal: 5,
                        kind: 'status',
                        eventType: 'chat.agent.summary',
                        steps: undefined,
                        status: 'done',
                        payload: {
                          executions: [
                            {
                              runId: 'fixture-run',
                              continued: false,
                              agent: ChatAgentDescriptorSchema.parse({
                                id: 'native-agent',
                                kind: 'provider',
                                workspaceId: 'fixture-workspace',
                                parentThreadId: threadId,
                                originTurnId: 'turn',
                                agentRunId: 'fixture-run',
                                threadId: null,
                                providerInstanceId: null,
                                providerKind: 'claude',
                                modelId: null,
                                title: 'Verify task list',
                                detailMode: 'provider-timeline',
                                status: 'completed',
                                createdAt: at,
                                updatedAt: at,
                              }),
                            },
                          ],
                        },
                      }),
                    ]
                  : []),
              ],
            },
          },
        },
      };
    }),
  );
}
async function mount() {
  await mountResponseFixture();
  window.hearth.git = {
    ...window.hearth.git,
    turnChanges: async ({ turnIds }) =>
      turnIds.map((turnId) => ({
        turnId,
        state: 'ready' as const,
        files: [{ path: 'task-list.tsx', state: 'text' as const, additions: 8, deletions: 2 }],
      })),
  };
  const host = document.body.lastElementChild as HTMLElement;
  host.style.cssText = 'display:flex;flex:1;min-height:0';
  update();
  await wait();
  const card = () => document.querySelector('section[aria-label="任务清单"]')!;
  const button = () => card().querySelector('button')!;
  const checks: string[] = [];
  const check = (name: string, value: unknown) => {
    if (!value) throw new Error(name);
    checks.push(name);
  };
  const fixtures = {
    taskListFixture: {
      async run() {
        const dock = () => document.querySelector('[data-chat-task-dock]');
        const agents = () => document.querySelector('[data-chat-agent-summary="turn"]')!;
        const agentButton = () =>
          agents().querySelector<HTMLButtonElement>('button[aria-expanded]')!;
        check('live tasks dock above composer', dock()?.contains(card()));
        check(
          'live progress animates',
          getComputedStyle(card().querySelector('.chat-task-dots circle')!).animationName ===
            'chat-task-dot-fade',
        );

        check(
          'no duplicate task card',
          document.querySelectorAll('section[aria-label="任务清单"]').length === 1,
        );
        const panel = () => card().querySelector<HTMLElement>('.chat-task-panel')!;
        // Match RetainedChatLayer: keep the Chat mounted but hide and disable its surface.
        host.style.visibility = 'hidden';
        host.inert = true;
        check(
          'expanded tasks inherit hidden tab visibility',
          getComputedStyle(panel()).visibility === 'hidden',
        );
        check(
          'task rows do not escape hidden tab',
          getComputedStyle(card().querySelector('li')!).visibility === 'hidden',
        );
        host.style.visibility = 'visible';
        host.inert = false;
        check(
          'returning to tab restores tasks',
          getComputedStyle(panel()).visibility === 'visible',
        );
        button().click();
        await wait();
        check('collapsed tasks remain hidden', getComputedStyle(panel()).visibility === 'hidden');
        button().click();
        host.style.visibility = 'hidden';
        host.inert = true;
        await wait();
        check(
          'expansion cannot reveal tasks after tab switch',
          getComputedStyle(panel()).visibility === 'hidden',
        );
        host.style.visibility = 'visible';
        host.inert = false;
        check(
          'task drawer shares composer shell and inset',
          dock()?.closest('[data-slot="chat-composer-shell"]') &&
            dock()!.getBoundingClientRect().left >
              document.querySelector('[data-slot="chat-composer-host"]')!.getBoundingClientRect()
                .left,
        );
        // Exercise the production ChatView boundary with both attached panels present.
        const patchSnapshot = (patch: Partial<ChatThreadSnapshot>) => {
          flushSync(() =>
            useAppStore.setState((state) => {
              const current = state.chatThreads[threadId]!;
              return {
                chatThreads: {
                  ...state.chatThreads,
                  [threadId]: {
                    ...current,
                    snapshot: { ...current.snapshot!, ...patch },
                  },
                },
              };
            }),
          );
        };
        const queue = ChatMessageQueueSchema.parse({
          paused: false,
          items: [
            {
              commandId: 'queued-command',
              messageId: 'queued-message',
              content: 'Queued follow-up',
              createdAt: at,
            },
          ],
        });
        const original = useAppStore.getState().chatThreads[threadId]!.snapshot!;
        const draft = useAppStore.getState().chatThreads[threadId]!.draft;
        const ordinaryThread = { ...original.thread, messageQueue: queue };
        patchSnapshot({ thread: ordinaryThread });
        await wait();
        const shell = () => document.querySelector('[data-slot="chat-composer-shell"]')!;
        const queueView = () => shell().querySelector('[data-slot="chat-composer-banner"]');
        const composer = () => shell().querySelector('[data-slot="chat-composer-host"]');
        check(
          'tasks and queue share the ordinary composer transition',
          dock()!.closest('[data-composer-surface]') ===
            composer()!.closest('[data-composer-surface]') &&
            queueView()!.closest('[data-composer-surface]') ===
              composer()!.closest('[data-composer-surface]'),
        );
        check(
          'tasks precede queue above composer',
          dock()!.getBoundingClientRect().top < queueView()!.getBoundingClientRect().top &&
            queueView()!.getBoundingClientRect().top < composer()!.getBoundingClientRect().top,
        );
        const lastTask = card().querySelector('li:last-child')!.getBoundingClientRect();
        check(
          'queue does not cover task content',
          lastTask.bottom <= queueView()!.getBoundingClientRect().top + 1,
        );
        check(
          'composer does not cover queue controls',
          queueView()!.querySelector('li')!.getBoundingClientRect().bottom <=
            composer()!.getBoundingClientRect().top + 1,
        );
        button().click();
        await wait();
        const request = (kind: 'user-input' | 'approval') =>
          ChatActivitySchema.parse({
            id: kind,
            threadId,
            turnId: 'turn',
            ordinal: 3,
            kind,
            status: 'pending',
            requestId: kind,
            eventType: 'fixture.request',
            title: 'Request',
            payload: {},
            interaction:
              kind === 'approval'
                ? { description: 'Approve command', options: [{ id: 'accept', label: 'Accept' }] }
                : {
                    questions: [
                      { id: 'q', title: 'Answer question', allowCustom: true, options: [] },
                    ],
                  },
            createdAt: at,
            updatedAt: at,
          });
        const transition = async (patch: Partial<ChatThreadSnapshot>) => {
          const outgoing = shell().querySelector<HTMLElement>('[data-composer-surface]')!;
          patchSnapshot(patch);
          check('outgoing surface immediately stops interaction', outgoing.inert);
          const until = performance.now() + 450;
          let slidDown = false;
          let slidUp = false;
          let overlapped = false;
          while (performance.now() < until) {
            await new Promise(requestAnimationFrame);
            overlapped ||= shell().querySelectorAll('[data-composer-surface]').length > 1;
            const incoming = shell().querySelector<HTMLElement>('[data-composer-surface]');
            if (incoming && incoming !== outgoing) {
              slidUp ||= new DOMMatrix(getComputedStyle(incoming).transform).m42 > 0;
            }
            if (outgoing.isConnected) {
              slidDown ||= new DOMMatrix(getComputedStyle(outgoing).transform).m42 > 0;
            }
          }
          check('only one surface during replacement', !overlapped);
          check('outgoing surface slides down', slidDown);
          check('incoming surface slides up from below', slidUp);
        };
        for (const kind of ['user-input', 'approval'] as const) {
          await transition({ pendingInteractions: [request(kind)] });
          check(
            `${kind} replaces the entire ordinary composer`,
            !dock() && !queueView() && !composer(),
          );
          await transition({ pendingInteractions: [] });
          check(`${kind} restores both panels`, dock() && queueView() && composer());
          check(
            `${kind} preserves collapsed tasks`,
            button().getAttribute('aria-expanded') === 'false',
          );
          check(
            `${kind} preserves composer draft`,
            useAppStore.getState().chatThreads[threadId]!.draft === draft,
          );
          check(`${kind} preserves queue`, queueView()!.textContent?.includes('Queued follow-up'));
        }
        const plan = ChatMessageSchema.parse({
          id: 'plan-decision',
          threadId,
          turnId: 'turn',
          ordinal: 4,
          role: 'assistant',
          content: 'Implement the change',
          proposedPlan: true,
          status: 'done',
          createdAt: at,
          updatedAt: at,
        });
        await transition({
          activePlan: plan,
          thread: {
            ...ordinaryThread,
            status: 'idle',
            pendingPlanRequest: {
              id: 'plan-request',
              messageId: plan.id,
              turnId: TurnIdSchema.parse('turn'),
            },
          },
        });
        check(
          'plan decision replaces both panels and composer',
          !dock() && !queueView() && !composer(),
        );
        await transition({ activePlan: undefined, thread: ordinaryThread });
        check(
          'plan dismissal restores panels and disclosure',
          dock() && queueView() && button().getAttribute('aria-expanded') === 'false',
        );
        // Superseding a request during exit must enter only the newest request.
        patchSnapshot({ pendingInteractions: [request('user-input')] });
        patchSnapshot({ pendingInteractions: [request('approval')] });
        await new Promise((resolve) => setTimeout(resolve, 450));
        check(
          'rapid replacement enters latest request',
          shell().textContent?.includes('Approve command') &&
            !shell().textContent?.includes('Answer question'),
        );
        patchSnapshot({ pendingInteractions: [], thread: original.thread });
        await new Promise((resolve) => setTimeout(resolve, 450));
        // Restore the default disclosure choice before testing completion behavior.
        flushSync(() =>
          useAppStore.setState((state) => ({
            chatThreads: {
              ...state.chatThreads,
              [threadId]: { ...state.chatThreads[threadId]!, expandedItems: [] },
            },
          })),
        );
        const longSteps = Array.from({ length: 30 }, (_, index) => ({
          id: String(index),
          title: `Task ${index}: ${'Long task title '.repeat(8)}`,
          status: 'pending' as const,
        }));
        update(longSteps);
        await wait();
        const content = card().querySelector('ul')!.parentElement!;
        check(
          'all tasks expand without internal scrolling',
          content.scrollHeight === content.clientHeight &&
            content.clientHeight > 288 &&
            getComputedStyle(content).maxHeight === 'none' &&
            getComputedStyle(content).overflowY === 'visible',
        );
        check(
          'task dock does not cap or scroll the card',
          getComputedStyle(dock()!).maxHeight === 'none' &&
            getComputedStyle(dock()!).overflowY === 'visible',
        );
        update();
        await wait();

        useAppStore.setState((state) => {
          const current = state.chatThreads[threadId]!;
          return {
            chatThreads: {
              ...state.chatThreads,
              [threadId]: {
                ...current,
                snapshot: {
                  ...current.snapshot!,
                  messages: [
                    ...current.snapshot!.messages,
                    ...Array.from({ length: 30 }, (_, index) =>
                      ChatMessageSchema.parse({
                        id: `scroll-message-${index}`,
                        threadId,
                        turnId: 'turn',
                        ordinal: index + 10,
                        role: 'assistant',
                        content: '正在处理任务。'.repeat(20),
                        status: 'done',
                        createdAt: at,
                        updatedAt: at,
                      }),
                    ),
                  ],
                },
              },
            },
          };
        });
        await wait();
        const top = dock()!.getBoundingClientRect().top;
        const timeline = document.querySelector<HTMLElement>('[data-chat-viewport]');
        check(
          'conversation has scrollable history',
          timeline && timeline.scrollHeight > timeline.clientHeight,
        );
        timeline!.scrollTop = 0;
        await wait();
        check(
          'task dock stays fixed while reading',
          Math.abs(dock()!.getBoundingClientRect().top - top) < 1,
        );
        update(
          activity.steps!.map((step) => ({ ...step, status: 'completed' })),
          false,
        );
        await wait();
        check('settled tasks leave dock', !dock());
        check(
          'no execution details wrapper',
          !document.querySelector('section[aria-label="执行详情"]'),
        );
        check(
          'completed groups default collapsed',
          button().getAttribute('aria-expanded') === 'false' &&
            agentButton().getAttribute('aria-expanded') === 'false',
        );
        const changes = document.querySelector('[data-turn-changes="turn"]')!;
        check(
          'one changes card',
          document.querySelectorAll('[data-turn-changes="turn"]').length === 1,
        );
        check(
          'agents precede tasks and changes',
          agents().compareDocumentPosition(card()) & Node.DOCUMENT_POSITION_FOLLOWING &&
            card().compareDocumentPosition(changes) & Node.DOCUMENT_POSITION_FOLLOWING,
        );
        button().click();
        await wait();
        check(
          'tasks expand independently',
          button().getAttribute('aria-expanded') === 'true' &&
            agentButton().getAttribute('aria-expanded') === 'false',
        );
        agentButton().click();
        await wait();
        check(
          'agents expand independently',
          button().getAttribute('aria-expanded') === 'true' &&
            agentButton().getAttribute('aria-expanded') === 'true' &&
            agents().textContent?.includes('Verify task list'),
        );
        button().click();
        await wait();
        update(activity.steps!, false);
        await wait();
        check(
          'independent disclosure choices survive updates',
          button().getAttribute('aria-expanded') === 'false' &&
            agentButton().getAttribute('aria-expanded') === 'true',
        );
        useAppStore.setState((state) => ({
          chatThreads: {
            ...state.chatThreads,
            [threadId]: {
              ...state.chatThreads[threadId]!,
              expandedItems: [],
            },
          },
        }));
        await wait();
        check(
          'unfinished tasks expand without expanding completed agents',
          button().getAttribute('aria-expanded') === 'true' &&
            agentButton().getAttribute('aria-expanded') === 'false',
        );
        const unfinished = card().querySelector('[data-status="in-progress"]')!;
        check(
          'settled unfinished task retains status without loading',
          !unfinished.querySelector('.chat-task-dots') &&
            getComputedStyle(unfinished.querySelector('circle')!).animationName === 'none' &&
            getComputedStyle(unfinished).transform === 'none',
        );
        update();
        await wait();
        button().click();
        await wait();
        button().click();
        await wait();
        update(
          activity.steps!.map((step) => ({ ...step, status: 'completed' })),
          false,
        );
        await wait();
        check(
          'explicit task expansion survives completion',
          button().getAttribute('aria-expanded') === 'true',
        );
        const snapshot = useAppStore.getState().chatThreads[threadId]!.snapshot!;
        const probe = document.createElement('div');
        probe.style.cssText = 'position:fixed;left:-10000px;width:600px';
        document.body.appendChild(probe);
        const root = createRoot(probe);
        const toggles: string[] = [];
        try {
          flushSync(() =>
            root.render(
              <ChatTurnProgress
                row={{
                  id: 'turn-progress:turn',
                  type: 'turn-progress',
                  turnId: TurnIdSchema.parse('turn'),
                  ordinal: 2,
                  createdAt: at,
                  tasks: snapshot.activities.filter((entry) => entry.kind === 'plan'),
                  agents: snapshot.activities.filter(
                    (entry) => entry.eventType === 'chat.agent.summary',
                  ),
                }}
                workspaceId={WorkspaceIdSchema.parse('fixture-workspace')}
                onExpandedChange={(id) => toggles.push(id)}
              />,
            ),
          );
          const taskTrigger = probe.querySelector<HTMLButtonElement>('section button')!;
          const agentTrigger = probe.querySelector<HTMLButtonElement>(
            '[data-chat-agent-summary] button[aria-expanded]',
          )!;
          for (const trigger of [taskTrigger, agentTrigger, taskTrigger, agentTrigger]) {
            trigger.click();
            await wait();
          }
          check(
            'each disclosure uses its own stable scroll identity',
            toggles.length === 4 &&
              toggles[0] === toggles[2] &&
              toggles[1] === toggles[3] &&
              toggles[0] !== toggles[1],
          );
        } finally {
          flushSync(() => root.unmount());
          probe.remove();
        }
        update([]);
        await wait();
        check('empty task snapshot removes dock', !dock());
        return checks;
      },
      update,
    },
  };
  Object.assign(window, fixtures);
  if (new URLSearchParams(location.search).has('autorun')) {
    const checks = await fixtures.taskListFixture.run();
    console.log(`CHAT_TASK_LIST:PASS ${checks.length} checks`);
  }
}
void mount().catch((error) => {
  document.body.dataset.error = String(error);
  console.error(`CHAT_TASK_LIST:FAIL ${error}`);
});
