import type { NativeImage, WebContents } from 'electron';
import { setTimeout as delay } from 'node:timers/promises';

/** Waits for matching Chromium pixels; false means the request was superseded or its guest closed. */
export async function waitForBrowserFrame(
  guest: Pick<WebContents, 'capturePage' | 'isDestroyed'>,
  size: { width: number; height: number },
  isCurrent: () => boolean,
): Promise<boolean> {
  const deadline = Date.now() + 2_000;
  while (Date.now() < deadline) {
    if (guest.isDestroyed() || !isCurrent()) return false;
    let image: NativeImage;
    try {
      image = await guest.capturePage(undefined, { stayHidden: true, stayAwake: true });
    } catch (error) {
      if (guest.isDestroyed() || !isCurrent()) return false;
      throw error;
    }
    if (guest.isDestroyed() || !isCurrent()) return false;
    const frame = image.getSize();
    if (Math.abs(frame.width - size.width) <= 1 && Math.abs(frame.height - size.height) <= 1)
      return true;
    // Poll only while Chromium still presents the old viewport; this delay does not signal readiness.
    await delay(16);
  }
  if (guest.isDestroyed() || !isCurrent()) return false;
  throw new Error('Browser frame did not reach the restored viewport size.');
}
