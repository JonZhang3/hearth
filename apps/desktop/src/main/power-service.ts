import type {
  PowerPreferences,
  PowerPreferencesPatch,
  PowerRequest,
  PowerStatus,
} from '@hearth/contracts';
import { PowerPreferencesPatchSchema } from '@hearth/contracts';
import { LinuxPowerInhibitor } from './linux-power-inhibitor';

export interface SleepBlocker {
  start(type: 'prevent-app-suspension'): number;
  stop(id: number): void;
  isStarted(id: number): boolean;
}

/** Main owns OS resources independently of Renderer visibility and lifetime. */
export class PowerService {
  private blockerId?: number;
  private count = 0;
  private revision = 0;
  private sleep: PowerRequest = { state: 'off', error: null };
  private readonly lid: LinuxPowerInhibitor;
  private retry?: ReturnType<typeof setTimeout>;
  private disposed = false;
  private syncFailed = false;
  private retryAt = 0;
  private readonly listeners = new Set<(status: PowerStatus) => void>();

  constructor(
    private preferences: PowerPreferences,
    private readonly blocker: SleepBlocker,
    private readonly persist: (preferences: PowerPreferences) => void,
    private readonly platform: NodeJS.Platform = process.platform,
    makeLid = (changed: () => void) => new LinuxPowerInhibitor(changed),
  ) {
    this.sleep = { state: preferences.preventSleep ? 'waiting' : 'off', error: null };
    this.lid = makeLid(() => {
      this.publish();
      this.scheduleRetry();
    });
  }

  getStatus(): PowerStatus {
    const enabled = this.preferences.preventSleep;
    return {
      revision: this.revision,
      preferences: { ...this.preferences },
      platform: ['darwin', 'win32', 'linux'].includes(this.platform)
        ? (this.platform as 'darwin' | 'win32' | 'linux')
        : 'other',
      workingAgentCount: this.count,
      sleep:
        enabled && this.syncFailed && this.sleep.state !== 'failed'
          ? { state: 'failed', error: 'sync' }
          : { ...this.sleep },
      lid:
        this.platform !== 'linux'
          ? { state: 'unsupported', error: null }
          : !enabled || !this.preferences.keepAwakeOnLidClose
            ? { state: 'off', error: null }
            : this.syncFailed
              ? { state: 'failed', error: 'sync' }
              : !this.count
                ? { state: 'waiting', error: null }
                : { ...this.lid.status },
    };
  }

  update(patch: PowerPreferencesPatch): PowerStatus {
    const next = { ...this.preferences, ...PowerPreferencesPatchSchema.parse(patch) };
    this.persist(next);
    this.preferences = next;
    this.retryAt = 0;
    this.lid.resetFailure();
    this.reconcile();
    return this.getStatus();
  }

  setWorkingCount(count: number, syncFailed = false): void {
    this.count = count;
    this.syncFailed = syncFailed;
    this.reconcile();
  }

  subscribe(listener: (status: PowerStatus) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  /** Rechecks OS ownership after resume; no stale ID is treated as a live assertion. */
  reconcile(): void {
    if (this.disposed) return;
    const wanted = this.preferences.preventSleep && this.count > 0;
    try {
      if (this.blockerId !== undefined && !this.blocker.isStarted(this.blockerId))
        this.blockerId = undefined;
      if (wanted) {
        if (this.blockerId === undefined && Date.now() < this.retryAt)
          throw new Error('Waiting for retry');
        if (this.blockerId === undefined)
          this.blockerId = this.blocker.start('prevent-app-suspension');
        if (!this.blocker.isStarted(this.blockerId))
          throw new Error('Sleep assertion was not registered');
        this.sleep = { state: 'requested', error: null };
      } else {
        if (this.blockerId !== undefined) {
          this.blocker.stop(this.blockerId);
          if (this.blocker.isStarted(this.blockerId))
            throw new Error('Sleep assertion was not released');
          this.blockerId = undefined;
        }
        this.sleep = { state: this.preferences.preventSleep ? 'waiting' : 'off', error: null };
      }
    } catch {
      if (Date.now() >= this.retryAt) this.retryAt = Date.now() + 30_000;
      this.sleep = { state: 'failed', error: wanted ? 'service' : 'release' };
    }
    if (wanted && this.preferences.keepAwakeOnLidClose && this.platform === 'linux')
      this.lid.start();
    else this.lid.stop();
    if (this.sleep.state !== 'failed' && this.lid.status.state !== 'failed' && this.retry) {
      clearTimeout(this.retry);
      this.retry = undefined;
    }
    this.publish();
    this.scheduleRetry();
  }

  dispose(): void {
    this.count = 0;
    this.reconcile();
    this.disposed = true;
    if (this.retry) clearTimeout(this.retry);
    this.lid.stop();
    this.listeners.clear();
  }

  private scheduleRetry(): void {
    if (this.disposed || this.retry) return;
    const lidRetry = this.lid.status.state === 'failed' && this.lid.status.error === 'service';
    if (this.sleep.state !== 'failed' && !lidRetry) return;
    this.retry = setTimeout(() => {
      this.retry = undefined;
      this.reconcile();
    }, 30_000);
    this.retry.unref();
  }

  private publish(): void {
    this.revision++;
    const status = this.getStatus();
    for (const listener of this.listeners) listener(status);
  }
}
