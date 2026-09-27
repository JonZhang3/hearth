import type { DiscoveredProviderSkill, ProviderSkillScope } from '@hearth/contracts';

export const GLOBAL_SKILL_GROUPS = [
  'personal',
  'plugin',
  'builtin',
  'managed',
] as const satisfies readonly ProviderSkillScope[];

export type SkillGroupFilter = 'all' | (typeof GLOBAL_SKILL_GROUPS)[number];
export type SkillProviderOption = DiscoveredProviderSkill['providers'][number];

/** Collects stable Provider-instance options from a deduplicated Skill inventory. */
export function collectSkillProviders(
  skills: readonly DiscoveredProviderSkill[],
): SkillProviderOption[] {
  const providers = new Map<string, SkillProviderOption>();
  for (const skill of skills)
    for (const provider of skill.providers) providers.set(provider.instanceId, provider);
  return [...providers.values()].sort((left, right) =>
    left.displayName.localeCompare(right.displayName, undefined, { sensitivity: 'base' }),
  );
}

/** Combines text, source, and Provider filters; selected Providers match with OR semantics. */
export function filterSkills(
  skills: readonly DiscoveredProviderSkill[],
  options: {
    query: string;
    group: SkillGroupFilter;
    providerInstanceIds: readonly string[];
  },
): DiscoveredProviderSkill[] {
  const normalized = options.query.trim().toLocaleLowerCase();
  const providerIds = new Set(options.providerInstanceIds);
  return skills.filter(
    (skill) =>
      (options.group === 'all' || skill.scope === options.group) &&
      (providerIds.size === 0 ||
        skill.providers.some(({ instanceId }) => providerIds.has(instanceId))) &&
      (!normalized ||
        [
          skill.name,
          skill.description,
          skill.sourceName,
          ...skill.providers.map(({ displayName }) => displayName),
        ].some((value) => value?.toLocaleLowerCase().includes(normalized))),
  );
}
