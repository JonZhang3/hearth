import { expect, test } from 'bun:test';
import { readFile, stat, access, mkdtemp, writeFile, rm } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { ProviderInstanceConfigSchema } from '@hearth/contracts';
import { prepareTerminalMcp } from './terminal-mcp.ts';
import type { ProviderTerminalLaunch } from './provider-registry.ts';
import type { SessionMcpAccess, SessionMcpBinding } from './managed-mcp.ts';

const bindings: SessionMcpBinding[] = [
  {
    name: 'docs',
    alias: 'hearth_managed_test',
    enabled: true,
    url: 'http://127.0.0.1:9876/binding',
    headers: { Authorization: 'Bearer temporary' },
  },
  {
    name: 'disabled',
    alias: 'hearth_managed_disabled',
    enabled: false,
    url: 'http://127.0.0.1:9876/disabled',
    headers: { Authorization: 'Bearer temporary' },
  },
];
function setup(kind: 'codex' | 'claude' | 'pi' | 'opencode') {
  const config = ProviderInstanceConfigSchema.parse({
    instanceId: kind,
    kind,
    displayName: kind,
    binaryPath: kind,
    enabled: true,
  });
  const launch: ProviderTerminalLaunch = {
    agent: kind,
    accountId: null,
    executable: kind,
    args: [],
    environment: {},
  };
  const released: string[] = [];
  const access: SessionMcpAccess = {
    prepare: async (_provider, key) => {
      expect(key).toBe('terminal:test');
      return bindings;
    },
    release: (key) => {
      released.push(key);
    },
  };
  return { config, launch, released, access };
}
for (const kind of ['codex', 'claude', 'opencode'] as const)
  test(`Terminal ${kind} injects ephemeral MCP without mutating native launch and releases once`, async () => {
    const { config, launch, released, access } = setup(kind);
    launch.environment.OPENCODE_CONFIG_CONTENT = JSON.stringify({
      model: 'test/model',
      mcp: { unrelated: { enabled: false } },
    });
    const result = await prepareTerminalMcp(
      access,
      config,
      launch,
      'test',
      process.cwd(),
      async () => new Set(['docs']),
      async () => new Set(['docs']),
    );
    expect(launch.args).toEqual([]);
    expect(launch.environment.HEARTH_TERMINAL_MCP_CONFIG).toBeUndefined();
    if (kind === 'codex') {
      expect(result.args).toContain('mcp_servers.docs.enabled=false');
      expect(result.args.join(' ')).toContain('hearth_managed_disabled={enabled=false');
      expect(result.args.join(' ')).toContain(bindings[0]!.url);
    } else if (kind === 'claude') {
      expect(result.args[0]).toBe('--mcp-config');
      const servers = JSON.parse(result.args[1]!).mcpServers;
      expect(servers.hearth_managed_test.url).toBe(bindings[0]!.url);
      expect(servers.hearth_managed_disabled.url).toBe(bindings[1]!.url);
      expect(result.args).not.toContain('--strict-mcp-config');
    } else {
      const injected = JSON.parse(result.environment.HEARTH_TERMINAL_MCP_CONFIG!);
      expect(injected.model).toBe('test/model');
      expect(injected.mcp.unrelated.enabled).toBe(false);
      expect(injected.mcp.docs.enabled).toBe(false);
      expect(injected.mcp.hearth_managed_test.url).toBe(bindings[0]!.url);
      expect(injected.mcp.hearth_managed_disabled.enabled).toBe(false);
      expect(result.environment.OPENCODE_CONFIG_CONTENT).toBe(
        launch.environment.OPENCODE_CONFIG_CONTENT,
      );
    }
    result.releaseMcp?.();
    result.releaseMcp?.();
    expect(released).toEqual(['terminal:test']);
  });

test('Terminal external OpenCode attach refuses managed injection and releases allocated bindings', async () => {
  const { config, launch, released, access } = setup('opencode');
  launch.args = ['attach', 'http://localhost:5555'];
  await expect(prepareTerminalMcp(access, config, launch, 'test')).rejects.toThrow(
    'MCP_INTERFACE_UNAVAILABLE',
  );
  expect(released).toEqual(['terminal:test']);
});

