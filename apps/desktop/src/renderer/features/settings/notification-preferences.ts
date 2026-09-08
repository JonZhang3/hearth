import type { NotificationTiming } from '@hearth/contracts';

const TIMING_KEY = 'hearth-notification-timing';
const PERMISSION_KEY = 'hearth-notification-permission-enabled';
const QUESTION_KEY = 'hearth-notification-question-enabled';

export interface NotificationPreferences {
  timing: NotificationTiming;
  permissionEnabled: boolean;
  questionEnabled: boolean;
}

/** Reads notification preferences with stable defaults for a new installation. */
export function readNotificationPreferences(): NotificationPreferences {
  if (typeof window === 'undefined') return { timing: 'when-unfocused', permissionEnabled: true, questionEnabled: true };
  const timing = window.localStorage.getItem(TIMING_KEY);
  return {
    timing: timing === 'never' || timing === 'always' ? timing : 'when-unfocused',
    permissionEnabled: window.localStorage.getItem(PERMISSION_KEY) !== 'false',
    questionEnabled: window.localStorage.getItem(QUESTION_KEY) !== 'false',
  };
}

/** Persists one notification preference without coupling it to Provider settings. */
export function writeNotificationPreference(key: keyof NotificationPreferences, value: NotificationPreferences[keyof NotificationPreferences]): void {
  if (typeof window === 'undefined') return;
  const storageKey = key === 'timing' ? TIMING_KEY : key === 'permissionEnabled' ? PERMISSION_KEY : QUESTION_KEY;
  window.localStorage.setItem(storageKey, String(value));
}
