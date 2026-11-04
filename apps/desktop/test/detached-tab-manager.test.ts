import { afterEach, expect, jest, mock, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import type { BrowserWindow, HandlerDetails } from 'electron';
import { type DetachedTabTarget, type WorkspaceSession } from '@hearth/contracts';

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
    test(`${kind}: secure independent host, readiness and stale tickets`, async () => {
      const { manager, details, open } = setup(kind);
      expect(manager.windowOpen(details('unissued')).action).toBe('deny');
      const { ticket, child, result } = await open();
      expect(result.overrideBrowserWindowOptions).toMatchObject({
        webPreferences: { sandbox: true, contextIsolation: true, nodeIntegration: false },
      });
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
