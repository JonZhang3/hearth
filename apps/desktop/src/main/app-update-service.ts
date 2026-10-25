import type { AppUpdateProgress, AppUpdateSnapshot } from '@hearth/contracts';

export interface AppUpdateClient {
  check(signal: AbortSignal): Promise<{ version: string } | null>;
  download(
    onProgress: (progress: AppUpdateProgress) => void,
    onPreparing: () => void,
  ): Promise<void>;
  install(relaunch: boolean): Promise<void> | void;
  dispose(): void;
}

export interface AppUpdateServiceOptions {
  currentVersion: string;
  mode: AppUpdateSnapshot['mode'];
  createClient(): AppUpdateClient;
  changed(snapshot: AppUpdateSnapshot): void;
  requestInstall(): void;
  openRelease(url: string): Promise<void>;
  lastCheckedAt?: number | null;
  persistLastCheckedAt?(time: number): void;
  checkTimeoutMs?: number;
}
const CHECK_INTERVAL = 24 * 60 * 60 * 1000;
const RETRY_INTERVAL = 60 * 60 * 1000;

/** Owns update operations independently of windows and the business Runtime. */
export class AppUpdateService {
  private snapshot: AppUpdateSnapshot;
  private client?: AppUpdateClient;
  private checking = false;
  private generation = 0;
  private disposed = false;
  private retries = 0;
  private timer?: ReturnType<typeof setTimeout>;
  private checkController?: AbortController;
  private started = false;
  private nextCheckAt = 0;

  constructor(private readonly options: AppUpdateServiceOptions) {
    this.snapshot = {
      sequence: 0,
      currentVersion: options.currentVersion,
      mode: options.mode,
      phase: 'idle',
      version: null,
      releaseUrl: null,
      progress: null,
      error: null,
      lastCheckedAt: options.lastCheckedAt ?? null,
    };
  }
  getSnapshot(): AppUpdateSnapshot {
    return this.snapshot;
  }

