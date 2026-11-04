import { type AppUpdateClient } from '../src/main/app-update-service';
import type { AppUpdateProgress, AppUpdateSnapshot } from '@hearth/contracts';
import { describe, expect, test } from 'bun:test';
import { AppUpdateService } from '../src/main/app-update-service';
import {
  acceptAppUpdate,
  appUpdateAction,
  useAppUpdates,
} from '../src/renderer/features/app-updates/app-update-state';

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<T>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}
function harness(mode: AppUpdateSnapshot['mode'] = 'automatic', timeout = 1000) {
  let checks = 0,
    downloads = 0,
    installs = 0,
    requests = 0,
    persisted = 0;
  const opened: string[] = [];
  const result = deferred<{ version: string } | null>();
  let download = deferred<void>();
  let progress!: (value: AppUpdateProgress) => void;
  let preparing!: () => void;
  const client: AppUpdateClient = {
    check: () => {
      checks++;
      return result.promise;
    },
    download: (tick, prepare) => {
      downloads++;
      progress = tick;
      preparing = prepare;
      return download.promise;
    },
    install: () => {
      installs++;
    },
    dispose() {},
  };
  const service = new AppUpdateService({
    currentVersion: '0.2.0',
    mode,
    createClient: () => client,
    changed() {},
    requestInstall: () => {
      requests++;
    },
    openRelease: async (url) => {
      opened.push(url);
    },
    persistLastCheckedAt: () => {
      persisted++;
    },
    checkTimeoutMs: timeout,
  });
  return {
    service,
    result,
    client,
    opened,
    get counts() {
      return { checks, downloads, installs, requests, persisted };
    },
    get download() {
      return download;
    },
    retry() {
      download = deferred<void>();
    },
    progress(value: AppUpdateProgress) {
      progress(value);
    },
    preparing() {
      preparing();
    },
  };
}
async function offer(h: ReturnType<typeof harness>) {
  const pending = h.service.check();
  h.result.resolve({ version: '0.3.0' });
  await pending;
}

describe('desktop updates', () => {
  test('deduplicates checks, downloads and installation requests; cancellation keeps the staged update', async () => {
    const h = harness();
    try {
      const check = h.service.check();
      void h.service.check();
      expect(h.counts.checks).toBe(1);
      h.result.resolve({ version: '0.3.0' });
      await check;
      const download = h.service.download();
      void h.service.download();
      void h.service.check();
      expect(h.counts.downloads).toBe(1);
      h.progress({ percent: 42, total: 100, transferred: 42, bytesPerSecond: 2 });
      expect(h.service.getSnapshot().progress?.percent).toBe(42);
      h.preparing();
      expect(h.service.getSnapshot().phase).toBe('preparing');
      h.service.install();
      expect(h.counts.requests).toBe(0);
      h.download.resolve();
      await download;
      h.service.install();
      h.service.install();
      expect(h.counts.requests).toBe(1);
      expect(h.counts.installs).toBe(0);
      h.service.abortInstall();
      expect(h.service.getSnapshot().phase).toBe('ready');
      expect(h.service.getSnapshot().version).toBe('0.3.0');
      h.service.install();
      expect(h.counts.requests).toBe(2);
      expect(await h.service.commitInstall(true)).toBe(true);
      expect(h.counts.installs).toBe(1);
    } finally {
      h.service.dispose();
    }
  });
  test('late check completion cannot resurrect an offer after timeout', async () => {
    const h = harness('automatic', 5);
    try {
      const check = h.service.check();
      await Bun.sleep(15);
      expect(h.service.getSnapshot().error?.code).toBe('check');
      h.result.resolve({ version: '0.3.0' });
      await check;
      expect(h.service.getSnapshot().phase).toBe('error');
      expect(h.counts.persisted).toBe(0);
    } finally {
      h.service.dispose();
    }
  });
  test('download failure retains the target and retry returns to ready', async () => {
    const h = harness();
    try {
      await offer(h);
      const download = h.service.download();
      h.download.reject(new Error('Network disconnected'));
      await download;
      expect(appUpdateAction(h.service.getSnapshot())).toBe('download');
      expect(h.service.getSnapshot().version).toBe('0.3.0');
      h.retry();
      const retry = h.service.download();
      h.download.resolve();
      await retry;
      h.service.install();
      h.service.abortInstall(new Error('Workbench unavailable'));
      expect(appUpdateAction(h.service.getSnapshot())).toBe('install');
      expect(h.counts.installs).toBe(0);
    } finally {
      h.service.dispose();
    }
  });
  test('manual installations open the fixed release page without invoking an installer', async () => {
    const h = harness('manual');
    try {
      await offer(h);
      await h.service.download();
      h.service.install();
      expect(h.opened).toEqual(['https://github.com/JonZhang3/hearth/releases/tag/v0.3.0']);
      expect(h.counts.downloads).toBe(0);
      expect(h.counts.installs).toBe(0);
    } finally {
      h.service.dispose();
    }
  });
  test('development builds do not create an updater or issue requests', async () => {
    const h = harness('disabled');
    h.service.start();
    h.service.wake();
    await h.service.check();
    await h.service.download();
    h.service.install();
    expect(h.counts.checks + h.counts.downloads + h.counts.installs).toBe(0);
    h.service.dispose();
  });
  test('disposing a download suppresses its late progress and completion', async () => {
    const h = harness();
    await offer(h);
    const download = h.service.download();
    h.service.dispose();
    const sequence = h.service.getSnapshot().sequence;
    h.progress({ percent: 100, transferred: 100, total: 100, bytesPerSecond: 1 });
    h.download.resolve();
    await download;
    expect(h.service.getSnapshot().sequence).toBe(sequence);
  });
  test('installation exceptions report recovery instead of success', async () => {
    const h = harness();
    try {
      await offer(h);
      const download = h.service.download();
      h.download.resolve();
      await download;
      h.client.install = () => {
        throw new Error('Installer failed');
      };
      expect(await h.service.commitInstall(true)).toBe(false);
      expect(h.service.getSnapshot().error?.code).toBe('restart-required');
    } finally {
      h.service.dispose();
    }
  });
  test('initial snapshot cannot overwrite a newer event in the Renderer', () => {
    const h = harness();
    const snapshot = h.service.getSnapshot();
    useAppUpdates.setState({ snapshot: null });
    acceptAppUpdate({ ...snapshot, sequence: 2, phase: 'available', version: '0.3.0' });
    acceptAppUpdate({ ...snapshot, sequence: 1 });
    expect(useAppUpdates.getState().snapshot?.phase).toBe('available');
    useAppUpdates.setState({ snapshot: null });
    h.service.dispose();
  });
});

