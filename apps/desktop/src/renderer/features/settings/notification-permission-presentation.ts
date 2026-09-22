import type { NotificationPermissionStatus, NotificationTiming } from '@hearth/contracts';

export type NotificationPermissionPresentation =
  'hidden' | 'checking' | 'authorized' | 'request' | 'blocked' | 'unknown';

/** Resolves the notification permission UI without conflating app policy with operating-system state. */
export function resolveNotificationPermissionPresentation(
  status: NotificationPermissionStatus | undefined,
  timing: NotificationTiming,
): NotificationPermissionPresentation {
  if (timing === 'never') return 'hidden';
  if (!status) return 'checking';
  if (status.authorization === 'not-determined') return 'request';
  if (status.authorization === 'denied' || status.alert === 'disabled') return 'blocked';
  if (status.authorization === 'authorized') return 'authorized';
  return 'unknown';
}
