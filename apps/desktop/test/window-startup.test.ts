import { expect, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import type { BrowserWindow } from 'electron';
import { showMainWindowWhenReady } from '../src/main/window-startup';

class Window extends EventEmitter {
  visible = false;
  maximized = false;
  destroyed = false;
  isDestroyed() {
    return this.destroyed;
  }
  maximize() {
    // Match Windows/Electron: maximizing a hidden window also makes it visible.
    this.visible = true;
    this.maximized = true;
  }
  show() {
    this.visible = true;
  }
}

for (const maximized of [false, true]) {
  test(`Windows startup stays hidden until its first frame (restore maximized: ${maximized})`, () => {
    const window = new Window();
    showMainWindowWhenReady(window as unknown as BrowserWindow, maximized, 'win32');
    expect(window.visible).toBe(false);
    expect(window.maximized).toBe(false);
    window.emit('ready-to-show');
    expect(window.visible).toBe(true);
    expect(window.maximized).toBe(maximized);
  });
}

test('does not resurrect a window closed during startup', () => {
  const window = new Window();
  showMainWindowWhenReady(window as unknown as BrowserWindow, true, 'win32');
  window.destroyed = true;
  window.emit('ready-to-show');
  expect(window.visible).toBe(false);
  expect(window.maximized).toBe(false);
});

for (const platform of ['darwin', 'linux'] as const) {
  test(`${platform} retains its existing maximize timing`, () => {
    const window = new Window();
    showMainWindowWhenReady(window as unknown as BrowserWindow, true, platform);
    expect(window.maximized).toBe(true);
  });
}
