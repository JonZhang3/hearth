import { describe, expect, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import type { BrowserWindow } from 'electron';
import {
  installWindowsChrome,
  rememberWindowsHeaderAppearance,
  windowsChromeOptions,
} from '../src/main/windows-chrome';
import { isWindowsHeaderAppearance, isWindowsMenuRequest } from '../src/window-chrome';

describe('Windows native chrome boundary', () => {
  test.skipIf(process.platform !== 'win32')(
    'does not invalidate unchanged chrome and tracks zoom per window',
    () => {
      class NativeWindow extends EventEmitter {
        zoom = 1;
        updates: unknown[] = [];
        webContents = { getZoomFactor: () => this.zoom };
        isDestroyed() {
          return false;
        }
        setAutoHideMenuBar() {}
        setMenuBarVisibility() {}
        setTitleBarOverlay(update: unknown) {
          this.updates.push(update);
        }
      }
      const main = new NativeWindow();
      const detached = new NativeWindow();
      const original = { color: '#202020', symbolColor: '#eeeeee' };
      rememberWindowsHeaderAppearance(original);
      installWindowsChrome(main as unknown as BrowserWindow);
      installWindowsChrome(detached as unknown as BrowserWindow);
      try {
        const startup = new NativeWindow();
        installWindowsChrome(startup as unknown as BrowserWindow, true);
        rememberWindowsHeaderAppearance(original);
        expect(startup.updates).toEqual([{ color: original.color }]);
        startup.emit('closed');
        for (let i = 0; i < 20; i++) rememberWindowsHeaderAppearance({ ...original });
        expect(main.updates).toEqual([]);
        expect(detached.updates).toEqual([]);
        detached.zoom = 1.25;
        rememberWindowsHeaderAppearance(original);
        expect(main.updates).toEqual([]);
        expect(detached.updates).toEqual([{ height: 50 }]);
        const light = { color: '#fafafa', symbolColor: '#202020' };
        rememberWindowsHeaderAppearance(light);
        expect(main.updates).toEqual([light]);
        expect(detached.updates).toEqual([{ height: 50 }, light]);
        rememberWindowsHeaderAppearance({ ...light });
        expect(main.updates).toHaveLength(1);
        expect(detached.updates).toHaveLength(2);
        detached.emit('closed');
        rememberWindowsHeaderAppearance(original);
        expect(main.updates).toHaveLength(2);
        expect(detached.updates).toHaveLength(2);
      } finally {
        main.emit('closed');
        detached.emit('closed');
        rememberWindowsHeaderAppearance(original);
      }
    },
  );
  test('only Windows opts into native overlay controls', () => {
    expect(windowsChromeOptions('win32')).toMatchObject({
      titleBarStyle: 'hidden',
      titleBarOverlay: { height: 40 },
    });
    expect(windowsChromeOptions('darwin')).toEqual({});
    expect(windowsChromeOptions('linux')).toEqual({});
    expect(windowsChromeOptions('win32', true)).toMatchObject({
      titleBarOverlay: { color: '#00000000', height: 40 },
    });
  });
  test('rejects CSS expressions and invalid native colors', () => {
    expect(isWindowsHeaderAppearance({ color: '#fafafa', symbolColor: '#202020' })).toBe(true);
    for (const value of [
      null,
      {},
      { color: 'var(--canvas)', symbolColor: '#ffffff' },
      { color: '#ffffff', symbolColor: 123 },
    ])
      expect(isWindowsHeaderAppearance(value)).toBe(false);
  });
  test('only fixed menu IDs and finite nonnegative positions cross the bridge', () => {
    expect(isWindowsMenuRequest({ menu: 'edit', x: 16, y: 36 })).toBe(true);
    expect(isWindowsMenuRequest({ menu: 'application', x: 8, y: 36 })).toBe(true);
    for (const value of [
      null,
      {},
      { menu: 'quit', x: 0, y: 0 },
      { menu: 'file', x: -1, y: 0 },
      { menu: 'view', x: NaN, y: 0 },
      { menu: 'window', x: 0, y: Infinity },
    ])
      expect(isWindowsMenuRequest(value)).toBe(false);
  });
});
