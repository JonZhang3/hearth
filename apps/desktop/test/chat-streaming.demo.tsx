import '../src/renderer/index.css';
import {
  ChatActivitySchema,
  ChatMessageSchema,
  ThreadIdSchema,
  TurnIdSchema,
} from '@hearth/contracts';
import { mountResponseFixture } from './chat-response.browser-test';
import { useAppStore } from '../src/renderer/store/app-store';

const threadId = ThreadIdSchema.parse('fixture-chat');
const turnId = TurnIdSchema.parse('stream-turn');
const report = document.querySelector<HTMLOutputElement>('#report')!;
let commits = 0;
let maxCommit = 0;
let generation = 0;
let stopRun: (() => void) | undefined;
let publishTimer: ReturnType<typeof setTimeout> | undefined;
let sampleFrame = 0;
let frames: number[] = [];
let longTasks: number[] = [];
let errors: string[] = [];
window.addEventListener('error', (event) => {
  errors.push(event.message);
  report.value = errors.join('\n');
});
window.addEventListener('unhandledrejection', (event) => {
  errors.push(String(event.reason));
  report.value = errors.join('\n');
});
useAppStore.setState({ inspectChatSessionAccess: async () => {} });
await mountResponseFixture((_id, _phase, duration) => {
  commits++;
  maxCommit = Math.max(maxCommit, duration);
});
const host = document.body.lastElementChild as HTMLElement;
host.style.height = '0';
host.style.flex = '1';
new PerformanceObserver((list) => {
  longTasks.push(...list.getEntries().map((entry) => entry.duration));
}).observe({ type: 'longtask', buffered: false });

