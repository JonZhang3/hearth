import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { Toaster, toast } from '@hearth/ui/components/toast';
import { registerHostWindow } from '@hearth/ui/lib/host-environment';
import '../src/renderer/index.css';

const root = createRoot(document.getElementById('root')!);
const wait = (ms = 300) => new Promise((resolve) => setTimeout(resolve, ms));
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
const card = (id: string, host = document) =>
  host.querySelector<HTMLElement>(`[data-toast-id="${id}"]`)!;

function focusControl(element: HTMLElement) {
  const previous = element.ownerDocument.activeElement;
  element.focus();
  // Hidden Chromium documents set activeElement without emitting native focus events.
  if (!element.ownerDocument.hasFocus()) {
    if (previous !== element)
      previous?.dispatchEvent(
        new FocusEvent('focusout', { bubbles: true, relatedTarget: element }),
      );
    element.dispatchEvent(new FocusEvent('focusin', { bubbles: true, relatedTarget: previous }));
  }
}

function enterNotifications(element: HTMLElement) {
  const event = new KeyboardEvent('keydown', {
    code: 'KeyT',
    key: 't',
    altKey: true,
    bubbles: true,
    cancelable: true,
  });
  element.dispatchEvent(event);
  return event.defaultPrevented;
}

function luminance(color: string) {
  const canvas = document.createElement('canvas');
  const context = canvas.getContext('2d')!;
  context.fillStyle = color;
  context.fillRect(0, 0, 1, 1);
  const rgb = [...context.getImageData(0, 0, 1, 1).data].slice(0, 3).map((value) => {
    const channel = value / 255;
    return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
  });
  return rgb[0]! * 0.2126 + rgb[1]! * 0.7152 + rgb[2]! * 0.0722;
}

