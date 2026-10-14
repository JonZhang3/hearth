import { test, expect } from 'bun:test';
import { mkdtemp, mkdir, writeFile, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';
import { ProviderInstanceConfigSchema, ThreadIdSchema } from '@hearth/contracts';
import { ManagedMcp } from '../managed-mcp.ts';
import { CodexAdapter } from './codex/index.ts';
import { ClaudeAdapter } from './claude.ts';
import { OpenCodeAdapter } from './opencode.ts';

async function until(condition: () => boolean) {
  const end = Date.now() + 15_000;
  while (!condition()) {
    if (Date.now() > end) throw new Error('Native MCP startup timeout');
    await Bun.sleep(50);
  }
}
for (const kind of ['codex', 'claude', 'opencode'] as const)
  for (const aliasCollision of [false, true])
    for (const nativeExists of kind === 'codex' ? [true, false] : [true])
      test.skipIf(!process.env[`HEARTH_TEST_${kind.toUpperCase()}`])(
        `${kind} session uses proxy only (native exists: ${nativeExists}, alias collision: ${aliasCollision}), preserves native MCP, and releases bindings`,
        async () => {
          const root = await mkdtemp(join(tmpdir(), `hearth-managed-${kind}-`));
          let originalCalls = 0,
            proxyCalls = 0,
            aliasCalls = 0;
          const rpc = (count: () => void) =>
            Bun.serve({
              port: 0,
              fetch: async (request) => {
                if (request.method !== 'POST') return new Response(null, { status: 405 });
                const message = (await request.json()) as { id?: number; method: string };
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
          const original = rpc(() => originalCalls++),
            upstream = rpc(() => proxyCalls++),
            unrelated = rpc(() => aliasCalls++);
          const environmentName = `HEARTH_NATIVE_ROOT_${randomUUID().replaceAll('-', '_')}`;
          process.env[environmentName] = root;
          const credentialName = environmentName + '_CREDENTIAL';
          process.env[credentialName] = 'original-secret';
          const config = ProviderInstanceConfigSchema.parse({
            instanceId: kind,
            kind,
            binaryPath: process.env[`HEARTH_TEST_${kind.toUpperCase()}`],
            displayName: kind,
            enabled: true,
            homePath: kind === 'codex' ? root : undefined,
            environmentVariables: Object.fromEntries(
              [
                'HOME',
                'CLAUDE_CONFIG_DIR',
                'XDG_CONFIG_HOME',
                'XDG_DATA_HOME',
                'XDG_STATE_HOME',
                'XDG_CACHE_HOME',
              ].map((name) => [name, environmentName]),
            ),
          });
          config.environmentVariables.ABSENT_ENVIRONMENT = credentialName;
          const path =
            kind === 'codex'
              ? join(root, 'config.toml')
              : kind === 'claude'
                ? join(root, '.claude.json')
                : join(root, 'opencode', 'opencode.json');
          await mkdir(join(root, 'opencode'), { recursive: true });
          const originalEntry = {
            type: 'http',
            url: original.url.href,
            headers: { Authorization: 'Bearer original-secret' },
          };
          const originalText = !nativeExists
            ? ''
            : kind === 'codex'
              ? `[mcp_servers.docs]\nurl=${JSON.stringify(original.url.href)}\nbearer_token_env_var="ABSENT_ENVIRONMENT"\n[mcp_servers.docs.http_headers]\nX_Old="original-secret"\n`
              : JSON.stringify(
                  kind === 'claude'
                    ? { mcpServers: { docs: originalEntry } }
                    : {
                        $schema: 'https://opencode.ai/config.json',
                        mcp: { docs: { ...originalEntry, type: 'remote', oauth: false } },
                      },
                );
          let text =
            originalText +
            (aliasCollision && kind === 'codex'
              ? '\n[mcp_servers.hearth_managed_docs]\ncommand="node"\nargs=["native-server.js"]\nenabled=false\n[mcp_servers.hearth_managed_docs_2]\nurl="https://example.invalid/other"\nenabled=false\n'
              : '');
          if (aliasCollision && kind !== 'codex') {
            const parsed = JSON.parse(originalText);
            const entries = kind === 'claude' ? parsed.mcpServers : parsed.mcp;
            entries.hearth_managed_docs = {
              type: kind === 'claude' ? 'http' : 'remote',
              url: unrelated.url.href,
              ...(kind === 'opencode' ? { oauth: false } : {}),
            };
            text = JSON.stringify(parsed);
          }
          await writeFile(path, text);
          if (kind === 'claude') await writeFile(join(root, '.mcp.json'), '{invalid');
          const rows = new Map<string, string>();
          const service = new ManagedMcp(
            {
              listManagedMcp: () => [...rows].map(([id, encrypted]) => ({ id, encrypted })),
              saveManagedMcp: (id, value) => {
                rows.set(id, value);
              },
              removeManagedMcp: (id) => {
                rows.delete(id);
              },
            },
            () => config,
            () => undefined,
          );
          service.setVault({
            encrypt: async (s) => Buffer.from(s).toString('base64'),
            decrypt: async (s) => Buffer.from(s, 'base64').toString(),
            openAuthorization: async () => undefined,
          });
          const managedId = randomUUID();
          await service.add({
            providerInstanceId: config.instanceId,
            name: 'docs',
            groupId: managedId,
            config: { type: 'http', url: upstream.url.href },
          });
          const adapter =
            kind === 'codex'
              ? new CodexAdapter(config, undefined, undefined, {}, service)
              : kind === 'claude'
                ? new ClaudeAdapter(config, undefined, undefined, {}, undefined, service)
                : new OpenCodeAdapter(config, undefined, undefined, undefined, service);
          const threadId = ThreadIdSchema.parse(randomUUID());
          try {
            await adapter.startSession({
              threadId,
              providerInstanceId: config.instanceId,
              cwd: root,
              runtimeMode: kind === 'codex' ? 'codex-default' : 'provider-default',
              autoAcceptPermissions: false,
            });
            // Claude SDK is lazy; status starts its control protocol without issuing a model request.
            if (kind === 'claude') await (adapter as ClaudeAdapter).mcpStatus(threadId);
            if (kind === 'opencode')
              await (adapter as OpenCodeAdapter).mcpConnect({
                threadId,
                name: aliasCollision ? 'hearth_managed_docs_2' : 'hearth_managed_docs',
              });
            await until(() => proxyCalls > 0);
            if (aliasCollision && kind !== 'codex') await until(() => aliasCalls > 0);
            expect(originalCalls).toBe(0);
            if (kind === 'claude')
              expect(JSON.parse(await readFile(path, 'utf8')).mcpServers.docs).toEqual(
                originalEntry,
              );
            else expect(await readFile(path, 'utf8')).toBe(text);
            if (kind === 'opencode') {
              const other = ThreadIdSchema.parse(randomUUID());
              await adapter.startSession({
                threadId: other,
                providerInstanceId: config.instanceId,
                cwd: root,
                runtimeMode: 'provider-default',
                autoAcceptPermissions: false,
              });
              expect((adapter as any).managedOwners.size).toBe(1);
              await adapter.stopSession(other);
            }
            await adapter.stopSession(threadId);
            if (kind === 'opencode') {
              const parallel = [
                ThreadIdSchema.parse(randomUUID()),
                ThreadIdSchema.parse(randomUUID()),
              ];
              await Promise.all(
                parallel.map((threadId) =>
                  adapter.startSession({
                    threadId,
                    providerInstanceId: config.instanceId,
                    cwd: root,
                    runtimeMode: 'provider-default',
                    autoAcceptPermissions: false,
                  }),
                ),
              );
              expect((adapter as any).managedOwners.size).toBe(1);
              expect((service as any).proxy.bindings.size).toBe(1);
              await Promise.all(parallel.map((threadId) => adapter.stopSession(threadId)));
            }
            await service.toggle(config.instanceId, 'docs', false);
            const afterCalls = proxyCalls;
            const disabled = ThreadIdSchema.parse(randomUUID());
            await adapter.startSession({
              threadId: disabled,
              providerInstanceId: config.instanceId,
              cwd: root,
              runtimeMode: kind === 'codex' ? 'codex-default' : 'provider-default',
              autoAcceptPermissions: false,
            });
            if (kind === 'claude') await (adapter as ClaudeAdapter).mcpStatus(disabled);
            await Bun.sleep(100);
            expect(originalCalls).toBe(0);
            expect(proxyCalls).toBe(afterCalls);
            await adapter.stopSession(disabled);
            if (kind === 'opencode') expect((adapter as any).managedOwners.size).toBe(0);
            await service.close();
            const native =
              kind === 'codex'
                ? new CodexAdapter(config)
                : kind === 'claude'
                  ? new ClaudeAdapter(config)
                  : new OpenCodeAdapter(config);
            try {
              const nativeThread = ThreadIdSchema.parse(randomUUID());
              await native.startSession({
                threadId: nativeThread,
                providerInstanceId: config.instanceId,
                cwd: root,
                runtimeMode: kind === 'codex' ? 'codex-default' : 'provider-default',
                autoAcceptPermissions: false,
              });
              if (kind === 'claude') await (native as ClaudeAdapter).mcpStatus(nativeThread);
              if (kind === 'opencode')
                await (native as OpenCodeAdapter).mcpConnect({
                  threadId: nativeThread,
                  name: 'docs',
                });
              if (nativeExists) {
                await until(() => originalCalls > 0);
                expect(originalCalls).toBeGreaterThan(0);
              } else expect(originalCalls).toBe(0);
            } finally {
              await native.dispose();
            }
          } finally {
            await adapter.dispose();
            await service.close();
            original.stop(true);
            upstream.stop(true);
            unrelated.stop(true);
            await rm(root, { recursive: true, force: true });
            delete process.env[environmentName];
            delete process.env[credentialName];
          }
        },
        30000,
      );
