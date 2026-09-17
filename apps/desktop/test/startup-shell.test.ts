import { describe, expect, test } from 'bun:test';

import { THEME_STORAGE_KEY } from '../src/renderer/theme/theme-state';

describe('desktop startup shell', () => {
  test('applies the persisted theme before loading React and renders the animated logo', async () => {
    const html = await Bun.file(new URL('../index.html', import.meta.url)).text();
    const themeBootstrap = html.indexOf(`localStorage.getItem('${THEME_STORAGE_KEY}')`);
    const rendererEntry = html.indexOf('/src/renderer/index.tsx');

    expect(themeBootstrap).toBeGreaterThan(-1);
    expect(themeBootstrap).toBeLessThan(rendererEntry);
    expect(html).toContain('id="startup-splash"');
    expect(html).toContain('./assets/logo-animated.svg');
    expect(html).toContain('@media (prefers-reduced-motion: reduce)');
  });
});
