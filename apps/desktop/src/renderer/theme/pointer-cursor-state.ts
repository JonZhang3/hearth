export const POINTER_CURSOR_STORAGE_KEY = 'hearth-pointer-cursor';

type PointerCursorStorage = Pick<Storage, 'getItem' | 'setItem'>;
type PointerCursorRoot = Pick<HTMLElement, 'dataset'>;

/** Reads whether enabled interactive elements should use the pointer cursor. */
export function readStoredPointerCursor(storage?: Pick<PointerCursorStorage, 'getItem'>): boolean {
  try {
    const value =
      storage?.getItem(POINTER_CURSOR_STORAGE_KEY) ??
      (typeof window === 'undefined'
        ? null
        : window.localStorage.getItem(POINTER_CURSOR_STORAGE_KEY));
    if (value === 'false') return false;
    if (value === 'true') return true;
  } catch {
    // The product default remains active when Renderer preference storage is unavailable.
  }
  return true;
}

/** Applies the pointer-cursor preference to every Renderer portal through the root element. */
export function applyPointerCursor(
  enabled: boolean,
  root: PointerCursorRoot = document.documentElement,
): void {
  root.dataset.pointerCursor = enabled ? 'enabled' : 'disabled';
}

/** Persists the pointer-cursor preference without blocking its live update. */
export function writeStoredPointerCursor(
  enabled: boolean,
  storage?: Pick<PointerCursorStorage, 'setItem'>,
): void {
  try {
    (storage ?? window.localStorage).setItem(POINTER_CURSOR_STORAGE_KEY, String(enabled));
  } catch {
    // The in-memory preference remains active when persistence is unavailable.
  }
}
