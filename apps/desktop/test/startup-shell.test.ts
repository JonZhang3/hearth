import { describe, expect, test } from 'bun:test';
import { runInNewContext } from 'node:vm';

import { THEME_STORAGE_KEY } from '../src/renderer/theme/theme-state';

describe('desktop startup shell', () => {
  test('keeps startup foreground out of the application-wide color cascade', async () => {
    const html = await Bun.file(new URL('../index.html', import.meta.url)).text();
    const styles = html.match(/<style>([\s\S]*?)<\/style>/)![1]!;
    const body = styles.match(/html,\s*body\s*\{([^}]+)\}/)![1]!;
    const splash = styles.match(/#startup-splash\s*\{([^}]+)\}/)![1]!;
    expect(body).not.toMatch(/(?:^|;)\s*color\s*:/);
    expect(splash).toContain('color: var(--startup-foreground, inherit)');
  });

  test('uses the selected palette before React without losing mode on a corrupt snapshot', async () => {
    const html = await Bun.file(new URL('../index.html', import.meta.url)).text();
    const script = html.match(/<script>([\s\S]*?)<\/script>/)![1]!;
    for (const snapshot of [
      JSON.stringify({ light: { background: '#eff1f5', foreground: '#4c4f69' } }),
      '{',
    ]) {
      const variables = new Map<string, string>();
      let dark: unknown;
      const style: Record<string, unknown> = {
        setProperty: (key: string, value: string) => variables.set(key, value),
      };
      runInNewContext(script, {
        localStorage: {
          getItem: (key: string) => (key === THEME_STORAGE_KEY ? 'light' : snapshot),
        },
        matchMedia: () => ({ matches: true }),
        document: {
          documentElement: {
            classList: {
              toggle: (_key: string, value: boolean) => {
                dark = value;
              },
            },
            style,
          },
        },
      });
      expect(dark).toBe(false);
      expect(style.colorScheme).toBe('light');
      expect(variables.get('--startup-background')).toBe(snapshot === '{' ? undefined : '#eff1f5');
    }
  });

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