/** Replays deterministic Provider-shaped updates through the real store and Chat View. */
function replay(burst: boolean) {
  generation++;
  const run = generation;
  clearTimeout(publishTimer);
  cancelAnimationFrame(sampleFrame);
  commits = 0;
  maxCommit = 0;
  frames = [];
  longTasks = [];
  errors = [];
  const createdAt = new Date().toISOString();
  const base = useAppStore.getState().chatThreads[threadId]!;
  const original = base.snapshot!;
  const user = ChatMessageSchema.parse({
    id: `user-${run}`,
    threadId,
    turnId,
    role: 'user',
    content: '检查流式输出、工具状态、代码块和完成折叠。',
    ordinal: 0,
    status: 'done',
    createdAt,
    updatedAt: createdAt,
  });
  const reasoning = ChatMessageSchema.parse({
    id: `reasoning-${run}`,
    threadId,
    turnId,
    role: 'assistant',
    stream: 'reasoning',
    content: '分析文件与验证步骤。',
    ordinal: 1,
    status: 'streaming',
    createdAt,
    updatedAt: createdAt,
  });
  const answer = ChatMessageSchema.parse({
    id: `answer-${run}`,
    threadId,
    turnId,
    role: 'assistant',
    content: '',
    ordinal: 50,
    status: 'streaming',
    createdAt,
    updatedAt: createdAt,
  });
  const activities = Array.from({ length: 12 }, (_, index) => {
    const ordinal = index * 3 + 2;
    return [
      ChatActivitySchema.parse({
        id: `tool-${run}-${index}`,
        threadId,
        turnId,
        ordinal,
        kind: 'tool',
        title: 'commandExecution',
        eventType: 'item.started',
        status: index === 11 ? 'running' : 'done',
        detail: 'one\ntwo\nthree\n',
        payload: {
          toolName: 'commandExecution',
          itemType: 'command',
          action: 'run',
          target: `cat apps/desktop/src/example-${index}.ts`,
          status: index === 11 ? 'inProgress' : 'completed',
          data: {
            item: {
              commandActions: [{ type: 'read', path: `apps/desktop/src/example-${index}.ts` }],
            },
          },
        },
        createdAt,
        updatedAt: createdAt,
      }),
      ChatActivitySchema.parse({
        id: `approval-${run}-${index}`,
        threadId,
        turnId,
        ordinal: ordinal + 1,
        kind: 'approval',
        title: 'Approval resolved',
        eventType: 'approval.resolved',
        status: 'resolved',
        payload: {},
        createdAt,
        updatedAt: createdAt,
      }),
      ChatActivitySchema.parse({
        id: `diff-${run}-${index}`,
        threadId,
        turnId,
        ordinal: ordinal + 2,
        kind: 'diff',
        title: 'Files changed',
        eventType: 'codex.diff.updated',
        status: 'done',
        payload: {},
        createdAt,
        updatedAt: createdAt,
      }),
    ];
  }).flat();
  const text = Array.from(
    { length: 36 },
    (_, index) =>
      `### 第 ${index + 1} 段\n\n中文流式内容与 emoji 👨‍👩‍👧‍👦，保持阅读位置，逐步展示增量。\n\n${index % 6 === 0 ? '```ts\nconst message = "streaming output";\nconsole.log(message);\n```\n\n' : ''}`,
  ).join('');
  let offset = 0;
  let lastTime = 0;
  let scrollSamples = 0;
  let fractionalSteps = 0;
  let previousTop = 0;
  const sample = (now: number) => {
    if (lastTime) frames.push(now - lastTime);
    lastTime = now;
    const viewport = document.querySelector<HTMLElement>('[data-chat-viewport]');
    if (viewport && viewport.scrollTop !== previousTop) {
      scrollSamples++;
      if (Math.abs(viewport.scrollTop - previousTop) < 16) fractionalSteps++;
      previousTop = viewport.scrollTop;
    }
    sampleFrame = requestAnimationFrame(sample);
  };
  const publish = (done = false, interrupted = false) => {
    const current = useAppStore.getState().chatThreads[threadId]!;
    useAppStore.setState({
      chatThreads: {
        [threadId]: {
          ...current,
          sessionAccess: { status: 'available', checkedAt: createdAt },
          status: done ? 'idle' : 'running',
          snapshot: {
            ...original,
            snapshotSequence: offset + run,
            thread: {
              ...original.thread,
              interactionMode: 'default',
              status: done ? 'idle' : 'running',
              activeTurnId: done ? null : turnId,
              latestTurn: {
                turnId,
                state: done ? 'completed' : 'running',
                requestedAt: createdAt,
                startedAt: createdAt,
                completedAt: done ? new Date().toISOString() : null,
                assistantMessageId: answer.id,
              },
            },
            messages: [
              user,
              { ...reasoning, status: done ? 'done' : 'streaming' },
              {
                ...answer,
                content: text.slice(0, offset),
                status: done ? 'done' : 'streaming',
                interrupted,
              },
            ],
            activities: activities.map((activity) =>
              done ? { ...activity, status: 'done' } : activity,
            ),
            pendingInteractions: [],
          },
        },
      },
    });
  };
  const finish = (interrupted = false) => {
    clearTimeout(publishTimer);
    publish(true, interrupted);
    publishTimer = setTimeout(() => {
      cancelAnimationFrame(sampleFrame);
      const sorted = frames.toSorted((a, b) => a - b);
      const viewport = document.querySelector<HTMLElement>('[data-chat-viewport]');
      const gap = viewport
        ? viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop
        : NaN;
      report.value = `Finished | frame P95 ${(sorted[Math.floor(sorted.length * 0.95)] ?? 0).toFixed(1)}ms | long tasks ${longTasks.length} | commits ${commits}, max ${maxCommit.toFixed(1)}ms | scroll samples ${scrollSamples}, small steps ${fractionalSteps} | bottom gap ${gap.toFixed(1)}px | errors ${errors.length}`;
    }, 1200);
  };
  stopRun = () => finish(true);
  useAppStore.setState({ chatScrollByThread: { [threadId]: { followOutput: true } } });
  publish();
  sampleFrame = requestAnimationFrame(sample);
  const next = () => {
    if (run !== generation) return;
    offset = Math.min(text.length, offset + (burst ? 650 : 35));
    publish();
    report.value = `Streaming ${offset}/${text.length} | commits ${commits}`;
    if (offset === text.length) finish();
    else publishTimer = setTimeout(next, 80);
  };
  publishTimer = setTimeout(next, 1500);
}
document.querySelector('#replay')!.addEventListener('click', () => replay(false));
document.querySelector('#burst')!.addEventListener('click', () => replay(true));
document.querySelector('#stop')!.addEventListener('click', () => stopRun?.());
report.value = 'Ready. Replay uses synthetic data only.';