test.skipIf(!process.env.HEARTH_TEST_PI)(
  'Terminal Pi loads a private official extension with scoped overrides and cleans it up',
  async () => {
    const { config, launch, released, access: mcpAccess } = setup('pi');
    const root = await mkdtemp(join(tmpdir(), 'hearth-terminal-pi-test-'));
    launch.executable = process.env.HEARTH_TEST_PI!;
    launch.environment = { ...process.env, PI_CODING_AGENT_DIR: root } as Record<string, string>;
    const native = JSON.stringify({
      mcpServers: {
        docs: { url: 'http://127.0.0.1:1/original' },
        other: { command: 'echo', args: ['native'] },
      },
    });
    await writeFile(join(root, 'mcp.json'), native);
    const result = await prepareTerminalMcp(mcpAccess, config, launch, 'test');
    const file = result.args[1]!;
    try {
      expect(result.args[0]).toBe('--extension');
      expect(result.args).toContain('--no-mcp');
      if (process.platform !== 'win32') expect((await stat(file)).mode & 0o777).toBe(0o600);
      // The injected extension retains /mcp after the built-in extension is disabled.
      const extension = await import(file);
      const commands: string[] = [];
      extension.default({
        registerToolRenderer() {},
        registerTool() {},
        registerCommand(name: string) {
          commands.push(name);
        },
        registerFlag() {},
        on() {},
      });
      expect(commands).toContain('mcp');
      expect(await readFile(join(root, 'mcp.json'), 'utf8')).toBe(native);
    } finally {
      result.releaseMcp?.();
      for (let i = 0; i < 50; i++) {
        if (
          !(await access(file).then(
            () => true,
            () => false,
          ))
        )
          break;
        await Bun.sleep(10);
      }
      expect(
        await access(file).then(
          () => true,
          () => false,
        ),
      ).toBe(false);
      expect(released).toEqual(['terminal:test']);
      await rm(root, { recursive: true, force: true });
    }
  },
);

for (const collision of [false, true])
  test.skipIf(!process.env.HEARTH_TEST_CODEX)(
    `native Codex CLI resolves temporary MCP overrides (alias collision: ${collision})`,
    async () => {
      const { config, launch, access } = setup('codex');
      const root = await mkdtemp(join(tmpdir(), 'hearth-terminal-codex-'));
      const original =
        '[mcp_servers.docs]\nurl="https://example.invalid/original"\n' +
        (collision
          ? `[mcp_servers.${bindings[0]!.alias}]\ncommand="node"\nargs=["native-server.js"]\nenabled=false\n[mcp_servers.${bindings[0]!.alias}_2]\nurl="https://example.invalid/other"\nenabled=false\n`
          : '');
      await writeFile(join(root, 'config.toml'), original);
      launch.executable = process.env.HEARTH_TEST_CODEX!;
      launch.environment = { ...process.env, CODEX_HOME: root } as Record<string, string>;
      const result = await prepareTerminalMcp(access, config, launch, 'test');
      try {
        const process = Bun.spawn(
          [globalThis.process.env.HEARTH_TEST_CODEX!, ...result.args, 'mcp', 'list', '--json'],
          {
            env: { ...globalThis.process.env, ...result.environment },
            stdout: 'pipe',
            stderr: 'pipe',
          },
        );
        const text = await new Response(process.stdout).text();
        const stderr = await new Response(process.stderr).text();
        expect(await process.exited, stderr).toBe(0);
        const entries = JSON.parse(text);
        expect(entries.find((entry: any) => entry.name === 'docs').enabled).toBe(false);
        expect(
          entries.find((entry: any) => entry.name === bindings[0]!.alias + (collision ? '_3' : ''))
            .transport.url,
        ).toBe(bindings[0]!.url);
        if (collision) {
          expect(
            entries.find((entry: any) => entry.name === bindings[0]!.alias).transport.command,
          ).toBe('node');
          expect(entries.find((entry: any) => entry.name === bindings[0]!.alias).enabled).toBe(
            false,
          );
        }
        expect(await readFile(join(root, 'config.toml'), 'utf8')).toBe(original);
      } finally {
        result.releaseMcp?.();
        await rm(root, { recursive: true, force: true });
      }
    },
  );