test('startup reconfirms an available update even after a recent successful check', async () => {
  let checks = 0;
  const service = new AppUpdateService({
    currentVersion: '0.2.0',
    mode: 'automatic',
    lastCheckedAt: Date.now(),
    changed() {},
    requestInstall() {},
    openRelease: async () => {},
    createClient: () => ({
      check: async () => {
        checks++;
        return { version: '0.3.0' };
      },
      download: async () => {},
      install() {},
      dispose() {},
    }),
  });
  try {
    service.start();
    service.start();
    await Bun.sleep(20);
    expect(checks).toBe(1);
    expect(service.getSnapshot().phase).toBe('available');
    expect(service.getSnapshot().version).toBe('0.3.0');
  } finally {
    service.dispose();
  }
});

test('timeout aborts and replaces the client; late results cannot replace a retry', async () => {
  const first = deferred<{ version: string } | null>();
  const second = deferred<{ version: string } | null>();
  let created = 0,
    disposed = 0;
  let signal!: AbortSignal;
  const service = new AppUpdateService({
    currentVersion: '0.2.0',
    mode: 'automatic',
    checkTimeoutMs: 50,
    changed() {},
    requestInstall() {},
    openRelease: async () => {},
    createClient: () => {
      const pending = created++ === 0 ? first : second;
      return {
        check: (current) => {
          signal = current;
          return pending.promise;
        },
        download: async () => {},
        install() {},
        dispose() {
          disposed++;
        },
      };
    },
  });
  try {
    await service.check();
    expect(signal.aborted).toBe(true);
    expect(disposed).toBe(1);
    const retry = service.check();
    first.resolve({ version: '9.0.0' });
    await Bun.sleep(0);
    expect(service.getSnapshot().phase).toBe('checking');
    second.resolve({ version: '0.3.0' });
    await retry;
    expect(created).toBe(2);
    expect(service.getSnapshot().version).toBe('0.3.0');
  } finally {
    service.dispose();
  }
});

test('commit waits for asynchronous installation failure and reports recovery', async () => {
  const h = harness();
  try {
    await offer(h);
    const download = h.service.download();
    h.download.resolve();
    await download;
    const launch = deferred<void>();
    h.client.install = () => launch.promise;
    let completed = false;
    const commit = h.service.commitInstall(true).then((result) => {
      completed = true;
      return result;
    });
    await Bun.sleep(0);
    expect(completed).toBe(false);
    launch.reject(new Error('Installer launch failed'));
    expect(await commit).toBe(false);
    expect(h.service.getSnapshot().error?.code).toBe('restart-required');
  } finally {
    h.service.dispose();
  }
});
