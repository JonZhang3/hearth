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
const turnId = TurnIdSchema.parse('scroll-turn');
const at = new Date().toISOString();
const checks: string[] = [];
const wait = (ms = 250) => new Promise((resolve) => setTimeout(resolve, ms));
const report = document.querySelector<HTMLOutputElement>('#report')!;
function check(name: string, condition: boolean, details: unknown) {
  if (!condition) throw new Error(`${name}: ${JSON.stringify(details)}`);
  checks.push(name);
}
async function run() {
  await mountResponseFixture();
  const host = document.body.lastElementChild as HTMLElement;
  host.style.height = '0';
  host.style.flex = '1';
  const base = useAppStore.getState().chatThreads[threadId]!;
  const history = Array.from({ length: 6 }, (_, index) =>
    ChatMessageSchema.parse({
      id: `history-${index}`,
      threadId,
      role: 'assistant',
      ordinal: index,
      stream: 'assistant',
      content: 'Historical response line\n\n'.repeat(12),
      status: 'done',
      createdAt: at,
      updatedAt: at,
    }),
  );
  useAppStore.setState({
    chatThreads: {
      [threadId]: {
        ...base,
        status: 'idle',
        draft: 'Scroll regression request',
        snapshot: {
          ...base.snapshot!,
          messages: history,
          activities: [],
          pendingInteractions: [],
          thread: {
            ...base.snapshot!.thread,
            status: 'idle',
            activeTurnId: null,
            interactionMode: 'default',
            nextOrdinal: 6,
          },
        },
      },
    },
  });
  let userId = '';
  // Exercise the production send action while replacing only the Provider boundary.
  window.hearth.chat.send = async (input) => {
    userId = input.messageId;
    const current = useAppStore.getState().chatThreads[threadId]!;
    const user = ChatMessageSchema.parse({ ...current.optimisticMessage, turnId, status: 'done' });
    useAppStore.setState({
      chatThreads: {
        [threadId]: {
          ...current,
          status: 'running',
          optimisticMessage: undefined,
          snapshot: {
            ...current.snapshot!,
            messages: [...history, user],
            thread: {
              ...current.snapshot!.thread,
              status: 'running',
              activeTurnId: turnId,
              latestTurn: {
                turnId,
                state: 'running',
                requestedAt: at,
                startedAt: at,
                completedAt: null,
                assistantMessageId: null,
              },
            },
          },
        },
      },
    });
    return {} as Awaited<ReturnType<typeof window.hearth.chat.send>>;
  };
  await wait();
  const viewport = document.querySelector<HTMLElement>('[data-chat-viewport]')!;
  const startTop = viewport.scrollTop;
  await useAppStore.getState().sendChatMessage(threadId);
  await wait(100);
  const middleTop = viewport.scrollTop;
  const entrance = viewport.querySelector(
    `[data-chat-row="message:${userId}"] [data-slot="message"]`,
  );
  check(
    'confirmed user message still animates',
    Boolean(entrance?.getAnimations().length),
    entrance?.getAnimations().length,
  );
  await wait(500);
  check(
    'send has intermediate scroll frames',
    middleTop > startTop && middleTop < viewport.scrollTop,
    { startTop, middleTop, end: viewport.scrollTop },
  );
  const userRow = () => document.querySelector<HTMLElement>(`[data-chat-row="message:${userId}"]`)!;
  const offset = () => userRow().getBoundingClientRect().top - viewport.getBoundingClientRect().top;
  const before = offset();
  check('send positions user at top', Math.abs(before - 24) < 3, before);
  const current = useAppStore.getState().chatThreads[threadId]!;
  useAppStore.setState({
    chatThreads: {
      [threadId]: {
        ...current,
        snapshot: {
          ...current.snapshot!,
          activities: [
            ChatActivitySchema.parse({
              id: 'early-tool',
              threadId,
              turnId,
              ordinal: 8,
              kind: 'tool',
              eventType: 'item.started',
              status: 'running',
              title: 'Read',
              payload: {
                toolName: 'Read',
                itemType: 'file-read',
                action: 'read',
                status: 'inProgress',
              },
              createdAt: at,
              updatedAt: at,
            }),
          ],
        },
      },
    },
  });
  await wait(400);
  check('early tool preserves send anchor', Math.abs(offset() - before) < 3, {
    before,
    after: offset(),
  });
  // A scrollable child must not steal the main Timeline's follow state.
  const child = document.createElement('div');
  child.style.cssText = 'height:40px;overflow-y:auto';
  child.innerHTML = '<div style="height:200px">nested content</div>';
  userRow().appendChild(child);
  child.scrollTop = 50;
  child.dispatchEvent(new WheelEvent('wheel', { deltaY: -10, bubbles: true }));
  await wait();
  check(
    'nested wheel preserves following',
    useAppStore.getState().chatScrollByThread[threadId]?.followOutput === true,
    useAppStore.getState().chatScrollByThread[threadId],
  );
  child.remove();
  // A burst grows the real streamed Markdown row and exercises ResizeObserver follow writes.
  const state = useAppStore.getState().chatThreads[threadId]!;
  const answer = ChatMessageSchema.parse({
    id: 'stream-answer',
    threadId,
    turnId,
    ordinal: 9,
    role: 'assistant',
    stream: 'assistant',
    content: 'Streamed answer paragraph\n\n'.repeat(45),
    status: 'streaming',
    createdAt: at,
    updatedAt: at,
  });
  useAppStore.setState({
    chatThreads: {
      [threadId]: {
        ...state,
        snapshot: { ...state.snapshot!, messages: [...state.snapshot!.messages, answer] },
      },
    },
  });
  await wait(1000);
  check(
    'burst remains following',
    useAppStore.getState().chatScrollByThread[threadId]?.followOutput === true,
    useAppStore.getState().chatScrollByThread[threadId],
  );
  check(
    'burst reaches bottom',
    viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight < 2,
    viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight,
  );
  // Model asynchronous row measurement above the viewport while output below grows.
  const measured = document.createElement('div');
  measured.style.height = '80px';
  userRow().appendChild(measured);
  await wait();
  const growth = document.createElement('div');
  growth.style.height = '40px';
  const response = document.querySelector<HTMLElement>('[data-chat-row="message:stream-answer"]')!;
  measured.remove();
  response.appendChild(growth);
  await wait(500);
  check(
    'measurement compensation preserves following',
    useAppStore.getState().chatScrollByThread[threadId]?.followOutput === true,
    useAppStore.getState().chatScrollByThread[threadId],
  );
  growth.remove();
  await wait();
  viewport.dispatchEvent(new WheelEvent('wheel', { deltaY: -20, bubbles: true }));
  viewport.scrollTop -= 20;
  await wait(250);
  check(
    'manual scroll exits following',
    useAppStore.getState().chatScrollByThread[threadId]?.followOutput === false,
    useAppStore.getState().chatScrollByThread[threadId],
  );
  const readingTop = viewport.scrollTop;
  const readingState = useAppStore.getState().chatThreads[threadId]!;
  useAppStore.setState({
    chatThreads: {
      [threadId]: {
        ...readingState,
        snapshot: {
          ...readingState.snapshot!,
          messages: readingState.snapshot!.messages.map((message) =>
            message.id === answer.id
              ? { ...message, content: message.content + '\n\nMore streamed output.' }
              : message,
          ),
        },
      },
    },
  });
  await wait(500);
  check(
    'streaming preserves manual reading position',
    Math.abs(viewport.scrollTop - readingTop) < 2,
    { readingTop, after: viewport.scrollTop },
  );
  const button = viewport.parentElement!.querySelector('button[aria-label="滚动到底部"]');
  check(
    'small manual scroll offers return button',
    Boolean(button),
    document.querySelectorAll('button[aria-label]').length,
  );
  check(
    'entrance does not replay after streaming updates',
    !document
      .querySelector(`[data-chat-row="message:${userId}"] [data-slot="message"]`)
      ?.getAnimations().length,
    userId,
  );
  const prepareSend = () => {
    const current = useAppStore.getState().chatThreads[threadId]!;
    useAppStore.setState({
      chatThreads: {
        [threadId]: {
          ...current,
          status: 'idle',
          mutation: undefined,
          draft: 'Another scroll request',
          snapshot: {
            ...current.snapshot!,
            thread: { ...current.snapshot!.thread, status: 'idle', activeTurnId: null },
          },
        },
      },
    });
  };
  prepareSend();
  await useAppStore.getState().sendChatMessage(threadId);
  await wait(80);
  viewport.dispatchEvent(new WheelEvent('wheel', { deltaY: -40, bubbles: true }));
  viewport.scrollTop -= 40;
  const interrupted = viewport.scrollTop;
  await wait(500);
  check('manual input cancels send animation', Math.abs(viewport.scrollTop - interrupted) < 2, {
    interrupted,
    after: viewport.scrollTop,
  });
  const matchMedia = window.matchMedia.bind(window);
  window.matchMedia = (query) => {
    const media = matchMedia(query);
    if (query === '(prefers-reduced-motion: reduce)')
      Object.defineProperty(media, 'matches', { value: true });
    return media;
  };
  try {
    prepareSend();
    await useAppStore.getState().sendChatMessage(threadId);
    await wait(80);
    check('reduced motion row is mounted', Boolean(userRow()), {
      userId,
      scroll: viewport.scrollTop,
      state: useAppStore.getState().chatThreads[threadId]?.error,
      rows: [...viewport.querySelectorAll('[data-chat-row]')].map((row) =>
        row.getAttribute('data-chat-row'),
      ),
    });
    check('reduced motion positions immediately', Math.abs(offset() - 24) < 3, offset());
    check(
      'reduced motion skips entrance',
      !userRow().querySelector('[data-slot="message"]')?.getAnimations().length,
      userId,
    );
  } finally {
    window.matchMedia = matchMedia;
  }
}
run()
  .then(() => {
    report.value = `PASS ${checks.join('; ')}`;
    console.log(`SCROLL_REGRESSION:PASS ${checks.join('; ')}`);
  })
  .catch((error) => {
    report.value = String(error);
    console.error(
      `SCROLL_REGRESSION:FAIL ${error.stack ?? String(error)}; completed: ${checks.join('; ')}`,
    );
  });
