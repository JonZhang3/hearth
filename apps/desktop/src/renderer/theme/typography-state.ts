export const DEFAULT_UI_FONT_SIZE = 14;
export const MIN_UI_FONT_SIZE = 11;
export const MAX_UI_FONT_SIZE = 16;
export const DEFAULT_CODE_FONT_SIZE = 14;
export const MIN_CODE_FONT_SIZE = 8;
export const MAX_CODE_FONT_SIZE = 24;

export const UI_FONT_SIZE_STORAGE_KEY = 'hearth-ui-font-size';
export const CODE_FONT_SIZE_STORAGE_KEY = 'hearth-code-font-size';
export const UI_FONT_FAMILIES_STORAGE_KEY = 'hearth-ui-font-families';
export const CODE_FONT_FAMILIES_STORAGE_KEY = 'hearth-code-font-families';

export const DEFAULT_UI_FONT_FAMILY = 'ui-sans-serif, system-ui, sans-serif';
export const DEFAULT_CODE_FONT_FAMILY =
  'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace';

type TypographyStorage = Pick<Storage, 'getItem' | 'setItem'>;
type TypographyRoot = Pick<HTMLElement, 'style'>;

/** Keeps each entry a literal family name rather than accepting CSS declarations or lists. */
export function normalizeFontFamilies(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  const seen = new Set<string>();
  return value.flatMap((entry) => {
    if (typeof entry !== 'string') return [];
    const family = entry.trim();
    const key = family.toLowerCase();
    if (!family || /[\u0000-\u001f\u007f]/.test(family) || seen.has(key)) return [];
    seen.add(key);
    return [family];
  });
}

/** Quotes names individually so commas, quotes, and backslashes cannot change the CSS stack. */
export function fontFamilyStack(families: readonly string[], fallback: string): string {
  const names = normalizeFontFamilies(families).map(
    (family) => `"${family.replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`,
  );
  return [...names, fallback].filter(Boolean).join(', ');
}

/** Missing or malformed preferences preserve the surface's existing default fonts. */
export function readStoredFontFamilies(
  key: typeof UI_FONT_FAMILIES_STORAGE_KEY | typeof CODE_FONT_FAMILIES_STORAGE_KEY,
  storage?: TypographyStorage,
): string[] {
  try {
    const raw = (storage ?? window.localStorage).getItem(key);
    return raw ? normalizeFontFamilies(JSON.parse(raw)) : [];
  } catch {
    return [];
  }
}

/** Applies family preferences independently from sizes, retaining platform fallback fonts. */
export function applyFontFamilies(
  ui: readonly string[],
  code: readonly string[],
  root: TypographyRoot = document.documentElement,
): void {
  root.style.setProperty('--ui-font-family', fontFamilyStack(ui, DEFAULT_UI_FONT_FAMILY));
  // UI identifiers retain their monospace default while following the UI preference.
  root.style.setProperty(
    '--ui-monospace-font-family',
    fontFamilyStack(ui, DEFAULT_CODE_FONT_FAMILY),
  );
  root.style.setProperty('--code-font-family', fontFamilyStack(code, DEFAULT_CODE_FONT_FAMILY));
}

/** Persistence failure does not prevent the live in-memory preference from taking effect. */
export function writeStoredFontFamilies(
  key: typeof UI_FONT_FAMILIES_STORAGE_KEY | typeof CODE_FONT_FAMILIES_STORAGE_KEY,
  families: readonly string[],
  storage?: TypographyStorage,
): void {
  try {
    (storage ?? window.localStorage).setItem(key, JSON.stringify(normalizeFontFamilies(families)));
  } catch {
    // Keep the current session usable when local preference storage is unavailable.
  }
}

/** Restricts a font-size preference to an integer supported by its visual surface. */
export function clampFontSize(value: number, minimum: number, maximum: number): number {
  const integer = Number.isFinite(value) ? Math.round(value) : minimum;
  return Math.min(maximum, Math.max(minimum, integer));
}

/** Reads one persisted integer preference and rejects malformed or out-of-range values. */
function readStoredFontSize(
  storageKey: string,
  fallback: number,
  minimum: number,
  maximum: number,
  storage?: TypographyStorage,
): number {
  try {
    const raw =
      storage?.getItem(storageKey) ??
      (typeof window === 'undefined' ? null : window.localStorage.getItem(storageKey));
    if (raw === null || raw.trim() === '') return fallback;
    const value = Number(raw);
    if (Number.isInteger(value) && value >= minimum && value <= maximum) return value;
  } catch {
    // The default remains usable when Renderer preference storage is unavailable.
  }
  return fallback;
}

/** Returns the persisted UI font size or the product default. */
export function readStoredUiFontSize(storage?: TypographyStorage): number {
  return readStoredFontSize(
    UI_FONT_SIZE_STORAGE_KEY,
    DEFAULT_UI_FONT_SIZE,
    MIN_UI_FONT_SIZE,
    MAX_UI_FONT_SIZE,
    storage,
  );
}

/** Returns the persisted code font size or the product default. */
export function readStoredCodeFontSize(storage?: TypographyStorage): number {
  return readStoredFontSize(
    CODE_FONT_SIZE_STORAGE_KEY,
    DEFAULT_CODE_FONT_SIZE,
    MIN_CODE_FONT_SIZE,
    MAX_CODE_FONT_SIZE,
    storage,
  );
}

/** Applies both live typography preferences without changing root layout dimensions. */
export function applyTypography(
  uiFontSize: number,
  codeFontSize: number,
  root: TypographyRoot = document.documentElement,
): void {
  root.style.setProperty('--ui-font-size', `${uiFontSize}px`);
  root.style.setProperty('--code-font-size', `${codeFontSize}px`);
}

/** Persists one validated font-size preference without making storage mandatory. */
export function writeStoredFontSize(
  storageKey: typeof UI_FONT_SIZE_STORAGE_KEY | typeof CODE_FONT_SIZE_STORAGE_KEY,
  value: number,
  storage?: TypographyStorage,
): void {
  try {
    (storage ?? window.localStorage).setItem(storageKey, String(value));
  } catch {
    // The in-memory preference remains active when persistence is unavailable.
  }
}
