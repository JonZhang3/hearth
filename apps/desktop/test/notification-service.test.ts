import type { SystemNotificationRequest } from '@hearth/contracts';
import { afterEach, beforeEach, expect, mock, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import type { NotificationPermissionStatus } from '@hearth/contracts';

import {
  isLegacyDevelopmentShortcut,
  isOwnedDevelopmentShortcut,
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

test('releases the identity after permission denial so delivery can be retried', async () => {
  const service = new NotificationService(() => undefined);
  service.getPermissionStatus = async () => ({ ...allowed, authorization: 'denied' });
  expect(await service.dispatch(request)).toEqual({ state: 'permission-blocked' });
  service.getPermissionStatus = async () => allowed;
  expect(await service.dispatch(request)).toEqual({ state: 'shown' });
  expect(FakeNotification.instances).toHaveLength(1);
});
