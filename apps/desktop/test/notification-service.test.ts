import { afterEach, beforeEach, expect, mock, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import type { NotificationPermissionStatus, SystemNotificationRequest } from '@hearth/contracts';
import { getWindowsNotificationPermission } from '../src/main/windows-notification-permission';
import {
  isLegacyDevelopmentShortcut,
  isOwnedDevelopmentShortcut,
  windowsAppIdentity,
} from '../src/main/windows-app-identity';

test('removes only the generated development launcher for this checkout', () => {
  const executable = 'C:\\dev\\electron.exe';
  const appPath = 'C:\\dev\\apps\\desktop';
  const owned = { target: executable, appUserModelId: 'dev.ifhearth.dev', args: `"${appPath}"` };
  expect(isOwnedDevelopmentShortcut(owned, executable, appPath)).toBe(true);
  expect(
    isOwnedDevelopmentShortcut({ ...owned, args: '"C:/dev/apps/desktop"' }, executable, appPath),
  ).toBe(true);
  expect(isOwnedDevelopmentShortcut({ ...owned, args: '"C:\\other"' }, executable, appPath)).toBe(
    false,
  );
  expect(
    isOwnedDevelopmentShortcut({ ...owned, appUserModelId: 'dev.ifhearth' }, executable, appPath),
  ).toBe(false);
  expect(
    isOwnedDevelopmentShortcut(
      { ...owned, target: 'C:\\other\\electron.exe' },
      executable,
      appPath,
    ),
  ).toBe(false);
});

test('development notification identity is isolated from the installed application', () => {
  expect(windowsAppIdentity(false).appId).not.toBe(windowsAppIdentity(true).appId);
});

test('legacy shortcut cleanup preserves other Electron apps and explicit launch arguments', () => {
  const executable = 'C:\\dev\\electron.exe';
  const owned = { target: executable, appUserModelId: 'dev.ifhearth', args: '' };
  expect(isLegacyDevelopmentShortcut(owned, executable)).toBe(true);
  expect(isLegacyDevelopmentShortcut({ ...owned, appUserModelId: 'other.app' }, executable)).toBe(
    false,
  );
  expect(
    isLegacyDevelopmentShortcut({ ...owned, target: 'C:\\other\\electron.exe' }, executable),
  ).toBe(false);
  expect(isLegacyDevelopmentShortcut({ ...owned, args: 'other-app' }, executable)).toBe(false);
});

test('maps native Windows notification settings without claiming sound permission', async () => {
  expect(
    await getWindowsNotificationPermission('dev.ifhearth.dev', async () => 'Enabled\r\n'),
  ).toEqual({
    authorization: 'authorized',
    alert: 'enabled',
    sound: 'unknown',
    authoritative: true,
  });
  for (const setting of [
    'DisabledForApplication',
    'DisabledForUser',
    'DisabledByGroupPolicy',
    'DisabledByManifest',
  ]) {
    expect(await getWindowsNotificationPermission('dev.ifhearth.dev', async () => setting)).toEqual(
      {
        authorization: 'denied',
        alert: 'disabled',
        sound: 'unknown',
        authoritative: true,
      },
    );
  }
});

test('keeps failed and unrecognized Windows permission queries unknown', async () => {
  for (const read of [
    async () => '',
    async () => 'FutureValue',
    async () => {
      throw new Error('query timed out');
    },
  ]) {
    expect(await getWindowsNotificationPermission('dev.ifhearth.dev', read)).toEqual({
      authorization: 'unknown',
      alert: 'unknown',
      sound: 'unknown',
      authoritative: false,
    });
  }
});

test('Windows permission requests re-read system settings instead of requesting macOS permission', async () => {
  Object.defineProperty(process, 'platform', { ...originalPlatform, value: 'win32' });
  const service = new NotificationService(() => undefined);
  service.getPermissionStatus = async () => allowed;
  expect(await service.requestPermission()).toEqual(allowed);
});

class FakeNotification extends EventEmitter {
  static instances: FakeNotification[] = [];
  static supported = true;
  static isSupported() {
    return FakeNotification.supported;
  }
  constructor(readonly options: { id: string }) {
    super();
    FakeNotification.instances.push(this);
  }
  show() {
    this.emit('show');
  }
}
let focused = false;
mock.module('electron', () => ({
  app: { isPackaged: false },
  Notification: FakeNotification,
  BrowserWindow: { getFocusedWindow: () => (focused ? {} : null) },
  shell: { openExternal: async () => undefined },
}));
const { NotificationService } = await import('../src/main/notification-service');
const originalPlatform = Object.getOwnPropertyDescriptor(process, 'platform')!;

beforeEach(() => {
  Object.defineProperty(process, 'platform', { ...originalPlatform, value: 'darwin' });
  focused = false;
  FakeNotification.supported = true;
});
afterEach(() => {
  for (const notification of FakeNotification.instances) notification.emit('close');
  FakeNotification.instances = [];
  Object.defineProperty(process, 'platform', originalPlatform);
});

const allowed: NotificationPermissionStatus = {
  authorization: 'authorized',
  alert: 'enabled',
  sound: 'enabled',
  authoritative: true,
};
const request: SystemNotificationRequest = {
  id: 'chat:thread-1:3:waiting-input',
  category: 'chat-status',
  title: 'Codex needs input',
  body: 'Input required',
  timing: 'always',
};

test('does not report Windows permission granted when native notifications are unavailable', async () => {
  Object.defineProperty(process, 'platform', { ...originalPlatform, value: 'win32' });
  FakeNotification.supported = false;
  const service = new NotificationService(() => undefined);
  expect(await service.getPermissionStatus()).toEqual({
    authorization: 'unknown',
    alert: 'unknown',
    sound: 'unknown',
    authoritative: false,
  });
});
/** Holds native permission IPC while another request with the same identity arrives. */
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((accept) => {
    resolve = accept;
  });
  return { promise, resolve };
}

