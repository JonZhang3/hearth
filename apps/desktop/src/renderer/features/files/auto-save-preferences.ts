export type AutoSaveMode = 'off' | 'after-delay' | 'on-focus-change' | 'on-window-change';

export const AUTO_SAVE_MODE_STORAGE_KEY = 'hearth-auto-save-mode';
export const AUTO_SAVE_DELAY_STORAGE_KEY = 'hearth-auto-save-delay-ms';
export const DEFAULT_AUTO_SAVE_DELAY_MS = 1_000;
export const MIN_AUTO_SAVE_DELAY_MS = 100;
export const MAX_AUTO_SAVE_DELAY_MS = 60_000;

/** Clamps an Auto Save delay to the supported, bounded persistence interval. */
export function clampAutoSaveDelay(value: number): number {
  if (!Number.isFinite(value)) return DEFAULT_AUTO_SAVE_DELAY_MS;
  return Math.min(MAX_AUTO_SAVE_DELAY_MS, Math.max(MIN_AUTO_SAVE_DELAY_MS, Math.round(value)));
}

/** Reads a validated Auto Save mode without requiring persistent storage. */
export function readStoredAutoSaveMode(storage?: Pick<Storage, 'getItem'>): AutoSaveMode {
  try {
    const value =
      storage?.getItem(AUTO_SAVE_MODE_STORAGE_KEY) ??
      (typeof window === 'undefined'
        ? null
        : window.localStorage.getItem(AUTO_SAVE_MODE_STORAGE_KEY));
    if (
      value === 'off' ||
      value === 'after-delay' ||
      value === 'on-focus-change' ||
      value === 'on-window-change'
    )
      return value;
  } catch {
    // Auto Save remains disabled when persistence is unavailable.
  }
  return 'off';
}

/** Reads and bounds the persisted Auto Save delay. */
export function readStoredAutoSaveDelay(storage?: Pick<Storage, 'getItem'>): number {
  try {
    const value =
      storage?.getItem(AUTO_SAVE_DELAY_STORAGE_KEY) ??
      (typeof window === 'undefined'
        ? null
        : window.localStorage.getItem(AUTO_SAVE_DELAY_STORAGE_KEY));
    if (value !== null && value.trim() !== '') return clampAutoSaveDelay(Number(value));
  } catch {
    // The default delay remains available without storage.
  }
  return DEFAULT_AUTO_SAVE_DELAY_MS;
}

/** Persists one Auto Save preference while keeping the live setting usable on failure. */
export function writeAutoSavePreference(
  key: string,
  value: string,
  storage?: Pick<Storage, 'setItem'>,
): void {
  try {
    (storage ?? window.localStorage).setItem(key, value);
  } catch {
    // The current Renderer session still uses the selected preference.
  }
}
