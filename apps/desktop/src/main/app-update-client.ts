import { autoUpdater as nativeUpdater, shell } from 'electron';
import type { AppUpdateProgress } from '@hearth/contracts';
import type { AppUpdater } from 'electron-updater';
import type { StdioOptions } from 'node:child_process';
import { waitForUpdateInstaller } from './app-update-installer';
import type { AppUpdateClient } from './app-update-service';

/** Keeps installer-specific APIs out of the service and Renderer. Loaded only for packaged apps. */
export function createAppUpdateClient(platform: NodeJS.Platform): AppUpdateClient {
  const { MacUpdater, NsisUpdater, AppImageUpdater, DebUpdater, RpmUpdater, CancellationToken } =
    require('electron-updater') as typeof import('electron-updater');
  const { ElectronHttpExecutor } =
    require('electron-updater/out/electronHttpExecutor') as typeof import('electron-updater/out/electronHttpExecutor');
  const nativeErrors = new Set(nativeUpdater.listeners('error'));
  const nativeDownloads = new Set(nativeUpdater.listeners('update-downloaded'));
  let launched: (() => void) | undefined;
  // BaseUpdater.quitAndInstall schedules quit before asynchronous spawn errors settle.
  const observeLaunch = async (pending: Promise<boolean>) => {
    const result = await pending;
    launched?.();
    return result;
  };
  class WindowsInstaller extends NsisUpdater {
    protected spawnLog(
      command: string,
      args: string[] = [],
      env?: NodeJS.ProcessEnv,
      stdio?: StdioOptions,
    ): Promise<boolean> {
      return observeLaunch(
        super.spawnLog(command, args, env, stdio).catch(async (error: NodeJS.ErrnoException) => {
          // Observe NSIS's shell fallback here; other errors retain its elevation handling.
          if (error.code !== 'ENOENT' || command !== this.installerPath) throw error;
          try {
            const message = await shell.openPath(command);
            if (message) throw new Error(message);
            return true;
          } catch (cause) {
            // Do not let NSIS repeat a failed shell fallback based on its error code.
            throw new Error('Update installer could not be opened.', { cause });
          }
        }),
      );
    }
  }
  class LinuxInstaller extends AppImageUpdater {
    protected spawnLog(
      command: string,
      args: string[] = [],
      env?: NodeJS.ProcessEnv,
      stdio?: StdioOptions,
    ): Promise<boolean> {
      return observeLaunch(super.spawnLog(command, args, env, stdio)).catch((error) => {
        // AppImage does not await spawnLog and has no elevation fallback.
        this.emit('error', error instanceof Error ? error : new Error(String(error)));
        return false;
      });
    }
  }
  let updater: AppUpdater;
  if (platform === 'darwin') updater = new MacUpdater();
  else if (platform === 'linux' && !process.env.APPIMAGE) {
    const { readFileSync } = require('node:fs') as typeof import('node:fs');
    const { join } = require('node:path') as typeof import('node:path');
    let kind = '';
    try {
      kind = readFileSync(join(process.resourcesPath, 'package-type'), 'utf8').trim();
    } catch {
      /* Unpacked Linux applications use metadata checks only. */
    }
    updater = kind === 'rpm' ? new RpmUpdater() : new DebUpdater();
  } else updater = platform === 'win32' ? new WindowsInstaller() : new LinuxInstaller();
  const ownedNativeErrors = nativeUpdater
    .listeners('error')
    .filter((listener) => !nativeErrors.has(listener));
  const ownedNativeDownloads = nativeUpdater
    .listeners('update-downloaded')
    .filter((listener) => !nativeDownloads.has(listener));
  const requests = new Set<Electron.ClientRequest>();
  let stopped = false;
  class CancellableExecutor extends ElectronHttpExecutor {
    createRequest(
      options: Parameters<InstanceType<typeof ElectronHttpExecutor>['createRequest']>[0],
      callback: Parameters<InstanceType<typeof ElectronHttpExecutor>['createRequest']>[1],
    ): Electron.ClientRequest {
      const request = super.createRequest(options, callback);
      requests.add(request);
      request.once('close', () => requests.delete(request));
      if (stopped) queueMicrotask(() => abortRequest(request, new Error('Update client stopped.')));
      return request;
    }
  }
  const abortRequest = (request: Electron.ClientRequest, reason: Error) => {
    requests.delete(request);
    // Electron abort does not emit error, so also reject the updater's pending HTTP promise.
    request.emit('error', reason);
    request.abort();
  };
  const abortRequests = (reason: Error) => {
    for (const request of [...requests]) abortRequest(request, reason);
  };
  // The pinned updater exposes this executor at runtime but omits it from its public declarations.
  Object.assign(updater, {
    httpExecutor: new CancellableExecutor((info, callback) =>
      updater.emit('login', info, callback),
    ),
  });
  updater.autoDownload = false;
  updater.allowPrerelease = false;
  updater.allowDowngrade = false;
  // macOS stages natively during download; other installers are invoked after Main's shutdown barrier.
  updater.autoInstallOnAppQuit = platform === 'darwin';
  updater.logger = console;
  let cancel: (() => void) | undefined;
  let installing = false;
  let installError: Error | undefined;
  const onError = (error: Error) => {
    console.warn('[app-update]', error);
    if (installing) installError = error;
  };
  updater.on('error', onError);
  return {
    async check(signal) {
      const abort = () => {
        stopped = true;
        abortRequests(
          signal.reason instanceof Error ? signal.reason : new Error('Update check stopped.'),
        );
      };
      signal.addEventListener('abort', abort, { once: true });
      try {
        if (signal.aborted) {
          abort();
          throw signal.reason;
        }
        const result = await updater.checkForUpdates();
        return result?.isUpdateAvailable ? { version: result.updateInfo.version } : null;
      } finally {
        signal.removeEventListener('abort', abort);
      }
    },
    download(onProgress, onPreparing) {
      return new Promise<void>((resolve, reject) => {
        const token = new CancellationToken();
        let timer: ReturnType<typeof setTimeout>;
        let complete = false;
        let downloaded = false;
        let nativeReady = platform !== 'darwin';
        const cleanup = () => {
          clearTimeout(timer);
          updater.removeListener('download-progress', progress);
          updater.removeListener('update-downloaded', preparing);
          updater.removeListener('error', failure);
          if (platform === 'darwin') nativeUpdater.removeListener('update-downloaded', ready);
          cancel = undefined;
        };
        const finish = (error?: Error) => {
          if (complete) return;
          complete = true;
          cleanup();
          if (error) {
            token.cancel();
            reject(error);
          } else resolve();
        };
        const armTimeout = () => {
          clearTimeout(timer);
          timer = setTimeout(
            () => finish(new Error('Update download or preparation stalled.')),
            120_000,
          );
          timer.unref?.();
        };
        const progress = (value: AppUpdateProgress) => {
          armTimeout();
          const finite = (number: number) => (Number.isFinite(number) ? Math.max(0, number) : 0);
          onProgress({
            percent: Math.min(100, finite(value.percent)),
            transferred: finite(value.transferred),
            total: finite(value.total),
            bytesPerSecond: finite(value.bytesPerSecond),
          });
        };
        const preparing = () => {
          onPreparing();
          armTimeout();
        };
        const ready = () => {
          nativeReady = true;
          if (downloaded) finish();
        };
        const failure = (error: Error) => finish(error);
        updater.on('download-progress', progress);
        updater.on('update-downloaded', preparing);
        updater.on('error', failure);
        if (platform === 'darwin') nativeUpdater.on('update-downloaded', ready);
        cancel = () => finish(new Error('Update download stopped.'));
        armTimeout();
        void updater.downloadUpdate(token).then(() => {
          downloaded = true;
          if (nativeReady) finish();
        }, failure);
      });
    },
    async install(relaunch) {
      installing = true;
      installError = undefined;
      updater.autoRunAppAfterInstall = relaunch;
      if (updater instanceof WindowsInstaller || updater instanceof LinuxInstaller) {
        await waitForUpdateInstaller(
          updater,
          relaunch,
          platform === 'win32' || relaunch,
          (done) => {
            launched = done;
            return () => {
              launched = undefined;
            };
          },
        );
      } else updater.quitAndInstall(true, relaunch);
      if (installError) throw installError;
    },
    dispose() {
      stopped = true;
      abortRequests(new Error('Update client stopped.'));
      cancel?.();
      for (const listener of ownedNativeErrors) nativeUpdater.removeListener('error', listener);
      for (const listener of ownedNativeDownloads)
        nativeUpdater.removeListener('update-downloaded', listener);
      updater.removeListener('error', onError);
    },
  };
}
