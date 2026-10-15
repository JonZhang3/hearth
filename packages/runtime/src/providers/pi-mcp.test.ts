import { expect, test } from 'bun:test';
import { mkdtemp, mkdir, readFile, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { ProviderInstanceConfigSchema, ThreadIdSchema } from '@hearth/contracts';
import { PiAdapter } from './pi.ts';
import { createPiCliSession } from './pi-cli-session.ts';
import { resolvePiInstallation } from './pi-installation.ts';

async function until(condition: () => boolean, timeout = 15_000) {
  const deadline = Date.now() + timeout;
  while (!condition()) {
    if (Date.now() > deadline) throw new Error('Pi CLI test timeout');
    await Bun.sleep(20);
  }
}

test.skipIf(!process.env.HEARTH_TEST_PI)(
  'external Pi CLI runs model, images, MCP, agent tools, resources and independent forks',
  async () => {
    const binary = process.env.HEARTH_TEST_PI!;
    const installation = await resolvePiInstallation(binary, process.env);
    const root = await mkdtemp(join(tmpdir(), 'hearth-external-pi-'));
    const agentDir = join(root, 'agent');
    await mkdir(join(agentDir, 'extensions'), { recursive: true });
    await mkdir(join(agentDir, 'skills', 'test-skill'), { recursive: true });
    await writeFile(
      join(agentDir, 'skills', 'test-skill', 'SKILL.md'),
      '---\nname: test-skill\ndescription: Test skill\n---\nTest instructions\n',
    );
    await writeFile(
      join(agentDir, 'settings.json'),
      JSON.stringify({ compaction: { keepRecentTokens: 1, reserveTokens: 32 } }),
    );
    const ai = pathToFileURL(
      join(installation, 'node_modules/@earendil-works/pi-ai/dist/index.js'),
    ).href;
    await writeFile(
      join(agentDir, 'extensions', 'test.ts'),
      `
import { fauxProvider, fauxAssistantMessage, fauxToolCall } from ${JSON.stringify(ai)};
import { existsSync } from 'node:fs';
export default function(pi) {
  const faux = fauxProvider({ provider: 'hearth-test', models: [{ id: 'one', input: ['text','image'] }, { id: 'two' }] });
  pi.registerProvider(faux.provider);
  pi.on('session_start', async (event, ctx) => {
    if (event.reason !== 'startup') return;
    ctx.ui.notify('startup-notice');
    if (!await ctx.ui.confirm('Startup', 'Ready?')) throw new Error('Startup UI declined');
  });
  pi.registerCommand('large-history', { handler: () => { pi.appendEntry('large-history', 'x'.repeat(34 * 1024 * 1024)); } });
  pi.registerCommand('ask-wait', { handler: () => { pi.sendUserMessage('wait'); } });
  pi.on('before_agent_start', event => {
    faux.setResponses(event.prompt === 'wait' ? [async (_context, options) => {
      await new Promise(resolve => options.signal.addEventListener('abort', resolve, { once: true }));
      return fauxAssistantMessage('cancelled', { stopReason: 'aborted' });
    }] : [
      fauxAssistantMessage(fauxToolCall('codemode', { code: 'text(await tools.mcp__local__echo({value:"stdio-ok"}));' }), { stopReason: 'toolUse' }),
      fauxAssistantMessage(fauxToolCall('list_agents', {}), { stopReason: 'toolUse' }),
      fauxAssistantMessage('CLI verified 中文'),
    ]);
  });
  pi.registerCommand('test-ui', { handler: async (_, ctx) => { const answer = await ctx.ui.confirm('Test', 'Continue?'); if (!answer) throw new Error('UI declined'); } });
  pi.on('session_before_fork', () => existsSync(${JSON.stringify(join(root, 'cancel-fork'))}) ? { cancel: true } : undefined);
  pi.on('session_before_compact', () => { faux.setResponses([fauxAssistantMessage('Compact summary')]); });
}
`,
    );
    const pidFile = join(root, 'mcp.pid');
    const native = JSON.stringify({
      mcpServers: {
        local: {
          type: 'stdio',
          command: process.env.HEARTH_TEST_NODE || 'node',
          args: [join(import.meta.dir, 'fixtures/mcp-echo.mjs'), pidFile],
        },
      },
    });
    await writeFile(join(agentDir, 'mcp.json'), native);
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'pi',
      kind: 'pi',
      displayName: 'Pi',
      enabled: true,
      binaryPath: binary,
      agentDir,
    });
    let toolCalls = 0;
    const runtime = await createPiCliSession({
      config,
      cwd: root,
      agentDir,
      executeTool: async () => {
        toolCalls++;
        return { content: [{ type: 'text', text: 'agents-ok' }], details: {} };
      },
    });
    let target: Awaited<ReturnType<typeof createPiCliSession>> | undefined;
    const events: any[] = [];
    let delayUi = false;
    runtime.session.subscribe((event) => {
      events.push(event);
      if (event.type === 'extension_ui_request' && event.method === 'confirm')
        setTimeout(
          () =>
            void runtime.session.rpc.send({
              type: 'extension_ui_response',
              id: event.id,
              confirmed: true,
            }),
          delayUi && event.title === 'Test' ? 31_000 : 0,
        );
    });
    try {
      await runtime.session.ready();
      expect(
        events.some(
          (event) => event.type === 'extension_ui_request' && event.message === 'startup-notice',
        ),
      ).toBe(true);
      expect(
        events.some((event) => event.type === 'extension_ui_request' && event.title === 'Startup'),
      ).toBe(true);
      expect(
        runtime.session.modelRuntime
          .getModels()
          .some((model: any) => model.provider === 'hearth-test'),
      ).toBe(true);
      await runtime.session.setModel({ provider: 'hearth-test', id: 'one' });
      expect(
        (
          await runtime.session.prompt('run', {
            images: [
              {
                type: 'image',
                mimeType: 'image/png',
                data: 'iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAIAAACQkWg2AAAAF0lEQVR4nGP4z8BAEiJN9aiGUQ1DSgMAkPn/Afnh+ngAAAAASUVORK5CYII=',
              },
            ],
          })
        ).disposition,
      ).toBe('started');
      await until(() => events.some((event) => event.type === 'agent_settled'));
      const entries = (await runtime.session.rpc.request('get_entries')).entries;
      expect(JSON.stringify(entries)).toContain('CLI verified');
      expect(JSON.stringify(entries)).toContain('stdio-ok');
      expect(JSON.stringify(entries)).toContain('agents-ok');
      expect(
        entries.some((entry: any) =>
          entry.message?.content?.some?.((block: any) => block.type === 'image'),
        ),
      ).toBe(true);
      expect(toolCalls).toBe(1);
      expect(events.some((event) => event.type === 'message_update')).toBe(true);
      expect((await runtime.session.prompt('/test-ui')).disposition).toBe('handled');
      expect(
        (await runtime.session.resources()).skills.skills.some(
          (skill: any) => skill.name === 'test-skill',
        ),
      ).toBe(true);
      const compacted = await runtime.session.compact('Summarize briefly');
      expect(compacted.summary).toContain('Compact summary');
      await runtime.session.setModel({ provider: 'hearth-test', id: 'two' });
      await runtime.session.reload();
      const sourceFile = runtime.session.sessionFile;
      const source = await readFile(sourceFile, 'utf8');
      expect(source).not.toContain('hearth_bridge_');
      const user = entries.find(
        (entry: any) => entry.type === 'message' && entry.message.role === 'user',
      );
      target = await createPiCliSession({
        config,
        cwd: root,
        agentDir,
        sessionFile: sourceFile,
        fork: true,
      });
      target.session.subscribe((event) => {
        if (event.type === 'extension_ui_request' && event.method === 'confirm')
          void target!.session.rpc.send({
            type: 'extension_ui_response',
            id: event.id,
            confirmed: true,
          });
      });
      await target.session.ready();
      expect(
        await target.session.bridge.request(target.session.rpc, 'fork', {
          entryId: user.id,
          position: 'at',
        }),
      ).toEqual({ cancelled: false });
      await target.session.refresh();
      expect(target.session.sessionFile).not.toBe(sourceFile);
      expect(await readFile(sourceFile, 'utf8')).toBe(source);
      const history = await target.session.bridge.request(target.session.rpc, 'history-read', {
        file: sourceFile,
      });
      expect(JSON.stringify(history)).toContain('CLI verified');
      expect(await readFile(sourceFile, 'utf8')).toBe(source);
      events.length = 0;
      await runtime.session.prompt('wait');
      await runtime.session.abort();
      await until(() => events.some((event) => event.type === 'agent_settled'));
      expect(await readFile(join(agentDir, 'mcp.json'), 'utf8')).toBe(native);
      await runtime.session.prompt('/large-history');
      const adapter = new PiAdapter(config) as any;
      const adapterEvents: any[] = [];
      adapter.queue.push = (event: any) => adapterEvents.push(event);
      const threadId = ThreadIdSchema.parse('handled-command');
      await adapter.attachRuntime(
        {
          threadId,
          providerInstanceId: config.instanceId,
          cwd: root,
          runtimeMode: 'provider-default',
        },
        runtime,
      );
      await adapter.sendTurn({ threadId, input: '/ask-wait' });
      await until(() => adapterEvents.some((event) => event.type === 'message.user.bound'));
      expect(adapterEvents.some((event) => event.type === 'turn.completed')).toBe(false);
      expect(adapter.sessions.get(threadId).session.activeTurnId).toBeDefined();
      await adapter.interruptTurn({ threadId });
      await until(() => adapterEvents.some((event) => event.type === 'turn.interrupted'));
      delayUi = true;
      await adapter.sendTurn({ threadId, input: '/test-ui' });
      await until(() => adapterEvents.some((event) => event.type === 'turn.completed'), 40_000);
      expect(adapterEvents.some((event) => event.type === 'turn.failed')).toBe(false);
      await writeFile(
        join(agentDir, 'extensions', 'broken.ts'),
        'export default function() { throw new Error("reload-test-failure"); }',
      );
      await expect(runtime.session.reload()).rejects.toThrow('reload-test-failure');
    } finally {
      await target?.dispose();
      await runtime.dispose();
      await rm(root, { recursive: true, force: true });
    }
  },
  60_000,
);