test('shows one notification for concurrent copies during permission lookup', async () => {
  const permission = deferred<NotificationPermissionStatus>();
  const service = new NotificationService(() => undefined);
  let reads = 0;
  service.getPermissionStatus = () => {
    reads += 1;
    return permission.promise;
  };
  const first = service.dispatch(request);
  expect(await service.dispatch(request)).toEqual({ state: 'skipped-duplicate' });
  expect(FakeNotification.instances).toHaveLength(0);
  expect(reads).toBe(1);
  permission.resolve(allowed);
  expect(await first).toEqual({ state: 'shown' });
  expect(FakeNotification.instances).toHaveLength(1);
  expect(await service.dispatch(request)).toEqual({ state: 'skipped-duplicate' });
});

test('keeps the identity reserved throughout the permission prompt', async () => {
  const permission = deferred<NotificationPermissionStatus>();
  const promptStarted = deferred<void>();
  const service = new NotificationService(() => undefined);
  service.getPermissionStatus = async () => ({ ...allowed, authorization: 'not-determined' });
  service.requestPermission = () => {
    promptStarted.resolve();
    return permission.promise;
  };
  const first = service.dispatch(request);
  await promptStarted.promise;
  expect(await service.dispatch(request)).toEqual({ state: 'skipped-duplicate' });
  permission.resolve(allowed);
  expect(await first).toEqual({ state: 'shown' });
  expect(FakeNotification.instances).toHaveLength(1);
});

test('releases the identity after permission denial so delivery can be retried', async () => {
  const service = new NotificationService(() => undefined);
  service.getPermissionStatus = async () => ({ ...allowed, authorization: 'denied' });
  expect(await service.dispatch(request)).toEqual({ state: 'permission-blocked' });
  service.getPermissionStatus = async () => allowed;
  expect(await service.dispatch(request)).toEqual({ state: 'shown' });
  expect(FakeNotification.instances).toHaveLength(1);
});

test('releases the identity when permission lookup throws', async () => {
  const service = new NotificationService(() => undefined);
  service.getPermissionStatus = async () => {
    throw new Error('permission lookup failed');
  };
  await expect(service.dispatch(request)).rejects.toThrow('permission lookup failed');
  service.getPermissionStatus = async () => allowed;
  expect(await service.dispatch(request)).toEqual({ state: 'shown' });
});

test('releases the identity when focus policy blocks delivery after permission lookup', async () => {
  const permission = deferred<NotificationPermissionStatus>();
  const service = new NotificationService(() => undefined);
  service.getPermissionStatus = () => permission.promise;
  const unfocusedRequest = { ...request, timing: 'when-unfocused' as const };
  const first = service.dispatch(unfocusedRequest);
  focused = true;
  permission.resolve(allowed);
  expect(await first).toEqual({ state: 'skipped-policy' });
  focused = false;
  expect(await service.dispatch(unfocusedRequest)).toEqual({ state: 'shown' });
});

test('delivers different notification identities concurrently', async () => {
  const permission = deferred<NotificationPermissionStatus>();
  const service = new NotificationService(() => undefined);
  service.getPermissionStatus = () => permission.promise;
  const first = service.dispatch(request);
  const second = service.dispatch({ ...request, id: 'other-notification' });
  permission.resolve(allowed);
  expect(await Promise.all([first, second])).toEqual([{ state: 'shown' }, { state: 'shown' }]);
  expect(FakeNotification.instances).toHaveLength(2);
});
