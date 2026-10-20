import { observeWindowsHeader } from './window-header-windows';
import { app, type BrowserWindow } from 'electron';
import { createRequire } from 'node:module';
import { join } from 'node:path';

/** Observes native double-clicks without replacing platform dragging. */
export function observeWindowHeader(
  window: BrowserWindow,
  accept: (x: number, y: number) => boolean,
): () => void {
  if (process.platform === 'win32') return observeWindowsHeader(window, accept);
  if (process.platform !== 'darwin') return () => {};
  const file = app.isPackaged
    ? join(process.resourcesPath, 'window-header.node')
    : join(app.getAppPath(), '.native', 'window-header.node');
  const binding = createRequire(__filename)(file) as {
    observe(handle: Buffer, callback: typeof accept): () => void;
  };
  return binding.observe(window.getNativeWindowHandle(), accept);
}
