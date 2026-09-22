import type { NotificationTiming } from '@hearth/contracts';

const TIMING_KEY = 'hearth-notification-timing';
const PERMISSION_KEY = 'hearth-notification-permission-enabled';
const QUESTION_KEY = 'hearth-notification-question-enabled';
const SOUND_KEY = 'hearth-notification-sound';
const SOUND_VOLUME_KEY = 'hearth-notification-sound-volume';

/** Stable identifiers persisted for the system option and bundled sound catalog. */
export const NOTIFICATION_SOUND_IDS = [
  'system',
  'correct-answer',
  'long-pop',
  'bell',
  'message-pop',
  'happy-bells',
  'sci-fi-confirmation',
  'positive',
  'confirmation',
  'magic-ring',
  'clear-announce',
  'interface-hint',
  'digital-quick',
] as const;
export type NotificationSoundId = (typeof NOTIFICATION_SOUND_IDS)[number];

/** New installations play bundled notification sounds at full volume. */
export const DEFAULT_NOTIFICATION_SOUND_VOLUME = 100;

/** Maps each preference field to one independent localStorage entry. */
const STORAGE_KEYS = {
  timing: TIMING_KEY,
  permissionEnabled: PERMISSION_KEY,
  questionEnabled: QUESTION_KEY,
  sound: SOUND_KEY,
  soundVolume: SOUND_VOLUME_KEY,
} as const;

export interface NotificationPreferences {
  timing: NotificationTiming;
  permissionEnabled: boolean;
  questionEnabled: boolean;
  sound: NotificationSoundId;
  soundVolume: number;
}

/** Constrains persisted notification volume to the supported percentage range. */
export function normalizeNotificationSoundVolume(value: unknown): number {
  if (value === null || value === undefined || value === '')
    return DEFAULT_NOTIFICATION_SOUND_VOLUME;
  const parsed = typeof value === 'number' ? value : Number(value);
  return Number.isFinite(parsed)
    ? Math.min(100, Math.max(0, Math.round(parsed)))
    : DEFAULT_NOTIFICATION_SOUND_VOLUME;
}

/** Accepts only stable built-in sound identifiers from persisted preferences. */
function normalizeNotificationSound(value: string | null): NotificationSoundId {
  return NOTIFICATION_SOUND_IDS.find((id) => id === value) ?? 'system';
}

/** Reads notification preferences with stable defaults for a new installation. */
export function readNotificationPreferences(): NotificationPreferences {
  if (typeof window === 'undefined') {
    return {
      timing: 'when-unfocused',
      permissionEnabled: true,
      questionEnabled: true,
      sound: 'system',
      soundVolume: DEFAULT_NOTIFICATION_SOUND_VOLUME,
    };
  }
  const timing = window.localStorage.getItem(TIMING_KEY);
  return {
    timing: timing === 'never' || timing === 'always' ? timing : 'when-unfocused',
    permissionEnabled: window.localStorage.getItem(PERMISSION_KEY) !== 'false',
    questionEnabled: window.localStorage.getItem(QUESTION_KEY) !== 'false',
    sound: normalizeNotificationSound(window.localStorage.getItem(SOUND_KEY)),
    soundVolume: normalizeNotificationSoundVolume(window.localStorage.getItem(SOUND_VOLUME_KEY)),
  };
}

/** Persists one notification preference without coupling it to Provider settings. */
export function writeNotificationPreference<K extends keyof NotificationPreferences>(
  key: K,
  value: NotificationPreferences[K],
): void {
  if (typeof window === 'undefined') return;
  window.localStorage.setItem(STORAGE_KEYS[key], String(value));
}
