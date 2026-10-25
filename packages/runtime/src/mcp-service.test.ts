import { afterEach, describe, expect, test } from 'bun:test';
import { mkdtemp, mkdir, readFile, writeFile, rm, symlink, rename } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  ProviderInstanceConfigSchema,
  type McpAddInput,
  type ProviderInstanceConfig,
} from '@hearth/contracts';
import { McpService, mcpInventory } from './mcp-service.ts';

const roots: string[] = [];
const services: McpService[] = [];
const environmentNames: string[] = [];
afterEach(async () => {
  await Promise.all(services.splice(0).map((service) => service.close()));
  await Promise.all(roots.splice(0).map((root) => rm(root, { recursive: true, force: true })));
  for (const name of environmentNames.splice(0)) delete process.env[name];
});
async function setup(kind: ProviderInstanceConfig['kind'] = 'pi', binaryPath = 'unused') {
  const root = await mkdtemp(join(tmpdir(), 'hearth-mcp-'));
  roots.push(root);
  const source = `HEARTH_MCP_TEST_HOME_${roots.length}`;
  const xdgSource = `HEARTH_MCP_TEST_XDG_${roots.length}`;
  process.env[source] = root;
  process.env[xdgSource] = join(root, '.config');
  environmentNames.push(source, xdgSource);
  const config = ProviderInstanceConfigSchema.parse({
    instanceId: kind,
    kind,
    displayName: kind,
    enabled: true,
    binaryPath,
    agentDir: root,
    homePath: kind === 'claude' ? root : join(root, '.codex'),
    environmentVariables: { HOME: source, XDG_CONFIG_HOME: xdgSource },
  });
  let resourceChanges = 0;
  const service = new McpService(
    (id) => (id === config.instanceId ? config : undefined),
    undefined,
    undefined,
    join(root, 'hearth', 'mcp'),
    undefined,
    undefined,
    undefined,
    () => {
      resourceChanges++;
    },
  );
  services.push(service);
  const input: McpAddInput = {
    providerInstanceId: config.instanceId,
    name: 'docs',
    config: {
      type: 'http',
      url: 'https://example.com/mcp?token=secret',
      headers: { Authorization: 'Bearer secret' },
    },
  };
  return { root, config, service, input, resourceChanges: () => resourceChanges };
}
describe('persistent MCP configuration', () => {
  test('invalidates resources after native mutations, but not reads or rejected edits', async () => {
    const { config, service, input, resourceChanges } = await setup();
    await service.list(config.instanceId);
    expect(resourceChanges()).toBe(0);
    await service.add(input);
    expect(resourceChanges()).toBe(1);
    await service.list(config.instanceId);
    await expect(service.add(input)).rejects.toThrow('MCP_NAME_EXISTS');
    expect(resourceChanges()).toBe(1);
    await service.setEnabled({
      providerInstanceId: config.instanceId,
      name: input.name,
      enabled: false,
    });
    expect(resourceChanges()).toBe(2);
    const edit = await service.editRead({
      providerInstanceId: config.instanceId,
      name: input.name,
    });
    expect(resourceChanges()).toBe(2);
    expect(
      (
        await service.editUpdate({
          editId: edit.editId,
          config: { type: 'http', url: 'https://example.com/updated' },
        })
      ).complete,
    ).toBe(true);
    expect(resourceChanges()).toBe(3);
    const removal = await service.editRead({
      providerInstanceId: config.instanceId,
      name: input.name,
    });
    expect((await service.remove({ editId: removal.editId })).complete).toBe(true);
    expect(resourceChanges()).toBe(4);
    await service.list(config.instanceId);
    expect(resourceChanges()).toBe(4);
  });
  test('creates the default STDIO directory, reuses it, and honors a custom directory', async () => {
    const { root, service, input } = await setup();
    await service.add({
      ...input,
      name: 'default',
      config: { type: 'stdio', command: 'node', args: [] },
    });
    const directory = join(root, 'hearth', 'mcp');
    await writeFile(join(directory, 'keep.txt'), 'keep');
    await service.add({
      ...input,
      name: 'again',
      config: { type: 'stdio', command: 'node', args: [] },
    });
    const custom = join(root, 'custom', 'mcp');
    await service.add({
      ...input,
      name: 'custom',
      config: { type: 'stdio', command: 'node', args: [], cwd: custom },
    });
    const stored = JSON.parse(await readFile(join(root, 'mcp.json'), 'utf8')).mcpServers;
    expect(stored.default.cwd).toBe(directory);
    expect(stored.again.cwd).toBe(directory);
    expect(stored.custom.cwd).toBe(custom);
    expect(await readFile(join(directory, 'keep.txt'), 'utf8')).toBe('keep');
    await writeFile(join(custom, 'created.txt'), 'created');
    const blocked = join(root, 'not-a-directory');
    await writeFile(blocked, 'file');
    await expect(
      service.add({
        ...input,
        name: 'blocked',
        config: { type: 'stdio', command: 'node', args: [], cwd: blocked },
      }),
    ).rejects.toThrow('MCP_OPERATION_FAILED');
    expect((await service.list(input.providerInstanceId)).servers).toHaveLength(3);
  });
  test('preserves Pi working directory and rejects unsupported fields before writing', async () => {
    const { root, service, input } = await setup();
    await service.add({
      ...input,
      config: { type: 'stdio', command: 'node', args: [], cwd: root },
    });
    expect(JSON.parse(await readFile(join(root, 'mcp.json'), 'utf8')).mcpServers.docs.cwd).toBe(
      root,
    );
    for (const config of [
      { type: 'stdio' as const, command: 'node', args: [], envVars: ['API_KEY'] },
    ])
      await expect(service.add({ ...input, name: 'unsupported', config })).rejects.toThrow(
        'MCP_FIELDS_UNSUPPORTED',
      );
    expect((await service.list(input.providerInstanceId)).servers).toHaveLength(1);
    const { service: claude, input: claudeInput, root: claudeRoot } = await setup('claude');
    await expect(
      claude.add({
        ...claudeInput,
        config: { type: 'stdio', command: 'node', args: [], cwd: root },
      }),
    ).rejects.toThrow('MCP_FIELDS_UNSUPPORTED');
    await expect(readFile(join(claudeRoot, '.claude.json'))).rejects.toThrow();
  });
  test('lists missing Pi config without creating it and preserves unrelated settings when adding', async () => {
    const { root, config, service, input } = await setup();
    expect((await service.list(config.instanceId)).servers).toEqual([]);
    await expect(readFile(join(root, 'mcp.json'))).rejects.toThrow();
    await writeFile(
      join(root, 'mcp.json'),
      JSON.stringify({
        autoEnableCodemode: false,
        mcpServers: {
          old: { command: 'python', args: ['secret'], env: { KEY: 'hidden' }, enabled: false },
        },
      }),
    );
    const result = await service.add(input);
    expect(result.servers).toEqual([
      { name: 'docs', transport: 'http', endpoint: 'https://example.com/mcp', enabled: true },
      { name: 'old', transport: 'stdio', endpoint: 'python', enabled: false },
    ]);
    const saved = JSON.parse(await readFile(join(root, 'mcp.json'), 'utf8'));
    expect(saved.autoEnableCodemode).toBe(false);
    expect(saved.mcpServers.old.env.KEY).toBe('hidden');
    expect(saved.mcpServers.docs.headers.Authorization).toBe('Bearer secret');
    expect(JSON.stringify(result)).not.toContain('secret');
    await expect(service.add(input)).rejects.toThrow('MCP_NAME_EXISTS');
    expect((await service.list(config.instanceId)).servers.length).toBe(2);
  });
  test('persists Pi enable state while preserving transport, secrets and unrelated fields', async () => {
    const { root, config, service, input } = await setup();
    await service.add(input);
    const disabled = await service.setEnabled({
      providerInstanceId: config.instanceId,
      name: input.name,
      enabled: false,
    });
    expect(disabled.canToggle).toBe(true);
    expect(disabled.servers[0]?.enabled).toBe(false);
    const saved = JSON.parse(await readFile(join(root, 'mcp.json'), 'utf8'));
    expect(saved.mcpServers.docs.url).toBe(input.config.type === 'http' ? input.config.url : '');
    expect(saved.mcpServers.docs.headers.Authorization).toBe('Bearer secret');
    expect((await service.list(config.instanceId)).servers[0]?.enabled).toBe(false);
    await expect(
      service.setEnabled({
        providerInstanceId: config.instanceId,
        name: 'missing',
        enabled: false,
      }),
    ).rejects.toThrow('MCP_CONFIG_INVALID');
  });
  test('reports a missing OpenCode executable without leaking its startup output', async () => {
    const { root, config, service } = await setup('opencode');
    config.binaryPath = join(root, 'missing-opencode');
    await expect(service.list(config.instanceId)).rejects.toMatchObject({
      code: 'MCP_EXECUTABLE_NOT_FOUND',
      message: 'MCP_EXECUTABLE_NOT_FOUND',
    });
  });
  test('records only Hearth additions, restores provenance, and retries association without reinstalling', async () => {
    const { root, config, input } = await setup();
    const records = new Map<string, string>();
    let fail = true;
    let saves = 0;
    const store = {
      get: (id: string, target: string, name: string) =>
        records.get(JSON.stringify([id, target, name])),
      save: (id: string, target: string, name: string, groupId: string) => {
        saves++;
        if (fail) throw new Error('disk unavailable');
        records.set(JSON.stringify([id, target, name]), groupId);
      },
    };
    const service = new McpService(() => config, undefined, store);
    services.push(service);
    await writeFile(
      join(root, 'mcp.json'),
      JSON.stringify({ mcpServers: { external: { command: 'other' } } }),
    );
    const request = { ...input, groupId: '11111111-1111-4111-8111-111111111111' };
    const first = await service.add(request);
    expect(first.associationError).toBe(true);
    expect((await service.list(config.instanceId)).servers.every((server) => !server.groupId)).toBe(
      true,
    );
    fail = false;
    const repaired = await service.add({ ...request, associationOnly: true });
    expect(repaired.servers.find((server) => server.name === 'docs')?.groupId).toBe(
      request.groupId,
    );
    expect(repaired.servers.find((server) => server.name === 'external')?.groupId).toBeUndefined();
    expect(saves).toBe(2);
    const reopened = new McpService(() => config, undefined, store);
    services.push(reopened);
    expect(
      (await reopened.list(config.instanceId)).servers.find((server) => server.name === 'docs')
        ?.groupId,
    ).toBe(request.groupId);
    expect(
      (await reopened.add(request)).servers.find((server) => server.name === 'docs')?.groupId,
    ).toBe(request.groupId);
    expect(
      (
        await reopened.setEnabled({
          providerInstanceId: config.instanceId,
          name: 'docs',
          enabled: false,
        })
      ).servers.find((server) => server.name === 'docs')?.groupId,
    ).toBe(request.groupId);
    await expect(
      reopened.add({
        ...input,
        groupId: '22222222-2222-4222-8222-222222222222',
        associationOnly: true,
      }),
    ).rejects.toThrow('MCP_ASSOCIATION_FAILED');
    const other = new McpService(
      () => ({ ...config, agentDir: join(root, 'new') }),
      undefined,
      store,
    );
    services.push(other);
    expect((await other.list(config.instanceId)).servers).toHaveLength(0);
  });
  test('rejects Claude user-level toggles without creating configuration', async () => {
    const { root, config, service } = await setup('claude');
    await expect(
      service.setEnabled({ providerInstanceId: config.instanceId, name: 'docs', enabled: false }),
    ).rejects.toThrow('MCP_INTERFACE_UNAVAILABLE');
    await expect(readFile(join(root, '.claude.json'))).rejects.toThrow();
  });
  test('serializes aliases sharing one configuration and preserves its symlink', async () => {
    const { root, config, input } = await setup();
    await writeFile(join(root, 'shared.json'), '{}');
    await symlink(join(root, 'shared.json'), join(root, 'mcp.json'));
    await symlink(root, join(root, 'alias'));
    const alias = ProviderInstanceConfigSchema.parse({
      ...config,
      instanceId: 'pi-alias',
      agentDir: join(root, 'alias'),
    });
    const service = new McpService((id) => (id === alias.instanceId ? alias : config));
    services.push(service);
    const results = await Promise.allSettled([
      service.add(input),
      service.add({ ...input, providerInstanceId: alias.instanceId }),
    ]);
    expect(results.filter((result) => result.status === 'fulfilled')).toHaveLength(1);
    expect(
      JSON.parse(await readFile(join(root, 'shared.json'), 'utf8')).mcpServers.docs.url,
    ).toContain('example.com');
    expect((await service.list(config.instanceId)).servers.length).toBe(1);
  });
  test('rejects Pi namespace collisions and Hearth-owned server names', async () => {
    const { root, service, input } = await setup();
    await writeFile(
      join(root, 'mcp.json'),
      JSON.stringify({ mcpServers: { 'my-server': { command: 'unused' } } }),
    );
    await expect(service.add({ ...input, name: 'my_server' })).rejects.toThrow('MCP_NAME_EXISTS');
    const { service: claude, input: claudeInput } = await setup('claude');
    await expect(claude.add({ ...claudeInput, name: 'hearth_agents' })).rejects.toThrow(
      'MCP_NAME_RESERVED',
    );
  });
  test('does not replace a dangling configuration symlink', async () => {
    const { root, service, input } = await setup();
    const target = join(root, 'missing.json');
    await symlink(target, join(root, 'mcp.json'));
    await expect(service.add(input)).rejects.toThrow('MCP_CONFIG_INVALID');
    await expect(readFile(target)).rejects.toThrow();
    await writeFile(target, '{}');
    await service.add(input);
    expect(JSON.parse(await readFile(target, 'utf8')).mcpServers.docs).toBeDefined();
  });
  test('rejects malformed config and invalid inputs without writing', async () => {
    const { root, service, input } = await setup();
    await writeFile(join(root, 'mcp.json'), '{ invalid');
    await expect(service.add(input)).rejects.toThrow('MCP_CONFIG_INVALID');
    expect(await readFile(join(root, 'mcp.json'), 'utf8')).toBe('{ invalid');
    await writeFile(join(root, 'mcp.json'), '{"mcpServers":{"bad":null}}');
    await expect(service.add(input)).rejects.toThrow('MCP_CONFIG_INVALID');
    expect(await readFile(join(root, 'mcp.json'), 'utf8')).toBe('{"mcpServers":{"bad":null}}');
    await expect(service.add({ ...input, name: '-flag.name' })).rejects.toThrow();
    await expect(
      service.add({
        ...input,
        config: { ...input.config, dangerous: true },
      } as unknown as McpAddInput),
    ).rejects.toThrow();
    await service.close();
    await expect(service.list(input.providerInstanceId)).rejects.toThrow('MCP_CLOSED');
  });
  test('OpenCode uses the selected server global API and preserves existing MCP entries', async () => {
    const { config, input } = await setup('opencode');
    let stored: Record<string, unknown> = {
      model: 'original',
      mcp: { previous: { type: 'local', command: ['python', 'secret'] } },
    };
    const paths: string[] = [];
    const server = Bun.serve({
      port: 0,
      fetch: async (request) => {
        paths.push(`${request.method} ${new URL(request.url).pathname}`);
        if (request.method === 'PATCH') {
          const patch = (await request.json()) as { mcp: Record<string, unknown> };
          stored = { ...stored, mcp: { ...(stored.mcp as object), ...patch.mcp } };
        }
        return Response.json(stored);
      },
    });
    const remote = { ...config, serverUrl: server.url.toString() };
    let resourceChanges = 0;
    const service = new McpService(
      () => remote,
      undefined,
      undefined,
      undefined,
      undefined,
      undefined,
      undefined,
      () => {
        resourceChanges++;
      },
    );
    services.push(service);
    try {
      const result = await service.add(input);
      expect(paths).toEqual(['GET /global/config', 'PATCH /global/config']);
      expect(stored.model).toBe('original');
      expect(result.servers.map((entry) => entry.name)).toEqual(['docs', 'previous']);
      expect(resourceChanges).toBe(1);
      await expect(service.add(input)).rejects.toThrow('MCP_NAME_EXISTS');
      await service.list(config.instanceId);
      expect(resourceChanges).toBe(1);
      await service.setEnabled({
        providerInstanceId: config.instanceId,
        name: 'docs',
        enabled: false,
      });
      expect(resourceChanges).toBe(2);
    } finally {
      server.stop(true);
    }
  });
  test('redacts URL credentials, queries and fragments from inventory', async () => {
    const { config } = await setup();
    expect(
      mcpInventory(config, {
        api: {
          url: 'https://user:pass@example.com/mcp?key=secret#token',
          headers: { KEY: 'secret' },
        },
      }).servers[0]!.endpoint,
    ).toBe('https://example.com/mcp');
  });
  test.skipIf(!process.env.HEARTH_TEST_CODEX)(
    'official Codex API preserves advanced environment references without reading their values',
    async () => {
      const { root, config, service, input } = await setup('codex', process.env.HEARTH_TEST_CODEX);
      await mkdir(config.homePath!, { recursive: true });
      await writeFile(join(config.homePath!, 'config.toml'), '# preserve\n');
      await service.add({
        ...input,
        name: 'local',
        config: {
          type: 'stdio',
          command: 'node',
          args: ['server.js'],
          cwd: root,
          env: { MODE: 'test' },
          envVars: ['MCP_API_KEY'],
        },
      });
      await service.add({
        ...input,
        config: {
          type: 'http',
          url: 'https://example.com/mcp',
          bearerTokenEnvVar: 'MCP_TOKEN',
          headers: { 'X-Tenant': 'tenant' },
          envHeaders: { 'X-API-Key': 'MCP_API_KEY' },
        },
      });
      const text = await readFile(join(config.homePath!, 'config.toml'), 'utf8');
      expect(text).toContain('env_vars = ["MCP_API_KEY"]');
      expect(text).toContain(`cwd = "${root}"`);
      expect(text).toContain('bearer_token_env_var = "MCP_TOKEN"');
      expect(text).toContain('env_http_headers');
      expect(text).toContain('MCP_API_KEY');
      expect((await service.list(config.instanceId)).servers).toHaveLength(2);
    },
    60000,
  );
  test.skipIf(!process.env.HEARTH_TEST_CODEX)(
    'official Codex config API persists only user MCP entries',
    async () => {
      const { root, config, service, input } = await setup('codex', process.env.HEARTH_TEST_CODEX);
      await mkdir(config.homePath!, { recursive: true });
      await writeFile(join(config.homePath!, 'config.toml'), '# preserve\nmodel = "gpt-5"\n');
      expect((await service.list(config.instanceId)).servers).toEqual([]);
      await service.add(input);
      const text = await readFile(join(root, '.codex', 'config.toml'), 'utf8');
      expect(text).toContain('# preserve');
      expect(text).toContain('model = "gpt-5"');
      expect(text).toContain('[mcp_servers.docs]');
      expect((await service.list(config.instanceId)).servers[0]!.name).toBe('docs');
      await service.setEnabled({
        providerInstanceId: config.instanceId,
        name: 'docs',
        enabled: false,
      });
      const disabled = await service.list(config.instanceId);
      expect(disabled.servers[0]?.enabled).toBe(false);
      expect(disabled.servers[0]?.endpoint).toBe('https://example.com/mcp');
      expect(await readFile(join(config.homePath!, 'config.toml'), 'utf8')).toContain(
        'Bearer secret',
      );
      await service.setEnabled({
        providerInstanceId: config.instanceId,
        name: 'docs',
        enabled: true,
      });
      expect((await service.list(config.instanceId)).servers[0]?.enabled).toBe(true);
      const edit = await service.editRead({ providerInstanceId: config.instanceId, name: 'docs' });
      const changed = await service.editUpdate({
        editId: edit.editId,
        config: { type: 'http', url: 'https://example.com/edited' },
      });
      expect(changed.complete).toBe(true);
      const edited = await readFile(join(config.homePath!, 'config.toml'), 'utf8');
      expect(edited).toContain('https://example.com/edited');
      expect(edited).not.toContain('Bearer secret');
      const removal = await service.editRead({
        providerInstanceId: config.instanceId,
        name: 'docs',
      });
      expect((await service.remove({ editId: removal.editId })).complete).toBe(true);
      expect((await service.list(config.instanceId)).servers).toHaveLength(0);
      expect(await readFile(join(config.homePath!, 'config.toml'), 'utf8')).toContain('model =');
    },
    60000,
  );
  test.skipIf(!process.env.HEARTH_TEST_CLAUDE)(
    'official Claude add-json preserves credentials and uses user scope',
    async () => {
      const { root, config, service, input } = await setup(
        'claude',
        process.env.HEARTH_TEST_CLAUDE,
      );
      await writeFile(
        join(root, '.claude.json'),
        JSON.stringify({
          oauthAccount: { emailAddress: 'keep@example.com' },
          mcpServers: { existing: { command: 'python' } },
        }),
      );
      const result = await service.add(input);
      expect(result.servers.map((entry) => entry.name)).toEqual(['docs', 'existing']);
      expect(
        JSON.parse(await readFile(join(root, '.claude.json'), 'utf8')).oauthAccount.emailAddress,
      ).toBe('keep@example.com');
      const edit = await service.editRead({ providerInstanceId: config.instanceId, name: 'docs' });
      expect(
        (
          await service.editUpdate({
            editId: edit.editId,
            config: { type: 'http', url: 'https://example.com/edited' },
          })
        ).complete,
      ).toBe(true);
      const updated = JSON.parse(await readFile(join(root, '.claude.json'), 'utf8'));
      expect(updated.oauthAccount.emailAddress).toBe('keep@example.com');
      expect(updated.mcpServers.existing.command).toBe('python');
      expect(updated.mcpServers.docs.url).toBe('https://example.com/edited');
      const removal = await service.editRead({
        providerInstanceId: config.instanceId,
        name: 'docs',
      });
      expect((await service.remove({ editId: removal.editId })).complete).toBe(true);
      const removed = JSON.parse(await readFile(join(root, '.claude.json'), 'utf8'));
      expect(removed.mcpServers.docs).toBeUndefined();
      expect(removed.mcpServers.existing.command).toBe('python');
      expect(removed.oauthAccount.emailAddress).toBe('keep@example.com');
    },
    60000,
  );
  test.skipIf(!process.env.HEARTH_TEST_OPENCODE)(
    'official OpenCode global API persists configuration across server restarts',
    async () => {
      const { root, config, service, input } = await setup(
        'opencode',
        process.env.HEARTH_TEST_OPENCODE,
      );
      const directory = join(root, '.config', 'opencode');
      await mkdir(directory, { recursive: true });
      await writeFile(
        join(directory, 'opencode.json'),
        JSON.stringify({
          model: 'original/model',
          mcp: { existing: { type: 'local', command: ['unused'] } },
        }),
      );
      expect((await service.list(config.instanceId)).servers[0]!.name).toBe('existing');
      const added = await service.add(input);
      expect(added.servers.map((entry) => entry.name)).toEqual(['docs', 'existing']);
      await service.setEnabled({
        providerInstanceId: config.instanceId,
        name: 'docs',
        enabled: false,
      });
      const disabled = await service.list(config.instanceId);
      expect(disabled.servers.find((server) => server.name === 'docs')?.enabled).toBe(false);
      expect(disabled.servers.find((server) => server.name === 'docs')?.endpoint).toBe(
        'https://example.com/mcp',
      );
      const saved = JSON.parse(await readFile(join(directory, 'opencode.json'), 'utf8'));
      expect(saved.model).toBe('original/model');
      expect(saved.mcp.docs.type).toBe('remote');
      const edit = await service.editRead({ providerInstanceId: config.instanceId, name: 'docs' });
      const edited = await service.editUpdate({
        editId: edit.editId,
        config: { type: 'http', url: 'https://example.com/edited', headers: { 'X-Test': 'kept' } },
      });
      expect(edited.complete).toBe(true);
      const changed = JSON.parse(await readFile(join(directory, 'opencode.json'), 'utf8'));
      expect(changed.mcp.docs.url).toBe('https://example.com/edited');
      expect(changed.mcp.docs.enabled).toBe(false);
      expect(changed.mcp.existing.command).toEqual(['unused']);
      expect((await service.list(config.instanceId)).servers.map((entry) => entry.name)).toEqual([
        'docs',
        'existing',
      ]);
      await rename(join(directory, 'opencode.json'), join(directory, 'opencode.jsonc'));
      await writeFile(
        join(directory, 'opencode.jsonc'),
        '// keep this comment\n' + JSON.stringify(changed, null, 2),
      );
      const removal = await service.editRead({
        providerInstanceId: config.instanceId,
        name: 'docs',
      });
      expect((await service.remove({ editId: removal.editId })).complete).toBe(true);
      expect((await service.list(config.instanceId)).servers.map((server) => server.name)).toEqual([
        'existing',
      ]);
      const remaining = await readFile(join(directory, 'opencode.jsonc'), 'utf8');
      expect(remaining).toContain('// keep this comment');
      expect(remaining).toContain('original/model');
    },
    60000,
  );
});

