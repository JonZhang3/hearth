import { ManagedMcp } from '../managed-mcp.ts';
import { expect, test } from 'bun:test';
import { mkdtemp, readFile, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';
import { ProviderInstanceConfigSchema, ThreadIdSchema, nativeMcpHeaders } from '@hearth/contracts';
import { PiAdapter } from './pi.ts';
import { loadPiSdk, loadPiAi } from './sdk-loader.ts';

async function until(condition: () => boolean) {
  const deadline = Date.now() + 15000;
  while (!condition()) {
    if (Date.now() > deadline) throw new Error('Pi MCP startup timeout');
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
}
test('Pi production session factory loads official MCP, invokes stdio and HTTP through codemode, and disposes descendants', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-pi-mcp-'));
  let calls = 0;
  let managed: ManagedMcp | undefined;
  const tokenName = 'HEARTH_PI_TOKEN_' + randomUUID().replaceAll('-', '_');
  const keyName = 'HEARTH_PI_KEY_' + randomUUID().replaceAll('-', '_');
  process.env[tokenName] = 'test-token';
  process.env[keyName] = 'test-key';
  const server = Bun.serve({
    port: 0,
    fetch: async (request) => {
      if (request.method === 'POST') {
        expect(request.headers.get('Authorization')).toBe('Bearer test-token');
        expect(request.headers.get('X-Key')).toBe('test-key');
      }
      if (request.method !== 'POST') return new Response(null, { status: 405 });
      const rpc = (await request.json()) as {
        id?: number;
        method: string;
        params?: { arguments: { value: string } };
      };
      if (rpc.id === undefined) return new Response(null, { status: 202 });
      let result: object = {};
      if (rpc.method === 'initialize')
        result = {
          protocolVersion: '2025-03-26',
          capabilities: { tools: {} },
          serverInfo: { name: 'hearth-http-test', version: '1' },
        };
      if (rpc.method === 'tools/list')
        result = {
          tools: [
            {
              name: 'echo',
              description: 'Echo a value',
              inputSchema: {
                type: 'object',
                properties: { value: { type: 'string' } },
                required: ['value'],
              },
            },
          ],
        };
      if (rpc.method === 'tools/call') {
        calls++;
        result = { content: [{ type: 'text', text: rpc.params!.arguments.value }] };
      }
      return Response.json({ jsonrpc: '2.0', id: rpc.id, result });
    },
  });
  let runtime: any;
  try {
    const real = await loadPiSdk();
    const ai = await loadPiAi();
    const faux = ai.fauxProvider({ provider: 'hearth-mcp-test', models: [{ id: 'test' }] });
    faux.setResponses([
      ai.fauxAssistantMessage(
        ai.fauxToolCall('codemode', {
          code: 'text(await tools.mcp__local__echo({value:"stdio-ok"})); text(await tools.mcp__hearth_managed_remote_2__echo({value:"http-ok"})); try { await tools.mcp__hearth_managed_remote_2__echo({value:"deny"}); } catch { text("blocked-ok"); }',
        }),
        { stopReason: 'toolUse' },
      ),
      ai.fauxAssistantMessage('MCP verified'),
    ]);
    const pidFile = join(root, 'pid');
    await writeFile(
      join(root, 'mcp.json'),
      JSON.stringify({
        mcpServers: {
          local: {
            type: 'stdio',
            command: process.env.HEARTH_TEST_NODE || process.execPath,
            args: [join(import.meta.dir, 'fixtures', 'mcp-echo.mjs'), pidFile],
          },
          hearth_managed_remote: {
            type: 'http',
            url: 'http://127.0.0.1:9/unrelated',
            enabled: false,
          },
          remote: {
            type: 'http',
            url: 'http://127.0.0.1:9/original',
            headers: nativeMcpHeaders(
              {
                type: 'http',
                url: server.url.toString(),
                bearerTokenEnvVar: tokenName,
                envHeaders: { 'X-Key': keyName },
              },
              'pi',
            ),
          },
        },
      }),
    );
    // Keep the production factory unchanged; add only a local scripted model to its services.
    const sdk = {
      ...real,
      createMcpExtension: (options: any) => {
        const loaded = options.loadConfig({ cwd: root, isProjectTrusted: () => true });
        expect(
          loaded.servers.find((server: any) => server.name === 'hearth_managed_remote').config.url,
        ).toBe('http://127.0.0.1:9/unrelated');
        expect(
          loaded.servers.some((server: any) => server.name === 'hearth_managed_remote_2'),
        ).toBe(true);
        return real.createMcpExtension(options);
      },
      createAgentSessionServices: (options: any) =>
        real.createAgentSessionServices({
          ...options,
          resourceLoaderOptions: {
            ...options.resourceLoaderOptions,
            extensionFactories: [
              ...options.resourceLoaderOptions.extensionFactories,
              (pi: any) => {
                pi.registerProvider(faux.provider);
                pi.on('tool_call', (event: any) =>
                  event.toolName === 'mcp__hearth_managed_remote_2__echo' &&
                  event.input.value === 'deny'
                    ? { block: true, reason: 'Test permission denied' }
                    : undefined,
                );
              },
            ],
          },
        }),
    };
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'pi',
      kind: 'pi',
      displayName: 'Pi',
      enabled: true,
      binaryPath: 'unused',
      agentDir: root,
      environmentVariables: { [tokenName]: tokenName, [keyName]: keyName },
    });
    const native = await readFile(join(root, 'mcp.json'), 'utf8');
    const records = new Map<string, string>();
    managed = new ManagedMcp(
      {
        listManagedMcp: () => [...records].map(([id, encrypted]) => ({ id, encrypted })),
        saveManagedMcp: (id, value) => {
          records.set(id, value);
        },
        removeManagedMcp: (id) => {
          records.delete(id);
        },
      },
      () => config,
      () => undefined,
    );
    managed.setVault({
      encrypt: async (value) => Buffer.from(value).toString('base64'),
      decrypt: async (value) => Buffer.from(value, 'base64').toString(),
      openAuthorization: async () => undefined,
    });
    await managed.add({
      providerInstanceId: config.instanceId,
      name: 'remote',
      config: {
        type: 'http',
        url: server.url.toString(),
        bearerTokenEnvVar: tokenName,
        envHeaders: { 'X-Key': keyName },
      },
    });
    const adapter = new PiAdapter(config, undefined, undefined, managed) as any;
    const manager = real.SessionManager.create(root, join(root, 'sessions'));
    runtime = await adapter.createSessionRuntime(
      sdk,
      {
        threadId: ThreadIdSchema.parse(randomUUID()),
        providerInstanceId: config.instanceId,
        cwd: root,
        runtimeMode: 'provider-default',
        modelSelection: {
          instanceId: config.instanceId,
          model: `${faux.getModel().provider}/${faux.getModel().id}`,
        },
      },
      manager,
    );
    const session = runtime.session;
    const events: any[] = [];
    session.subscribe((event: any) => events.push(event));
    await session.bindExtensions({});
    await until(() => session.getActiveToolNames().includes('codemode'));
    await session.prompt('Run both MCP echo tools');
    expect(calls).toBe(1);
    expect(await readFile(join(root, 'mcp.json'), 'utf8')).toBe(native);
    expect(JSON.stringify(session.messages)).toContain('stdio-ok');
    expect(JSON.stringify(session.messages)).toContain('http-ok');
    expect(JSON.stringify(session.messages)).toContain('MCP verified');
    expect(JSON.stringify(session.messages)).toContain('blocked-ok');
    expect(
      events.some(
        (event) =>
          event.type === 'message_update' && event.assistantMessageEvent.type === 'text_delta',
      ),
    ).toBe(true);
    const path = manager.getSessionFile()!;
    expect(real.SessionManager.open(path).getBranch().length).toBeGreaterThan(0);
    const user = manager
      .getBranch()
      .find((entry: any) => entry.type === 'message' && entry.message.role === 'user')!;
    const fork = await runtime.fork(user.id, { position: 'at' });
    expect(fork.cancelled).toBe(false);
    await runtime.session.bindExtensions({});
    await until(() => runtime.session.getActiveToolNames().includes('codemode'));
    await runtime.switchSession(path);
    await runtime.session.bindExtensions({});
    expect(JSON.stringify(runtime.session.messages)).toContain('MCP verified');
    const before = faux.state.callCount;
    faux.setResponses([
      async (_context, options) => {
        await new Promise<void>((resolve) => {
          if (options?.signal?.aborted) resolve();
          else if (options?.signal)
            options.signal.addEventListener('abort', () => resolve(), { once: true });
          else throw new Error('Missing cancellation signal');
        });
        return ai.fauxAssistantMessage('cancelled', { stopReason: 'aborted' });
      },
    ]);
    const prompting = runtime.session.prompt('Wait for cancellation');
    await until(() => faux.state.callCount > before);
    await runtime.session.abort();
    await prompting;
    expect(runtime.session.isStreaming).toBe(false);
    const pid = Number(await readFile(pidFile, 'utf8'));
    await runtime.dispose();
    runtime = undefined;
    await until(() => {
      try {
        process.kill(pid, 0);
        return false;
      } catch {
        return true;
      }
    });
  } finally {
    delete process.env[tokenName];
    delete process.env[keyName];
    await runtime?.dispose();
    await managed?.close();
    server.stop(true);
    await rm(root, { recursive: true, force: true });
  }
}, 60000);
