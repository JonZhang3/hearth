import type { ProviderBackgroundActivity, ProviderHostPowerState } from '@hearth/contracts';

/** Decides whether periodic Provider work is justified by active UI demand and host state. */
export class ProviderBackgroundPolicy {
  private activityExpiresAt = 0;
  private activityEligible = false;
  private hostState: ProviderHostPowerState = {
    suspended: false,
    locked: false,
    lowPower: false,
    thermalState: 'unknown',
  };

  constructor(private readonly now: () => number = Date.now) {}

  /** Replaces the Renderer activity lease using its bounded TTL. */
  reportActivity(activity: ProviderBackgroundActivity): void {
    this.activityEligible =
      activity.scope === 'provider-status' &&
      activity.visible &&
      (activity.focused || activity.recentlyInteracted);
    this.activityExpiresAt = this.now() + activity.ttlMs;
  }

  /** Updates Main-owned power and lock constraints. */
  updateHostState(state: ProviderHostPowerState): void {
    this.hostState = state;
  }

  /** Returns whether the current activity lease permits periodic Provider probes. */
  shouldRefresh(): boolean {
    const constrained =
      this.hostState.suspended ||
      this.hostState.locked ||
      this.hostState.lowPower ||
      this.hostState.thermalState === 'serious' ||
      this.hostState.thermalState === 'critical';
    return this.activityEligible && this.activityExpiresAt > this.now() && !constrained;
  }
}
