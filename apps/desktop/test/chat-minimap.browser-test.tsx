import '../src/renderer/index.css';
import { ChatMessageSchema, ThreadIdSchema } from '@hearth/contracts';
import { mountResponseFixture } from './chat-response.browser-test';
import { useAppStore } from '../src/renderer/store/app-store';

const threadId = ThreadIdSchema.parse('fixture-chat');
const at = '2026-10-06T00:00:00.000Z';
const wait = (ms = 300) => new Promise((resolve) => setTimeout(resolve, ms));
const checks: string[] = [];
const report = document.querySelector<HTMLOutputElement>('#report')!;
function check(name: string, condition: boolean) {
  if (!condition) throw new Error(name);
  checks.push(name);
}
function messages(count = 80, offset = 0) {
  return Array.from({ length: count }, (_, index) =>
    ChatMessageSchema.parse({
      id: `minimap-${offset + index}`,
      threadId,
      role: index % 2 === 0 ? 'user' : 'assistant',
      ordinal: Math.max(0, offset + index),
      stream: 'assistant',
      content:
        index % 2 === 0
          ? `Question ${offset + index}\n${'Preview text '.repeat(40)}`
          : `Reply ${offset + index}\n\n${'Response paragraph.\n\n'.repeat(index % 6 === 1 ? 18 : 4)}`,
      status: 'done',
      createdAt: at,
      updatedAt: at,
    }),
  );
}
function setMessages(next: ReturnType<typeof messages>) {
  const current = useAppStore.getState().chatThreads[threadId]!;
  useAppStore.setState({
    chatThreads: {
      [threadId]: {
        ...current,
        status: 'idle',
        snapshot: {
          ...current.snapshot!,
          messages: next,
          activities: [],
          pendingInteractions: [],
          thread: { ...current.snapshot!.thread, status: 'idle', activeTurnId: null },
        },
      },
    },
  });
}
function button(label: string, action: () => void) {
  const control = document.createElement('button');
  control.textContent = label;
  control.onclick = action;
  document.querySelector('#controls')!.append(control);
}
async function run() {
  await mountResponseFixture();
  const host = document.body.lastElementChild as HTMLElement;
  host.style.height = '0';
  host.style.flex = '1';
  let history = messages();
  setMessages(history);
  await wait(700);
  const viewport = document.querySelector<HTMLElement>('[data-chat-viewport]')!;
  const rail = document.querySelector<HTMLElement>('[data-chat-minimap]')!;
  check(
    'overview is visible for overflowing content',
    getComputedStyle(rail).visibility === 'visible',
  );
  check(
    'oldest loaded question survives the previous 64-row limit',
    !!rail.querySelector('[aria-label="已加载提问 1"]') ||
      !!rail.querySelector('[aria-label$="个已加载提问"]'),
  );
  const track = rail.querySelector<HTMLElement>('[role="scrollbar"]')!;
  track.focus();
  track.dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true }));
  await wait(1000);
  check(`Home reaches the start (${viewport.scrollTop})`, viewport.scrollTop <= 1);
  track.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', bubbles: true }));
  await wait();
  check(
    'End reaches the end',
    Math.abs(viewport.scrollTop - (viewport.scrollHeight - viewport.clientHeight)) <= 2,
  );
  check('accessible scroll value tracks the end', track.getAttribute('aria-valuenow') === '100');
  const thumb = rail.querySelector<HTMLElement>('.will-change-transform')!;
  check('thumb has an absolute minimum size', thumb.getBoundingClientRect().height >= 24);
  const railScroll = rail.querySelector<HTMLElement>('[data-minimap-scroll]')!;
  const oldHeight = railScroll.clientHeight;
  host.style.maxHeight = '480px';
  await wait();
  check(
    `track responds to container resize (${oldHeight} -> ${railScroll.clientHeight})`,
    railScroll.clientHeight < oldHeight,
  );
  host.style.maxHeight = '';
  await wait();
  const chat = viewport.closest<HTMLElement>('[data-chat-thread]')!;
  const previousStyle = chat.getAttribute('style');
  const previousThumbPosition = thumb.style.transform;
  chat.style.width = '639px';
  chat.style.flex = 'none';
  chat.style.height = '100%';
  await wait();
  check('narrow Chat hides the overview', getComputedStyle(rail).display === 'none');
  check(
    'hidden overview retains its thumb position',
    thumb.style.transform === previousThumbPosition,
  );
  chat.style.width = '640px';
  await wait();
  check(
    'restored overview retains its scroll mapping',
    getComputedStyle(rail).display === 'block' &&
      thumb.style.transform === previousThumbPosition &&
      track.getAttribute('aria-valuenow') === '100',
  );
  if (previousStyle === null) chat.removeAttribute('style');
  else chat.setAttribute('style', previousStyle);
  await wait();
  const controls = document.createElement('div');
  controls.id = 'controls';
  document.body.insertBefore(controls, host);
  button('Append streaming content', () => {
    const last = history.at(-1)!;
    history = [
      ...history.slice(0, -1),
      { ...last, content: last.content + '\n\nStreamed paragraph.\n\n'.repeat(30) },
    ];
    setMessages(history);
  });
  button('Prepend history', () => {
    history = [
      ...messages(20, -20).map((value, index) => ({ ...value, ordinal: index })),
      ...history.map((value, index) => ({ ...value, ordinal: index + 20 })),
    ];
    setMessages(history);
  });
  button('Sparse long reply', () => {
    history = messages(3).map((value, index) =>
      index === 1 ? { ...value, content: 'A long Provider reply.\n\n'.repeat(100) } : value,
    );
    setMessages(history);
  });
  button('Add question', () => {
    const offset = history.length;
    history = [...history, ...messages(2, offset)];
    setMessages(history);
  });
  button('Short conversation', () => setMessages(messages(1)));
  button('Dense questions', () => {
    history = messages(200).map((value) => ({
      ...value,
      role: 'user' as const,
      content: value.id,
    }));
    setMessages(history);
  });
  button('Grow Composer', () =>
    useAppStore.getState().setChatDraft(threadId, 'Composer line\n'.repeat(8)),
  );
  button('Toggle theme', () => document.documentElement.classList.toggle('dark'));
  const dense = messages(200).map((value) => ({
    ...value,
    role: 'user' as const,
    content: value.id,
  }));
  setMessages(dense);
  await wait();
  const markers = [...rail.querySelectorAll<HTMLElement>('[data-minimap-position]')];
  check('dense history retains one target per question', markers.length === dense.length);
  check('dense rail scrolls independently', railScroll.scrollHeight > railScroll.clientHeight);
  check(
    'node spacing stays fixed in dense history',
    markers
      .slice(1)
      .every(
        (marker, index) =>
          Math.abs(
            Number(marker.dataset.minimapPosition) -
              Number(markers[index]!.dataset.minimapPosition) -
              10,
          ) < 0.01,
      ),
  );
  setMessages(history);
  await wait();
  report.textContent = `PASS ${checks.length}\n${checks.join('\n')}`;
}
void run().catch((error) => {
  report.textContent = `FAIL ${error.stack ?? error}`;
  console.error(error);
});
