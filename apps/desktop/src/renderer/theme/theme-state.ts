export type Theme = 'light' | 'dark' | 'system';
export type ResolvedTheme = 'light' | 'dark';

export const THEME_STORAGE_KEY = 'hearth-theme';
export const SYSTEM_DARK_QUERY = '(prefers-color-scheme: dark)';

type ThemeStorage = Pick<Storage, 'getItem' | 'setItem'>;

/** Returns a persisted theme only when it matches the supported values. */
export function readStoredTheme(storage?: ThemeStorage): Theme {
  try {
    const value =
      storage?.getItem(THEME_STORAGE_KEY) ??
      (typeof window === 'undefined' ? null : window.localStorage.getItem(THEME_STORAGE_KEY));
    if (value === 'light' || value === 'dark' || value === 'system') return value;
  } catch {
    // An unavailable preference store must not prevent Renderer startup.
  }
  return 'system';
}

/** Resolves an explicit or system-backed preference to the active color mode. */
export function resolveTheme(theme: Theme, systemPrefersDark: boolean): ResolvedTheme {
  return theme === 'dark' || (theme === 'system' && systemPrefersDark) ? 'dark' : 'light';
}

/** Applies the resolved color mode to the document root. */
export function applyTheme(theme: Theme): ResolvedTheme {
  const systemPrefersDark = window.matchMedia(SYSTEM_DARK_QUERY).matches;
  const resolvedTheme = resolveTheme(theme, systemPrefersDark);
  document.documentElement.classList.toggle('dark', resolvedTheme === 'dark');
  document.documentElement.style.colorScheme = resolvedTheme;
  return resolvedTheme;
}

/** Persists a theme without making storage availability a UI requirement. */
export function writeStoredTheme(theme: Theme, storage?: ThemeStorage): void {
  try {
    (storage ?? window.localStorage).setItem(THEME_STORAGE_KEY, theme);
  } catch {
    // The in-memory preference remains active when persistence is unavailable.
  }
}
