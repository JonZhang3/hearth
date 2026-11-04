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

function luminance(color: string): number {
  const rgb = [1, 3, 5]
    .map((i) => parseInt(color.slice(i, i + 2), 16) / 255)
    .map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
  return rgb[0]! * 0.2126 + rgb[1]! * 0.7152 + rgb[2]! * 0.0722;
}

function contrast(first: string, second: string): number {
  const a = luminance(first),
    b = luminance(second);
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
}

/** Adjusts only a derived color toward an endpoint until all reference colors remain readable. */
function readableColor(
  start: string,
  endpoint: string,
  surfaces: string[],
  minimum: number,
): string {
  for (let step = 0; step <= 100; step++) {
    const candidate = mix(start, endpoint, step / 100);
    if (surfaces.every((surface) => contrast(candidate, surface) >= minimum)) return candidate;
  }
  return endpoint;
}

/** Picks the button text with the higher WCAG contrast against the accent. */
function accentText(color: string): string {
  return luminance(color) > 0.179 ? '#000000' : '#ffffff';
}

const LIGHT_DERIVED_TOKENS = ['muted-foreground', 'skill-foreground', 'context-fill'] as const;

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
  // Custom colors can reverse a mode's polarity. Keep the lift subordinate to text contrast,
  // and never reduce an already low-contrast user choice further or replace its endpoints.
  const lightBackground = luminance(bg) > luminance(fg);
  const popover = readableColor(
    mix(bg, lightBackground ? '#ffffff' : fg, lightBackground ? 0.4 : 0.04),
    bg,
    [fg],
    Math.min(4.5, contrast(bg, fg)),
  );
  // The 8% foreground surface conservatively covers recessed surfaces and menu hover layers.
  // Include the lighter endpoint too so custom foreground/background polarity remains supported.
  const lightSurfaces = [bg, mix(bg, fg, 0.08), mix(bg, '#ffffff', 0.4)];
  const lightDerived: Record<string, string> =
    mode === 'light'
      ? {
          'muted-foreground': readableColor(secondaryText, fg, lightSurfaces, 4.5),
          'skill-foreground': readableColor(accent, fg, [mix(bg, accent, 0.1)], 4.5),
          'context-fill': readableColor(bg, fg, lightSurfaces, 3),
        }
      : {};
  const tokens: Record<string, string> = {
    background: bg,
    foreground: fg,
    card,
    'card-foreground': fg,
    popover,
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
    ...lightDerived,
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
  for (const key of LIGHT_DERIVED_TOKENS) root.style.removeProperty('--' + key);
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
  if (mode === 'light') {
    for (const key of LIGHT_DERIVED_TOKENS) root.style.setProperty('--' + key, tokens[key]!);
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
