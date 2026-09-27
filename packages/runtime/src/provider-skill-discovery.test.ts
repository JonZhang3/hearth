import { afterEach, describe, expect, test } from 'bun:test';
import { mkdtempSync, mkdirSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { reconcileNativeSkills, scanProviderSkillRoots } from './provider-skill-discovery';

const directories: string[] = [];

function temporaryDirectory(): string {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-provider-skills-'));
  directories.push(directory);
  return directory;
}

afterEach(() => {
  for (const directory of directories.splice(0))
    rmSync(directory, { recursive: true, force: true });
});

describe('Provider Skill discovery', () => {
  test('scans only declared roots and reads Skill frontmatter', () => {
    const personalRoot = temporaryDirectory();
    const unrelatedRoot = temporaryDirectory();
    mkdirSync(join(personalRoot, 'reviewer'));
    mkdirSync(join(unrelatedRoot, 'ignored'));
    writeFileSync(
      join(personalRoot, 'reviewer', 'SKILL.md'),
      '---\nname: code-review\ndescription: Review a change carefully.\n---\n',
    );
    writeFileSync(
      join(unrelatedRoot, 'ignored', 'SKILL.md'),
      '---\nname: ignored\ndescription: Must not be discovered.\n---\n',
    );

    const skills = scanProviderSkillRoots([{ path: personalRoot, scope: 'personal' }]);

    expect(skills).toHaveLength(1);
    expect(skills[0]).toMatchObject({
      name: 'code-review',
      description: 'Review a change carefully.',
      scope: 'personal',
      enabled: true,
    });
    expect(skills[0]?.path).toBe(realpathSync(join(personalRoot, 'reviewer', 'SKILL.md')));
  });

  test('combines native availability while retaining unavailable filesystem Skills', () => {
    const reconciled = reconcileNativeSkills(
      [
        { name: 'plugin:writer', description: 'Native description' },
        { name: 'built-in-only', description: 'Provided by the Agent' },
      ],
      [
        {
          name: 'writer',
          description: 'Filesystem description',
          scope: 'plugin',
          path: '/plugins/writer/SKILL.md',
          enabled: true,
        },
        {
          name: 'disabled-skill',
          description: '',
          scope: 'personal',
          path: '/skills/disabled-skill/SKILL.md',
          enabled: true,
        },
      ],
    );

    expect(reconciled).toEqual([
      {
        name: 'plugin:writer',
        description: 'Native description',
        scope: 'plugin',
        path: '/plugins/writer/SKILL.md',
        enabled: true,
      },
      {
        name: 'built-in-only',
        description: 'Provided by the Agent',
        scope: 'builtin',
        enabled: true,
      },
      {
        name: 'disabled-skill',
        description: '',
        scope: 'personal',
        path: '/skills/disabled-skill/SKILL.md',
        enabled: false,
      },
    ]);
  });
});
