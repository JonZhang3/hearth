import { BrowserWindow, screen, type HandlerDetails } from 'electron';
import { randomUUID } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';
import {
  DETACHED_TAB_SIZES,
  type DetachedTabState,
  type DetachedTabTarget,
  type WorkspaceSession,
  type NotificationNavigationTarget,
} from '@hearth/contracts';
import { detachedTabGeometry } from './detached-tab-geometry';

interface Entry {
  state: DetachedTabState;
  ticket: string;
  consumed?: boolean;
  title: string;
  window?: BrowserWindow;
  timer?: ReturnType<typeof setTimeout>;
  returned?: (success: boolean) => void;
  moving?: Promise<void>;
}
interface Options {
  main: () => BrowserWindow | undefined;
  showMain: () => BrowserWindow;
  session: (workspaceId: DetachedTabTarget['workspaceId']) => Promise<WorkspaceSession>;
  geometryFile: () => string;
}

/** Owns native chrome only. All Tab content, state and operations stay in the opener. */
export class DetachedTabManager {
  private entries = new Map<string, Entry>();
  private generation = 0;
  private shuttingDown = false;
  private preparingShutdown = false;
  private flushSequence = 0;
  private flushRequests = new Map<number, (success: boolean) => void>();
  constructor(private readonly options: Options) {}
  get size() {
    return this.entries.size;
  }
  private key(target: DetachedTabTarget) {
    return `${target.workspaceId}:${target.tabId}`;
  }
  private send(channel: string, value: unknown) {
    const sender = this.options.main()?.webContents;
    if (sender && !sender.isDestroyed()) sender.send(channel, value);
  }
  private publish() {
    this.send('hearth:detached-tabs:changed', this.list());
  }
  list() {
    return [...this.entries.values()].map((entry) => entry.state);
  }

  /** Issues an expiring single-use capability for an about:blank window from the trusted opener. */
  async open(target: DetachedTabTarget): Promise<string | null> {
    this.shuttingDown = false;
    if (this.preparingShutdown) throw new Error('The application is closing.');
    if (this.entries.has(this.key(target))) {
      this.focus(target);
      return null;
    }
    const session = await this.options.session(target.workspaceId);
    const tab = session.tabs.find((tab) => tab.id === target.tabId);
    if (
      !tab ||
      (tab.kind !== 'chat' && tab.kind !== 'terminal') ||
      ('status' in tab && tab.status !== 'ready')
    )
      throw new Error('Tab is unavailable.');
    if (this.entries.has(this.key(target))) return null;
    const entry: Entry = {
      ticket: `hearth-tab-${randomUUID()}`,
      title: tab.title,
      state: {
        ...target,
        kind: tab.kind,
        phase: 'preparing',
        generation: ++this.generation,
        ...(tab.kind === 'chat' ? { threadId: tab.threadId } : {}),
      },
    };
    this.entries.set(this.key(target), entry);
    entry.timer = setTimeout(() => {
      this.options.showMain();
      this.remove(entry);
    }, 30_000);
    entry.timer.unref();
    this.publish();
    return entry.ticket;
  }

  /** About:blank preserves the opener's origin and Renderer; arbitrary URLs are never allowed. */
  windowOpen(details: HandlerDetails): Electron.WindowOpenHandlerResponse {
    const entry = [...this.entries.values()].find(
      (entry) => entry.ticket === details.frameName && !entry.consumed,
    );
    if (!entry || details.url !== 'about:blank' || this.preparingShutdown)
      return { action: 'deny' };
    // Consume before Chromium creates the window, including repeated opens during this callback.
    entry.consumed = true;
    const main = this.options.main();
    if (!main) return { action: 'deny' };
    const base = main.getBounds();
    let saved: Partial<Electron.Rectangle> = {};
    try {
      saved = JSON.parse(readFileSync(this.options.geometryFile(), 'utf8'))[entry.state.kind] ?? {};
    } catch {
      /* Optional geometry. */
    }
    const display = screen.getDisplayMatching({
      x: saved.x ?? base.x,
      y: saved.y ?? base.y,
      width: 1,
      height: 1,
    }).workArea;
    const geometry = detachedTabGeometry(entry.state.kind, saved, display, {
      x: base.x + 32,
      y: base.y + 32,
    });
    const minimum = DETACHED_TAB_SIZES[entry.state.kind].minimum;
    return {
      action: 'allow',
      overrideBrowserWindowOptions: {
        ...geometry,
        useContentSize: true,
        minWidth: Math.min(display.width, minimum.width),
        minHeight: Math.min(display.height, minimum.height),
        show: false,
        backgroundColor: main.getBackgroundColor(),
        title: entry.title,
        fullscreenable: false,
        maximizable: false,
        ...(process.platform === 'darwin'
          ? { titleBarStyle: 'hiddenInset', trafficLightPosition: { x: 16, y: 21 } }
          : { frame: false }),
        // No parent: the window can move to another screen or Space independently.
        webPreferences: {
          contextIsolation: true,
          sandbox: true,
          nodeIntegration: false,
          backgroundThrottling: false,
        },
      },
    };
  }

