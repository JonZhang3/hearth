import { mock } from 'bun:test';
import { EventEmitter } from 'node:events';
import assert from 'node:assert/strict';

// Run in a subprocess so Electron mocks never leak into other domain tests.
const native = new EventEmitter();
Object.assign(process, { resourcesPath: '/unused/resources' });
const requests: Array<EventEmitter & { aborted: boolean; abort(): void }> = [];
let quitCalls = 0;
let openInstaller: (path: string) => Promise<string> = async () => {
  throw new Error('Unexpected shell launch');
};
mock.module('electron', () => ({
  autoUpdater: native,
  shell: { openPath: (path: string) => openInstaller(path) },
  app: {
    getVersion: () => '0.2.0',
    getName: () => 'Hearth',
    isPackaged: true,
    quit: () => {
      quitCalls++;
    },
    getPath: () => '/unused',
    getAppPath: () => '/unused',
    whenReady: async () => {},
  },
  net: {
    request: () => {
      const request = Object.assign(new EventEmitter(), {
        aborted: false,
        abort() {
          this.aborted = true;
          this.emit('close');
        },
        end() {},
      });
      requests.push(request);
      return request;
    },
  },
  session: { fromPartition: () => ({}) },
}));
const { NsisUpdater, MacUpdater } =
  require('electron-updater') as typeof import('electron-updater');
const { createAppUpdateClient } = await import('../src/main/app-update-client');
const scenario = process.argv[2];
const turns = () => new Promise((resolve) => setImmediate(resolve));
if (scenario === 'abort') {
  NsisUpdater.prototype.checkForUpdates = function () {
    return new Promise((resolve, reject) => {
      const request = (this as any).httpExecutor.createRequest({}, () => resolve(null));
      request.on('error', reject);
    });
  };
  const first = createAppUpdateClient('win32');
  const controller = new AbortController();
  const check = first.check(controller.signal);
  controller.abort(new Error('timeout'));
  await assert.rejects(check, /timeout/);
  assert.equal(requests[0]!.aborted, true);
  first.dispose();
  const next = createAppUpdateClient('win32');
  const nextController = new AbortController();
  const retry = next.check(nextController.signal);
  assert.equal(requests.length, 2);
  requests[1]!.emit('error', new Error('complete'));
  await assert.rejects(retry, /complete/);
  next.dispose();
} else if (scenario === 'native-listeners') {
  for (let i = 0; i < 3; i++) {
    const client = createAppUpdateClient('darwin');
    assert.equal(native.listenerCount('error'), 1);
    client.dispose();
    assert.equal(native.listenerCount('error'), 0);
    assert.equal(native.listenerCount('update-downloaded'), 0);
  }
} else {
  // Use the real NSIS install/fallback implementation, replacing only process launch.
  let release!: () => void;
  let attempts = 0;
  let shellCalls = 0;
  const shellScenario = scenario.startsWith('shell-');
  openInstaller = async (path) => {
    shellCalls++;
    assert.equal(path, 'mock-setup.exe');
    await new Promise<void>((resolve) => {
      release = resolve;
    });
    if (scenario === 'shell-rejection')
      throw Object.assign(new Error('Shell rejected launch'), { code: 'ENOENT' });
    return scenario === 'shell-failure' ? 'Shell could not open installer' : '';
  };
  (NsisUpdater.prototype as any).spawnLog = async () => {
    attempts++;
    if (shellScenario) throw Object.assign(new Error('spawn ENOENT'), { code: 'ENOENT' });
    if (scenario === 'failure') throw Object.assign(new Error('busy'), { code: 'EBUSY' });
    if (scenario === 'elevation' && attempts === 1)
      throw Object.assign(new Error('denied'), { code: 'EACCES' });
    await new Promise<void>((resolve) => {
      release = resolve;
    });
    return true;
  };
  const originalInstall = NsisUpdater.prototype.install;
  NsisUpdater.prototype.install = function (...args) {
    (this as any).downloadedUpdateHelper = {
      file: 'mock-setup.exe',
      downloadedFileInfo: { isAdminRightsRequired: false },
    };
    return originalInstall.apply(this, args);
  };
  const client = createAppUpdateClient('win32');
  let settled = false;
  const installing = Promise.resolve(client.install(true));
  void installing.then(
    () => {
      settled = true;
    },
    () => {
      settled = true;
    },
  );
  if (scenario === 'failure') await assert.rejects(installing, /busy/);
  else {
    await turns();
    assert.equal(settled, false);
    release();
    if (scenario === 'shell-failure' || scenario === 'shell-rejection')
      await assert.rejects(installing, /Update installer could not be opened/);
    else await installing;
    assert.equal(attempts, scenario === 'elevation' ? 2 : 1);
    assert.equal(shellCalls, shellScenario ? 1 : 0);
  }
  await turns();
  assert.equal(quitCalls, 0);
  client.dispose();
}
console.log(`PASS ${scenario}`);
