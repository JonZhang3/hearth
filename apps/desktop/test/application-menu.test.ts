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