  created(window: BrowserWindow, frameName: string) {
    const entry = [...this.entries.values()].find(
      (entry) => entry.ticket === frameName && entry.consumed && !entry.window,
    );
    if (!entry) {
      window.destroy();
      return;
    }
    entry.window = window;
    const visibility = () => {
      if (window.isDestroyed()) return;
      const visible = window.isVisible() && !window.isMinimized();
      if (entry.state.visible === visible) return;
      entry.state = { ...entry.state, visible };
      this.publish();
    };
    window.on('show', visibility);
    window.on('hide', visibility);
    window.on('minimize', visibility);
    window.on('restore', visibility);
    window.on('close', (event) => {
      if (this.shuttingDown) return;
      event.preventDefault();
      void this.restore(entry.state, false).catch(() => window.show());
    });
    window.on('closed', () => this.remove(entry));
    window.webContents.setWindowOpenHandler(() => ({ action: 'deny' }));
    window.webContents.on('will-navigate', (event) => event.preventDefault());
  }
  relocate(target: DetachedTabTarget, destination: DetachedTabTarget) {
    const entry = this.entries.get(this.key(target));
    if (!entry) return;
    // Runtime already committed the resource move. Main only rebinds native metadata.
    if (
      entry.state.kind !== 'chat' ||
      destination.tabId !== target.tabId ||
      this.entries.has(this.key(destination))
    )
      throw new Error('The moved Tab is unavailable.');
    this.entries.delete(this.key(target));
    entry.state = { ...entry.state, workspaceId: destination.workspaceId };
    this.entries.set(this.key(destination), entry);
    this.publish();
  }
  ready(target: DetachedTabTarget, ticket?: string) {
    const entry = this.entries.get(this.key(target));
    if (
      !entry?.window ||
      entry.state.phase !== 'preparing' ||
      (ticket !== undefined && ticket !== entry.ticket)
    )
      return;
    clearTimeout(entry.timer);
    entry.state = { ...entry.state, phase: 'detached' };
    this.publish();
    entry.window.show();
    entry.window.focus();
  }
  control(target: DetachedTabTarget, action: unknown) {
    const window = this.entries.get(this.key(target))?.window;
    if (action === 'close') window?.close();
    else if (action === 'minimize') window?.minimize();
    else throw new Error('Unsupported window action.');
  }
  /** Native visibility remains authoritative while the shared Renderer keeps animating. */
  activitySnapshot() {
    const windows = [
      this.options.main(),
      ...[...this.entries.values()].map((entry) => entry.window),
    ].filter((window): window is BrowserWindow => !!window && !window.isDestroyed());
    return {
      visible: windows.some((window) => window.isVisible() && !window.isMinimized()),
      focused: windows.some((window) => window.isFocused()),
    };
  }
  /** Native pickers follow the Thread's current presentation instead of the IPC sender. */
  windowForThread(threadId: string) {
    return [...this.entries.values()].find(
      (entry) =>
        entry.state.kind === 'chat' &&
        entry.state.threadId === threadId &&
        entry.state.phase === 'detached',
    )?.window;
  }
  focusMain() {
    const window = this.options.showMain();
    if (window.isMinimized()) window.restore();
    window.focus();
  }
  focus(target: DetachedTabTarget) {
    const window = this.entries.get(this.key(target))?.window;
    if (!window || window.isDestroyed()) return;
    if (window.isMinimized()) window.restore();
    window.show();
    window.focus();
  }
  async restore(target: DetachedTabTarget, activate: boolean) {
    const entry = this.entries.get(this.key(target));
    if (!entry) return;
    if (entry.moving) return entry.moving;
    this.focusMain();
    entry.moving = new Promise<void>((resolve, reject) => {
      const fail = (message: string) => {
        clearTimeout(timer);
        entry.returned = undefined;
        entry.moving = undefined;
        entry.state = { ...entry.state, phase: 'detached' };
        this.publish();
        reject(new Error(message));
      };
      const timer = setTimeout(() => fail('Returning the Tab timed out.'), 30_000);
      entry.returned = (success) => {
        if (!success) {
          fail('Could not return the Tab.');
          return;
        }
        clearTimeout(timer);
        this.remove(entry);
        resolve();
      };
      entry.state = { ...entry.state, phase: 'returning' };
      this.send('hearth:detached-tabs:return', { target: entry.state, activate });
      this.publish();
    });
    return entry.moving;
  }
  returned(target: DetachedTabTarget, success = true) {
    const entry = target.generation
      ? [...this.entries.values()].find((entry) => entry.state.generation === target.generation)
      : this.entries.get(this.key(target));
    const returned = entry?.returned;
    if (entry) entry.returned = undefined;
    returned?.(success);
  }
  cancel(target: DetachedTabTarget, ticket?: string) {
    const entry = this.entries.get(this.key(target));
    if (entry && (ticket === undefined || ticket === entry.ticket)) this.remove(entry);
  }
  private remove(entry: Entry) {
    if (this.entries.get(this.key(entry.state)) !== entry) return;
    this.entries.delete(this.key(entry.state));
    clearTimeout(entry.timer);
    const returned = entry.returned;
    entry.returned = undefined;
    returned?.(true);
    const window = entry.window;
    if (window && !window.isDestroyed()) {
      try {
        let saved: Record<string, unknown> = {};
        try {
          saved = JSON.parse(readFileSync(this.options.geometryFile(), 'utf8'));
        } catch {
          /* Optional geometry. */
        }
        const [width, height] = window.getContentSize();
        const { x, y } = window.getBounds();
        saved[entry.state.kind] = { x, y, width, height };
        writeFileSync(this.options.geometryFile(), JSON.stringify(saved));
      } catch {
        /* Geometry must never block docking. */
      }
      window.destroy();
    }
    if (!this.shuttingDown) this.publish();
  }
  observeSession(session: WorkspaceSession) {
    for (const entry of this.entries.values()) {
      if (entry.state.workspaceId !== session.workspaceId) continue;
      const tab = session.tabs.find((tab) => tab.id === entry.state.tabId);
      if (!tab) {
        void this.restore(entry.state, false).catch(() => this.remove(entry));
        continue;
      }
      entry.window?.setTitle(tab.title);
      if (tab.kind === 'chat' && tab.status === 'ready')
        entry.state = { ...entry.state, threadId: tab.threadId };
    }
  }
  focusNotification(target: NotificationNavigationTarget) {
    const entry = [...this.entries.values()].find(
      (entry) =>
        entry.state.workspaceId === target.workspaceId &&
        (target.kind === 'chat-thread'
          ? entry.state.threadId === target.threadId
          : entry.state.tabId === target.tabId),
    );
    if (!entry) return false;
    this.send('hearth:detached-tabs:notification', target);
    this.focus(entry.state);
    return true;
  }
  async flushDrafts() {
    const id = ++this.flushSequence;
    await new Promise<void>((resolve, reject) => {
      const timer = setTimeout(() => finish(false), 15_000);
      const finish = (success: boolean) => {
        clearTimeout(timer);
        this.flushRequests.delete(id);
        if (success) resolve();
        else reject(new Error('Could not save window drafts.'));
      };
      this.flushRequests.set(id, finish);
      this.send('hearth:detached-tabs:flush', id);
    });
  }
  flushed(id: number, success: boolean) {
    this.flushRequests.get(id)?.(success);
  }
  async prepareShutdown(includeWorkbench = true) {
    if (!includeWorkbench) return;
    this.preparingShutdown = true;
    this.send('hearth:detached-tabs:freeze', true);
    try {
      await this.flushDrafts();
    } catch (error) {
      this.preparingShutdown = false;
      this.send('hearth:detached-tabs:freeze', false);
      throw error;
    }
  }
  shutdown() {
    this.shuttingDown = true;
    for (const entry of [...this.entries.values()]) this.remove(entry);
  }
}
