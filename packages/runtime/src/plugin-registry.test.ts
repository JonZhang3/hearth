import { describe, expect, test } from 'bun:test';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { PluginRegistry } from './plugin-registry.ts';
import { bundledPluginFiles } from './bundled-plugins.ts';
import { prepareTerminalPlugins } from './terminal-plugins.ts';
import { ProviderRegistry } from './provider-registry.ts';
import type { ProviderAdapter } from './provider-adapter.ts';
import { SkillCatalog } from './skill-catalog.ts';
import type { ProviderTerminalLaunch } from './provider-registry.ts';
import { ChatResourceSchema, RuntimeRequestSchema, PluginDetailSchema } from '@hearth/contracts';

function fixture() {
  let disabled: string[] = [];
  let changes = 0;
  const plugins = new PluginRegistry(
    () => disabled,
    (ids) => {
      disabled = ids;
    },
    () => changes++,
  );
  return {
    plugins,
    changes: () => changes,
    reload: () =>
      new PluginRegistry(
        () => disabled,
        (ids) => {
          disabled = ids;
        },
      ),
  };
}
const id = 'hearth.code-simplifier';

describe('bundled plugins', () => {
  test('ships exact reviewed sources without third-party notices for the original plugin', () => {
    for (const [path, content] of Object.entries(bundledPluginFiles)) {
      const [pluginName, ...resourcePath] = path.split('/');
      const directory = new URL(`../../plugins/${pluginName}/`, import.meta.url);
      const bytes = readFileSync(new URL(resourcePath.join('/'), directory));
      // Text resources are archived with LF endings regardless of the checkout's line endings.
      const source =
        resourcePath.join('/') === 'icon.png'
          ? bytes.toString('base64')
          : bytes.toString('utf8').replace(/\r\n?/g, '\n');
      expect(source).toBe(content);
      if (resourcePath.join('/') === 'plugin.json') {
        const metadata = JSON.parse(readFileSync(new URL('package.json', directory), 'utf8'));
        expect(JSON.parse(content).version).toBe(metadata.version);
      }
    }
    const detail = PluginDetailSchema.parse(fixture().plugins.read(id));
    expect(detail.name).toBe('code-simplifier');
    expect(detail.displayName).toBe('Code Simplifier');
    expect(detail.category).toBe('development');
    expect(detail.icon).toBe(
      `data:image/png;base64,${bundledPluginFiles['code-simplifier/icon.png']}`,
    );
    expect(detail.license).toBeUndefined();
    expect(ChatResourceSchema.parse(fixture().plugins.resources()[0])).toMatchObject({
      displayName: detail.displayName,
      icon: detail.icon,
      pluginOwner: { pluginId: id, componentId: `${id}/skills/code-simplifier` },
    });
    expect(detail.licenseText).toBeUndefined();
    expect(detail.upstream).toBeUndefined();
    expect(bundledPluginFiles['code-simplifier/LICENSE']).toBeUndefined();
    expect(bundledPluginFiles['code-simplifier/UPSTREAM.md']).toBeUndefined();
    expect(detail.markdown).not.toContain('model: opus');
    expect(detail.markdown).toContain('disable-model-invocation: true');
    expect(bundledPluginFiles['code-simplifier/skills/code-simplifier/agents/openai.yaml']).toBe(
      'policy:\n  allow_implicit_invocation: false\n',
    );
  });
  test('keeps same-named components owned by distinct plugin namespaces', () => {
    const files = { ...bundledPluginFiles };
    for (const [path, content] of Object.entries(bundledPluginFiles)) {
      files[path.replace('code-simplifier/', 'another-plugin/')] = path.endsWith('/plugin.json')
        ? JSON.stringify({
            ...JSON.parse(content),
            name: 'another-plugin',
            hearth: { id: 'example.another', invocation: 'code-simplifier' },
          })
        : content;
    }
    const plugins = new PluginRegistry(
      () => [],
      () => {},
      undefined,
      files,
    );
    expect(plugins.calls('/hearth-another-plugin:code-simplifier')).toEqual([
      { pluginId: 'example.another', componentId: 'example.another/skills/code-simplifier' },
    ]);
    expect(plugins.calls('/code-simplifier')).toEqual([]);
    expect(plugins.calls('/hearth-code-simplifier:code-simplifier')).toEqual([
      { pluginId: id, componentId: `${id}/skills/code-simplifier` },
    ]);
  });
  test('loads plugins without presentation metadata and materializes exact PNG bytes', () => {
    const manifest = JSON.parse(bundledPluginFiles['code-simplifier/plugin.json']!);
    const { icon, category, displayName, ...minimal } = manifest;
    const files = { ...bundledPluginFiles };
    delete files['code-simplifier/icon.png'];
    files['code-simplifier/plugin.json'] = JSON.stringify(minimal);
    const plugins = new PluginRegistry(
      () => [],
      () => {},
      undefined,
      files,
    );
    expect(plugins.read(id)).toMatchObject({
      name: manifest.name,
      displayName: manifest.name,
      category: 'other',
    });
    expect(plugins.read(id).icon).toBeUndefined();
    const directory = mkdtempSync(join(tmpdir(), 'hearth-plugin-icon-'));
    try {
      const registry = fixture().plugins;
      const root = registry.materialize(directory);
      const target = join(root, 'code-simplifier/icon.png');
      expect(
        readFileSync(target).equals(
          Buffer.from(bundledPluginFiles['code-simplifier/icon.png']!, 'base64'),
        ),
      ).toBe(true);
      writeFileSync(target, 'corrupted image');
      expect(() => registry.materialize(directory)).toThrow('modified');
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
    expect(
      () =>
        new PluginRegistry(
          () => [],
          () => {},
          undefined,
          {
            ...files,
            'code-simplifier/plugin.json': JSON.stringify({ ...minimal, icon: '../icon.png' }),
          },
        ),
    ).toThrow();
    expect(
      () =>
        new PluginRegistry(
          () => [],
          () => {},
          undefined,
          {
            ...files,
            'code-simplifier/plugin.json': JSON.stringify(manifest),
          },
        ),
    ).toThrow('Missing plugin resource: icon.png');
  });
  test('preserves optional license and attribution resources when supplied', () => {
    const manifest = JSON.parse(bundledPluginFiles['code-simplifier/plugin.json']!);
    const plugins = new PluginRegistry(
      () => [],
      () => {},
      undefined,
      {
        ...bundledPluginFiles,
        'code-simplifier/plugin.json': JSON.stringify({ ...manifest, license: 'MIT' }),
        'code-simplifier/LICENSE': 'Example license text',
        'code-simplifier/UPSTREAM.md': 'Example source attribution',
      },
    );
    expect(PluginDetailSchema.parse(plugins.read(id))).toMatchObject({
      license: 'MIT',
      licenseText: 'Example license text',
      upstream: 'Example source attribution',
    });
  });
  test('persists stable plugin state independently of the skill inventory', () => {
    const f = fixture();
    expect(f.plugins.resources()).toHaveLength(1);
    const component = f.plugins.list()[0]!.components[0]!.id;
    f.plugins.setEnabled(id, false);
    expect(f.reload().read(id).enabled).toBe(false);
    expect(f.plugins.resources()).toEqual([]);
    expect(f.plugins.list()[0]!.components[0]!.id).toBe(component);
    f.plugins.setEnabled(id, true);
    expect(f.changes()).toBe(2);
    expect(f.plugins.resources()[0]).toMatchObject({
      pluginOwner: { pluginId: id, componentId: component },
    });
  });
  test('rejects unknown plugins, malformed paths and missing resources', () => {
    expect(() => fixture().plugins.read('../LICENSE')).toThrow();
    expect(
      () =>
        new PluginRegistry(
          () => [],
          () => {},
          undefined,
          { ...bundledPluginFiles, 'code-simplifier/.mcp.json': '{}' },
        ),
    ).toThrow('Unsupported');
    expect(
      () =>
        new PluginRegistry(
          () => [],
          () => {},
          undefined,
          { '../x': 'x' },
        ),
    ).toThrow();
    const files = { ...bundledPluginFiles };
    delete files['code-simplifier/skills/code-simplifier/SKILL.md'];
    expect(
      () =>
        new PluginRegistry(
          () => [],
          () => {},
          undefined,
          files,
        ),
    ).toThrow();
  });
  test('expands only explicit unquoted invocations and blocks disabled old messages', () => {
    const { plugins } = fixture();
    expect(plugins.expand('Please review this.')).toBe('Please review this.');
    expect(plugins.expand('> /hearth-code-simplifier:code-simplifier')).toBe(
      '> /hearth-code-simplifier:code-simplifier',
    );
    expect(plugins.expand('```\n/hearth-code-simplifier:code-simplifier\n```')).toBe(
      '```\n/hearth-code-simplifier:code-simplifier\n```',
    );
    expect(plugins.expand('/simplify')).toBe('/simplify');
    expect(plugins.expand('/hearth-code-simplifier:code-simplifier src')).toContain(
      plugins.read(id).markdown,
    );
    expect(
      plugins.expand('hello', 'other skill body /hearth-code-simplifier:code-simplifier'),
    ).toBe('other skill body /hearth-code-simplifier:code-simplifier');
    plugins.setEnabled(id, false);
    expect(plugins.expand('/simplify')).toBe('/simplify');
    expect(plugins.expand('/custom-skill')).toBe('/custom-skill');
    expect(() => plugins.expand('/hearth-code-simplifier:code-simplifier src')).toThrow(
      'Enable its plugin',
    );
  });
  test('applies the same policy to native plugin spellings without capturing other commands', () => {
    const { plugins } = fixture();
    const spellings = [
      '/hearth-code-simplifier:code-simplifier',
      '/hearth-code-simplifier:code-simplifier',
    ];
    const expected = plugins.calls('/hearth-code-simplifier:code-simplifier');
    for (const token of spellings) {
      expect(plugins.calls(`${token} src`)).toEqual(expected);
      expect(plugins.calls(`\`${token}\``)).toEqual([]);
      expect(plugins.calls(`> ${token}`)).toEqual([]);
      expect(plugins.calls(`\`\`\`\n${token}\n\`\`\``)).toEqual([]);
    }
    for (const token of [
      '/code-simplifier',
      '/skill:code-simplifier',
      '$code-simplifier:code-simplifier',
      '/skill:another',
      '/hearth-debug:review',
      '$another:code-simplifier',
    ])
      expect(plugins.calls(token)).toEqual([]);
    plugins.setEnabled(id, false);
    for (const token of spellings)
      expect(() => plugins.assertAvailable(`${token} src`)).toThrow('Enable its plugin');
  });
  test('preserves unrelated hearth-prefixed skills while deduplicating exact bundled names', async () => {
    const { plugins } = fixture();
    const resources = [
      'hearth-debug',
      'hearth-code-simplifier-notes',
      'code-simplifier',
      'hearth-code-simplifier:code-simplifier',
    ].map((name) => ({ kind: 'skill', name }));
    const registry = Object.assign(Object.create(ProviderRegistry.prototype), {
      plugins,
      skills: { listComposer: async () => resources },
    }) as ProviderRegistry;
    expect(
      (await registry.listComposerSkills({} as ProviderAdapter, '/workspace')).map(
        (resource) => resource.name,
      ),
    ).toEqual([
      'code-simplifier',
      'hearth-debug',
      'hearth-code-simplifier-notes',
      'code-simplifier',
    ]);
    plugins.setEnabled(id, false);
    expect(
      (await registry.listComposerSkills({} as ProviderAdapter, '/workspace')).map(
        (resource) => resource.name,
      ),
    ).toEqual(['hearth-debug', 'hearth-code-simplifier-notes', 'code-simplifier']);
  });
  test('keeps relay clients isolated and uses the latest policy for queued dispatch', async () => {
    const { plugins } = fixture();
    const a = { owner: 'desktop-a', revision: 1, disabled: [] };
    const b = { owner: 'desktop-b', revision: 1, disabled: [id] };
    plugins.run(a, () => plugins.bindInvocation('thread-a'));
    plugins.run(b, () => plugins.bindInvocation('thread-b'));
    expect(plugins.runForInvocation('thread-a', () => plugins.resources())).toHaveLength(1);
    expect(plugins.runForInvocation('thread-b', () => plugins.resources())).toHaveLength(0);
    plugins.sync({ ...a, revision: 2, disabled: [id] });
    plugins.sync(a);
    expect(() =>
      plugins.runForInvocation('thread-a', () =>
        plugins.expand('/hearth-code-simplifier:code-simplifier'),
      ),
    ).toThrow();
    expect(plugins.read(id).enabled).toBe(true);
    await plugins.run(b, async () => {
      await Promise.resolve();
      expect(plugins.resources()).toEqual([]);
    });
  });
  test('preserves policy through transport validation', () => {
    expect(
      RuntimeRequestSchema.parse({
        kind: 'request',
        id: '1',
        method: 'plugins.list',
        params: {},
        pluginPolicy: { owner: 'a', revision: 4, disabled: [id] },
      }).pluginPolicy?.revision,
    ).toBe(4);
  });
  test('a restarted relay fails closed until a desktop supplies policy', () => {
    const plugins = new PluginRegistry(
      () => [],
      () => {},
      undefined,
      bundledPluginFiles,
      true,
    );
    expect(() => plugins.expand('/hearth-code-simplifier:code-simplifier')).toThrow();
    expect(
      plugins.run({ owner: 'desktop', revision: 0, disabled: [] }, () => plugins.resources()),
    ).toHaveLength(1);
    expect(
      plugins.run({ owner: 'desktop', revision: 0, disabled: [] }, () =>
        plugins.runForInvocation('unbound-restored-command', () => plugins.resources()),
      ),
    ).toEqual([]);
  });
  for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const)
    test(`expands Hearth skills for ${kind} including native catalogs`, async () => {
      const { plugins } = fixture();
      const adapter = {
        kind,
        skillCatalogMode: kind === 'pi' ? 'native' : 'file',
        config: { instanceId: kind },
        discoverSkills: async () => [],
      } as unknown as ProviderAdapter;
      const directory = mkdtempSync(join(tmpdir(), 'hearth-plugin-chat-'));
      try {
        const registry = Object.assign(Object.create(ProviderRegistry.prototype), {
          plugins,
          skills: new SkillCatalog(
            () => [adapter],
            () => [],
            () => {},
            directory,
          ),
        }) as ProviderRegistry;
        expect(
          await registry.expandSkillPrompt(
            adapter,
            directory,
            '/hearth-code-simplifier:code-simplifier',
          ),
        ).toContain(plugins.read(id).markdown);
        plugins.setEnabled(id, false);
        await expect(
          registry.expandSkillPrompt(adapter, directory, '/hearth-code-simplifier:code-simplifier'),
        ).rejects.toThrow();
      } finally {
        rmSync(directory, { recursive: true, force: true });
      }
    });
  test('materializes immutable host-local snapshots and detects modified resources', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-plugin-resource-'));
    try {
      const { plugins } = fixture();
      const root = plugins.materialize(directory);
      expect(plugins.materialize(directory)).toBe(root);
      plugins.setEnabled(id, false);
      expect(plugins.materialize(directory)).toBe(root);
      writeFileSync(join(root, 'code-simplifier/skills/code-simplifier/SKILL.md'), 'changed');
      expect(() => plugins.materialize(directory)).toThrow('modified');
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });
});

