import { expect, test } from 'bun:test';
import { randomUUID } from 'node:crypto';
import { RuntimeRequestSchema, RuntimeInstanceIdSchema } from '@hearth/contracts';
import { RemoteWorkspaces } from './remote-workspaces.ts';
import type { RemoteRpcClient } from './remote-rpc-client.ts';

function harness(capabilities: string[], offline = false) {
  const host = { kind: 'ssh', connectionProfileId: 'ssh-test' };
  const workspace = { id: 'workspace', projectId: 'project', bindingId: 'binding' };
  const binding = { id: 'binding', projectId: 'project', remoteProjectId: 'remote-project', host };
  const calls: Array<{ method: string; params: unknown }> = [];
  const router = new RemoteWorkspaces(
    {
      getWorkspace: () => workspace,
      getProjectHostBinding: () => binding,
      getLocalProjectBinding: () => undefined,
      getScript: () => ({
        id: '12345678-1234-4234-8234-123456789012',
        projectId: 'project',
        name: 'test',
        command: 'bun run test',
        workingDirectory: 'packages/app',
        createdAt: '2026-10-20T00:00:00.000Z',
        updatedAt: '2026-10-20T00:00:00.000Z',
      }),
    } as never,
    { publish() {} } as never,
    {} as never,
    {} as never,
    {} as never,
    RuntimeInstanceIdSchema.parse('runtime'),
  );
  const relay = {
    hello: { capabilities },
    buildCompatible: true,
    isClosed: false,
    request: async (method: string, params: unknown) => {
      calls.push({ method, params });
      if (offline) throw Object.assign(new Error('offline'), { code: 'SSH_CONNECTION_LOST' });
      return { candidates: [], diagnostics: [], truncated: false };
    },
  } as unknown as RemoteRpcClient;
  (router as unknown as { relays: Map<string, Promise<RemoteRpcClient>> }).relays.set(
    'ssh-test',
    Promise.resolve(relay),
  );
  const route = (method: string, params: unknown) =>
    router.route(RuntimeRequestSchema.parse({ kind: 'request', id: randomUUID(), method, params }));
  return { route, calls };
}

test('discovery follows the Workspace SSH owner and never falls back to local scanning', async () => {
  const { route, calls } = harness(['script-discovery']);
  expect(await route('script.discover', { workspaceId: 'workspace' })).toMatchObject({
    handled: true,
    result: { candidates: [] },
  });
  expect(calls).toEqual([{ method: 'script.discover', params: { workspaceId: 'workspace' } }]);
  const offline = harness(['script-discovery'], true);
  await expect(offline.route('script.discover', { workspaceId: 'workspace' })).rejects.toThrow(
    'offline',
  );
});

test('old relays reject discovery and subdirectory execution with an upgrade message', async () => {
  const { route, calls } = harness([]);
  await expect(route('script.discover', { workspaceId: 'workspace' })).rejects.toMatchObject({
    code: 'REMOTE_RELAY_UPGRADE_REQUIRED',
  });
  await expect(
    route('script.run', {
      workspaceId: 'workspace',
      scriptId: '12345678-1234-4234-8234-123456789012',
      targetGroupId: 'main',
    }),
  ).rejects.toMatchObject({ code: 'REMOTE_RELAY_UPGRADE_REQUIRED' });
  expect(calls).toHaveLength(0);
});

test('remote launch transfers relative command directories while rewriting only Project identity', async () => {
  const { route, calls } = harness(['script-discovery']);
  await route('script.run', {
    workspaceId: 'workspace',
    scriptId: '12345678-1234-4234-8234-123456789012',
    targetGroupId: 'main',
  });
  expect(calls[0]?.params).toMatchObject({
    definition: { projectId: 'remote-project', workingDirectory: 'packages/app' },
  });
});
