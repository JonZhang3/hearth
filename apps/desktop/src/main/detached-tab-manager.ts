import { animateWindowBounds } from './window-bounds-animation';
import { BrowserWindow, screen, systemPreferences, type HandlerDetails } from 'electron';
import { randomUUID } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';
import {
  DETACHED_TAB_SIZES,
  type DetachedTabState,
  type DetachedTabTarget,
  type WorkspaceSession,
  type NotificationNavigationTarget,
} from '@hearth/contracts';
import { observeWindowHeader } from './window-header-macos';
import type { DetachedHeaderRegions } from '@hearth/contracts';
import { detachedTabGeometry } from './detached-tab-geometry';
import { windowsChromeOptions, installWindowsChrome } from './windows-chrome';

interface Entry {
  state: DetachedTabState;
  ticket: string;
  consumed?: boolean;
  title: string;
  window?: BrowserWindow;
  timer?: ReturnType<typeof setTimeout>;
  returned?: (success: boolean) => void;
  moving?: Promise<void>;
  closingTab?: boolean;
  expandedWidth?: number;
  boundsAnimation?: { target: Electron.Rectangle; cancel: () => void };
  headerRegions?: DetachedHeaderRegions;
  stopHeaderObserver?: () => void;
  normalFrameSize?: { width: number; height: number };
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
  isMaximized(target: DetachedTabTarget): boolean {
    const entry = this.entries.get(this.key(target));
    if (
      !entry ||
      entry.state.generation !== target.generation ||
      !entry.window ||
      entry.window.isDestroyed()
    )
      return false;
    return entry.window.isMaximized();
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
        fullscreenable: process.platform === 'darwin',
        maximizable: process.platform === 'darwin' || process.platform === 'win32',
        ...(process.platform === 'darwin'
          ? { titleBarStyle: 'hiddenInset', trafficLightPosition: { x: 16, y: 19 } }
          : process.platform === 'win32'
            ? windowsChromeOptions()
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
    installWindowsChrome(window);
    if (process.platform === 'win32')
      window.on('maximize', () => {
        entry.boundsAnimation?.cancel();
        entry.boundsAnimation = undefined;
      });
    // Capture normal window chrome before full screen can remove it.
    const initialBounds = window.getBounds();
    const [contentWidth, contentHeight] = window.getContentSize();
    entry.normalFrameSize = {
      width: initialBounds.width - contentWidth,
      height: initialBounds.height - contentHeight,
    };
    if (process.platform !== 'win32')
      entry.stopHeaderObserver = observeWindowHeader(window, (x, y) => {
        // AppKit reports points; Windows already converts its caption coordinates to CSS pixels.
        if (process.platform === 'darwin') {
          const zoom = window.webContents.getZoomFactor();
          x /= zoom;
          y /= zoom;
        }
        const regions = entry.headerRegions;
        if (
          !regions ||
          entry.state.phase !== 'detached' ||
          window.isFullScreen() ||
          window.isMaximized()
        )
          return false;
        const contains = (rect: DetachedHeaderRegions['bounds']) =>
          x >= rect.x && y >= rect.y && x < rect.x + rect.width && y < rect.y + rect.height;
        if (!contains(regions.bounds) || regions.excluded.some(contains)) return false;
        this.control(entry.state, 'toggle-width');
        return true;
      });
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
      if (!entry.moving) this.send('hearth:detached-tabs:close', entry.state);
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
  setHeaderRegions(target: DetachedTabTarget, regions: DetachedHeaderRegions) {
    const entry = this.entries.get(this.key(target));
    if (entry) entry.headerRegions = regions;
  }
  control(target: DetachedTabTarget, action: unknown) {
    const entry = this.entries.get(this.key(target));
    const window = entry?.window;
    if (action === 'close') window?.close();
    else if (action === 'minimize') window?.minimize();
    else if (action === 'toggle-width') {
      if (!entry || !window || window.isDestroyed() || entry.state.phase !== 'detached') return;
      // Full-screen and maximized bounds belong to the OS, not the compact-width toggle.
      if (window.isFullScreen() || window.isMaximized()) return;
      const bounds = window.getBounds();
      const intended = entry.boundsAnimation?.target ?? bounds;
      entry.boundsAnimation?.cancel();
      const area = screen.getDisplayMatching(bounds).workArea;
      const chromeWidth = bounds.width - window.getContentSize()[0];
      const preset = DETACHED_TAB_SIZES[entry.state.kind];
      const minimum = Math.min(
        area.width,
        Math.max(window.getMinimumSize()[0], preset.minimum.width + chromeWidth),
      );
      const compact = intended.width > minimum + 1;
      if (compact) entry.expandedWidth = intended.width;
      const width = compact
        ? minimum
        : Math.min(
            area.width,
            Math.max(minimum, entry.expandedWidth ?? preset.initial.width + chromeWidth),
          );
      // Keep height and vertical position, even after a manual height change while compact.
      const x = compact
        ? bounds.x
        : Math.max(area.x, Math.min(bounds.x, area.x + area.width - width));
      const targetBounds = { ...bounds, x, width };
      const { prefersReducedMotion, shouldRenderRichAnimation } =
        systemPreferences.getAnimationSettings();
      const animate = !prefersReducedMotion && shouldRenderRichAnimation !== false;
      if (process.platform === 'darwin' || !animate) {
        window.setBounds(targetBounds, animate && process.platform === 'darwin');
      } else {
        entry.boundsAnimation = {
          target: targetBounds,
          cancel: animateWindowBounds(window, targetBounds, () => {
            entry.boundsAnimation = undefined;
          }),
        };
      }
    } else throw new Error('Unsupported window action.');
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
    if (entry.closingTab) throw new Error('The Tab is closing.');
    entry.boundsAnimation?.cancel();
    if (activate) this.focusMain();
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
  /** Suppresses automatic docking while Renderer commits a Tab close. */
  setClosing(target: DetachedTabTarget, closing: boolean) {
    const entry = this.entries.get(this.key(target));
    if (!entry) return;
    if (closing && entry.moving) throw new Error('The Tab is already returning.');
    entry.closingTab = closing;
  }
  cancel(target: DetachedTabTarget, ticket?: string) {
    const entry = this.entries.get(this.key(target));
    if (entry && (ticket === undefined || ticket === entry.ticket)) this.remove(entry);
  }
  private remove(entry: Entry) {
    if (this.entries.get(this.key(entry.state)) !== entry) return;
    this.entries.delete(this.key(entry.state));
    entry.boundsAnimation?.cancel();
    entry.stopHeaderObserver?.();
    entry.stopHeaderObserver = undefined;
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
        const restoreNormal = window.isFullScreen() || window.isMaximized() || window.isMinimized();
        const bounds = restoreNormal ? window.getNormalBounds() : window.getBounds();
        const [width, height] = restoreNormal
          ? [
              bounds.width - (entry.normalFrameSize?.width ?? 0),
              bounds.height - (entry.normalFrameSize?.height ?? 0),
            ]
          : window.getContentSize();
        const { x, y } = bounds;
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
        if (entry.closingTab) continue;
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
