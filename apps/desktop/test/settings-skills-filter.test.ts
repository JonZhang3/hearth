import { describe, expect, test } from 'bun:test';
import {
  DiscoveredProviderSkillSchema,
  ProviderInstanceIdSchema,
  type DiscoveredProviderSkill,
} from '@hearth/contracts';
import {
  collectSkillProviders,
  filterSkills,
} from '../src/renderer/features/settings/skills-filter';

const codexId = ProviderInstanceIdSchema.parse('codex');
const claudeId = ProviderInstanceIdSchema.parse('claude');
const skills: DiscoveredProviderSkill[] = [
  DiscoveredProviderSkillSchema.parse({
    id: 'shared-review',
    name: 'Review',
    description: 'Review source changes',
    scope: 'personal',
    sourceName: 'Local',
    execution: { kind: 'file', invocation: 'review' },
    enabled: true,
    manageable: true,
    revealable: true,
    providers: [
      { instanceId: codexId, kind: 'codex', displayName: 'Codex', enabled: true },
      { instanceId: claudeId, kind: 'claude', displayName: 'Claude', enabled: true },
    ],
  }),
  DiscoveredProviderSkillSchema.parse({
    id: 'plugin-design',
    name: 'Design',
    description: 'Polish product UI',
    scope: 'plugin',
    execution: { kind: 'file', invocation: 'design' },
    enabled: true,
    manageable: true,
    revealable: true,
    providers: [{ instanceId: claudeId, kind: 'claude', displayName: 'Claude', enabled: true }],
  }),
];

describe('Settings Skill filters', () => {
  test('combines text, source, and Provider dimensions', () => {
    expect(
      filterSkills(skills, {
        query: 'source',
        group: 'personal',
        providerInstanceIds: [claudeId],
      }).map(({ id }) => id),
    ).toEqual(['shared-review']);
    expect(
      filterSkills(skills, {
        query: 'design',
        group: 'personal',
        providerInstanceIds: [],
      }),
    ).toEqual([]);
  });

  test('matches any selected Provider and returns unique sorted options', () => {
    expect(
      filterSkills(skills, {
        query: '',
        group: 'all',
        providerInstanceIds: [codexId, claudeId],
      }),
    ).toHaveLength(2);
    expect(collectSkillProviders(skills).map(({ displayName }) => displayName)).toEqual([
      'Claude',
      'Codex',
    ]);
  });
});
