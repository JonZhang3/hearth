import { describe, expect, test } from 'bun:test';
import type { MenuItemConstructorOptions } from 'electron';
import { createApplicationMenuTemplate } from '../src/main/application-menu';

function collectRoles(items: readonly MenuItemConstructorOptions[]): string[] {
  return items.flatMap((item) => {
    const nested = Array.isArray(item.submenu) ? collectRoles(item.submenu) : [];
    return item.role ? [item.role, ...nested] : nested;
  });
}

describe('application menu', () => {
  test('keeps developer tools but disables host reload and close accelerators on every platform', () => {
    for (const platform of ['darwin', 'win32', 'linux'] as const) {
      const template = createApplicationMenuTemplate(false, platform)!;
      expect(collectRoles(template)).toContain('toggleDevTools');
      const items = template.flatMap((item) => (Array.isArray(item.submenu) ? item.submenu : []));
      for (const role of ['close', 'reload', 'forceReload', 'resetZoom', 'zoomIn', 'zoomOut'])
        expect(items.find((item) => item.role === role)?.registerAccelerator).toBe(false);
    }
  });

  test('removes reload and DevTools commands from packaged builds', () => {
    const template = createApplicationMenuTemplate(true, 'darwin');
    expect(template).toBeDefined();
    const roles = collectRoles(template!);

    expect(roles).not.toContain('reload');
    expect(roles).not.toContain('forceReload');
    expect(roles).not.toContain('toggleDevTools');
    expect(roles).toContain('editMenu');
    expect(roles).toContain('windowMenu');
    expect(roles).toContain('togglefullscreen');
  });
});

import { WindowsMenuService } from '../src/main/windows-menu';
import type { BrowserWindow, WebContents } from 'electron';
function menuHarness(packaged = false, platform: NodeJS.Platform = 'win32') {
  const calls: string[] = [];
  let guestRegistered = true;
  function contents(id: number) {
    let destroyed = false;
    let zoom = 0;
    return {
      id,
      isDestroyed: () => destroyed,
      destroy: () => {
        destroyed = true;
      },
      focus: () => calls.push(`${id}:focus`),
      ...Object.fromEntries(
        [
          'undo',
          'redo',
          'cut',
          'copy',
          'paste',
          'delete',
          'selectAll',
          'reload',
          'reloadIgnoringCache',
          'toggleDevTools',
        ].map((command) => [command, () => calls.push(`${id}:${command}`)]),
      ),
      getZoomLevel: () => zoom,
      setZoomLevel: (value: number) => {
        zoom = value;
      },
    } as unknown as WebContents;
  }
  const owner = contents(1);
  const guest = contents(2);
  let maximized = false;
  let fullScreen = false;
  const window = {
    webContents: owner,
    isDestroyed: () => false,
    close: () => calls.push('close-handshake'),
    minimize: () => calls.push('minimize'),
    isMaximized: () => maximized,
    maximize: () => {
      maximized = true;
    },
    unmaximize: () => {
      maximized = false;
    },
    isFullScreen: () => fullScreen,
    setFullScreen: (value: boolean) => {
      fullScreen = value;
    },
  } as unknown as BrowserWindow;
  const service = new WindowsMenuService({
    packaged,
    platform,
    window: () => window,
    quit: () => calls.push('quit-handshake'),
    target: (sender, id) => {
      if (sender !== owner || id !== guest.id || !guestRegistered)
        throw new Error('unregistered guest');
      return guest;
    },
  });
  return {
    service,
    owner,
    guest,
    window,
    calls,
    unregister: () => {
      guestRegistered = false;
    },
  };
}
describe('Windows custom menu commands', () => {
  test('rejects unknown commands, other senders, stale sessions and duplicate execution', () => {
    const h = menuHarness();
    const first = h.service.begin(h.owner, undefined);
    const second = h.service.begin(h.owner, undefined);
    expect(() => h.service.execute(h.owner, first.sessionId, 'copy')).toThrow();
    expect(() => h.service.execute(h.guest, second.sessionId, 'copy')).toThrow();
    expect(() => h.service.execute(h.owner, second.sessionId, 'executeJavaScript')).toThrow();
    h.service.execute(h.owner, second.sessionId, 'copy');
    expect(h.calls).toEqual(['1:focus', '1:copy']);
    expect(() => h.service.execute(h.owner, second.sessionId, 'copy')).toThrow();
  });
  test('enforces packaged and platform restrictions in both state and dispatch', () => {
    const h = menuHarness(true);
    const state = h.service.begin(h.owner, undefined);
    for (const command of ['reload', 'forceReload', 'toggleDevTools']) {
      expect(state.commands).not.toContain(command);
      expect(() => h.service.execute(h.owner, state.sessionId, command)).toThrow();
    }
    const other = menuHarness(false, 'linux');
    expect(() => other.service.begin(other.owner, undefined)).toThrow();
    expect(h.calls).toEqual([]);
  });
  test('pins editing to a registered guest without falling back after target loss', () => {
    const h = menuHarness();
    for (const command of ['copy', 'paste', 'undo']) {
      h.service.execute(h.owner, h.service.begin(h.owner, h.guest.id).sessionId, command);
    }
    expect(h.calls).toEqual(['2:focus', '2:copy', '2:focus', '2:paste', '2:focus', '2:undo']);
    const state = h.service.begin(h.owner, h.guest.id);
    h.unregister();
    expect(() => h.service.execute(h.owner, state.sessionId, 'copy')).toThrow();
    expect(() => h.service.begin(h.owner, 999)).toThrow();
    expect(() => h.service.begin(h.owner, NaN)).toThrow();
    expect(h.calls).toHaveLength(6);
  });
  test('rejects destroyed editing targets', () => {
    const h = menuHarness();
    const state = h.service.begin(h.owner, h.guest.id);
    h.guest.destroy();
    expect(() => h.service.execute(h.owner, state.sessionId, 'paste')).toThrow();
    expect(h.calls).toEqual([]);
  });
  test('uses existing close and quit handshakes and toggles window state', () => {
    const h = menuHarness();
    for (const command of ['close', 'quit', 'minimize', 'zoom', 'togglefullscreen'])
      h.service.execute(h.owner, h.service.begin(h.owner, undefined).sessionId, command);
    expect(h.calls).toEqual(['close-handshake', 'quit-handshake', 'minimize']);
    expect(h.window.isMaximized()).toBe(true);
    expect(h.window.isFullScreen()).toBe(true);
    h.service.execute(h.owner, h.service.begin(h.owner, undefined).sessionId, 'zoom');
    expect(h.window.isMaximized()).toBe(false);
  });
  test('keeps native zoom increments and developer command targets', () => {
    const h = menuHarness();
    h.service.execute(h.owner, h.service.begin(h.owner, undefined).sessionId, 'zoomIn');
    expect(h.owner.getZoomLevel()).toBe(0.5);
    h.service.execute(h.owner, h.service.begin(h.owner, undefined).sessionId, 'resetZoom');
    expect(h.owner.getZoomLevel()).toBe(0);
    h.service.execute(h.owner, h.service.begin(h.owner, undefined).sessionId, 'forceReload');
    expect(h.calls).toEqual(['1:reloadIgnoringCache']);
  });
});
