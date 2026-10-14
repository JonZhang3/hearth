import { expect, test } from 'bun:test';
import { mkdtemp, mkdir, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { claudeManagedMcpSettings, claudeNativeMcpNames } from './claude-mcp-settings.ts';

test('managed aliases preserve CLI settings and existing denials without changing the file', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-claude-settings-'));
  const original = { model: 'test', deniedMcpServers: [{ serverName: 'blocked' }] };
  try {
    await writeFile(join(root, 'settings.json'), JSON.stringify(original));
    for (const flag of [
      ['--settings', 'settings.json'],
      [`--settings=${JSON.stringify(original)}`],
    ]) {
      const args = ['--verbose', ...flag, '--continue'];
      const settings = await claudeManagedMcpSettings(
        [
          {
            name: 'Supabase',
            alias: 'hearth_managed_Supabase',
            enabled: true,
            url: 'http://localhost',
            headers: {},
          },
        ],
        args,
        root,
      );
      expect(settings).toEqual({
        ...original,
        deniedMcpServers: [...original.deniedMcpServers, { serverName: 'Supabase' }],
      });
      expect(args).toEqual(['--verbose', '--continue']);
    }
    expect(await Bun.file(join(root, 'settings.json')).json()).toEqual(original);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('Claude reserves user, local, ancestor and explicit MCP names before allocating aliases', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-claude-alias-'));
  try {
    const cwd = join(root, 'project');
    await mkdir(cwd);
    await writeFile(
      join(root, '.claude.json'),
      JSON.stringify({
        mcpServers: { hearth_managed_docs: { command: 'native' } },
        projects: { [cwd]: { mcpServers: { hearth_managed_docs_2: { command: 'local' } } } },
      }),
    );
    await writeFile(
      join(root, '.mcp.json'),
      JSON.stringify({ mcpServers: { hearth_managed_docs_3: {} } }),
    );
    await writeFile(
      join(cwd, 'extra.json'),
      JSON.stringify({ mcpServers: { hearth_managed_docs_4: {} } }),
    );
    const names = await claudeNativeMcpNames(
      { CLAUDE_CONFIG_DIR: root },
      ['--mcp-config', 'extra.json', '{"mcpServers":{"hearth_managed_docs_5":{}}}'],
      cwd,
    );
    for (const name of [
      'hearth_managed_docs',
      ...[2, 3, 4, 5].map((n) => `hearth_managed_docs_${n}`),
    ])
      expect(names.has(name)).toBe(true);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('Claude skips malformed discovered project files while retaining valid names and strict explicit config', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-claude-malformed-'));
  try {
    const parent = join(root, 'parent');
    const cwd = join(parent, 'project');
    await mkdir(cwd, { recursive: true });
    await writeFile(
      join(root, '.claude.json'),
      JSON.stringify({ mcpServers: { hearth_managed_docs: { command: 'native' } } }),
    );
    await writeFile(
      join(root, '.mcp.json'),
      JSON.stringify({ mcpServers: { hearth_managed_docs_2: { command: 'ancestor' } } }),
    );
    await writeFile(join(parent, '.mcp.json'), '{invalid');
    await writeFile(join(cwd, '.mcp.json'), '{also-invalid');
    const environment = { CLAUDE_CONFIG_DIR: root };
    const names = await claudeNativeMcpNames(environment, [], cwd);
    expect(names.has('hearth_managed_docs')).toBe(true);
    expect(names.has('hearth_managed_docs_2')).toBe(true);
    await expect(
      claudeNativeMcpNames(environment, ['--mcp-config', '.mcp.json'], cwd),
    ).rejects.toThrow('MCP_CONFIG_INVALID');
    await expect(claudeNativeMcpNames(environment, ['--mcp-config={invalid'], cwd)).rejects.toThrow(
      'MCP_CONFIG_INVALID',
    );
    await expect(
      claudeNativeMcpNames(environment, ['--mcp-config', 'missing.json'], cwd),
    ).rejects.toThrow('MCP_CONFIG_INVALID');
    expect(await Bun.file(join(parent, '.mcp.json')).text()).toBe('{invalid');
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