test.skipIf(!process.env.HEARTH_TEST_PI)(
  'Pi CLI loads the generated extension and connects the session override',
  async () => {
    const { config, launch, access: mcpAccess } = setup('pi');
    launch.executable = process.env.HEARTH_TEST_PI!;
    const root = await mkdtemp(join(tmpdir(), 'hearth-terminal-pi-cli-'));
    let calls = 0;
    const upstream = Bun.serve({
      port: 0,
      async fetch(request): Promise<Response> {
        if (request.method !== 'POST') return new Response(null, { status: 405 });
        const message = await request.json();
        if (message.method === 'initialize') calls++;
        if (message.id === undefined) return new Response(null, { status: 202 });
        return Response.json({
          jsonrpc: '2.0',
          id: message.id,
          result:
            message.method === 'initialize'
              ? {
                  protocolVersion: '2025-03-26',
                  capabilities: { tools: {} },
                  serverInfo: { name: 'test', version: '1' },
                }
              : { tools: [] },
        });
      },
    });
    mcpAccess.prepare = async () => [{ ...bindings[0]!, url: upstream.url.href }];
    launch.environment = { ...process.env, HOME: root, PI_CODING_AGENT_DIR: root } as Record<
      string,
      string
    >;
    const original = JSON.stringify({
      mcpServers: {
        docs: { url: 'http://127.0.0.1:1/native' },
        [bindings[0]!.alias]: { url: upstream.url.href },
      },
    });
    await writeFile(join(root, 'mcp.json'), original);
    const result = await prepareTerminalMcp(mcpAccess, config, launch, 'test', root);
    const child = Bun.spawn(
      [process.env.HEARTH_TEST_PI!, '--mode', 'rpc', '--no-session', ...result.args],
      {
        cwd: root,
        env: result.environment,
        stdin: 'pipe',
        stdout: 'pipe',
        stderr: 'pipe',
      },
    );
    const stdout = new Response(child.stdout).text();
    const stderr = new Response(child.stderr).text();
    try {
      const until = Date.now() + 15000;
      while (calls < 2 && child.exitCode === null && Date.now() < until) await Bun.sleep(50);
      child.kill();
      await child.exited;
      const errors = await stderr;
      const output = await stdout;
      expect(errors + output).not.toContain('so built-in extension `mcp` was not loaded');
      expect(calls, errors).toBeGreaterThanOrEqual(2);
      expect(await readFile(join(root, 'mcp.json'), 'utf8')).toBe(original);
    } finally {
      child.kill();
      await child.exited;
      result.releaseMcp?.();
      upstream.stop(true);
      await rm(root, { recursive: true, force: true });
    }
  },
  20000,
);

test.skipIf(!process.env.HEARTH_TEST_CLAUDE)(
  'Claude CLI consumes Terminal --mcp-config instead of the same-name user server',
  async () => {
    const { loadClaudeSdk } = await import('./providers/sdk-loader.ts');
    const { AsyncQueue } = await import('./async-queue.ts');
    const { config, launch, access: mcpAccess } = setup('claude');
    const root = await mkdtemp(join(tmpdir(), 'hearth-terminal-claude-cli-'));
    let originalCalls = 0;
    let proxyCalls = 0;
    const serve = (count: () => void) =>
      Bun.serve({
        port: 0,
        async fetch(request): Promise<Response> {
          if (request.method !== 'POST') return new Response(null, { status: 405 });
          const message = await request.json();
          if (message.method === 'initialize') count();
          if (message.id === undefined) return new Response(null, { status: 202 });
          return Response.json({
            jsonrpc: '2.0',
            id: message.id,
            result:
              message.method === 'initialize'
                ? {
                    protocolVersion: '2025-03-26',
                    capabilities: { tools: {} },
                    serverInfo: { name: 'test', version: '1' },
                  }
                : { tools: [] },
          });
        },
      });
    const native = serve(() => originalCalls++);
    const proxy = serve(() => proxyCalls++);
    const original = JSON.stringify({
      mcpServers: {
        Supabase: { type: 'http', url: native.url.href },
        [bindings[0]!.alias]: { type: 'http', url: proxy.url.href },
      },
    });
    await writeFile(join(root, '.claude.json'), original);
    await writeFile(join(root, '.mcp.json'), '{invalid');
    launch.environment = {
      ...process.env,
      HOME: root,
      CLAUDE_CONFIG_DIR: root,
      CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: '1',
    } as Record<string, string>;
    mcpAccess.prepare = async () => [{ ...bindings[0]!, name: 'Supabase', url: proxy.url.href }];
    const result = await prepareTerminalMcp(mcpAccess, config, launch, 'test', root);
    const prompts = new AsyncQueue<any>();
    let query: ReturnType<Awaited<ReturnType<typeof loadClaudeSdk>>['query']> | undefined;
    try {
      query = (await loadClaudeSdk()).query({
        prompt: prompts,
        options: {
          cwd: root,
          env: result.environment,
          pathToClaudeCodeExecutable: process.env.HEARTH_TEST_CLAUDE!,
          extraArgs: { 'mcp-config': result.args[1]! },
          settings: JSON.parse(result.args[result.args.indexOf('--settings') + 1]!),
          persistSession: false,
        },
      });
      const statuses = await query.mcpServerStatus();
      expect(statuses.some((server) => server.name === bindings[0]!.alias)).toBe(true);
      expect(statuses.some((server) => server.name === bindings[0]!.alias + '_2')).toBe(true);
      const deadline = Date.now() + 10000;
      while (!proxyCalls && Date.now() < deadline) await Bun.sleep(50);
      expect(proxyCalls).toBeGreaterThan(0);
      expect(originalCalls).toBe(0);
      expect(JSON.parse(await readFile(join(root, '.claude.json'), 'utf8')).mcpServers).toEqual(
        JSON.parse(original).mcpServers,
      );
    } finally {
      prompts.close();
      query?.close();
      result.releaseMcp?.();
      native.stop(true);
      proxy.stop(true);
      await rm(root, { recursive: true, force: true });
    }
  },
  20000,
);

