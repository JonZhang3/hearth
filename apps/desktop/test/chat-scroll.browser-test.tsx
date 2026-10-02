import '../src/renderer/index.css';
import {
  ChatActivitySchema,
  ChatMessageSchema,
  ChatQueuedMessageSchema,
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
  child.scrollTop = 0;
  child.dispatchEvent(new WheelEvent('wheel', { deltaY: -10, bubbles: true }));
  await wait();
  check(
    'exhausted nested wheel exits following through Timeline',
    useAppStore.getState().chatScrollByThread[threadId]?.followOutput === false,
    useAppStore.getState().chatScrollByThread[threadId],
  );
  child.remove();
  viewport.scrollTop = viewport.scrollHeight;
  viewport.dispatchEvent(new Event('scroll'));
  await wait();
  check(
    'returning to the Timeline end resumes following',
    useAppStore.getState().chatScrollByThread[threadId]?.followOutput === true,
    useAppStore.getState().chatScrollByThread[threadId],
  );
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
  let resolveImageRead!: (value: Awaited<ReturnType<typeof window.hearth.chat.action>>) => void;
  const imageRead = new Promise<Awaited<ReturnType<typeof window.hearth.chat.action>>>(
    (resolve) => {
      resolveImageRead = resolve;
    },
  );
  window.hearth.chat.action = async () => imageRead;
  const beforeAttachment = useAppStore.getState().chatThreads[threadId]!;
  useAppStore.setState({
    chatThreads: {
      [threadId]: {
        ...beforeAttachment,
        snapshot: {
          ...beforeAttachment.snapshot!,
          messages: beforeAttachment.snapshot!.messages.map((message) =>
            message.id === userId
              ? {
                  ...message,
                  document: {
                    version: 1 as const,
                    contexts: [
                      {
                        id: '22222222-2222-4222-8222-222222222222',
                        kind: 'file' as const,
                        label: 'context.ts',
                        text: 'context',
                        pathKind: 'file' as const,
                      },
                      {
                        id: '33333333-3333-4333-8333-333333333333',
                        kind: 'browser' as const,
                        label: 'Annotated element',
                        text: 'annotation',
                        browserAnnotation: {
                          comment: 'Check this element',
                          targetLabel: 'main',
                          baseText: 'Main content',
                        },
                      },
                    ],
                    images: [
                      {
                        id: '11111111-1111-4111-8111-111111111111',
                        name: 'delayed.png',
                        mimeType: 'image/png' as const,
                        sizeBytes: 68,
                      },
                    ],
                    files: [
                      {
                        id: '44444444-4444-4444-8444-444444444444',
                        name: 'notes.txt',
                        mimeType: 'text/plain',
                        sizeBytes: 32,
                      },
                    ],
                  },
                }
              : message,
          ),
        },
      },
    },
  });
  await wait(500);
  const imageTrigger = userRow().querySelector<HTMLElement>(
    '[data-chat-image-preview="user-message"]',
  )!;
  const attachmentItems = [
    ...userRow().querySelector<HTMLElement>('[data-slot="chat-message-attachments"]')!.children,
  ] as HTMLElement[];
  check(
    'user message attachment types share one height',
    attachmentItems.length === 4 &&
      attachmentItems.every((item) => item.getBoundingClientRect().height === 48),
    attachmentItems.map((item) => item.getBoundingClientRect().height),
  );
  const beforeImageLoad = {
    scrollTop: viewport.scrollTop,
    rowHeight: userRow().getBoundingClientRect().height,
    width: imageTrigger.getBoundingClientRect().width,
    height: imageTrigger.getBoundingClientRect().height,
  };
  resolveImageRead({
    action: 'image.read',
    image: {
      mimeType: 'image/png',
      data: 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M/wHwAF/gL+Y9ZFAAAAAElFTkSuQmCC',
    },
  });
  await wait(500);
  check(
    'image loading preserves attachment geometry and reading position',
    beforeImageLoad.width === 48 &&
      beforeImageLoad.height === 48 &&
      Math.abs(userRow().getBoundingClientRect().height - beforeImageLoad.rowHeight) < 1 &&
      Math.abs(viewport.scrollTop - beforeImageLoad.scrollTop) < 2,
    {
      before: beforeImageLoad,
      after: {
        scrollTop: viewport.scrollTop,
        rowHeight: userRow().getBoundingClientRect().height,
        width: imageTrigger.getBoundingClientRect().width,
        height: imageTrigger.getBoundingClientRect().height,
      },
    },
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
  // Queue dispatch must enter the same positioning path as a manual submission.
  const queuedId = 'queued-scroll-request';
  const queued = ChatQueuedMessageSchema.parse({
    commandId: 'queued-scroll-command',
    messageId: queuedId,
    content: 'Queued scroll request',
    createdAt: at,
  });
  const beforeQueue = useAppStore.getState().chatThreads[threadId]!;
  useAppStore.setState({
    chatThreads: {
      [threadId]: {
        ...beforeQueue,
        snapshot: {
          ...beforeQueue.snapshot!,
          thread: {
            ...beforeQueue.snapshot!.thread,
            messageQueue: { paused: false, items: [queued] },
          },
        },
      },
    },
    chatScrollByThread: { [threadId]: { followOutput: false } },
  });
  await wait();
  const queuedMessage = ChatMessageSchema.parse({
    id: queuedId,
    threadId,
    ordinal: 100,
    role: 'user',
    source: 'user',
    stream: 'assistant',
    content: queued.content,
    status: 'done',
    createdAt: at,
    updatedAt: at,
  });
  const queuedState = useAppStore.getState().chatThreads[threadId]!;
  useAppStore.getState().applyChatUpdated({
    eventId: 'queued-scroll-dispatched',
    type: 'chat.updated',
    createdAt: at,
    workspaceId: queuedState.snapshot!.thread.workspaceId,
    threadId,
    sequence: queuedState.observedSequence + 1,
    thread: {
      ...queuedState.snapshot!.thread,
      status: 'running',
      messageQueue: { paused: false, items: [] },
    },
    messages: [queuedMessage],
    summaryChange: 'none',
  });
  userId = queuedId;
  await wait(650);
  check(
    'queue dispatch resumes following',
    useAppStore.getState().chatScrollByThread[threadId]?.followOutput === true,
    useAppStore.getState().chatScrollByThread[threadId],
  );
  check(
    'queue dispatch positions user at the same top inset',
    Boolean(userRow()) && Math.abs(offset() - 24) < 3,
    userRow() ? offset() : 'missing queued row',
  );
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
