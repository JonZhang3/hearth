import type { BrowserWindow, Rectangle } from 'electron';
import { EASE_STANDARD_CSS, MOTION_MS } from '@hearth/ui/lib/ease';

const [x1, y1, x2, y2] = EASE_STANDARD_CSS.match(/[\d.]+/g)!.map(Number);
const curve = (t: number, a: number, b: number) =>
  3 * (1 - t) ** 2 * t * a + 3 * (1 - t) * t ** 2 * b + t ** 3;
function ease(progress: number) {
  let low = 0;
  let high = 1;
  for (let iteration = 0; iteration < 12; iteration++) {
    const t = (low + high) / 2;
    if (curve(t, x1, x2) < progress) low = t;
    else high = t;
  }
  return curve((low + high) / 2, y1, y2);
}

/** A bounded fallback for platforms where Electron cannot animate window bounds. */
export function animateWindowBounds(
  window: BrowserWindow,
  target: Rectangle,
  finished: () => void,
): () => void {
  const from = window.getBounds();
  const started = Date.now();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;
  let applying = false;
  let last = from;
  const stop = () => {
    if (stopped) return;
    stopped = true;
    clearTimeout(timer);
    window.removeListener('will-move', stop);
    window.removeListener('will-resize', stop);
    window.removeListener('resize', externalChange);
    window.removeListener('move', externalChange);
    window.removeListener('closed', stop);
    window.removeListener('minimize', stop);
    finished();
  };
  const externalChange = () => {
    if (applying || window.isDestroyed()) return;
    const actual = window.getBounds();
    if (
      Object.keys(last).some(
        (key) => actual[key as keyof Rectangle] !== last[key as keyof Rectangle],
      )
    )
      stop();
  };
  const tick = () => {
    if (stopped) return;
    if (window.isDestroyed() || window.isFullScreen() || window.isMaximized()) return stop();
    const progress = Math.min(1, (Date.now() - started) / MOTION_MS.slow);
    const amount = ease(progress);
    const frame = Object.fromEntries(
      Object.entries(target).map(([key, value]) => [
        key,
        progress === 1
          ? value
          : Math.round(
              from[key as keyof Rectangle] + (value - from[key as keyof Rectangle]) * amount,
            ),
      ]),
    ) as unknown as Rectangle;
    applying = true;
    try {
      window.setBounds(frame);
      last = window.getBounds();
    } catch (error) {
      stop();
      console.warn('Could not animate detached window bounds.', error);
      return;
    } finally {
      applying = false;
    }
    if (progress === 1) stop();
    else timer = setTimeout(tick, 16);
  };
  window.on('will-move', stop);
  window.on('will-resize', stop);
  window.on('resize', externalChange);
  window.on('move', externalChange);
  window.on('closed', stop);
  window.on('minimize', stop);
  timer = setTimeout(tick, 16);
  return stop;
}