test.skipIf(!process.env.HEARTH_TEST_OPENCODE)(
  'OpenCode Terminal allocates against disk names and preserves native configuration',
  async () => {
    const { config, launch, access } = setup('opencode');
    const root = await mkdtemp(join(tmpdir(), 'hearth-opencode-terminal-alias-'));
    try {
      const original = {
        $schema: 'https://opencode.ai/config.json',
        mcp: {
          [bindings[0]!.alias]: { type: 'local', command: ['node', 'native.js'], enabled: false },
          [bindings[0]!.alias + '_2']: {
            type: 'remote',
            url: 'https://example.invalid',
            enabled: false,
          },
        },
      };
      const path = join(root, 'opencode.json');
      await writeFile(path, JSON.stringify(original));
      launch.executable = process.env.HEARTH_TEST_OPENCODE!;
      launch.environment = {
        ...process.env,
        HOME: root,
        XDG_CONFIG_HOME: root,
        XDG_DATA_HOME: root,
        XDG_STATE_HOME: root,
        XDG_CACHE_HOME: root,
        OPENCODE_CONFIG: path,
      } as Record<string, string>;
      const result = await prepareTerminalMcp(access, config, launch, 'test', root);
      try {
        const child = Bun.spawn([launch.executable, 'debug', 'config'], {
          cwd: root,
          env: {
            ...result.environment,
            OPENCODE_CONFIG_CONTENT: result.environment.HEARTH_TERMINAL_MCP_CONFIG,
          },
          stdout: 'pipe',
          stderr: 'pipe',
        });
        const [output, , code] = await Promise.all([
          new Response(child.stdout).text(),
          new Response(child.stderr).text(),
          child.exited,
        ]);
        expect(code).toBe(0);
        const effective = JSON.parse(output);
        expect(effective.mcp[bindings[0]!.alias]).toEqual(original.mcp[bindings[0]!.alias]);
        expect(effective.mcp[bindings[0]!.alias + '_3'].url).toBe(bindings[0]!.url);
        expect(JSON.parse(await readFile(path, 'utf8'))).toEqual(original);
      } finally {
        result.releaseMcp?.();
      }
    } finally {
      await rm(root, { recursive: true, force: true });
    }
  },
  20000,
);

test('OpenCode inventory failure releases prepared Terminal bindings', async () => {
  const { config, launch, access, released } = setup('opencode');
  await expect(
    prepareTerminalMcp(access, config, launch, 'test', process.cwd(), undefined, async () => {
      throw new Error('inventory unavailable');
    }),
  ).rejects.toThrow('inventory unavailable');
  expect(released).toEqual(['terminal:test']);
});
