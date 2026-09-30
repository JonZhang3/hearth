import { useSyncExternalStore } from 'react';
import {
  setShortcutOverrides,
  validateShortcutOverrides,
  shortcutConflicts,
  type ShortcutOverrides,
  type ShortcutPlatform,
} from './shortcut-registry';

export const SHORTCUT_STORAGE_KEY = 'hearth-shortcuts-v1';
interface Preferences {
  version: 1;
  platforms: Partial<Record<ShortcutPlatform, ShortcutOverrides>>;
}
let preferences: Preferences = { version: 1, platforms: {} };
let revision = 0;
const listeners = new Set<() => void>();
export let shortcutRecording = false;
export function setShortcutRecording(value: boolean): void {
  shortcutRecording = value;
  window.dispatchEvent(new Event('hearth-shortcut-context'));
}
function publish(): void {
  setShortcutOverrides(
    preferences.platforms[window.hearth.getPlatform() as ShortcutPlatform] ?? {},
  );
  revision++;
  listeners.forEach((listener) => listener());
}
function validatedPlatform(value: unknown, platform: string): ShortcutOverrides {
  const result = validateShortcutOverrides(value);
  // Removing one bad override can expose a default-binding collision with another.
  let invalid: string[];
  do {
    invalid = Object.entries(result)
      .filter(
        ([id, chord]) =>
          chord && shortcutConflicts(id as keyof ShortcutOverrides, chord, platform, result).length,
      )
      .map(([id]) => id);
    invalid.forEach((id) => {
      delete result[id as keyof ShortcutOverrides];
    });
  } while (invalid.length);
  return result;
}
export function parseShortcutPreferences(raw: string | null): Preferences {
  try {
    const value = JSON.parse(raw ?? '{}');
    if (value.version !== 1 || !value.platforms) return { version: 1, platforms: {} };
    return {
      version: 1,
      platforms: Object.fromEntries(
        ['darwin', 'win32', 'linux'].map((platform) => [
          platform,
          validatedPlatform(value.platforms[platform], platform),
        ]),
      ),
    };
  } catch {
    return { version: 1, platforms: {} };
  }
}
/** Hydrates before installing listeners; storage changes use the same validation path. */
export function initializeShortcutPreferences(): () => void {
  try {
    preferences = parseShortcutPreferences(window.localStorage.getItem(SHORTCUT_STORAGE_KEY));
  } catch {
    /* Keep defaults when storage is unavailable. */
  }
  publish();
  const storage = (event: StorageEvent) => {
    if (event.key === SHORTCUT_STORAGE_KEY || event.key === null) {
      preferences = parseShortcutPreferences(event.newValue);
      publish();
    }
  };
  window.addEventListener('storage', storage);
  return () => window.removeEventListener('storage', storage);
}
export function writeShortcutPreferences(overrides: ShortcutOverrides): void {
  const validated = validateShortcutOverrides(overrides);
  if (Object.keys(validated).length !== Object.keys(overrides).length)
    throw new Error('Invalid shortcut configuration');
  const persisted = parseShortcutPreferences(window.localStorage.getItem(SHORTCUT_STORAGE_KEY));
  const next: Preferences = {
    version: 1,
    platforms: { ...persisted.platforms, [window.hearth.getPlatform()]: validated },
  };
  // Persist first so a failed write never pretends to have saved a preference.
  window.localStorage.setItem(SHORTCUT_STORAGE_KEY, JSON.stringify(next));
  preferences = next;
  publish();
}
export function getShortcutPreferences(): ShortcutOverrides {
  return preferences.platforms[window.hearth.getPlatform() as ShortcutPlatform] ?? {};
}
export function subscribeShortcuts(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
export function useShortcutPreferences(): ShortcutOverrides {
  useSyncExternalStore(
    subscribeShortcuts,
    () => revision,
    () => 0,
  );
  return getShortcutPreferences();
}