describe('terminal plugin adapters', () => {
  for (const agent of ['codex', 'claude', 'opencode', 'pi'] as const)
    test(`${agent} preserves account configuration and recovery arguments`, async () => {
      const directory = mkdtempSync(join(tmpdir(), 'hearth-terminal-plugin-'));
      try {
        const { plugins } = fixture();
        const original: ProviderTerminalLaunch = {
          agent,
          accountId: null,
          executable: agent,
          args: ['resume', 'session-123'],
          environment: {
            CODEX_HOME: directory,
            ACCOUNT: 'preserved',
            OPENCODE_CONFIG_CONTENT: JSON.stringify({
              theme: 'custom',
              skills: { paths: ['/native'] },
              command: {
                review: { template: 'review' },
                'code-simplifier': { template: 'user command' },
              },
              mcp: { native: { enabled: false } },
            }),
          },
        };
        const launch = await prepareTerminalPlugins(
          plugins,
          original,
          directory,
          async () => '--plugin-dir plugin --skill opencode',
          directory,
        );
        expect(original.args).toEqual(['resume', 'session-123']);
        expect(launch.args.slice(0, 2)).toEqual(original.args);
        expect(launch.environment.ACCOUNT).toBe('preserved');
        if (agent === 'claude') expect(launch.args).toContain('--plugin-dir');
        if (agent === 'pi') expect(launch.args).toContain('--skill');
        if (agent === 'codex')
          expect(
            launch.args.some((arg) =>
              /^plugins.code-simplifier@hearth-bundled-.+\.enabled=true$/.test(arg),
            ),
          ).toBe(true);
        if (agent === 'opencode') {
          const config = JSON.parse(launch.environment.HEARTH_TERMINAL_MCP_CONFIG!);
          expect(config.skills).toEqual({ paths: ['/native'] });
          expect(config.command.review.template).toBe('review');
          expect(config.command['code-simplifier'].template).toBe('user command');
          expect(config.command['hearth-code-simplifier:code-simplifier'].template).toContain(
            '$ARGUMENTS',
          );
          expect(config.mcp.native.enabled).toBe(false);
        }
        plugins.setEnabled(id, false);
        expect(await prepareTerminalPlugins(plugins, original, directory)).toBe(original);
      } finally {
        rmSync(directory, { recursive: true, force: true });
      }
    });
  test('rejects unsupported CLI interfaces and external OpenCode servers truthfully', async () => {
    const launch: ProviderTerminalLaunch = {
      agent: 'claude',
      accountId: null,
      executable: 'fake',
      args: [],
      environment: {},
    };
    await expect(
      prepareTerminalPlugins(fixture().plugins, launch, '.', async () => 'old'),
    ).rejects.toThrow('Update the CLI');
    await expect(
      prepareTerminalPlugins(
        fixture().plugins,
        { ...launch, agent: 'opencode', args: ['attach', 'http://localhost:1'] },
        '.',
      ),
    ).rejects.toThrow();
  });
});
