import type { SystemScrollbarVisibility } from '@hearth/contracts';

export type ScrollbarPreference = 'system' | 'always' | 'when-scrolling';
export type ResolvedScrollbarVisibility = SystemScrollbarVisibility;

export const SCROLLBAR_PREFERENCE_STORAGE_KEY = 'hearth-scrollbar-visibility';
export const SCROLLBAR_IDLE_DELAY_MS = 800;

/** Keeps the interaction track large enough for native and custom scrollbars. */
export const SCROLLBAR_TRACK_SIZE = 12;
/** Keeps the visible thumb centered inside the shared interaction track. */
export const SCROLLBAR_THUMB_SIZE = 6;

type ScrollbarStorage = Pick<Storage, 'getItem' | 'setItem'>;

/** Reads only supported scrollbar preferences and otherwise follows the system. */
export function readStoredScrollbarPreference(
  storage?: Pick<ScrollbarStorage, 'getItem'>,
): ScrollbarPreference {
  try {
    const value =
      storage?.getItem(SCROLLBAR_PREFERENCE_STORAGE_KEY) ??
      (typeof window === 'undefined'
        ? null
        : window.localStorage.getItem(SCROLLBAR_PREFERENCE_STORAGE_KEY));
    if (value === 'system' || value === 'always' || value === 'when-scrolling') return value;
  } catch {
    // System behavior remains the safe default when persistence is unavailable.
  }
  return 'system';
}

/** Resolves an explicit preference against the latest platform policy. */
export function resolveScrollbarVisibility(
  preference: ScrollbarPreference,
  systemVisibility: SystemScrollbarVisibility,
): ResolvedScrollbarVisibility {
  if (preference === 'always') return 'always';
  if (preference === 'when-scrolling') return 'transient';
  return systemVisibility;
}

/** Applies the resolved policy without changing scrollbar layout dimensions. */
export function applyScrollbarVisibility(
  visibility: ResolvedScrollbarVisibility,
  root: HTMLElement = document.documentElement,
): void {
  root.dataset.scrollbarVisibility = visibility;
}

/** Persists the explicit scrollbar preference without blocking the live update. */
export function writeStoredScrollbarPreference(
  preference: ScrollbarPreference,
  storage?: Pick<ScrollbarStorage, 'setItem'>,
): void {
  try {
    (storage ?? window.localStorage).setItem(SCROLLBAR_PREFERENCE_STORAGE_KEY, preference);
  } catch {
    // The in-memory preference remains active when persistence is unavailable.
  }
}
