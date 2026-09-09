import { afterEach, describe, expect, test } from 'bun:test';

import {
  DEFAULT_NOTIFICATION_SOUND_VOLUME,
  NOTIFICATION_SOUND_IDS,
  normalizeNotificationSoundVolume,
  readNotificationPreferences,
  writeNotificationPreference,
} from '../src/renderer/features/settings/notification-preferences';

const originalWindow = globalThis.window;

/** Installs a minimal localStorage implementation for preference tests. */
function installStorage(initial: Record<string, string> = {}): Map<string, string> {
  const values = new Map(Object.entries(initial));
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      localStorage: {
        getItem: (key: string) => values.get(key) ?? null,
        setItem: (key: string, value: string) => values.set(key, value),
      },
    },
  });
  return values;
}

afterEach(() => {
  Object.defineProperty(globalThis, 'window', { configurable: true, value: originalWindow });
});

describe('notification preferences', () => {
  test('uses stable sound defaults and accepts every built-in identifier', () => {
    installStorage();
    expect(readNotificationPreferences()).toMatchObject({ sound: 'system', soundVolume: 100 });

    for (const sound of NOTIFICATION_SOUND_IDS) {
      installStorage({ 'hearth-notification-sound': sound });
      expect(readNotificationPreferences().sound).toBe(sound);
    }
  });

  test('recovers invalid stored sound and volume values', () => {
    installStorage({
      'hearth-notification-sound': 'missing',
      'hearth-notification-sound-volume': 'NaN',
    });
    expect(readNotificationPreferences()).toMatchObject({
      sound: 'system',
      soundVolume: DEFAULT_NOTIFICATION_SOUND_VOLUME,
    });
    expect(normalizeNotificationSoundVolume(-10)).toBe(0);
    expect(normalizeNotificationSoundVolume(110)).toBe(100);
    expect(normalizeNotificationSoundVolume(42.6)).toBe(43);
  });

  test('writes sound preferences to their dedicated storage keys', () => {
    const values = installStorage();
    writeNotificationPreference('sound', 'bell');
    writeNotificationPreference('soundVolume', 65);
    expect(values.get('hearth-notification-sound')).toBe('bell');
    expect(values.get('hearth-notification-sound-volume')).toBe('65');
  });
});