test.skipIf(!process.env.HEARTH_TEST_PI)(
  'Chat Pi MCP preserves native aliases, disabled servers and project trust without changing configuration',
  async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-pi-mcp-overlay-'));
    const agentDir = join(root, 'agent');
    await mkdir(agentDir);
    await mkdir(join(root, '.pi'));
    const calls = new Map<string, number>();
    const server = Bun.serve({
      port: 0,
      async fetch(request) {
        if (request.method !== 'POST') return new Response(null, { status: 405 });
        const path = new URL(request.url).pathname;
        const message = await request.json();
        if (message.method === 'initialize') calls.set(path, (calls.get(path) ?? 0) + 1);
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
    const url = (name: string) => new URL(name, server.url).href;
    const native = JSON.stringify({
      mcpServers: {
        remote: { type: 'http', url: url('native') },
        hearth_managed_remote: { type: 'http', url: url('collision') },
        disabled: { type: 'http', url: url('disabled'), enabled: false },
      },
    });
    const project = JSON.stringify({
      mcpServers: { project: { type: 'http', url: url('project') } },
    });
    await writeFile(join(agentDir, 'mcp.json'), native);
    await writeFile(join(root, '.pi', 'mcp.json'), project);
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'pi',
      kind: 'pi',
      displayName: 'Pi',
      enabled: true,
      binaryPath: process.env.HEARTH_TEST_PI!,
      agentDir,
    });
    let runtime: Awaited<ReturnType<typeof createPiCliSession>> | undefined;
    try {
      runtime = await createPiCliSession({
        config,
        cwd: root,
        agentDir,
        query: 'models',
        bindings: [
          {
            name: 'remote',
            alias: 'hearth_managed_remote',
            enabled: true,
            url: url('managed'),
            headers: {},
          },
          {
            name: 'disabled',
            alias: 'hearth_managed_disabled',
            enabled: false,
            url: url('disabled-managed'),
            headers: {},
          },
        ],
      });
      await until(() => calls.has('/managed') && calls.has('/collision'));
      expect(calls.has('/native')).toBe(false);
      expect(calls.has('/disabled')).toBe(false);
      expect(calls.has('/disabled-managed')).toBe(false);
      expect(calls.has('/project')).toBe(false);
      expect(await readFile(join(agentDir, 'mcp.json'), 'utf8')).toBe(native);
      expect(await readFile(join(root, '.pi', 'mcp.json'), 'utf8')).toBe(project);
    } finally {
      await runtime?.dispose();
      server.stop(true);
      await rm(root, { recursive: true, force: true });
    }
  },
  30_000,
);
