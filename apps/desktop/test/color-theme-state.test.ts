import { describe, expect, test } from 'bun:test';
import { COLOR_THEMES, loadSyntaxTheme } from '@hearth/ui/lib/color-themes';
import {
  APPEARANCE_STORAGE_KEY,
  STARTUP_APPEARANCE_STORAGE_KEY,
  applyAppearance,
  normalizeThemeColor,
  readAppearance,
  resolveAppearance,
  saveAppearance,
  updateAppearanceColor,
} from '../src/renderer/theme/color-theme-state';

describe('color theme preferences', () => {
  test('provides twelve paired palettes with loadable syntax and opaque ANSI colors', async () => {
    expect(COLOR_THEMES).toHaveLength(12);
    expect(new Set(COLOR_THEMES.map((theme) => theme.id)).size).toBe(12);
    for (const theme of COLOR_THEMES)
      for (const mode of ['light', 'dark'] as const) {
        const palette = theme[mode];
        expect((await loadSyntaxTheme(palette.syntax)).default.name).toBe(palette.syntax);
        for (const color of [
          palette.accent,
          palette.background,
          palette.foreground,
          ...Object.values(palette.ansi),
        ])
          expect(color).toMatch(/^#[0-9a-f]{6}$/i);
      }
  });

  test('normalizes Hex and rejects CSS, transparent colors, and incomplete input', () => {
    expect(normalizeThemeColor(' #AbC ')).toBe('#aabbcc');
    expect(normalizeThemeColor('#ABCDEF')).toBe('#abcdef');
    for (const value of ['#12', '#1234', '#12345678', 'red', 'var(--foreground)', null])
      expect(normalizeThemeColor(value)).toBeUndefined();
  });

  test('migrates absent or corrupt preferences and filters unknown palettes and invalid colors', () => {
    const read = (value: string | null) => readAppearance({ getItem: () => value });
    expect(read(null)).toEqual({ series: 'hearth', overrides: {} });
    expect(read('{')).toEqual(read(null));
    expect(
      read(
        JSON.stringify({
          series: 'removed',
          overrides: {
            github: { light: { accent: '#ABC', background: 'red' } },
            removed: { dark: { accent: '#fff' } },
          },
        }),
      ),
    ).toEqual({ series: 'hearth', overrides: { github: { light: { accent: '#aabbcc' } } } });
  });

  test('persists isolated family and mode overrides and scopes both reset actions', () => {
    let state = readAppearance({ getItem: () => null });
    state = updateAppearanceColor(state, 'light', 'accent', '#123456');
    state = updateAppearanceColor(state, 'dark', 'background', '#223344');
    state = updateAppearanceColor({ ...state, series: 'github' }, 'light', 'foreground', '#334455');
    const entries = new Map<string, string>();
    saveAppearance(state, {
      setItem: (key, value) => {
        entries.set(key, value);
      },
    });
    expect(readAppearance({ getItem: (key) => entries.get(key) ?? null })).toEqual(state);
    expect(JSON.parse(entries.get(STARTUP_APPEARANCE_STORAGE_KEY)!)).toEqual({
      light: { background: '#ffffff', foreground: '#334455' },
      dark: { background: '#24292e', foreground: '#e1e4e8' },
    });
    expect(entries.has(APPEARANCE_STORAGE_KEY)).toBe(true);
    state = updateAppearanceColor(state, 'light', 'foreground');
    expect(resolveAppearance(state, 'light').custom).toBe(false);
    state = updateAppearanceColor({ ...state, series: 'hearth' }, 'dark');
    expect(resolveAppearance(state, 'dark').custom).toBe(false);
    expect(resolveAppearance(state, 'light').colors.accent).toBe('#123456');
  });

  test('clears stale variables when restoring Hearth and derives readable accent text', () => {
    const variables = new Map<string, string>();
    const root = {
      style: {
        setProperty: (key: string, value: string) => {
          variables.set(key, value);
        },
        removeProperty: (key: string) => {
          variables.delete(key);
        },
      },
    } as unknown as HTMLElement;
    const defaults = readAppearance({ getItem: () => null });
    applyAppearance({ ...defaults, series: 'catppuccin' }, 'dark', root);
    expect(variables.get('--background')).toBe('#1e1e2e');
    const lightAccent = updateAppearanceColor(defaults, 'light', 'accent', '#ffffff');
    expect(resolveAppearance(lightAccent, 'light').tokens['primary-foreground']).toBe('#000000');
    applyAppearance(lightAccent, 'light', root);
    expect(variables.get('--primary')).toBe('#ffffff');
    expect(variables.has('--card')).toBe(false);
    expect(
      resolveAppearance(updateAppearanceColor(defaults, 'light', 'accent', '#000000'), 'light')
        .tokens['primary-foreground'],
    ).toBe('#ffffff');
    applyAppearance(defaults, 'light', root);
    expect(variables.size).toBe(0);
  });
});