for (const [kind, executable] of [
  ['pi', 'unused'],
  ['claude', process.env.HEARTH_TEST_CLAUDE],
  ['opencode', process.env.HEARTH_TEST_OPENCODE],
] as const) {
  test.skipIf(!executable)(
    `${kind} maps common HTTP credential references, edits and reads them without resolving secrets`,
    async () => {
      const { root, config, service, input } = await setup(kind, executable);
      if (kind === 'opencode') {
        await mkdir(join(root, '.config', 'opencode'), { recursive: true });
        await writeFile(join(root, '.config', 'opencode', 'opencode.json'), '{}');
      }
      const secretSource = 'HEARTH_MCP_FAKE_SECRET_' + roots.length;
      process.env[secretSource] = 'artificial-secret-must-not-persist';
      environmentNames.push(secretSource);
      config.environmentVariables = {
        ...config.environmentVariables,
        HEARTH_MCP_TOKEN: secretSource,
        HEARTH_MCP_KEY: secretSource,
      };
      await service.add({
        ...input,
        config: {
          type: 'http',
          url: 'https://example.com/mcp',
          bearerTokenEnvVar: 'HEARTH_MCP_TOKEN',
          envHeaders: { 'X-Key': 'HEARTH_MCP_KEY' },
          headers: { 'X-Tenant': 'tenant' },
        },
      });
      const path =
        kind === 'pi'
          ? join(root, 'mcp.json')
          : kind === 'claude'
            ? join(root, '.claude.json')
            : join(root, '.config', 'opencode', 'opencode.json');
      const text = await readFile(path, 'utf8');
      expect(text).not.toContain('artificial-secret-must-not-persist');
      expect(text).toContain(
        kind === 'opencode' ? 'Bearer {env:HEARTH_MCP_TOKEN}' : 'Bearer ${HEARTH_MCP_TOKEN}',
      );
      if (kind !== 'claude')
        await service.setEnabled({
          providerInstanceId: config.instanceId,
          name: input.name,
          enabled: false,
        });
      expect(await readFile(path, 'utf8')).not.toContain('artificial-secret-must-not-persist');
      const edit = await service.editRead({
        providerInstanceId: config.instanceId,
        name: input.name,
      });
      expect(edit.config).toMatchObject({
        bearerTokenEnvVar: 'HEARTH_MCP_TOKEN',
        envHeaders: { 'X-Key': 'HEARTH_MCP_KEY' },
        headers: { 'X-Tenant': 'tenant' },
      });
      expect(
        (
          await service.editUpdate({
            editId: edit.editId,
            config: {
              type: 'http',
              url: 'https://example.com/edited',
              bearerTokenEnvVar: 'NEXT_TOKEN',
              envHeaders: { 'X-New': 'NEXT_KEY' },
            },
          })
        ).complete,
      ).toBe(true);
      const next = await service.editRead({
        providerInstanceId: config.instanceId,
        name: input.name,
      });
      expect(next.config).toMatchObject({
        bearerTokenEnvVar: 'NEXT_TOKEN',
        envHeaders: { 'X-New': 'NEXT_KEY' },
      });
      expect(await readFile(path, 'utf8')).not.toContain('HEARTH_MCP_TOKEN');
    },
    60000,
  );
}
