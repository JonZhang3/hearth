import { allocateSessionMcpAliases } from '../managed-mcp.ts';
import { test, expect } from 'bun:test';
import { openCodeMcpConfig } from './opencode-mcp-config.ts';

test('session overlay preserves inline provider settings and unrelated MCP entries', () => {
  const existing = {
    model: 'local/model',
    provider: { local: { options: { baseURL: 'https://example.com' } } },
    mcp: {
      docs: { type: 'remote', url: 'https://example.com/docs' },
      other: { type: 'local', command: ['node', 'server.js'] },
    },
  };
  const result = JSON.parse(
    openCodeMcpConfig(JSON.stringify(existing), [
      {
        name: 'docs',
        alias: 'hearth_managed_docs',
        enabled: true,
        url: 'http://127.0.0.1:1234/mcp/route',
        headers: { Authorization: 'Bearer session' },
      },
    ]),
  );
  expect(result.model).toBe(existing.model);
  expect(result.provider).toEqual(existing.provider);
  expect(result.mcp.other).toEqual(existing.mcp.other);
  expect(result.mcp.docs).toEqual({ ...existing.mcp.docs, enabled: false });
  expect(result.mcp.hearth_managed_docs.url).toBe('http://127.0.0.1:1234/mcp/route');
  expect(result.mcp.hearth_managed_docs.oauth).toBe(false);
  expect(() => openCodeMcpConfig('{secret', [])).toThrow('MCP_CONFIG_INVALID');
  expect(() => openCodeMcpConfig('null', [])).toThrow('MCP_CONFIG_INVALID');
});

test('OpenCode preserves colliding native aliases and reserves names from disk configuration', () => {
  const native = { type: 'local', command: ['node', 'native.js'] };
  const bindings = [
    {
      name: 'docs',
      alias: 'hearth_managed_docs',
      enabled: true,
      url: 'http://127.0.0.1/proxy',
      headers: {},
    },
  ];
  const aliases = allocateSessionMcpAliases(
    bindings,
    new Set(['hearth_managed_docs', 'hearth_managed_docs_2']),
  );
  const result = JSON.parse(
    openCodeMcpConfig(JSON.stringify({ mcp: { hearth_managed_docs: native } }), aliases),
  );
  expect(result.mcp.hearth_managed_docs).toEqual(native);
  expect(result.mcp.hearth_managed_docs_3.url).toBe(bindings[0]!.url);
});
