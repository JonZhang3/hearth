import { afterEach, beforeEach, expect, mock, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import type { NotificationPermissionStatus, SystemNotificationRequest } from '@hearth/contracts';

class FakeNotification extends EventEmitter {
  static instances: FakeNotification[] = [];
  static isSupported() {
    return true;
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
  Notification: FakeNotification,
  BrowserWindow: { getFocusedWindow: () => (focused ? {} : null) },
  shell: { openExternal: async () => undefined },
}));
const { NotificationService } = await import('../src/main/notification-service');
const originalPlatform = Object.getOwnPropertyDescriptor(process, 'platform')!;

beforeEach(() => {
  Object.defineProperty(process, 'platform', { ...originalPlatform, value: 'darwin' });
  focused = false;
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
