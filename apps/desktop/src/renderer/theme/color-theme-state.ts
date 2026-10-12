import {
  COLOR_THEMES,
  getColorTheme,
  type ColorField,
  type ColorMode,
} from '@hearth/ui/lib/color-themes';

export const APPEARANCE_STORAGE_KEY = 'hearth-appearance';
export const STARTUP_APPEARANCE_STORAGE_KEY = 'hearth-appearance-startup';
export interface ColorOverrides {
  accent?: string;
  background?: string;
  foreground?: string;
}
export interface AppearancePreferences {
  series: string;
  overrides: Record<string, Partial<Record<ColorMode, ColorOverrides>>>;
}

/** Accepts only opaque Hex colors, keeping user input out of CSS syntax. */
export function normalizeThemeColor(value: unknown): string | undefined {
  if (typeof value !== 'string') return;
  const hex = value.trim().toLowerCase();
  if (/^#[0-9a-f]{6}$/.test(hex)) return hex;
  if (/^#[0-9a-f]{3}$/.test(hex)) return '#' + [...hex.slice(1)].map((c) => c + c).join('');
}

export function readAppearance(storage?: Pick<Storage, 'getItem'>): AppearancePreferences {
  const defaults: AppearancePreferences = { series: 'hearth', overrides: {} };
  try {
    const raw = JSON.parse(
      (storage ?? window.localStorage).getItem(APPEARANCE_STORAGE_KEY) ?? 'null',
    );
    if (!raw || typeof raw !== 'object') return defaults;
    const result: AppearancePreferences = { series: getColorTheme(raw.series).id, overrides: {} };
    for (const theme of COLOR_THEMES) {
      for (const mode of ['light', 'dark'] as const) {
        const values = raw.overrides?.[theme.id]?.[mode];
        const colors: ColorOverrides = {};
        for (const field of ['accent', 'background', 'foreground'] as const) {
          const value = normalizeThemeColor(values?.[field]);
          if (value) colors[field] = value;
        }
        if (Object.keys(colors).length) (result.overrides[theme.id] ??= {})[mode] = colors;
      }
    }
    return result;
  } catch {
    return defaults;
  }
}

function mix(background: string, foreground: string, amount: number): string {
  const channels = [1, 3, 5].map((index) => {
    const a = parseInt(background.slice(index, index + 2), 16);
    const b = parseInt(foreground.slice(index, index + 2), 16);
    return Math.round(a + (b - a) * amount)
      .toString(16)
      .padStart(2, '0');
  });
  return '#' + channels.join('');
}

/** Picks the button text with the higher WCAG contrast against the accent. */
function accentText(color: string): string {
  const rgb = [1, 3, 5]
    .map((i) => parseInt(color.slice(i, i + 2), 16) / 255)
    .map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
  const luminance = rgb[0]! * 0.2126 + rgb[1]! * 0.7152 + rgb[2]! * 0.0722;
  return luminance > 0.179 ? '#000000' : '#ffffff';
}

export function resolveAppearance(preferences: AppearancePreferences, mode: ColorMode) {
  const theme = getColorTheme(preferences.series);
  const overrides = preferences.overrides[theme.id]?.[mode] ?? {};
  const colors = { ...theme[mode], ...overrides };
  const { background: bg, foreground: fg, accent } = colors;
  // Explicit palette text stays stable when only neutral surfaces are customized.
  const primaryForeground = overrides.accent
    ? accentText(accent)
    : (colors.onPrimary ?? accentText(accent));
  const card = mix(bg, fg, 0.03),
    muted = mix(bg, fg, 0.06),
    hover = mix(bg, fg, 0.08);
  const border = mix(bg, fg, 0.14),
    secondaryText = mix(bg, fg, 0.6);
  const tokens: Record<string, string> = {
    background: bg,
    foreground: fg,
    card,
    'card-foreground': fg,
    popover: card,
    'popover-foreground': fg,
    primary: accent,
    'primary-foreground': primaryForeground,
    // An opaque hover moves away from the text color, preserving contrast on every surface.
    ...(theme.id !== 'hearth'
      ? { 'primary-hover': mix(accent, accentText(primaryForeground), 0.08) }
      : {}),
    secondary: muted,
    'secondary-foreground': fg,
    muted,
    'muted-foreground': secondaryText,
    accent: hover,
    'accent-foreground': fg,
    border,
    input: border,
    ring: accent,
    sidebar: card,
    'sidebar-foreground': secondaryText,
    'sidebar-primary': accent,
    'sidebar-primary-foreground': primaryForeground,
    'sidebar-accent': hover,
    'sidebar-hover': muted,
    'sidebar-accent-foreground': fg,
    'sidebar-border': border,
    'sidebar-ring': accent,
    selection: mix(bg, accent, mode === 'dark' ? 0.56 : 0.4),
    'selection-inactive': mix(bg, accent, mode === 'dark' ? 0.32 : 0.24),
  };
  return { colors, tokens, custom: Object.keys(overrides).length > 0 };
}

/** Clears the previous palette before applying another, preserving the original Hearth defaults. */
export function applyAppearance(
  preferences: AppearancePreferences,
  mode: ColorMode,
  root = document.documentElement,
): void {
  const { tokens, custom } = resolveAppearance(preferences, mode);
  root.style.removeProperty('--primary-hover');
  for (const key of Object.keys(tokens)) root.style.removeProperty('--' + key);
  if (preferences.series !== 'hearth' || custom) {
    const overrides = preferences.overrides[preferences.series]?.[mode];
    // An accent-only edit retains Hearth's established neutral surfaces.
    const accentOnly =
      preferences.series === 'hearth' && !overrides?.background && !overrides?.foreground;
    const accentTokens = new Set([
      'primary',
      'primary-foreground',
      'ring',
      'sidebar-primary',
      'sidebar-primary-foreground',
      'sidebar-ring',
      'selection',
      'selection-inactive',
    ]);
    for (const [key, value] of Object.entries(tokens))
      if (!accentOnly || accentTokens.has(key)) root.style.setProperty('--' + key, value);
  }
}

export function saveAppearance(
  preferences: AppearancePreferences,
  storage?: Pick<Storage, 'setItem'>,
): void {
  try {
    const target = storage ?? window.localStorage;
    target.setItem(APPEARANCE_STORAGE_KEY, JSON.stringify(preferences));
    target.setItem(
      STARTUP_APPEARANCE_STORAGE_KEY,
      JSON.stringify({
        ...Object.fromEntries(
          (['light', 'dark'] as const).map((mode) => {
            const { background, foreground } = resolveAppearance(preferences, mode).colors;
            return [mode, { background, foreground }];
          }),
        ),
      }),
    );
  } catch {
    /* Live preferences remain usable when storage is unavailable. */
  }
}

/** Resets are scoped to one family and mode; other customized palettes are retained. */
export function updateAppearanceColor(
  preferences: AppearancePreferences,
  mode: ColorMode,
  field?: ColorField,
  value?: string,
): AppearancePreferences {
  const colors = { ...preferences.overrides[preferences.series]?.[mode] };
  if (!field) for (const key of Object.keys(colors)) delete colors[key as ColorField];
  else if (value) colors[field] = value;
  else delete colors[field];
  return {
    ...preferences,
    overrides: {
      ...preferences.overrides,
      [preferences.series]: { ...preferences.overrides[preferences.series], [mode]: colors },
    },
  };
}
