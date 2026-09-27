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
  test('keeps the Electron development menu unchanged', () => {
    expect(createApplicationMenuTemplate(false, 'darwin')).toBeUndefined();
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
