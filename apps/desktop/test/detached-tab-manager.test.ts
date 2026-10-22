import { afterEach, expect, jest, mock, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import type { BrowserWindow, HandlerDetails } from 'electron';
import {
  DETACHED_TAB_SIZES,
  type DetachedTabTarget,
  type WorkspaceSession,
} from '@hearth/contracts';

// Bun module mocks are process-global. Keep Electron fakes out of other test suites.
if (process.env.HEARTH_TAB_MANAGER_UNIT_TEST !== '1') {
  for (const platform of ['darwin', 'win32', 'linux']) {
    test(`detached window lifecycle with ${platform} fakes and no native windows`, async () => {
      const child = Bun.spawn([process.execPath, 'test', import.meta.path], {
        env: {
          ...process.env,
          HEARTH_TAB_MANAGER_UNIT_TEST: '1',
          HEARTH_TAB_TEST_PLATFORM: platform,
        },
        stdout: 'ignore',
        stderr: 'pipe',
      });
      const [code, stderr] = await Promise.all([child.exited, new Response(child.stderr).text()]);
      expect(code, stderr).toBe(0);
    });
  }
} else {
  Object.defineProperty(process, 'platform', { value: process.env.HEARTH_TAB_TEST_PLATFORM });
  let prefersReducedMotion = true;
  class FakeWindow extends EventEmitter {
    visible = false;
    focused = false;
    destroyed = false;
    minimized = false;
    bounds = { x: 100, y: 80, width: 1000, height: 800 };
    normalBounds = { ...this.bounds };
    frameSize = { width: 0, height: 0 };
    zoomFactor = 1;
    fullScreen = false;
    maximized = false;
    getMinimumSize() {
      return [100, 100];
    }
    setAutoHideMenuBar() {}
    setMenuBarVisibility() {}
    setTitleBarOverlay() {}
    isFullScreen() {
      return this.fullScreen;
    }
    isMaximized() {
      return this.maximized;
    }
    animated = false;
    setBounds(bounds: typeof this.bounds, animate = false) {
      this.animated = animate;
      this.bounds = bounds;
    }
    messages: Array<[string, any]> = [];
    webContents = Object.assign(new EventEmitter(), {
      getZoomFactor: () => this.zoomFactor,
      isDestroyed: () => this.destroyed,
      send: (channel: string, value: unknown) => this.messages.push([channel, value]),
      setWindowOpenHandler: mock(() => {}),
    });
    getBounds() {
      return { ...this.bounds };
    }
    getNormalBounds() {
      return { ...this.normalBounds };
    }
    getContentSize() {
      return [this.bounds.width - this.frameSize.width, this.bounds.height - this.frameSize.height];
    }
    getBackgroundColor() {
      return '#ffffff';
    }
    isDestroyed() {
      return this.destroyed;
    }
    isVisible() {
      return this.visible;
    }
    isFocused() {
      return this.focused;
    }
    isMinimized() {
      return this.minimized;
    }
    show() {
      this.visible = true;
      this.emit('show');
    }
    focus() {
      this.focused = true;
    }
    restore() {
      this.minimized = false;
      this.emit('restore');
    }
    minimize() {
      this.minimized = true;
      this.emit('minimize');
    }
    destroy() {
      this.destroyed = true;
      this.emit('closed');
    }
    close() {
      const event = { preventDefault: mock(() => {}) };
      this.emit('close', event);
      if (!event.preventDefault.mock.calls.length) this.destroy();
    }
  }
  mock.module('electron', () => ({
    BrowserWindow: FakeWindow,
    systemPreferences: { getAnimationSettings: () => ({ prefersReducedMotion }) },
    screen: {
      screenToDipPoint: (point: { x: number; y: number }) => ({ x: point.x / 2, y: point.y / 2 }),
      getDisplayMatching: () => ({ workArea: { x: 0, y: 0, width: 1440, height: 900 } }),
    },
  }));
  let acceptDoubleClick: (x: number, y: number) => boolean;
  const stopObserver = mock(() => {});
  mock.module('../src/main/window-header-macos', () => ({
    observeWindowHeader: (_window: unknown, accept: typeof acceptDoubleClick) => {
      acceptDoubleClick = accept;
      return stopObserver;
    },
  }));
  const { DetachedTabManager } = await import('../src/main/detached-tab-manager');
  const cleanups: Array<() => void> = [];
  afterEach(() => {
    prefersReducedMotion = true;
    jest.useRealTimers();
    for (const cleanup of cleanups.splice(0)) cleanup();
  });
  const target = { workspaceId: 'workspace', tabId: 'tab' } as DetachedTabTarget;
  function setup(kind: 'chat' | 'terminal' = 'chat') {
    const dir = mkdtempSync(join(tmpdir(), 'hearth-tab-unit-'));
    const main = new FakeWindow();
    const manager = new DetachedTabManager({
      main: () => main as unknown as BrowserWindow,
      showMain: () => main as unknown as BrowserWindow,
      session: async () =>
        ({
          workspaceId: target.workspaceId,
          tabs: [{ id: target.tabId, kind, status: 'ready', title: 'Tab', threadId: 'thread' }],
        }) as WorkspaceSession,
      geometryFile: () => join(dir, 'geometry.json'),
    });
    cleanups.push(() => {
      manager.shutdown();
      rmSync(dir, { recursive: true, force: true });
    });
    const details = (ticket: string, url = 'about:blank') =>
      ({ frameName: ticket, url }) as HandlerDetails;
    async function open(frameSize = { width: 0, height: 0 }) {
      const ticket = (await manager.open(target))!;
      const result = manager.windowOpen(details(ticket));
      const child = new FakeWindow();
      child.frameSize = frameSize;
      manager.created(child as unknown as BrowserWindow, ticket);
      return { ticket, child, result };
    }
    return { manager, main, details, open };
  }
  for (const kind of ['chat', 'terminal'] as const) {
    for (const mode of ['fullScreen', 'maximized', 'minimized'] as const) {
      test(`${kind}: reopening after ${mode} restores normal content geometry`, async () => {
        const { manager, open } = setup(kind);
        const { child, ticket } = await open({ width: 8, height: 28 });
        manager.ready(target, ticket);
        child.normalBounds = { x: 200, y: 120, width: 1080, height: 740 };
        child[mode] = true;
        child.bounds = { x: 0, y: 0, width: 1440, height: 900 };
        child.frameSize = { width: 0, height: 0 };
        manager.cancel(target);
        const reopened = await open();
        expect(reopened.result.overrideBrowserWindowOptions).toMatchObject({
          x: 200,
          y: 120,
          width: 1072,
          height: 712,
        });
      });
    }
  }
  test('maximized state follows native windows and rejects stale generations', async () => {
    const { manager, open } = setup();
    const { child, ticket } = await open();
    manager.ready(target, ticket);
    const current = manager.list()[0];
    expect(manager.isMaximized(current)).toBe(false);
    child.maximized = true;
    expect(manager.isMaximized(current)).toBe(true);
    expect(manager.isMaximized({ ...current, generation: current.generation + 1 })).toBe(false);
    const before = { ...child.bounds };
    manager.control(current, 'toggle-width');
    expect(child.bounds).toEqual(before);
  });
  if (process.platform === 'win32')
    test('Windows leaves native caption double-clicks to the OS', async () => {
      acceptDoubleClick = undefined!;
      const { open } = setup();
      await open();
      expect(acceptDoubleClick).toBeUndefined();
    });
  for (const kind of ['chat', 'terminal'] as const) {
    test(`${kind}: secure independent host, readiness and stale tickets`, async () => {
      const { manager, details, open } = setup(kind);
      expect(manager.windowOpen(details('unissued')).action).toBe('deny');
      const { ticket, child, result } = await open();
      expect(result.overrideBrowserWindowOptions).toMatchObject({
        show: false,
        fullscreenable: process.platform === 'darwin',
        maximizable: process.platform === 'darwin' || process.platform === 'win32',
        webPreferences: { sandbox: true, contextIsolation: true, nodeIntegration: false },
      });
      expect(result.overrideBrowserWindowOptions?.parent).toBeUndefined();
      if (process.platform === 'win32') {
        expect(result.overrideBrowserWindowOptions).toMatchObject({
          titleBarStyle: 'hidden',
          titleBarOverlay: { height: 40 },
        });
        expect(result.overrideBrowserWindowOptions?.frame).toBeUndefined();
      }
      expect(manager.windowOpen(details(ticket)).action).toBe('deny');
      manager.ready(target, 'stale');
      manager.cancel(target, 'stale');
      expect(child.visible).toBe(false);
      expect(manager.size).toBe(1);
      manager.ready(target, ticket);
      expect(child.visible && child.focused).toBe(true);
      expect(await manager.open(target)).toBeNull();
      expect(manager.size).toBe(1);
    });
  }
  for (const kind of ['chat', 'terminal'] as const) {
    test(`${kind}: compact width preserves height and restores the last manually expanded width`, async () => {
      const { manager, open } = setup(kind);
      const { child, ticket } = await open();
      manager.ready(target, ticket);
      const minimum = DETACHED_TAB_SIZES[kind].minimum.width;
      manager.control(target, 'toggle-width');
      expect(child.bounds).toEqual({ x: 100, y: 80, width: minimum, height: 800 });
      child.bounds.height = 650;
      manager.control(target, 'toggle-width');
      expect(child.bounds).toEqual({ x: 100, y: 80, width: 1000, height: 650 });
      child.bounds.width = 1100;
      manager.control(target, 'toggle-width');
      manager.control(target, 'toggle-width');
      expect(child.bounds.width).toBe(1100);
      child.fullScreen = true;
      manager.control(target, 'toggle-width');
      expect(child.bounds.width).toBe(1100);
      child.fullScreen = false;
      child.maximized = true;
      manager.control(target, 'toggle-width');
      expect(child.bounds.width).toBe(1100);
    });
    test(`${kind}: compact reopen has a default restore width and expansion stays on screen`, async () => {
      const { manager, open } = setup(kind);
      const { child, ticket } = await open();
      manager.ready(target, ticket);
      child.bounds = { x: 800, y: 80, width: DETACHED_TAB_SIZES[kind].minimum.width, height: 700 };
      manager.control(target, 'toggle-width');
      const width = DETACHED_TAB_SIZES[kind].initial.width;
      expect(child.bounds).toEqual({ x: 1440 - width, y: 80, width, height: 700 });
    });
  }
  if (process.platform !== 'win32')
    test('native header double-click includes empty areas, excludes controls and releases the observer', async () => {
      const { manager, open } = setup();
      const { child, ticket } = await open();
      manager.ready(target, ticket);
      manager.setHeaderRegions(target, {
        bounds: { x: 0, y: 0, width: 1000, height: 52 },
        excluded: [
          { x: 0, y: 0, width: 96, height: 52 },
          { x: 950, y: 0, width: 50, height: 52 },
        ],
      });
      expect(acceptDoubleClick(700, 20)).toBe(true);
      expect(child.bounds.width).toBe(DETACHED_TAB_SIZES.chat.minimum.width);
      expect(child.bounds.height).toBe(800);
      expect(acceptDoubleClick(40, 20)).toBe(false);
      expect(acceptDoubleClick(975, 20)).toBe(false);
      expect(acceptDoubleClick(200, 100)).toBe(false);
      expect(acceptDoubleClick(120, 20)).toBe(true);
      expect(child.bounds.width).toBe(1000);
      child.fullScreen = true;
      expect(acceptDoubleClick(700, 20)).toBe(false);
      const before = stopObserver.mock.calls.length;
      manager.cancel(target);
      expect(stopObserver.mock.calls.length).toBe(before + 1);
    });
  if (process.platform === 'darwin') {
    test('native header hit testing follows live page zoom and excludes content and controls', async () => {
      const { manager, open } = setup();
      const { child, ticket } = await open();
      manager.ready(target, ticket);
      manager.setHeaderRegions(target, {
        bounds: { x: 0, y: 0, width: 1000, height: 52 },
        excluded: [{ x: 950, y: 10, width: 32, height: 32 }],
      });
      for (const zoom of [1, 1.25, 0.8]) {
        child.zoomFactor = zoom;
        expect(acceptDoubleClick(900 * zoom, 48 * zoom)).toBe(true);
        expect(acceptDoubleClick(960 * zoom, 20 * zoom)).toBe(false);
        expect(acceptDoubleClick(600 * zoom, 60 * zoom)).toBe(false);
      }
    });
  }
  if (process.platform !== 'win32')
    test('resizing the same Header updates right-side hit testing and control exclusions', async () => {
      const { manager, open } = setup();
      const { child, ticket } = await open();
      manager.ready(target, ticket);
      const regions = (width: number) => ({
        bounds: { x: 0, y: 0, width, height: 52 },
        excluded: [{ x: width - 48, y: 0, width: 48, height: 52 }],
      });
      manager.setHeaderRegions(target, regions(680));
      expect(acceptDoubleClick(1200, 20)).toBe(false);
      child.bounds.width = 1440;
      manager.setHeaderRegions(target, regions(1440));
      expect(acceptDoubleClick(1410, 20)).toBe(false);
      expect(acceptDoubleClick(1200, 20)).toBe(true);
      expect(child.bounds.width).toBe(DETACHED_TAB_SIZES.chat.minimum.width);
      expect(child.bounds.height).toBe(800);
    });
  test('compact and expanded widths use native animation unless reduced motion is enabled', async () => {
    const { manager, open } = setup();
    const { child, ticket } = await open();
    manager.ready(target, ticket);
    jest.useFakeTimers();
    prefersReducedMotion = false;
    manager.control(target, 'toggle-width');
    jest.advanceTimersByTime(224);
    expect(child.animated).toBe(process.platform === 'darwin');
    expect(child.bounds.height).toBe(800);
    manager.control(target, 'toggle-width');
    jest.advanceTimersByTime(224);
    expect(child.animated).toBe(process.platform === 'darwin');
    expect(child.bounds.width).toBe(1000);
    prefersReducedMotion = true;
    manager.control(target, 'toggle-width');
    expect(child.animated).toBe(false);
    expect(child.bounds.width).toBe(DETACHED_TAB_SIZES.chat.minimum.width);
    expect(child.bounds.height).toBe(800);
  });
  test('repeated toggles during a transition restore the intended expanded width', async () => {
    const { manager, open } = setup();
    const { child, ticket } = await open();
    manager.ready(target, ticket);
    jest.useFakeTimers();
    prefersReducedMotion = false;
    manager.control(target, 'toggle-width');
    jest.advanceTimersByTime(32);
    manager.control(target, 'toggle-width');
    jest.advanceTimersByTime(32);
    manager.control(target, 'toggle-width');
    jest.advanceTimersByTime(224);
    expect(child.bounds.width).toBe(DETACHED_TAB_SIZES.chat.minimum.width);
    manager.control(target, 'toggle-width');
    jest.advanceTimersByTime(224);
    expect(child.bounds.width).toBe(1000);
    expect(child.bounds.height).toBe(800);
  });
  test('Windows caption hook translates signed screen coordinates and unregisters cleanly', async () => {
    const { observeWindowsHeader } = await import('../src/main/window-header-windows');
    let callback: (w: Buffer, l: Buffer) => void;
    let unhooked = 0;
    const native = {
      hookWindowMessage: (message: number, fn: typeof callback) => {
        expect(message).toBe(0xa3);
        callback = fn;
      },
      unhookWindowMessage: (message: number) => {
        expect(message).toBe(0xa3);
        unhooked++;
      },
      getContentBounds: () => ({ x: -800, y: 100, width: 1000, height: 800 }),
      webContents: { getZoomFactor: () => 1.25 },
      isDestroyed: () => false,
    };
    const hits: number[][] = [];
    const stop = observeWindowsHeader(native as unknown as BrowserWindow, (x, y) => {
      hits.push([x, y]);
      return true;
    });
    const w = Buffer.alloc(8);
    w.writeUInt32LE(2);
    const l = Buffer.alloc(8);
    l.writeInt16LE(-1000, 0);
    l.writeInt16LE(240, 2);
    callback!(w, l);
    expect(hits).toEqual([[240, 16]]);
    w.writeUInt32LE(1);
    callback!(w, l);
    expect(hits.length).toBe(1);
    stop();
    expect(unhooked).toBe(1);
  });
  test('native close requests Tab closure at the relocated destination without focusing Main', async () => {
    const { manager, main, open } = setup();
    const { child, ticket } = await open();
    manager.ready(target, ticket);
    const destination = { ...target, workspaceId: 'other' } as DetachedTabTarget;
    manager.relocate(target, destination);
    child.close();
    expect(child.destroyed).toBe(false);
    expect(
      main.messages.findLast(([channel]) => channel === 'hearth:detached-tabs:close')?.[1],
    ).toMatchObject(destination);
    expect(main.focused).toBe(false);
    expect(main.messages.some(([channel]) => channel === 'hearth:detached-tabs:return')).toBe(
      false,
    );
    manager.cancel(destination);
    expect(child.destroyed).toBe(true);
    expect(manager.size).toBe(0);
  });
  test('committing a Tab close never requests docking or destroys the host early', async () => {
    const { manager, main, open } = setup();
    const { child, ticket } = await open();
    manager.ready(target, ticket);
    manager.setClosing(target, true);
    manager.observeSession({
      workspaceId: target.workspaceId,
      tabs: [],
    } as unknown as WorkspaceSession);
    expect(child.destroyed).toBe(false);
    expect(main.focused).toBe(false);
    expect(main.messages.some(([channel]) => channel === 'hearth:detached-tabs:return')).toBe(
      false,
    );
    await expect(manager.restore(target, true)).rejects.toThrow('The Tab is closing.');
    manager.setClosing(target, false);
    const retry = manager.restore(target, true);
    manager.returned(target);
    await retry;
    expect(child.destroyed).toBe(true);
  });
  test('background cleanup returns DOM without raising Main', async () => {
    const { manager, main, open } = setup();
    const { child, ticket } = await open();
    manager.ready(target, ticket);
    const returning = manager.restore(target, false);
    expect(main.focused).toBe(false);
    expect(child.destroyed).toBe(false);
    manager.returned(target);
    await returning;
    expect(child.destroyed).toBe(true);
  });
  test('failed return keeps the live host and permits retry', async () => {
    const { manager, open } = setup();
    const { child, ticket } = await open();
    manager.ready(target, ticket);
    const returning = manager.restore(target, true);
    void returning.catch(() => {});
    manager.returned(target, false);
    await expect(returning).rejects.toThrow('Could not return');
    expect(child.destroyed).toBe(false);
    expect(manager.list()[0].phase).toBe('detached');
    const retry = manager.restore(target, true);
    manager.returned(target);
    await retry;
    expect(child.destroyed).toBe(true);
  });
  test('failed shutdown flush unfreezes the shared editor and allows new windows', async () => {
    const { manager, main } = setup();
    const shutdown = manager.prepareShutdown();
    void shutdown.catch(() => {});
    expect(main.messages).toContainEqual(['hearth:detached-tabs:freeze', true]);
    await expect(manager.open(target)).rejects.toThrow('closing');
    const id = main.messages.findLast(([channel]) => channel === 'hearth:detached-tabs:flush')![1];
    manager.flushed(id, false);
    await expect(shutdown).rejects.toThrow('Could not save');
    expect(main.messages).toContainEqual(['hearth:detached-tabs:freeze', false]);
    expect(await manager.open(target)).toBeString();
  });
}
