import type { BrowserWindow } from 'electron';

/** Windows maximize() shows even a show:false window, so defer it until its first frame. */
export function showMainWindowWhenReady(
  window: BrowserWindow,
  maximized: boolean,
  platform = process.platform,
): void {
  if (platform !== 'win32' && maximized) window.maximize();
  window.once('ready-to-show', () => {
    if (window.isDestroyed()) return;
    if (platform === 'win32' && maximized) {
      window.maximize(); // Also shows the window; do not issue a second native Show.
    } else {
      window.show();
    }
  });
}