  start(): void {
    if (this.snapshot.mode === 'disabled' || this.started || this.disposed) return;
    this.started = true;
    // Reconfirm availability each launch; only subsequent checks use the daily interval.
    this.schedule(0);
  }
  wake(): void {
    if (Date.now() >= this.nextCheckAt) void this.check();
  }
  private getClient(): AppUpdateClient {
    return (this.client ??= this.options.createClient());
  }
  private set(patch: Partial<AppUpdateSnapshot>): void {
    if (this.disposed) return;
    this.snapshot = { ...this.snapshot, ...patch, sequence: this.snapshot.sequence + 1 };
    this.options.changed(this.snapshot);
  }
  private schedule(delay: number): void {
    if (this.timer) clearTimeout(this.timer);
    if (this.disposed || this.snapshot.mode === 'disabled') return;
    this.nextCheckAt = Date.now() + delay;
    this.timer = setTimeout(() => {
      this.timer = undefined;
      if (this.checking) {
        this.schedule(RETRY_INTERVAL);
        return;
      }
      void this.check();
    }, delay);
    this.timer.unref?.();
  }
  private fail(
    code: NonNullable<AppUpdateSnapshot['error']>['code'],
    error: unknown,
    retryAction: NonNullable<AppUpdateSnapshot['error']>['retryAction'],
  ): void {
    const message = error instanceof Error ? error.message : String(error);
    console.warn(`[app-update] ${code}: ${message}`);
    this.set({ phase: 'error', error: { code, message, retryAction } });
  }
  async check(): Promise<void> {
    if (
      this.disposed ||
      this.snapshot.mode === 'disabled' ||
      this.checking ||
      ['available', 'downloading', 'preparing', 'ready', 'installing'].includes(
        this.snapshot.phase,
      ) ||
      (this.snapshot.phase === 'error' && this.snapshot.error?.retryAction !== 'check')
    )
      return;
    this.checking = true;
    const generation = ++this.generation;
    this.set({ phase: 'checking', error: null, version: null, releaseUrl: null, progress: null });
    const controller = new AbortController();
    this.checkController = controller;
    let timeout: ReturnType<typeof setTimeout> | undefined;
    const cancelled = new Promise<never>((_, reject) => {
      controller.signal.addEventListener('abort', () => reject(controller.signal.reason), {
        once: true,
      });
    });
    timeout = setTimeout(
      () => controller.abort(new Error('Update check timed out.')),
      this.options.checkTimeoutMs ?? 45_000,
    );
    timeout.unref?.();
    try {
      const info = await Promise.race([this.getClient().check(controller.signal), cancelled]);
      if (generation !== this.generation || this.disposed) return;
      const lastCheckedAt = Date.now();
      this.retries = 0;
      try {
        this.options.persistLastCheckedAt?.(lastCheckedAt);
      } catch (error) {
        console.warn('Could not persist update check time', error);
      }
      this.set({
        phase: info ? 'available' : 'up-to-date',
        version: info?.version ?? null,
        releaseUrl: info
          ? `https://github.com/JonZhang3/hearth/releases/tag/v${encodeURIComponent(info.version)}`
          : null,
        lastCheckedAt,
      });
      this.schedule(CHECK_INTERVAL);
    } catch (error) {
      if (generation !== this.generation || this.disposed) return;
      // A new client prevents a stalled updater's cached promise or late result from affecting retries.
      this.client?.dispose();
      this.client = undefined;
      this.fail('check', error, 'check');
      this.scheduleRetry();
    } finally {
      clearTimeout(timeout);
      if (this.checkController === controller) this.checkController = undefined;
      this.checking = false;
    }
  }
  private scheduleRetry(): void {
    this.schedule(Math.min(RETRY_INTERVAL * 2 ** this.retries++, 6 * RETRY_INTERVAL));
  }
  async download(): Promise<void> {
    if (
      this.disposed ||
      !this.snapshot.version ||
      !(
        this.snapshot.phase === 'available' ||
        (this.snapshot.phase === 'error' && this.snapshot.error?.retryAction === 'download')
      )
    )
      return;
    if (this.snapshot.mode === 'manual') {
      try {
        if (this.snapshot.releaseUrl) await this.options.openRelease(this.snapshot.releaseUrl);
      } catch (error) {
        this.fail('download', error, 'download');
      }
      return;
    }
    if (this.snapshot.mode !== 'automatic') return;
    const generation = ++this.generation;
    this.set({ phase: 'downloading', progress: null, error: null });
    try {
      await this.getClient().download(
        (progress) => {
          if (generation !== this.generation || this.disposed) return;
          this.set({ phase: 'downloading', progress });
        },
        () => {
          if (generation === this.generation) this.set({ phase: 'preparing' });
        },
      );
      if (generation === this.generation) this.set({ phase: 'ready', error: null });
    } catch (error) {
      if (generation === this.generation) {
        const preparing = this.getSnapshot().phase === 'preparing';
        this.fail(preparing ? 'prepare' : 'download', error, preparing ? null : 'download');
      }
    }
  }
  install(): void {
    if (
      this.disposed ||
      !(
        this.snapshot.phase === 'ready' ||
        (this.snapshot.phase === 'error' && this.snapshot.error?.retryAction === 'install')
      )
    )
      return;
    this.set({ phase: 'installing', error: null });
    try {
      this.options.requestInstall();
    } catch (error) {
      this.abortInstall(error);
    }
  }
  /** Called before teardown when the user cancels or the Renderer cannot confirm. */
  abortInstall(error?: unknown): void {
    if (this.snapshot.phase !== 'installing') return;
    if (error) this.fail('renderer-unavailable', error, 'install');
    else this.set({ phase: 'ready', error: null });
  }
  /** Main calls this only after its normal shutdown barrier has completed. */
  async commitInstall(relaunch: boolean): Promise<boolean> {
    if (!['ready', 'installing'].includes(this.snapshot.phase)) return false;
    try {
      await this.getClient().install(relaunch);
      return true;
    } catch (error) {
      this.fail('restart-required', error, null);
      return false;
    }
  }
  dispose(): void {
    this.disposed = true;
    ++this.generation;
    clearTimeout(this.timer);
    this.checkController?.abort(new Error('Update service stopped.'));
    this.client?.dispose();
  }
}
