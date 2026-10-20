import { screen, type BrowserWindow } from 'electron';

/** Observe native caption double-clicks; normal caption dragging remains owned by Windows. */
export function observeWindowsHeader(
  window: BrowserWindow,
  accept: (x: number, y: number) => boolean,
): () => void {
  const WM_NCLBUTTONDBLCLK = 0x00a3;
  const HTCAPTION = 2;
  // Detached windows are non-maximizable on Windows, so DefWindowProc cannot also
  // maximize after this notification. hookWindowMessage cannot cancel that default.
  window.hookWindowMessage(WM_NCLBUTTONDBLCLK, (wParam, lParam) => {
    if (wParam.readUInt32LE(0) !== HTCAPTION) return;
    const point = screen.screenToDipPoint({
      x: lParam.readInt16LE(0),
      y: lParam.readInt16LE(2),
    });
    const content = window.getContentBounds();
    const zoom = window.webContents.getZoomFactor();
    accept((point.x - content.x) / zoom, (point.y - content.y) / zoom);
  });
  return () => {
    if (!window.isDestroyed()) window.unhookWindowMessage(WM_NCLBUTTONDBLCLK);
  };
}
