import { describe, expect, test } from 'bun:test';
import type { NotificationPermissionStatus } from '@hearth/contracts';
import { resolveNotificationPermissionPresentation } from '../src/renderer/features/settings/notification-permission-presentation';

const status = (patch: Partial<NotificationPermissionStatus>): NotificationPermissionStatus => ({
  authorization: 'authorized',
  alert: 'enabled',
  sound: 'enabled',
  authoritative: true,
  ...patch,
});

describe('notification permission presentation', () => {
  test('hides operating-system permission guidance when notifications are disabled by policy', () => {
    expect(
      resolveNotificationPermissionPresentation(status({ authorization: 'denied' }), 'never'),
    ).toBe('hidden');
  });

  test('distinguishes loading, first request, blocked, authorized, and unknown states', () => {
    expect(resolveNotificationPermissionPresentation(undefined, 'always')).toBe('checking');
    expect(
      resolveNotificationPermissionPresentation(
        status({ authorization: 'not-determined' }),
        'always',
      ),
    ).toBe('request');
    expect(
      resolveNotificationPermissionPresentation(status({ authorization: 'denied' }), 'always'),
    ).toBe('blocked');
    expect(resolveNotificationPermissionPresentation(status({ alert: 'disabled' }), 'always')).toBe(
      'blocked',
    );
    expect(resolveNotificationPermissionPresentation(status({}), 'always')).toBe('authorized');
    expect(
      resolveNotificationPermissionPresentation(
        status({ authorization: 'unknown', alert: 'unknown', authoritative: false }),
        'always',
      ),
    ).toBe('unknown');
  });
});
