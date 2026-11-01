import type { ProviderSkillInventory } from '@hearth/contracts';

let pending: Promise<ProviderSkillInventory> | undefined;

/** Shares an in-flight discovery between Settings search and the Skills section. */
export function loadSettingsSkillInventory(): Promise<ProviderSkillInventory> {
  pending ??= window.hearth.providers.listSkills(false).finally(() => {
    pending = undefined;
  });
  return pending;
}
