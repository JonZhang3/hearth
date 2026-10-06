import type { ProviderInstanceId, ProviderSettingsEntry } from '@hearth/contracts';

/** Keeps an in-flight update visible while its refreshed version replaces the old snapshot. */
export function availableProviderUpdates(
  entries: ProviderSettingsEntry[],
  maintainingIds: ProviderInstanceId[] = [],
): ProviderSettingsEntry[] {
  return entries.filter(
    (entry) =>
      entry.config.enabled &&
      entry.snapshot?.installed &&
      (entry.maintenance.updateAvailable || maintainingIds.includes(entry.config.instanceId)),
  );
}

/** Prefers an executable update method and preserves manual installation-channel guidance. */
export function providerUpdateMethod(entry: ProviderSettingsEntry) {
  return (
    entry.maintenance.methods.find(
      (method) => method.direct && method.actions.includes('update'),
    ) ?? entry.maintenance.methods.find((method) => method.actions.includes('update'))
  );
}
