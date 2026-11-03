import { randomUUID } from 'node:crypto';
import type { BrowserWindow, WebContents } from 'electron';
import {
  WINDOWS_MENU_COMMANDS,
  WINDOWS_DEVELOPER_COMMANDS,
  WINDOWS_EDIT_COMMANDS,
  isWindowsMenuCommand,
  type WindowsMenuState,
} from '../windows-menu';

/** One consumable session per trusted Renderer. The target never follows later focus changes. */
export class WindowsMenuService {
  private sessions = new WeakMap<
    WebContents,
    {
      id: string;
      window: BrowserWindow;
      target: WebContents;
    }
  >();
  constructor(
    private readonly options: {
      packaged: boolean;
      platform: NodeJS.Platform;
      window(): BrowserWindow | null | undefined;
      target(owner: WebContents, guestId: number): WebContents;
      quit(): void;
    },
  ) {}
  private requireWindow(owner: WebContents): BrowserWindow {
    const window = this.options.window();
    if (
      this.options.platform !== 'win32' ||
      !window ||
      window.isDestroyed() ||
      owner.isDestroyed() ||
      window.webContents !== owner
    )
      throw new Error('Invalid Windows menu owner.');
    return window;
  }
  begin(owner: WebContents, guestId: unknown): WindowsMenuState {
    this.sessions.delete(owner);
    const window = this.requireWindow(owner);
    if (
      guestId !== undefined &&
      (typeof guestId !== 'number' || !Number.isSafeInteger(guestId) || guestId <= 0)
    )
      throw new Error('Invalid menu target.');
    const target = guestId === undefined ? owner : this.options.target(owner, guestId as number);
    if (target.isDestroyed()) throw new Error('Menu target is unavailable.');
    const id = randomUUID();
    this.sessions.set(owner, { id, window, target });
    return {
      sessionId: id,
      commands: WINDOWS_MENU_COMMANDS.filter(
        (command) => !this.options.packaged || !WINDOWS_DEVELOPER_COMMANDS.includes(command),
      ),
    };
  }
  execute(owner: WebContents, id: unknown, command: unknown): null {
    const window = this.requireWindow(owner);
    const session = this.sessions.get(owner);
    if (
      !session ||
      session.id !== id ||
      session.window !== window ||
      !isWindowsMenuCommand(command) ||
      (this.options.packaged && WINDOWS_DEVELOPER_COMMANDS.includes(command))
    )
      throw new Error('Invalid Windows menu command.');
    this.sessions.delete(owner);
    const target = session.target;
    if (target.isDestroyed()) throw new Error('Menu target is unavailable.');
    // Revalidate ownership: a guest may have been moved or unregistered while the menu was open.
    if (target !== owner && this.options.target(owner, target.id) !== target)
      throw new Error('Menu target has changed.');
    if (WINDOWS_EDIT_COMMANDS.includes(command)) target.focus();
    switch (command) {
      case 'quit':
        this.options.quit();
        break;
      case 'close':
        window.close();
        break;
      case 'minimize':
        window.minimize();
        break;
      case 'zoom':
        window.isMaximized() ? window.unmaximize() : window.maximize();
        break;
      case 'togglefullscreen':
        window.setFullScreen(!window.isFullScreen());
        break;
      case 'undo':
        target.undo();
        break;
      case 'redo':
        target.redo();
        break;
      case 'cut':
        target.cut();
        break;
      case 'copy':
        target.copy();
        break;
      case 'paste':
        target.paste();
        break;
      case 'delete':
        target.delete();
        break;
      case 'selectAll':
        target.selectAll();
        break;
      case 'reload':
        target.reload();
        break;
      case 'forceReload':
        target.reloadIgnoringCache();
        break;
      case 'toggleDevTools':
        target.toggleDevTools();
        break;
      case 'resetZoom':
        target.setZoomLevel(0);
        break;
      case 'zoomIn':
        target.setZoomLevel(target.getZoomLevel() + 0.5);
        break;
      case 'zoomOut':
        target.setZoomLevel(target.getZoomLevel() - 0.5);
        break;
    }
    return null;
  }
}
