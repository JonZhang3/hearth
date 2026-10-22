import type { BrowserWindow, BrowserWindowConstructorOptions } from 'electron';
import { WINDOWS_HEADER_HEIGHT, type WindowsHeaderAppearance } from '../window-chrome';

let appearance: WindowsHeaderAppearance = { color: '#202020', symbolColor: '#eeeeee' };
type AppliedOverlay = WindowsHeaderAppearance & { height: number };
const windows = new Map<BrowserWindow, AppliedOverlay>();

export function windowsChromeOptions(
  platform = process.platform,
  startup = false,
): BrowserWindowConstructorOptions {
  return platform === 'win32'
    ? {
        titleBarStyle: 'hidden',
        titleBarOverlay: {
          ...appearance,
          ...(startup ? { color: '#00000000' } : {}),
          height: WINDOWS_HEADER_HEIGHT,
        },
      }
    : {};
}

export function rememberWindowsHeaderAppearance(value: WindowsHeaderAppearance): void {
  appearance = { ...value };
  for (const [window, applied] of windows) {
    if (window.isDestroyed()) continue;
    const next = {
      ...appearance,
      height: Math.round(WINDOWS_HEADER_HEIGHT * window.webContents.getZoomFactor()),
    };
    const update: Partial<AppliedOverlay> = {};
    if (next.color !== applied.color) update.color = next.color;
    if (next.symbolColor !== applied.symbolColor) update.symbolColor = next.symbolColor;
    if (next.height !== applied.height) update.height = next.height;
    // Electron invalidates native caption layout even when supplied values are identical.
    // Keep this per window: page zoom may differ between the workbench and a detached Tab.
    if (!Object.keys(update).length) continue;
    window.setTitleBarOverlay(update);
    windows.set(window, next);
  }
}

/** Only Hearth workbench windows have overlay chrome; browser previews do not. */
export function installWindowsChrome(window: BrowserWindow, startup = false): void {
  if (process.platform !== 'win32') return;
  // These values were already applied by windowsChromeOptions() in the constructor.
  windows.set(window, {
    ...appearance,
    ...(startup ? { color: '#00000000' } : {}),
    height: WINDOWS_HEADER_HEIGHT,
  });
  window.setAutoHideMenuBar(false);
  window.setMenuBarVisibility(false);
  window.once('closed', () => windows.delete(window));
}
