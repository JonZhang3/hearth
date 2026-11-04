import type { ProviderDiscoveredSkill } from './provider-adapter.ts';
import { createHash } from 'node:crypto';
import { mkdirSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { mkdtempSync } from 'node:fs';
import { describe, expect, test } from 'bun:test';
import { ProviderInstanceConfigSchema } from '@hearth/contracts';
import type { ProviderAdapter } from './provider-adapter.ts';
import { SkillCatalog } from './skill-catalog.ts';

function skillFile(root: string, directory: string, name: string, body: string): string {
  const path = join(root, directory, 'SKILL.md');
  mkdirSync(join(root, directory), { recursive: true });
  writeFileSync(path, `---\nname: ${name}\ndescription: ${name}\n---\n\n${body}\n`);
  return realpathSync(path);
}

function idForPath(path: string): string {
  return createHash('sha256').update(`path\0${path}`).digest('base64url');
}

function adapter(
  instanceId: string,
  mode: 'file' | 'native',
  skills: ProviderDiscoveredSkill[],
): ProviderAdapter {
  const config = ProviderInstanceConfigSchema.parse({
    instanceId,
    kind: mode === 'native' ? 'pi' : 'codex',
    displayName: instanceId,
    enabled: true,
    binaryPath: instanceId,
  });
  return {
    kind: config.kind,
    config,
    skillCatalogMode: mode,
    discoverSkills: async () => skills,
  } as unknown as ProviderAdapter;
}

describe('SkillCatalog', () => {
  test('filters disabled files before name precedence and ignores pathless native entries', async () => {
    const root = mkdtempSync(join(tmpdir(), 'hearth-skill-catalog-'));
    try {
      const home = join(root, 'home');
      const workspace = join(root, 'workspace');
      mkdirSync(workspace);
      const projectPath = skillFile(root, 'provider-project', 'review', 'Project instructions');
      const personalPath = skillFile(
        join(home, '.agents', 'skills'),
        'review',
        'review',
        'Personal instructions',
      );
      const disabled: string[] = [];
      const fileAdapter = adapter('files', 'file', [
        {
          name: 'review',
          description: 'Project',
          scope: 'project',
          path: projectPath,
          enabled: true,
        },
        {
          name: 'untrusted-native',
          description: '',
          scope: 'builtin',
          enabled: true,
          execution: 'native',
        },
      ]);
      const catalog = new SkillCatalog(
        () => [fileAdapter],
        () => disabled,
        () => undefined,
        home,
      );

      await expect(catalog.listComposer(fileAdapter, workspace)).resolves.toEqual([
        {
          kind: 'skill',
          name: 'review',
          description: 'review',
          scope: 'personal',
          execution: 'file',
          invocation: 'review',
        },
      ]);
      disabled.push(idForPath(personalPath));
      await expect(catalog.listComposer(fileAdapter, workspace)).resolves.toEqual([
        {
          kind: 'skill',
          name: 'review',
          description: 'Project',
          scope: 'project',
          execution: 'file',
          invocation: 'review',
        },
      ]);
      await expect(
        catalog.expandPrompt(fileAdapter, workspace, '/review inspect this'),
      ).resolves.toBe(
        'The user invoked skill(s) with /name. Follow every instruction in each skill body.\n\n' +
          '## /review\n\n---\nname: review\ndescription: review\n---\n\nProject instructions\n\n' +
          '---\n\n/review inspect this',
      );
      await expect(
        catalog.expandPrompt(fileAdapter, workspace, '> /review quoted\n/Review uppercase'),
      ).resolves.toBe('> /review quoted\n/Review uppercase');
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });

  test('uses the current Provider state instead of re-enabling a fallback file', async () => {
    const root = mkdtempSync(join(tmpdir(), 'hearth-skill-provider-state-'));
    try {
      const home = join(root, 'home');
      const workspace = join(root, 'workspace');
      mkdirSync(workspace);
      const personalPath = skillFile(
        join(home, '.agents', 'skills'),
        'review',
        'review',
        'Personal instructions',
      );
      const fileAdapter = adapter('files', 'file', [
        {
          name: 'review',
          description: 'Disabled by Provider',
          scope: 'personal',
          path: personalPath,
          enabled: false,
        },
      ]);
      const catalog = new SkillCatalog(
        () => [fileAdapter],
        () => [],
        () => undefined,
        home,
      );

      await expect(catalog.listComposer(fileAdapter, workspace)).resolves.toEqual([]);
      await expect(
        catalog.expandPrompt(fileAdapter, workspace, '/review inspect this'),
      ).resolves.toBe('/review inspect this');
      await expect(catalog.listGlobal()).resolves.toMatchObject({
        skills: [
          {
            name: 'review',
            enabled: false,
            providers: [{ instanceId: 'files', enabled: false }],
          },
        ],
      });
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });

  test('keeps prompt expansion paths isolated across workspaces', async () => {
    const root = mkdtempSync(join(tmpdir(), 'hearth-skill-workspaces-'));
    try {
      const first = join(root, 'first');
      const second = join(root, 'second');
      skillFile(join(first, '.agents', 'skills'), 'review', 'review', 'First workspace');
      skillFile(join(second, '.agents', 'skills'), 'review', 'review', 'Second workspace');
      const fileAdapter = adapter('files', 'file', []);
      const catalog = new SkillCatalog(
        () => [fileAdapter],
        () => [],
        () => undefined,
        join(root, 'home'),
      );

      const [firstPrompt, secondPrompt] = await Promise.all([
        catalog.expandPrompt(fileAdapter, first, '/review first'),
        catalog.expandPrompt(fileAdapter, second, '/review second'),
      ]);
      expect(firstPrompt).toContain('First workspace');
      expect(firstPrompt).not.toContain('Second workspace');
      expect(secondPrompt).toContain('Second workspace');
      expect(secondPrompt).not.toContain('First workspace');
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });
});