async function run() {
  flushSync(() => root.render(<Toaster label="通知" closeLabel="关闭通知" />));
  const editor = document.createElement('textarea');
  document.body.append(editor);
  focusControl(editor);
  toast.info('计时应恢复', { id: 'remaining', duration: 600 });
  toast.success('先关闭这一条', { id: 'closing', duration: Infinity });
  await wait(50);
  assert(enterNotifications(editor), 'Alt+T is handled before the editor consumes it');
  await wait(100);
  assert(
    card('closing').contains(document.activeElement),
    'Alt+T focuses the current notification',
  );
  document.activeElement!.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }),
  );
  await wait();
  assert(
    card('remaining').contains(document.activeElement),
    'Focus transfers after the exiting DOM node is removed',
  );
  focusControl(editor);
  await wait(850);
  assert(!card('remaining'), 'Leaving the recovered focus resumes dismissal');
  toast.success('最后一条', { id: 'last', duration: Infinity });
  await wait(50);
  enterNotifications(editor);
  await wait(50);
  document.activeElement!.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }),
  );
  await wait();
  assert(
    document.activeElement === editor,
    'Dismissing the final card restores the previous editor focus',
  );
  assert(!enterNotifications(editor), 'Alt+T is not swallowed when no notifications exist');

  flushSync(() => {
    toast.error('排队错误', { id: 'announce-queued', duration: Infinity });
    toast.error('折叠错误', { id: 'announce-collapsed', duration: Infinity });
    toast.info('折叠信息', { id: 'announce-info', duration: Infinity });
    toast.success('最新成功', { id: 'announce-front', duration: Infinity });
  });
  await wait();
  assert(
    !card('announce-queued') && card('announce-collapsed').inert,
    'Announcement scenario includes queued and inert cards',
  );
  for (const id of ['announce-queued', 'announce-collapsed', 'announce-info', 'announce-front']) {
    const announcement = document.querySelector<HTMLElement>(`[data-toast-announcement="${id}"]`)!;
    assert(
      announcement && !announcement.closest('[inert]'),
      'Every notification has live content outside inert cards',
    );
    assert(
      getComputedStyle(announcement).visibility === 'visible',
      'Live content remains in the accessibility tree',
    );
  }
  assert(
    document
      .querySelector('[data-toast-announcement="announce-collapsed"]')!
      .closest('[aria-live="assertive"]'),
    'Errors use the assertive announcer',
  );
  assert(
    document
      .querySelector('[data-toast-announcement="announce-info"]')!
      .closest('[aria-live="polite"]'),
    'Information uses the polite announcer',
  );
  assert(
    !document.querySelector('[data-toast] [role="status"], [data-toast] [role="alert"]'),
    'Visual cards do not duplicate live announcements when expanded',
  );
  toast.error('错误已更新', { id: 'announce-queued', description: '新的详情', duration: Infinity });
  await wait();
  assert(
    document.querySelectorAll('[data-toast-announcement="announce-queued"]').length === 1 &&
      document
        .querySelector('[data-toast-announcement="announce-queued"]')!
        .textContent?.includes('新的详情'),
    'Same-ID updates replace their live announcement',
  );
  toast.dismiss();
  await wait();

  let actions = 0;
  toast.error('保存失败', {
    id: 'action',
    description: '连接已断开，请重试。',
    action: {
      label: '重试',
      onClick: () => {
        actions++;
      },
    },
    duration: Infinity,
  });
  await wait();
  assert(card('action').textContent?.includes('连接已断开'), 'Descriptions are preserved');
  const action = [...card('action').querySelectorAll('button')].find(
    (button) => button.textContent === '重试',
  )!;
  action.click();
  await wait();
  assert(actions === 1 && !card('action'), 'Action runs once and dismisses its notification');

  toast.info('短暂通知', { id: 'hover', duration: 500 });
  await wait(50);
  card('hover').dispatchEvent(
    new PointerEvent('pointerover', { bubbles: true, pointerType: 'mouse' }),
  );
  await wait(600);
  assert(card('hover'), 'Hover pauses dismissal');
  card('hover').dispatchEvent(
    new PointerEvent('pointerout', {
      bubbles: true,
      pointerType: 'mouse',
      relatedTarget: document.body,
    }),
  );
  await wait(650);
  assert(!card('hover'), 'Leaving resumes the remaining lifetime');

  toast.success('已保存', { id: 'update', duration: 4000 });
  await wait();
  const updateCard = card('update');
  const updateWidth = updateCard.offsetWidth;
  const updateClose = updateCard.querySelector<HTMLButtonElement>('button')!;
  if (window.matchMedia('(hover: hover) and (pointer: fine)').matches) {
    assert(
      getComputedStyle(updateClose).opacity === '0',
      'Transient success keeps its close control quiet',
    );
  }
  focusControl(updateClose);
  await wait();
  assert(getComputedStyle(updateClose).opacity === '1', 'Keyboard focus reveals the close control');
  assert(card('update').offsetWidth === updateWidth, 'Revealing close does not resize the card');
  flushSync(() => toast.error('旧错误', { id: 'update', duration: Infinity }));
  await wait(20);
  flushSync(() => toast.success('最新结果', { id: 'update', duration: Infinity }));
  await wait();
  assert(
    card('update') === updateCard && document.activeElement === updateClose,
    'Rapid updates preserve the card, close target and keyboard focus',
  );
  assert(
    card('update').textContent?.includes('最新结果') &&
      !card('update').textContent?.includes('旧错误'),
    'Rapid updates settle on the latest content',
  );
  focusControl(editor);
  await wait();
  assert(
    getComputedStyle(updateClose).opacity === '1',
    'Persistent success always exposes dismissal',
  );
  toast.error('无法保存', {
    id: 'update',
    description: '/workspace/' + 'long-path/'.repeat(30),
    duration: Infinity,
  });
  await wait();
  assert(document.querySelectorAll('[data-toast]').length === 1, 'Same ID updates in place');
  assert(card('update').dataset.type === 'error', 'Updating changes semantic status');
  for (const dark of [false, true]) {
    document.documentElement.classList.toggle('dark', dark);
    for (const size of [11, 16]) {
      document.documentElement.style.setProperty('--ui-font-size', `${size}px`);
      for (const type of ['success', 'error', 'warning', 'info'] as const) {
        toast[type]('状态通知：' + '这是一条很长的中文消息'.repeat(8), {
          id: 'update',
          description: '/workspace/' + 'long-path/'.repeat(30),
          action: { label: '重试', onClick: () => {} },
          duration: Infinity,
        });
        await wait();
        const element = card('update');
        const title = element.querySelector<HTMLElement>('[data-toast-title]')!;
        assert(
          parseFloat(getComputedStyle(title).fontSize) === size,
          'Title follows UI font preference',
        );
        assert(
          element.getBoundingClientRect().right <= innerWidth - 15,
          'Long content stays in viewport',
        );
        assert(
          element.scrollWidth <= element.clientWidth + 1,
          `Long paths wrap without horizontal overflow: ${element.scrollWidth}/${element.clientWidth}`,
        );
        const foreground = luminance(getComputedStyle(title).color);
        const background = luminance(getComputedStyle(element).backgroundColor);
        const contrast =
          (Math.max(foreground, background) + 0.05) / (Math.min(foreground, background) + 0.05);
        assert(
          contrast >= 4.5,
          `${type} contrast is readable in ${dark ? 'dark' : 'light'} theme: ${contrast.toFixed(2)}`,
        );
        for (const [selector, minimum] of [
          ['.hearth-toast-description', 4.5],
          ['.hearth-toast-icon', 3],
          ['.hearth-toast-close', 3],
        ] as const) {
          const color = luminance(getComputedStyle(element.querySelector(selector)!).color);
          const ratio = (Math.max(color, background) + 0.05) / (Math.min(color, background) + 0.05);
          assert(
            ratio >= minimum,
            `${type} ${selector} remains readable on its inverted surface: ${ratio.toFixed(2)}`,
          );
        }
      }
    }
  }

  toast.dismiss();
  toast.info('第一条', { id: 'one', duration: Infinity });
  toast.warning('第二条', { id: 'two', duration: Infinity });
  toast.error('第三条', { id: 'three', duration: Infinity });
  toast.success('第四条', { id: 'four', duration: Infinity });
  await wait();
  assert(
    document.querySelectorAll('[data-toast]').length === 3 && !card('one'),
    'Only three notifications are displayed',
  );
  focusControl(card('four').querySelector<HTMLButtonElement>('button')!);
  await wait();
  const rectangles = ['four', 'three', 'two'].map((id) => card(id).getBoundingClientRect());
  assert(
    rectangles[1]!.top >= rectangles[0]!.bottom && rectangles[2]!.top >= rectangles[1]!.bottom,
    'Keyboard focus expands the stack without overlap',
  );
  card('four')
    .querySelector('button')!
    .dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  await wait();
  assert(
    !card('four') && card('one'),
    'Escape dismisses focused notification and reveals queued notification',
  );
  document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  await wait();
  assert(card('three'), 'Escape outside notifications leaves them alone');

  const iframe = document.createElement('iframe');
  iframe.style.cssText = 'width:320px;height:500px;border:0';
  document.body.append(iframe);
  const other = iframe.contentWindow!;
  const matchMedia = other.matchMedia.bind(other);
  other.matchMedia = (query) => {
    const media = matchMedia(query);
    if (query === '(prefers-reduced-motion: reduce)')
      Object.defineProperty(media, 'matches', { value: true });
    return media;
  };
  for (const style of document.querySelectorAll('style, link[rel="stylesheet"]'))
    other.document.head.append(style.cloneNode(true));
  const unregister = registerHostWindow(other);
  other.dispatchEvent(new Event('focus'));
  await wait();
  assert(
    !document.querySelector('[data-hearth-toaster]') && card('three', other.document),
    'Portal moves to the active document with messages intact',
  );
  assert(
    card('three', other.document).getBoundingClientRect().right <= 305,
    'Narrow host constrains notification width',
  );
  const otherEditor = other.document.createElement('textarea');
  other.document.body.append(otherEditor);
  focusControl(otherEditor);
  assert(
    !enterNotifications(editor),
    'The previous document no longer handles the notification shortcut',
  );
  assert(enterNotifications(otherEditor), 'The presenting document handles Alt+T');
  await wait();
  assert(
    card('three', other.document).contains(other.document.activeElement),
    'The shortcut focuses notifications in the destination document',
  );
  card('three', other.document).querySelector<HTMLButtonElement>('button')!.click();
  await wait();
  assert(!card('three', other.document), 'Dismiss remains functional in the destination document');
  flushSync(() => toast.success('减少动态效果', { id: 'reduced', duration: Infinity }));
  await wait(32);
  const transform = new DOMMatrix(
    other.getComputedStyle(card('reduced', other.document)).transform,
  );
  assert(
    transform.m22 === 1 && transform.m42 === 0,
    'Reduced motion in the destination document removes entrance translation and scale',
  );
  for (const id of ['long-one', 'long-two', 'long-three'])
    toast.error('详细错误', {
      id,
      description: '很长的错误详情。\n'.repeat(100),
      duration: Infinity,
    });
  await wait();
  focusControl(card('long-three', other.document).querySelector<HTMLButtonElement>('button')!);
  await wait();
  const last = card('long-one', other.document);
  assert(
    last.getBoundingClientRect().bottom <= 500,
    'Expanded long notifications fit a short host',
  );
  const message = last.querySelector<HTMLElement>('[data-toast-message]')!;
  assert(
    message.scrollHeight > message.clientHeight,
    'Full error details remain available by scrolling',
  );
  assert(
    last.querySelector('button')!.getBoundingClientRect().bottom <= 500,
    'Close controls remain reachable beside long details',
  );
  unregister();
  iframe.remove();
  window.dispatchEvent(new Event('focus'));
  await wait();
  assert(
    document.querySelector('[data-hearth-toaster]'),
    'Closing a host restores the primary document',
  );

  const header = document.createElement('div');
  header.className = 'windows-header';
  document.body.append(header);
  await wait();
  assert(
    document.querySelector('[data-hearth-toaster]')!.getBoundingClientRect().top === 48,
    'Windows titlebar safe area is respected',
  );
  header.remove();

  // Leave a stable, expanded showcase for the hidden launcher's optional screenshot.
  toast.dismiss();
  document.documentElement.classList.remove('dark');
  document.documentElement.style.setProperty('--ui-font-size', '14px');
  toast.warning('部分文件未上传', {
    description: '2 个文件超过大小限制，其余文件已上传。',
    duration: Infinity,
  });
  toast.error('连接已断开', {
    description: '请检查网络连接后重试。',
    action: { label: '重试', onClick: () => {} },
    duration: Infinity,
  });
  toast.success('更改已保存', { duration: Infinity });
  await wait();
  focusControl(document.querySelector<HTMLButtonElement>('[data-toast] button')!);
  await wait();
  console.log(
    'TOAST:PASS state, actions, exit focus recovery, host keyboard shortcuts, live announcements, themes, typography, stacking and safe area',
  );
}

run().catch((error) => console.error('TOAST:FAIL', error.stack ?? String(error)));
