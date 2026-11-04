import { type ProviderInstanceConfig } from '@hearth/contracts';
import { afterEach, describe, expect, test } from 'bun:test';
import { mkdtemp, mkdir, readFile, writeFile, rm, symlink } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ProviderInstanceConfigSchema, type McpAddInput } from '@hearth/contracts';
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
});
