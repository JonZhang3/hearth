import '../src/renderer/index.css';
import { ChatMessageSchema, type ChatThreadSnapshot } from '@hearth/contracts';
import { flushSync } from 'react-dom';
import { useAppStore } from '../src/renderer/store/app-store';
import { mountResponseFixture } from './chat-response.browser-test';

const checks: string[] = [];
const wait = (ms = 100) => new Promise((resolve) => setTimeout(resolve, ms));
function check(name: string, value: unknown) {
  if (!value) throw new Error(name);
  checks.push(name);
}

async function run() {
  await mountResponseFixture();
  const threadId = Object.keys(useAppStore.getState().chatThreads)[0]!;
  const initial = useAppStore.getState().chatThreads[threadId]!.snapshot!;
  const messages = (start: number, count: number) =>
    Array.from({ length: count }, (_, offset) => {
      const index = start + offset;
      return ChatMessageSchema.parse({
        id: `history-${index}`,
        threadId,
        role: 'assistant',
        status: 'done',
        content: `Message ${index}\n\nA paragraph of history for preserving the reading position.\n\nAnother paragraph with enough height to exercise virtual rows.`,
        createdAt: new Date(index * 1000).toISOString(),
        updatedAt: new Date(index * 1000).toISOString(),
      });
    });
  const page = (cursor: string | null) => ({
    beforeCursor: cursor,
    hasMore: cursor !== null,
    beforeActivityCursor: null,
    activityPageBeforeCursor: null,
    threadSequence: initial.snapshotSequence,
  });
  const seed = (count: number, cursor: string, questions = false) => {
    flushSync(() =>
      useAppStore.setState((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [threadId]: {
            ...state.chatThreads[threadId]!,
            error: undefined,
            loading: false,
            snapshot: {
              ...initial,
              messages: messages(100, count).map((message, index) => ({
                ...message,
                role: questions && index % 2 === 0 ? ('user' as const) : message.role,
              })),
              activities: [],
              pendingInteractions: [],
              page: page(cursor),
            },
          },
        },
      })),
    );
  };
  let reads = 0;
  let resolvePage: ((snapshot: ChatThreadSnapshot) => void) | undefined;
  let rejectPage: ((error: Error) => void) | undefined;
  window.hearth.chat.getThread = async () => {
    reads++;
    return await new Promise<ChatThreadSnapshot>((resolve, reject) => {
      resolvePage = resolve;
      rejectPage = reject;
    });
  };
  const result = (start: number, count: number, cursor: string | null): ChatThreadSnapshot => ({
    ...initial,
    messages: messages(start, count),
    activities: [],
    pendingInteractions: [],
    page: page(cursor),
  });
  const viewport = document.querySelector<HTMLElement>('[data-chat-viewport]')!;
  const wheel = (up = true) =>
    viewport.dispatchEvent(new WheelEvent('wheel', { deltaY: up ? -60 : 60, bubbles: true }));
  const scrollTo = async (top: number) => {
    wheel();
    viewport.scrollTop = top;
    viewport.dispatchEvent(new Event('scroll', { bubbles: true }));
    await wait();
  };
  const visibleAnchor = () => {
    const top = viewport.getBoundingClientRect().top;
    const row = [...viewport.querySelectorAll<HTMLElement>('[data-chat-row]')].find(
      (row) => row.getBoundingClientRect().bottom > top,
    );
    return { id: row?.dataset.chatRow, offset: row ? row.getBoundingClientRect().top - top : 0 };
  };

  seed(40, 'first');
  await wait(500);
  check('opening latest messages does not request history', reads === 0);
  check('latest messages initially stay at the bottom', viewport.scrollTop > 160);
  await scrollTo(120);
  check('upward navigation near the top starts a page', reads === 1);
  wheel();
  wheel();
  await wait();
  check('continuous upward gestures do not overlap requests', reads === 1);
  check('loading feedback is visible', viewport.textContent?.includes('正在加载更早'));
  wheel(false);
  viewport.scrollTop = 700;
  viewport.dispatchEvent(new Event('scroll', { bubbles: true }));
  await wait();
  const movedAnchor = visibleAnchor();
  resolvePage!(result(80, 20, 'second'));
  await wait(500);
  const restored = viewport.querySelector<HTMLElement>(`[data-chat-row="${movedAnchor.id}"]`);
  check(
    'prepend preserves the position reached during the request',
    restored &&
      Math.abs(
        restored.getBoundingClientRect().top -
          viewport.getBoundingClientRect().top -
          movedAnchor.offset,
      ) <= 2,
  );
  check('scrolling down stops automatic page filling', reads === 1);

  await scrollTo(100);
  check('a later upward navigation loads the next page', reads === 2);
  rejectPage!(new Error('fixture unavailable'));
  await wait(300);
  wheel();
  wheel();
  await wait();
  check('failed requests stop automatic retries', reads === 2);
  const retry = [...viewport.querySelectorAll('button')].find(
    (button) => button.textContent === '重试',
  );
  check('failure offers an inline retry', retry);
  retry!.click();
  await wait();
  check('retry explicitly requests the failed cursor', reads === 3);
  resolvePage!(result(60, 20, 'second'));
  await wait(300);
  wheel();
  await wait();
  check('an unchanged cursor stops automatic loading', reads === 3);

  // A retry can recover into an activity-only cursor, followed by the final page.
  await scrollTo(100);
  [...viewport.querySelectorAll('button')].find((button) => button.textContent === '重试')!.click();
  await wait();
  resolvePage!({
    ...result(50, 10, null),
    page: { ...page(null), beforeActivityCursor: 'activity-only' },
  });
  await wait(400);
  await scrollTo(80);
  check(`activity-only history still loads automatically (reads: ${reads})`, reads === 5);
  resolvePage!(result(40, 10, null));
  await wait(400);
  const beforeEnd = reads;
  await scrollTo(0);
  wheel();
  await wait();
  check('the final page stops further requests', reads === beforeEnd);
  check(
    'the final page removes the history status header',
    !viewport.textContent?.includes('正在加载更早') &&
      !viewport.textContent?.includes('暂时无法加载更早'),
  );

  seed(1, 'short-first');
  await wait(300);
  const shortStart = reads;
  wheel();
  await wait();
  check('an upward gesture loads history even without a scroll range', reads === shortStart + 1);
  const section = viewport.closest('section')!;
  section.inert = true;
  resolvePage!(result(99, 1, 'short-second'));
  await wait(300);
  check('an inactive viewport does not continue loading', reads === shortStart + 1);
  section.inert = false;
  wheel();
  await wait();
  check('returning to the viewport permits further upward loading', reads === shortStart + 2);
  resolvePage!(result(98, 1, 'short-third'));
  await wait(300);
  check('a still-short viewport automatically requests another page', reads === shortStart + 3);
  resolvePage!(result(70, 28, null));
  await wait(400);
  check('short-list filling stops when history is exhausted', reads === shortStart + 3);

  seed(1, 'keyboard-first');
  await wait(300);
  const keyboardStart = reads;
  viewport.dispatchEvent(new KeyboardEvent('keydown', { key: 'PageUp', bubbles: true }));
  await wait();
  check('keyboard navigation loads a short history window', reads === keyboardStart + 1);
  resolvePage!(result(99, 1, null));
  await wait(300);

  seed(1, 'touch-first');
  await wait(300);
  const touchStart = reads;
  const touch = (clientY: number) => new Touch({ identifier: 1, target: viewport, clientY });
  viewport.dispatchEvent(new TouchEvent('touchstart', { touches: [touch(100)], bubbles: true }));
  viewport.dispatchEvent(new TouchEvent('touchmove', { touches: [touch(160)], bubbles: true }));
  viewport.dispatchEvent(new TouchEvent('touchend', { touches: [], bubbles: true }));
  await wait();
  check('touch navigation loads a short history window', reads === touchStart + 1);
  resolvePage!(result(99, 1, null));
  await wait(300);

  seed(40, 'return-bottom');
  await wait(400);
  await scrollTo(100);
  await wait(200);
  const bottom = document.querySelector<HTMLButtonElement>('button[aria-label="滚动到底部"]');
  check('return-to-bottom is available during a history request', bottom);
  bottom!.click();
  await wait(100);
  resolvePage!(result(80, 20, null));
  await wait(700);
  check(
    'return-to-bottom supersedes the pending history anchor',
    Math.abs(viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight) <= 2,
  );

  seed(40, 'minimap-first', true);
  await wait(500);
  const minimapStart = reads;
  check('minimap navigation starts away from the preload region', viewport.scrollTop > 160);
  document
    .querySelector<HTMLButtonElement>('[data-chat-minimap] button[data-minimap-position]')!
    .click();
  await wait(1000);
  check(
    'selecting the earliest minimap question automatically loads history',
    reads === minimapStart + 1,
  );
  await wait(200);
  check('minimap scroll completion does not overlap page requests', reads === minimapStart + 1);
  const minimapAnchor = visibleAnchor();
  resolvePage!(result(80, 20, null));
  await wait(500);
  const minimapRow = viewport.querySelector<HTMLElement>(`[data-chat-row="${minimapAnchor.id}"]`);
  check(
    'minimap selection remains anchored after loading history',
    minimapRow &&
      Math.abs(
        minimapRow.getBoundingClientRect().top -
          viewport.getBoundingClientRect().top -
          minimapAnchor.offset,
      ) <= 2,
  );

  document.querySelector('#report')!.textContent = JSON.stringify(
    { passed: checks.length, checks },
    null,
    2,
  );
}
void run().catch((error) => {
  document.querySelector('#report')!.textContent = JSON.stringify(
    { error: String(error), checks },
    null,
    2,
  );
  console.error(error);
});
