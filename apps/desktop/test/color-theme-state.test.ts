import { resolveTheme } from '../src/renderer/theme/theme-state';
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

function contrastRatio(first: string, second: string): number {
  const luminance = (hex: string) =>
    [1, 3, 5]
      .map((index) => parseInt(hex.slice(index, index + 2), 16) / 255)
      .map((value) => (value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4))
      .reduce((sum, value, index) => sum + value * [0.2126, 0.7152, 0.0722][index]!, 0);
  const a = luminance(first);
  const b = luminance(second);
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
}

describe('color theme preferences', () => {
  test('popover text stays readable across every palette and mode', () => {
    for (const theme of COLOR_THEMES) {
      for (const mode of ['light', 'dark'] as const) {
        const { tokens } = resolveAppearance({ series: theme.id, overrides: {} }, mode);
        expect(
          contrastRatio(tokens.popover!, tokens['popover-foreground']!),
        ).toBeGreaterThanOrEqual(4.5);
      }
    }
  });

  test('popover lift respects custom polarity and preserves low-contrast user endpoints', () => {
    for (const mode of ['light', 'dark'] as const) {
      for (const [background, foreground] of [
        ['#444444', '#ffffff'],
        ['#eeeeee', '#222222'],
        ['#777777', '#888888'],
      ] as const) {
        let state = updateAppearanceColor(
          { series: 'hearth', overrides: {} },
          mode,
          'background',
          background,
        );
        state = updateAppearanceColor(state, mode, 'foreground', foreground);
        const { tokens } = resolveAppearance(state, mode);
        expect(tokens.background).toBe(background);
        expect(tokens.foreground).toBe(foreground);
        expect(tokens['popover-foreground']).toBe(foreground);
        expect(contrastRatio(tokens.popover!, foreground)).toBeGreaterThanOrEqual(
          Math.min(4.5, contrastRatio(background, foreground)),
        );
      }
    }
  });

  test('applies readable theme-specific primary text in both modes outside Hearth', () => {
    for (const theme of COLOR_THEMES.filter((theme) => theme.id !== 'hearth')) {
      for (const mode of ['light', 'dark'] as const) {
        const variables = new Map<string, string>();
        const root = {
          style: {
            setProperty: (key: string, value: string) => variables.set(key, value),
            removeProperty: (key: string) => variables.delete(key),
          },
        } as unknown as HTMLElement;
        applyAppearance({ series: theme.id, overrides: {} }, mode, root);
        const primary = variables.get('--primary')!;
        const text = variables.get('--primary-foreground')!;
        expect(text).toBe(theme[mode].onPrimary!);
        expect(text).toMatch(/^#[0-9a-f]{6}$/i);
        expect(variables.get('--sidebar-primary-foreground')).toBe(text);
        expect(contrastRatio(primary, text)).toBeGreaterThanOrEqual(4.5);
        expect(contrastRatio(variables.get('--primary-hover')!, text)).toBeGreaterThanOrEqual(
          contrastRatio(primary, text),
        );
      }
    }
  });

  test('uses light text for the refined One and Night Owl light primary surfaces', () => {
    for (const series of ['one', 'night-owl']) {
      const { tokens } = resolveAppearance({ series, overrides: {} }, 'light');
      expect(parseInt(tokens['primary-foreground']!.slice(1, 3), 16)).toBeGreaterThan(240);
      expect(contrastRatio(tokens.primary!, tokens['primary-foreground']!)).toBeGreaterThanOrEqual(
        4.5,
      );
    }
  });

  test('neutral edits preserve palette text while custom accents derive text and reset restores it', () => {
    for (const theme of COLOR_THEMES.filter((theme) => theme.id !== 'hearth')) {
      for (const mode of ['light', 'dark'] as const) {
        let state = { series: theme.id, overrides: {} };
        state = updateAppearanceColor(state, mode, 'background', '#112233');
        state = updateAppearanceColor(state, mode, 'foreground', '#aabbcc');
        expect(resolveAppearance(state, mode).tokens['primary-foreground']).toBe(
          theme[mode].onPrimary!,
        );
        for (const [accent, text] of [
          ['#ffffff', '#000000'],
          ['#000000', '#ffffff'],
        ]) {
          state = updateAppearanceColor(state, mode, 'accent', accent);
          const { tokens } = resolveAppearance(state, mode);
          expect(tokens['primary-foreground']).toBe(text);
          expect(tokens['sidebar-primary-foreground']).toBe(text);
        }
        state = updateAppearanceColor(state, mode, 'accent');
        expect(resolveAppearance(state, mode).tokens['primary-foreground']).toBe(
          theme[mode].onPrimary!,
        );
      }
    }
  });

  test('provides unique paired palettes with loadable syntax and opaque ANSI colors', async () => {
    expect(new Set(COLOR_THEMES.map((theme) => theme.id)).size).toBe(COLOR_THEMES.length);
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

  test('light derived text stays readable across palettes without replacing user colors', () => {
    for (const theme of COLOR_THEMES) {
      const { tokens } = resolveAppearance({ series: theme.id, overrides: {} }, 'light');
      for (const surface of ['background', 'card', 'muted', 'accent']) {
        expect(contrastRatio(tokens['muted-foreground']!, tokens[surface]!)).toBeGreaterThanOrEqual(
          4.5,
        );
        expect(contrastRatio(tokens['context-fill']!, tokens[surface]!)).toBeGreaterThanOrEqual(3);
      }
    }
    let preferences = updateAppearanceColor(
      { series: 'kanagawa', overrides: {} },
      'light',
      'background',
      '#eeeeee',
    );
    preferences = updateAppearanceColor(preferences, 'light', 'foreground', '#eeeeee');
    const { colors, tokens } = resolveAppearance(preferences, 'light');
    expect(colors.background).toBe('#eeeeee');
    expect(colors.foreground).toBe('#eeeeee');
    expect(tokens['muted-foreground']).toBe('#eeeeee');
    const restored = resolveAppearance(updateAppearanceColor(preferences, 'light'), 'light');
    expect(restored.colors).toEqual(COLOR_THEMES.find((theme) => theme.id === 'kanagawa')!.light);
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
    // Earlier palettes wrote a flat card color inline, masking the shared overlay surface.
    variables.set('--popover', '#303030');
    applyAppearance({ ...defaults, series: 'catppuccin' }, 'dark', root);
    expect(variables.get('--background')).toBe('#1e1e2e');
    expect(variables.get('--popover')).toBe(
      resolveAppearance({ ...defaults, series: 'catppuccin' }, 'dark').tokens.popover,
    );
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
    expect(variables.has('--background')).toBe(false);
    expect(contrastRatio(variables.get('--muted-foreground')!, '#faf9f5')).toBeGreaterThanOrEqual(
      4.5,
    );
    applyAppearance(defaults, 'dark', root);
    expect(variables.size).toBe(0);
  });
});

describe('desktop theme resolution', () => {
  test('keeps explicit light and dark choices independent of the system', () => {
    expect(resolveTheme('light', true)).toBe('light');
    expect(resolveTheme('dark', false)).toBe('dark');
  });

  test('resolves system theme from the active media query', () => {
    expect(resolveTheme('system', true)).toBe('dark');
    expect(resolveTheme('system', false)).toBe('light');
  });
});
