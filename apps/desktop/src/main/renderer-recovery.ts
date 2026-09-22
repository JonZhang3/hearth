export type RendererExitReason =
  | 'clean-exit'
  | 'abnormal-exit'
  | 'killed'
  | 'crashed'
  | 'oom'
  | 'launch-failed'
  | 'integrity-failure';

export type RendererRecoveryAction = 'ignore' | 'reload' | 'prompt';

/** Prevents an unhealthy Renderer from entering an automatic reload loop. */
export class RendererRecoveryPolicy {
  private lastAutomaticRecoveryAt: number | undefined;

  constructor(private readonly recoveryWindowMs: number) {}

  /** Chooses one bounded recovery action for the observed Renderer exit. */
  decide(reason: RendererExitReason, now: number): RendererRecoveryAction {
    if (reason === 'clean-exit') return 'ignore';
    if (
      this.lastAutomaticRecoveryAt !== undefined &&
      now - this.lastAutomaticRecoveryAt < this.recoveryWindowMs
    ) {
      return 'prompt';
    }
    this.lastAutomaticRecoveryAt = now;
    return 'reload';
  }

  /** Allows an explicit user retry to start a fresh bounded recovery window. */
  reset(): void {
    this.lastAutomaticRecoveryAt = undefined;
  }
}
