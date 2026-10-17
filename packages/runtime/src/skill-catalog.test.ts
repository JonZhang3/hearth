import { createHash } from 'node:crypto';
import { mkdirSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { mkdtempSync } from 'node:fs';
import { describe, expect, test } from 'bun:test';
import { ProviderInstanceConfigSchema, type ChatResource } from '@hearth/contracts';
import type { ProviderAdapter, ProviderDiscoveredSkill } from './provider-adapter.ts';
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
  for (const commandName of ['Review', 'review']) {
    for (const withNativeSkill of [false, true]) {
      test(`preserves native name casing and merge order: command=${commandName}, native=${withNativeSkill}`, async () => {
        const root = mkdtempSync(join(tmpdir(), 'hearth-skill-name-casing-'));
        try {
          const home = join(root, 'home');
          const workspace = join(root, 'workspace');
          skillFile(join(home, '.agents', 'skills'), 'review', 'review', 'File review');
          const fileAdapter = adapter('opencode', 'file', []);
          const catalog = new SkillCatalog(
            () => [fileAdapter],
            () => [],
            () => undefined,
            home,
          );
          const command: ChatResource = {
            kind: 'command',
            name: commandName,
            description: 'Custom review',
          };
          const nativeSkill: ChatResource = {
            kind: 'skill',
            name: 'review',
            description: 'Native review',
            execution: 'native',
            invocation: 'review',
          };
          const nativeResources = withNativeSkill ? [command, nativeSkill] : [command];
          const expected: ChatResource[] =
            commandName === 'review'
              ? []
              : [
                  {
                    kind: 'skill',
                    name: 'review',
                    description: withNativeSkill ? 'Native review' : 'review',
                    scope: 'personal',
                    execution: withNativeSkill ? 'native' : 'file',
                    invocation: 'review',
                  },
                ];
          expect(await catalog.listComposer(fileAdapter, workspace, nativeResources)).toEqual(
            expected,
          );
          expect(
            await catalog.listComposer(fileAdapter, workspace, [...nativeResources].reverse()),
          ).toEqual(expected);
        } finally {
          rmSync(root, { recursive: true, force: true });
        }
      });
    }
  }

  test('file expansion preserves exact names when native names differ only in casing', async () => {
    const root = mkdtempSync(join(tmpdir(), 'hearth-skill-exact-invocation-'));
    try {
      const home = join(root, 'home');
      const workspace = join(root, 'workspace');
      skillFile(join(home, '.agents', 'skills'), 'review', 'review', 'FILE_BODY_SENTINEL');
      const fileAdapter = adapter('opencode', 'file', []);
      const catalog = new SkillCatalog(
        () => [fileAdapter],
        () => [],
        () => undefined,
        home,
      );
      expect(
        await catalog.expandPrompt(fileAdapter, workspace, '/Review inspect', ['Review']),
      ).toBe('/Review inspect');
      const expanded = await catalog.expandPrompt(
        fileAdapter,
        workspace,
        '/Review /review inspect',
        ['Review'],
      );
      expect(expanded.split('FILE_BODY_SENTINEL')).toHaveLength(2);
      expect(expanded).toContain('## /review');
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });

  test('merges native Skill commands while preserving file scope and disabled state', async () => {
    const root = mkdtempSync(join(tmpdir(), 'hearth-native-skill-commands-'));
    try {
      const home = join(root, 'home');
      const workspace = join(root, 'workspace');
      const path = skillFile(join(home, '.agents', 'skills'), 'beui', 'beui', 'UI instructions');
      const fileAdapter = adapter('opencode', 'file', []);
      const disabled: string[] = [];
      const catalog = new SkillCatalog(
        () => [fileAdapter],
        () => disabled,
        () => undefined,
        home,
      );
      const nativeSkills = [
        {
          kind: 'skill' as const,
          name: 'beui',
          description: 'Native UI',
          execution: 'native' as const,
          invocation: 'beui',
        },
        {
          kind: 'skill' as const,
          name: 'provider-only',
          description: 'Native only',
          execution: 'native' as const,
          invocation: 'provider-only',
        },
      ];
      await expect(catalog.listComposer(fileAdapter, workspace, nativeSkills)).resolves.toEqual([
        {
          kind: 'skill',
          name: 'beui',
          description: 'Native UI',
          scope: 'personal',
          execution: 'native',
          invocation: 'beui',
        },
        nativeSkills[1]!,
      ]);
      await expect(
        catalog.listComposer(fileAdapter, workspace, [
          { kind: 'command', name: 'beui', description: 'Custom UI command', source: 'command' },
        ]),
      ).resolves.toEqual([]);
      expect(await catalog.expandPrompt(fileAdapter, workspace, '/beui inspect', ['beui'])).toBe(
        '/beui inspect',
      );
      expect(
        await catalog.expandPrompt(
          fileAdapter,
          workspace,
          'Attachment mentions /beui',
          [],
          'Explain attachment',
        ),
      ).toBe('Attachment mentions /beui');
      disabled.push(idForPath(path));
      await expect(catalog.listComposer(fileAdapter, workspace, nativeSkills)).resolves.toEqual([
        nativeSkills[1]!,
      ]);
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });

  test('isolates file catalogs by Provider while keeping project and personal .agents skills shared', async () => {
    const root = mkdtempSync(join(tmpdir(), 'hearth-skill-provider-isolation-'));
    try {
      const home = join(root, 'home');
      const workspace = join(root, 'workspace');
      skillFile(
        join(workspace, '.agents', 'skills'),
        'project-check',
        'project-check',
        'Shared project',
      );
      skillFile(
        join(home, '.agents', 'skills'),
        'personal-check',
        'personal-check',
        'Shared personal',
      );
      const codex = adapter('codex', 'file', [
        {
          name: 'review-agent',
          description: 'Codex review',
          scope: 'builtin',
          path: skillFile(root, 'codex/review-agent', 'review-agent', 'Codex instructions'),
          enabled: true,
        },
      ]);
      const claude = adapter('claude', 'file', [
        {
          name: 'claude-check',
          description: 'Claude check',
          scope: 'plugin',
          path: skillFile(root, 'claude/check', 'claude-check', 'Claude instructions'),
          enabled: true,
        },
      ]);
      const catalog = new SkillCatalog(
        () => [codex, claude],
        () => [],
        () => undefined,
        home,
      );

      expect((await catalog.listComposer(claude, workspace)).map(({ name }) => name)).toEqual([
        'project-check',
        'personal-check',
        'claude-check',
      ]);
      expect((await catalog.listComposer(codex, workspace)).map(({ name }) => name)).toEqual([
        'project-check',
        'personal-check',
        'review-agent',
      ]);
      await expect(catalog.expandPrompt(claude, workspace, '/review-agent inspect')).resolves.toBe(
        '/review-agent inspect',
      );
      await expect(catalog.expandPrompt(codex, workspace, '/claude-check inspect')).resolves.toBe(
        '/claude-check inspect',
      );
      const prompt = await catalog.expandPrompt(
        claude,
        workspace,
        '/project-check /personal-check /claude-check',
      );
      expect(prompt).toContain('Shared project');
      expect(prompt).toContain('Shared personal');
      expect(prompt).toContain('Claude instructions');
      expect(prompt).not.toContain('Codex instructions');
      // Settings retain the complete inventory even though Composer follows the selected Provider.
      expect((await catalog.listGlobal()).skills.map(({ name }) => name)).toContain('review-agent');
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });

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

  test('uses only the current native adapter catalog and preserves invocation metadata', async () => {
    const fileAdapter = adapter('files', 'file', []);
    const nativeAdapter = adapter('native', 'native', [
      {
        name: 'audit',
        description: 'Audit changes',
        scope: 'plugin',
        enabled: true,
        execution: 'native',
        invocation: 'skill:audit',
        aliases: ['check'],
      },
    ]);
    const catalog = new SkillCatalog(
      () => [fileAdapter, nativeAdapter],
      () => [],
      () => undefined,
    );

    await expect(catalog.listComposer(nativeAdapter, '/workspace')).resolves.toEqual([
      {
        kind: 'skill',
        name: 'audit',
        description: 'Audit changes',
        scope: 'plugin',
        execution: 'native',
        invocation: 'skill:audit',
        aliases: ['check'],
      },
    ]);
    await expect(catalog.expandPrompt(nativeAdapter, '/workspace', '/audit')).resolves.toBe(
      '/audit',
    );
  });

  test('creates and discovers a Personal file when only a native adapter is enabled', async () => {
    const root = mkdtempSync(join(tmpdir(), 'hearth-skill-create-'));
    try {
      const nativeAdapter = adapter('native', 'native', []);
      const catalog = new SkillCatalog(
        () => [nativeAdapter],
        () => [],
        () => undefined,
        root,
      );

      await expect(catalog.createPersonal('Code Review')).resolves.toMatchObject({
        name: 'code-review',
        scope: 'personal',
        execution: { kind: 'file', invocation: 'code-review' },
        enabled: true,
        manageable: true,
      });
      await expect(catalog.createPersonal('Code Review')).rejects.toMatchObject({
        code: 'SKILL_ALREADY_EXISTS',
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
