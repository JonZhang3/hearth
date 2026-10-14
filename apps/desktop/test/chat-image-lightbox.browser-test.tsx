import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { ChatImagePreview } from '../src/renderer/features/chat/chat-composer';
import { ThreadIdSchema, type ChatImage } from '@hearth/contracts';
import { initializeI18n } from '../src/renderer/i18n';

const wait = (ms = 100) => new Promise((resolve) => setTimeout(resolve, ms));
const checks: string[] = [];
function check(name: string, ok: boolean) {
  if (!ok) throw new Error(name);
  checks.push(name);
}
const lightbox = () => document.querySelector<HTMLElement>('[data-chat-image-lightbox]')!;
const image = () => lightbox().querySelector('img')!;
const button = (label: string) =>
  lightbox().querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
const stage = () => lightbox().querySelector<HTMLElement>('[data-image-stage]')!;

async function run() {
  await initializeI18n(['en']);
  const fixtures = [
    { name: 'landscape.png', width: 2400, height: 1200 },
    { name: 'portrait.png', width: 240, height: 2400 },
    { name: 'small.png', width: 80, height: 40 },
  ].map((item) => {
    const canvas = document.createElement('canvas');
    canvas.width = item.width;
    canvas.height = item.height;
    const ctx = canvas.getContext('2d')!;
    ctx.fillStyle = '#eee9de';
    ctx.fillRect(0, 0, item.width, item.height);
    ctx.fillStyle = '#24394d';
    ctx.fillRect(item.width * 0.15, item.height * 0.15, item.width * 0.7, item.height * 0.7);
    return { ...item, data: canvas.toDataURL('image/png').split(',')[1]! };
  });
  let resolveUserMessageImage!: (value: {
    action: 'image.read';
    image: { mimeType: 'image/png'; data: string };
  }) => void;
  const userMessageImage = new Promise<{
    action: 'image.read';
    image: { mimeType: 'image/png'; data: string };
  }>((resolve) => {
    resolveUserMessageImage = resolve;
  });
  window.hearth = {
    chat: {
      action: async (_threadId: string, action: { id: string }) =>
        action.id === '1'
          ? userMessageImage
          : {
              action: 'image.read',
              image: { mimeType: 'image/png', data: fixtures[Number(action.id)]!.data },
            },
    },
  } as unknown as typeof window.hearth;
  const host = document.createElement('main');
  document.body.append(host);
  createRoot(host).render(
    <div style={{ padding: 24, display: 'flex', gap: 24 }}>
      {fixtures.map((item, i) => (
        <ChatImagePreview
          key={item.name}
          threadId={ThreadIdSchema.parse('image-fixture')}
          variant={i === 1 ? 'user-message' : i === 2 ? 'message' : 'composer'}
          image={
            { id: String(i), name: item.name, mimeType: 'image/png', sizeBytes: 100 } as ChatImage
          }
        />
      ))}
    </div>,
  );
  await wait();
  let triggers = [...host.querySelectorAll<HTMLButtonElement>(':scope button')];
  const loadingUserMessageBounds = triggers[1]!.getBoundingClientRect();
  check(
    'user message image reserves a square before loading',
    loadingUserMessageBounds.width === 48 && loadingUserMessageBounds.height === 48,
  );
  resolveUserMessageImage({
    action: 'image.read',
    image: { mimeType: 'image/png', data: fixtures[1]!.data },
  });
  await wait(400);
  triggers = [...host.querySelectorAll<HTMLButtonElement>(':scope button')];
  const loadedUserMessageBounds = triggers[1]!.getBoundingClientRect();
  const userMessagePreview = triggers[1]!.querySelector('img')!;
  check(
    'user message image keeps the reserved square after loading',
    loadedUserMessageBounds.width === loadingUserMessageBounds.width &&
      loadedUserMessageBounds.height === loadingUserMessageBounds.height,
  );
  check(
    'user message image fills its square',
    getComputedStyle(userMessagePreview).objectFit === 'cover' &&
      userMessagePreview.getBoundingClientRect().width === triggers[1]!.clientWidth &&
      userMessagePreview.getBoundingClientRect().height === triggers[1]!.clientHeight,
  );
  check(
    'other image preview variants keep their existing geometry',
    triggers[0]!.getBoundingClientRect().height === 64 &&
      triggers[2]!.querySelector('img')!.getBoundingClientRect().width === fixtures[2]!.width &&
      triggers[2]!.querySelector('img')!.getBoundingClientRect().height === fixtures[2]!.height &&
      getComputedStyle(triggers[2]!.querySelector('img')!).objectFit === 'contain',
  );
  const open = async (index: number) => {
    triggers[index]!.focus();
    triggers[index]!.click();
    await wait(250);
    check('preview opens', !!lightbox());
  };
  await open(0);
  const viewport = lightbox().getBoundingClientRect();
  check(
    'full window surface',
    viewport.width === window.innerWidth && viewport.height === window.innerHeight,
  );
  check(
    'hidden accessible name',
    lightbox().querySelector('[data-slot="dialog-title"]')!.classList.contains('sr-only'),
  );
  check('only five image controls', lightbox().querySelectorAll('button').length === 5);
  check(
    'initial image fits stage',
    image().getBoundingClientRect().width > 0 &&
      image().getBoundingClientRect().width <= stage().clientWidth &&
      image().getBoundingClientRect().height <= stage().clientHeight,
  );
  image().click();
  await wait();
  check('image click stays open', !!lightbox());
  button('Zoom in').click();
  await wait();
  check('zoom button updates percentage', button('Reset zoom').textContent === '125%');
  const before = image().getBoundingClientRect().width;
  const wheel = new WheelEvent('wheel', {
    ctrlKey: true,
    deltaY: -30,
    clientX: window.innerWidth / 2 + 60,
    clientY: window.innerHeight / 2,
    bubbles: true,
    cancelable: true,
  });
  stage().dispatchEvent(wheel);
  await wait();
  check('pinch consumes browser zoom', wheel.defaultPrevented);
  check('pinch enlarges image', image().getBoundingClientRect().width > before);
  button('Reset zoom').click();
  await wait();
  check('reset restores zoom', button('Reset zoom').textContent === '100%');
  for (let i = 0; i < 20; i++) {
    button('Zoom in').click();
    await wait(5);
  }
  check(
    'zoom upper limit',
    button('Reset zoom').textContent === '800%' && button('Zoom in').disabled,
  );
  console.log('CHAT_IMAGE:DRAG');
  await wait(700);
  check('drag cannot dismiss', !!lightbox());
  check('drag pans image', !image().style.transform.includes('translate(0px, 0px)'));
  console.log('CHAT_IMAGE:RESIZE');
  await wait(700);
  check('stage follows window resize', stage().clientWidth === window.innerWidth - 96);
  button('Reset zoom').click();
  await wait();
  check('reset centers image', image().style.transform.includes('translate(0px, 0px)'));
  button('Download image').click();
  await wait(300);
  check('download stays open', !!lightbox());
  button('Close').click();
  await wait();
  check('close button dismisses', !lightbox());
  check('focus returns to thumbnail', document.activeElement === triggers[0]);
  await open(0);
  check('reopen resets zoom', button('Reset zoom').textContent === '100%');
  stage().click();
  await wait();
  check('backdrop dismisses', !lightbox());
  await open(1);
  check('portrait fits', image().getBoundingClientRect().height <= stage().clientHeight);
  const portraitHeight = image().getBoundingClientRect().height;
  const stageBounds = stage().getBoundingClientRect();
  for (let frame = 0; frame < 60; frame++) {
    const pinch = new WheelEvent('wheel', {
      ctrlKey: true,
      deltaY: -Math.log(0.43) / 0.01 / 60,
      clientX: stageBounds.right - 40,
      clientY: stageBounds.top + 40,
      bubbles: true,
      cancelable: true,
    });
    stage().dispatchEvent(pinch);
    check(`continuous pinch ${frame} prevents page zoom`, pinch.defaultPrevented);
    await new Promise(requestAnimationFrame);
  }
  await wait();
  const shrunk = image().getBoundingClientRect();
  check('continuous pinch reaches 43 percent', button('Reset zoom').textContent === '43%');
  check(
    'continuous pinch scales portrait geometry',
    Math.abs(shrunk.height / portraitHeight - 0.43) < 0.001,
  );
  check(
    'small portrait remains centered',
    Math.abs((shrunk.left + shrunk.right) / 2 - (stageBounds.left + stageBounds.right) / 2) < 1,
  );
  check('pinch keeps a single image', lightbox().querySelectorAll('img').length === 1);
  console.log('CHAT_IMAGE:PINCH_SCREENSHOT');
  await wait(700);
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  await wait();
  check('Escape dismisses message image', !lightbox());
  await open(2);
  check('small images keep original size', image().getBoundingClientRect().width === 80);
  for (let i = 0; i < 12; i++) {
    button('Zoom out').click();
    await wait(5);
  }
  check(
    'zoom lower limit',
    button('Reset zoom').textContent === '25%' && button('Zoom out').disabled,
  );
  button('Close').click();
  await wait();
  await open(0);
  console.log(`CHAT_IMAGE:PASS ${checks.length} checks`);
}
void run().catch((error) => console.log(`CHAT_IMAGE:FAIL ${error.stack ?? error}`));
