import { describe, expect, test } from 'bun:test';
import {
  McpAddInputSchema,
  McpSetEnabledInputSchema,
  McpServerConfigSchema,
  parseMcpImport,
  unsupportedMcpFields,
} from './mcp.ts';
describe('MCP import', () => {
  test('imports a portable entry, named wrapper and OpenCode local/remote entries', () => {
    expect(
      parseMcpImport('{"command":"npx","args":["-y","pkg","path with spaces"]}', 'local'),
    ).toEqual({
      name: 'local',
      config: { type: 'stdio', command: 'npx', args: ['-y', 'pkg', 'path with spaces'] },
    });
    expect(parseMcpImport('{"mcpServers":{"docs":{"url":"https://example.com/mcp"}}}', '')).toEqual(
      { name: 'docs', config: { type: 'http', url: 'https://example.com/mcp' } },
    );
    expect(
      parseMcpImport(
        '{"mcp":{"local":{"type":"local","command":["node","x.js"],"environment":{"KEY":"value"}}}}',
        '',
      ),
    ).toEqual({
      name: 'local',
      config: { type: 'stdio', command: 'node', args: ['x.js'], env: { KEY: 'value' } },
    });
    expect(
      parseMcpImport('{"type":"remote","url":"https://example.com/mcp"}', 'remote').config.type,
    ).toBe('http');
  });
  test('rejects multiple entries, unsupported fields and flag-like names', () => {
    expect(() => parseMcpImport('{"mcpServers":{"a":{},"b":{}}}', '')).toThrow('MCP_IMPORT_SINGLE');
    expect(() =>
      parseMcpImport('{"url":"https://example.com","oauth":{"secret":"value"}}', 'a'),
    ).toThrow();
    expect(() => parseMcpImport('{"mcpServers":{"a":{}},"other":1}', '')).toThrow(
      'MCP_IMPORT_FIELDS',
    );
    expect(() =>
      McpAddInputSchema.parse({
        providerInstanceId: 'codex',
        name: '--all',
        config: { type: 'http', url: 'https://example.com' },
      }),
    ).toThrow();
  });
});

test('imports native Codex environment references and rejects conflicting credential sources', () => {
  expect(
    parseMcpImport(
      JSON.stringify({
        mcp_servers: {
          docs: {
            url: 'https://example.com/mcp',
            bearer_token_env_var: 'MCP_TOKEN',
            http_headers: { 'X-Tenant': 'tenant' },
            env_http_headers: { 'X-API-Key': 'API_KEY' },
          },
        },
      }),
      '',
    ).config,
  ).toEqual({
    type: 'http',
    url: 'https://example.com/mcp',
    bearerTokenEnvVar: 'MCP_TOKEN',
    headers: { 'X-Tenant': 'tenant' },
    envHeaders: { 'X-API-Key': 'API_KEY' },
  });
  const stdio = parseMcpImport(
    '{"command":"node","env_vars":["API_KEY"],"cwd":"~/code"}',
    'local',
  ).config;
  expect(stdio).toMatchObject({ envVars: ['API_KEY'], cwd: '~/code' });
  expect(unsupportedMcpFields(stdio, 'codex')).toEqual([]);
  expect(unsupportedMcpFields(stdio, 'pi')).toEqual(['envVars']);
  expect(unsupportedMcpFields(stdio, 'claude')).toEqual(['envVars', 'cwd']);
  expect(
    unsupportedMcpFields({ type: 'stdio', command: 'node', args: [], envVars: [] }, 'claude'),
  ).toEqual(['envVars']);
  expect(
    unsupportedMcpFields({ type: 'http', url: 'https://example.com', envHeaders: {} }, 'opencode'),
  ).toEqual([]);
  for (const config of [
    { type: 'stdio', command: 'node', envVars: ['KEY', 'KEY'] },
    { type: 'stdio', command: 'node', envVars: ['TOKEN=value'] },
    { type: 'stdio', command: 'node', envVars: ['KEY'], env: { KEY: 'value' } },
    {
      type: 'http',
      url: 'https://example.com',
      bearerTokenEnvVar: 'TOKEN',
      headers: { authorization: 'secret' },
    },
    {
      type: 'http',
      url: 'https://example.com',
      headers: { 'X-Key': 'secret' },
      envHeaders: { 'x-key': 'KEY' },
    },
  ])
    expect(McpServerConfigSchema.safeParse(config).success).toBe(false);
  expect(() =>
    parseMcpImport('{"url":"https://example.com","headers":{},"http_headers":{}}', 'docs'),
  ).toThrow('MCP_IMPORT_FIELDS');
});

test('MCP enable requests require an explicit boolean and reject extra data', () => {
  expect(
    McpSetEnabledInputSchema.parse({ providerInstanceId: 'codex', name: 'docs', enabled: false })
      .enabled,
  ).toBe(false);
  expect(
    McpSetEnabledInputSchema.safeParse({
      providerInstanceId: 'codex',
      name: 'docs',
      enabled: 'false',
    }).success,
  ).toBe(false);
  expect(
    McpSetEnabledInputSchema.safeParse({
      providerInstanceId: 'codex',
      name: 'docs',
      enabled: false,
      command: 'unexpected',
    }).success,
  ).toBe(false);
});

test('imports provider header references into the common credential fields', () => {
  for (const token of ['${MCP_TOKEN}', '{env:MCP_TOKEN}']) {
    const config = parseMcpImport(
      JSON.stringify({
        type: 'http',
        url: 'https://example.com/mcp',
        headers: { Authorization: `Bearer ${token}`, 'X-Key': token, 'X-Tenant': 'tenant' },
      }),
      'docs',
    ).config;
    expect(config).toEqual({
      type: 'http',
      url: 'https://example.com/mcp',
      bearerTokenEnvVar: 'MCP_TOKEN',
      envHeaders: { 'X-Key': 'MCP_TOKEN' },
      headers: { 'X-Tenant': 'tenant' },
    });
  }
  expect(() =>
    parseMcpImport(
      JSON.stringify({
        type: 'http',
        url: 'https://example.com',
        headers: { Authorization: 'Bearer ${FIRST}' },
        bearerTokenEnvVar: 'SECOND',
      }),
      'docs',
    ),
  ).toThrow();
});
