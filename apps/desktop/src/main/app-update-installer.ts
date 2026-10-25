import type { BaseUpdater } from 'electron-updater';

/** Waits for process launch, including an elevation fallback, before Main may quit. */
export function waitForUpdateInstaller(
  updater: Pick<BaseUpdater, 'on' | 'removeListener' | 'install'>,
  relaunch: boolean,
  waitForLaunch: boolean,
  observeLaunch: (done: () => void) => () => void,
  timeoutMs = 60_000,
): Promise<void> {
  return new Promise((resolve, reject) => {
    let finished = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let unsubscribe = () => {};
    const finish = (error?: Error) => {
      if (finished) return;
      finished = true;
      clearTimeout(timer);
      updater.removeListener('error', failure);
      unsubscribe();
      if (error) reject(error);
      else resolve();
    };
    const failure = (error: Error) => finish(error);
    updater.on('error', failure);
    unsubscribe = observeLaunch(() => finish());
    timer = setTimeout(() => finish(new Error('Update installer did not start.')), timeoutMs);
    try {
      if (!updater.install(true, relaunch)) finish(new Error('Update installer could not start.'));
      else if (!waitForLaunch) finish();
    } catch (error) {
      finish(error instanceof Error ? error : new Error(String(error)));
    }
  });
}
