import { afterEach, expect, test } from 'bun:test';
import { mkdtemp, mkdir, readFile, writeFile, rm } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { ProviderInstanceConfigSchema, type ProviderInstanceId } from '@hearth/contracts';
import { McpService } from './mcp-service.ts';
import {
  mcpFingerprint,
  mergeMcpEntry,
  portableMcp,
  type McpAssociation,
  type McpAssociationStore,
} from './mcp-edit.ts';

const roots: string[] = [];
const services: McpService[] = [];
afterEach(async () => {
  await Promise.all(services.splice(0).map((service) => service.close()));
  await Promise.all(roots.splice(0).map((root) => rm(root, { recursive: true, force: true })));
});
async function fixture() {
  const root = await mkdtemp(join(tmpdir(), 'hearth-mcp-edit-'));
  roots.push(root);
  const providers = ['one', 'two'].map((id) =>
    ProviderInstanceConfigSchema.parse({
      instanceId: id,
      displayName: id,
      kind: 'pi',
      enabled: true,
      binaryPath: 'unused',
      agentDir: join(root, id),
    }),
  );
  for (const p of providers) await mkdir(p.agentDir!, { recursive: true });
  const associations = new Map<string, McpAssociation>();
  const operations = new Map<string, string>();
  const unavailable = new Set<string>();
  const key = (id: string, target: string, name: string) => JSON.stringify([id, target, name]);
  const store: McpAssociationStore = {
    get: (id, target, name) => associations.get(key(id, target, name))?.groupId,
    save: (id, target, name, groupId) =>
      associations.set(key(id, target, name), { providerId: id, target, name, groupId }),
    list: () => [...associations.values()].map((a) => ({ ...a })),
    fingerprint: (id, target, name, fingerprint) => {
      const a = associations.get(key(id, target, name));
      if (a) a.fingerprint = fingerprint;
    },
    remove: (id, target, name) => {
      associations.delete(key(id, target, name));
    },
    operations: () => [...operations.values()],
    saveOperation: (id, value) => {
      operations.set(id, value);
    },
    removeOperation: (id) => {
      operations.delete(id);
    },
  };
  const open = () => {
    const service = new McpService(
      (id) => providers.find((p) => p.instanceId === id),
      undefined,
      store,
      join(root, 'cwd'),
      (id) => !unavailable.has(id),
    );
    services.push(service);
    return service;
  };
  const groupId = '11111111-1111-4111-8111-111111111111';
  const config = {
    type: 'http' as const,
    url: 'https://example.com/mcp',
    headers: { Authorization: 'Bearer secret' },
  };
  let service = open();
  for (const p of providers)
    await service.add({ providerInstanceId: p.instanceId, name: 'docs', groupId, config });
  const native = async (id: string) =>
    JSON.parse(await readFile(join(root, id, 'mcp.json'), 'utf8'));
  const change = async (id: string, patch: object) => {
    const data = await native(id);
    data.mcpServers.docs = { ...data.mcpServers.docs, ...patch };
    await writeFile(join(root, id, 'mcp.json'), JSON.stringify(data));
  };
  return {
    root,
    providers,
    store,
    associations,
    operations,
    unavailable,
    open,
    service,
    groupId,
    native,
    change,
    config,
  };
}
test('group editor resolves all members, preserves enablement, and detaches external connection edits', async () => {
  const f = await fixture();
  await f.service.setEnabled({
    providerInstanceId: f.providers[1]!.instanceId,
    name: 'docs',
    enabled: false,
  });
  expect((await f.service.list(f.providers[1]!.instanceId)).servers[0]?.groupId).toBe(f.groupId);
  const edit = await f.service.editRead({
    providerInstanceId: f.providers[0]!.instanceId,
    name: 'docs',
  });
  expect(edit.members).toHaveLength(2);
  const result = await f.service.editUpdate({
    editId: edit.editId,
    config: { ...f.config, url: 'https://example.com/new' },
  });
  expect(result.complete).toBe(true);
  expect((await f.native('one')).mcpServers.docs.url).toBe('https://example.com/new');
  expect((await f.native('two')).mcpServers.docs.enabled).toBe(false);
  expect(f.operations.size).toBe(0);
  await f.change('two', { url: 'https://external.example/mcp' });
  expect((await f.service.list(f.providers[1]!.instanceId)).servers[0]?.groupId).toBeUndefined();
  expect((await f.service.list(f.providers[0]!.instanceId)).servers[0]?.groupId).toBe(f.groupId);
  const independent = await f.service.editRead({
    providerInstanceId: f.providers[1]!.instanceId,
    name: 'docs',
  });
  expect(independent.members).toHaveLength(1);
});
test('partial fan-out survives restart, keeps credentials out of durable state, and retries only failed targets', async () => {
  const f = await fixture();
  const edit = await f.service.editRead({
    providerInstanceId: f.providers[0]!.instanceId,
    name: 'docs',
  });
  f.unavailable.add('two');
  const result = await f.service.editUpdate({
    editId: edit.editId,
    config: {
      type: 'http',
      url: 'https://example.com/new?token=private',
      headers: { Authorization: 'Bearer new-secret' },
    },
  });
  expect(result.complete).toBe(false);
  expect(result.members.map((m) => m.status)).toEqual(['saved', 'failed']);
  const state = [...f.operations.values()].join('');
  expect(state).not.toContain('new-secret');
  expect(state).not.toContain('private');
  expect((await f.service.list(f.providers[0]!.instanceId)).servers[0]?.syncPending).toBe(true);
  const before = await readFile(join(f.root, 'one', 'mcp.json'), 'utf8');
  f.service.editRelease({ editId: edit.editId });
  expect(f.operations.size).toBe(1);
  await f.service.close();
  const reopened = f.open();
  f.unavailable.clear();
  const read = await reopened.editRead({
    providerInstanceId: f.providers[1]!.instanceId,
    name: 'docs',
  });
  expect(read.operationId).toBe(result.operationId);
  expect(read.config).toMatchObject({ url: 'https://example.com/new?token=private' });
  const retry = await reopened.editRetry(result.operationId);
  expect(retry.complete).toBe(true);
  expect(retry.inventories.map((i) => i.providerInstanceId)).toEqual([f.providers[1]!.instanceId]);
  expect(await readFile(join(f.root, 'one', 'mcp.json'), 'utf8')).toBe(before);
  expect(f.operations.size).toBe(0);
  await expect(reopened.editUpdate({ editId: read.editId, config: f.config })).rejects.toThrow(
    'MCP_EDIT_EXPIRED',
  );
});
test('rejects stale editing and preserves native extension fields and sibling servers', async () => {
  const f = await fixture();
  await f.change('one', { oauth: { provider: 'keep' }, timeout: 120 });
  const edit = await f.service.editRead({
    providerInstanceId: f.providers[0]!.instanceId,
    name: 'docs',
  });
  expect(edit.groupId).toBeUndefined();
  const result = await f.service.editUpdate({
    editId: edit.editId,
    config: { ...f.config, url: 'https://example.com/changed' },
  });
  expect(result.complete).toBe(true);
  expect((await f.native('one')).mcpServers.docs.oauth.provider).toBe('keep');
  expect((await f.native('one')).mcpServers.docs.timeout).toBe(120);
  const stale = await f.service.editRead({
    providerInstanceId: f.providers[0]!.instanceId,
    name: 'docs',
  });
  await f.change('one', { url: 'https://external.example' });
  const rejected = await f.service.editUpdate({ editId: stale.editId, config: f.config });
  expect(rejected.complete).toBe(false);
  expect(rejected.members[0]?.error).toBe('MCP_EDIT_CONFLICT');
  expect((await f.native('one')).mcpServers.docs.url).toBe('https://external.example');
});
test('legacy associations are verified, differing legacy connections split, and unknown transports stay read-only', async () => {
  const f = await fixture();
  for (const a of f.associations.values()) delete a.fingerprint;
  expect((await f.service.list(f.providers[0]!.instanceId)).servers[0]?.groupId).toBe(f.groupId);
  expect([...f.associations.values()].every((a) => !!a.fingerprint)).toBe(true);
  for (const a of f.associations.values()) delete a.fingerprint;
  await f.change('two', { url: 'https://different.example' });
  await f.service.list(f.providers[0]!.instanceId);
  expect(f.associations.size).toBe(0);
  await f.change('one', { type: 'sse' });
  const edit = await f.service.editRead({
    providerInstanceId: f.providers[0]!.instanceId,
    name: 'docs',
  });
  expect(edit.config).toBeUndefined();
  expect(edit.readOnlyDetails).not.toContain('secret');
});
test('connection fingerprint ignores enablement and object key order but tracks secrets', () => {
  expect(mcpFingerprint({ type: 'stdio', command: 'node', args: [], env: {} })).toBe(
    mcpFingerprint({ type: 'local', command: ['node'], environment: {} }),
  );
  expect(mcpFingerprint({ url: 'x', http_headers: { 'X-Key': 'secret' } })).toBe(
    mcpFingerprint({ type: 'http', url: 'x', headers: { 'x-key': 'secret' } }),
  );
  expect(mcpFingerprint({ url: 'x', enabled: false, headers: { A: 'a', B: 'b' } })).toBe(
    mcpFingerprint({ headers: { B: 'b', A: 'a' }, url: 'x', enabled: true }),
  );
  expect(mcpFingerprint({ headers: { Authorization: 'first' } })).not.toBe(
    mcpFingerprint({ headers: { Authorization: 'second' } }),
  );
});

test('unverified legacy member may resume only if its recovered configuration matches the old group baseline', async () => {
  const f = await fixture();
  for (const a of f.associations.values()) delete a.fingerprint;
  f.unavailable.add('two');
  const edit = await f.service.editRead({
    providerInstanceId: f.providers[0]!.instanceId,
    name: 'docs',
  });
  expect(edit.members[1]?.revision).toBeUndefined();
  const changed = await f.service.editUpdate({
    editId: edit.editId,
    config: { ...f.config, url: 'https://example.com/new' },
  });
  f.unavailable.clear();
  const result = await f.service.editRetry(changed.operationId);
  expect(result.complete).toBe(true);
  expect((await f.native('two')).mcpServers.docs.url).toBe('https://example.com/new');
});

test('recovers a native write whose fingerprint persistence failed without writing it twice', async () => {
  const f = await fixture();
  const original = f.store.fingerprint!;
  let fail = true;
  f.store.fingerprint = (...args) => {
    if (fail) {
      fail = false;
      throw new Error('disk temporarily unavailable');
    }
    original(...args);
  };
  const edit = await f.service.editRead({
    providerInstanceId: f.providers[0]!.instanceId,
    name: 'docs',
  });
  const result = await f.service.editUpdate({
    editId: edit.editId,
    config: { ...f.config, url: 'https://example.com/recovered' },
  });
  expect(result.complete).toBe(false);
  const before = await readFile(join(f.root, 'one', 'mcp.json'), 'utf8');
  f.service.editRelease({ editId: edit.editId });
  expect(f.operations.size).toBe(1);
  await f.service.close();
  const reopened = f.open();
  const retry = await reopened.editRetry(result.operationId);
  expect(retry.complete).toBe(true);
  expect(retry.inventories).toHaveLength(0);
  expect(await readFile(join(f.root, 'one', 'mcp.json'), 'utf8')).toBe(before);
});
test('external changes during partial synchronization detach the failed member and retire the batch', async () => {
  const f = await fixture();
  const edit = await f.service.editRead({
    providerInstanceId: f.providers[0]!.instanceId,
    name: 'docs',
  });
  f.unavailable.add('two');
  const result = await f.service.editUpdate({
    editId: edit.editId,
    config: { ...f.config, url: 'https://example.com/new' },
  });
  f.unavailable.clear();
  await f.change('two', { url: 'https://external.example' });
  const retry = await f.service.editRetry(result.operationId);
  expect(retry.members[1]?.error).toBe('MCP_EDIT_CONFLICT');
  expect(retry.pending).toBe(false);
  expect(f.operations.size).toBe(0);
  expect((await f.service.list(f.providers[1]!.instanceId)).servers[0]?.groupId).toBeUndefined();
});

test('editing cannot change server transport and leaves native configurations untouched', async () => {
  const f = await fixture();
  const edit = await f.service.editRead({
    providerInstanceId: f.providers[0]!.instanceId,
    name: 'docs',
  });
  await expect(
    f.service.editUpdate({
      editId: edit.editId,
      config: { type: 'stdio', command: 'node', args: [] },
    }),
  ).rejects.toThrow('MCP_TRANSPORT_IMMUTABLE');
  expect((await f.native('one')).mcpServers.docs.url).toBe(f.config.url);
  expect((await f.native('two')).mcpServers.docs.url).toBe(f.config.url);
  expect(f.operations.size).toBe(0);
});

test('shared uninstall preserves sibling settings, retries only failures, and clears association records', async () => {
  const f = await fixture();
  await f.change('one', { enabled: false });
  const data = await f.native('one');
  data.other = 'keep';
  data.mcpServers.sibling = { command: 'python', args: [] };
  await writeFile(join(f.root, 'one', 'mcp.json'), JSON.stringify(data));
  const edit = await f.service.editRead({
    providerInstanceId: f.providers[0]!.instanceId,
    name: 'docs',
  });
  f.unavailable.add('two');
  const partial = await f.service.remove({ editId: edit.editId });
  expect(partial.complete).toBe(false);
  expect((await f.native('one')).mcpServers.docs).toBeUndefined();
  expect((await f.native('one')).other).toBe('keep');
  expect((await f.native('one')).mcpServers.sibling.command).toBe('python');
  expect(f.associations.size).toBe(1);
  // A server recreated after a successful removal must not be deleted by the retry.
  const recreated = await f.native('one');
  recreated.mcpServers.docs = { url: 'https://example.com/recreated' };
  await writeFile(join(f.root, 'one', 'mcp.json'), JSON.stringify(recreated));
  f.unavailable.delete('two');
  expect((await f.service.remove({ editId: edit.editId })).complete).toBe(true);
  expect((await f.native('one')).mcpServers.docs.url).toBe('https://example.com/recreated');
  expect((await f.native('two')).mcpServers.docs).toBeUndefined();
  expect(f.associations.size).toBe(0);
});
test('uninstall rejects external changes after opening the editor', async () => {
  const f = await fixture();
  const edit = await f.service.editRead({
    providerInstanceId: f.providers[0]!.instanceId,
    name: 'docs',
  });
  await f.change('one', { url: 'https://example.com/external' });
  const result = await f.service.remove({ editId: edit.editId });
  expect(result.members[0]?.error).toBe('MCP_EDIT_CONFLICT');
  expect((await f.native('one')).mcpServers.docs.url).toBe('https://example.com/external');
});

test('all provider HTTP adapters round-trip common references and preserve unrelated native fields', () => {
  const config = {
    type: 'http' as const,
    url: 'https://example.com',
    bearerTokenEnvVar: 'TOKEN',
    envHeaders: { 'X-Key': 'KEY' },
    headers: { 'X-Tenant': 'tenant' },
  };
  const fingerprints = new Set<string>();
  for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const) {
    const native = mergeMcpEntry({ url: config.url, enabled: false }, config, kind);
    expect(native.enabled).toBe(false);
    expect(portableMcp(native, kind)).toEqual(config);
    fingerprints.add(mcpFingerprint(native));
  }
  expect(fingerprints.size).toBe(1);
});

test('native editor releases canceled, saved and removed snapshots without changing canceled config', async () => {
  const f = await fixture();
  const target = { providerInstanceId: f.providers[0]!.instanceId, name: 'docs' };
  const canceled = await f.service.editRead(target);
  const before = await f.native('one');
  expect(f.service.editRelease({ editId: canceled.editId })).toEqual({ released: true });
  expect(f.service.editRelease({ editId: canceled.editId })).toEqual({ released: true });
  await expect(f.service.editUpdate({ editId: canceled.editId, config: f.config })).rejects.toThrow(
    'MCP_EDIT_EXPIRED',
  );
  expect(await f.native('one')).toEqual(before);
  const edit = await f.service.editRead(target);
  expect((await f.service.editUpdate({ editId: edit.editId, config: f.config })).complete).toBe(
    true,
  );
  await expect(f.service.remove({ editId: edit.editId })).rejects.toThrow('MCP_EDIT_EXPIRED');
  const remove = await f.service.editRead(target);
  expect((await f.service.remove({ editId: remove.editId })).complete).toBe(true);
  await expect(f.service.remove({ editId: remove.editId })).rejects.toThrow('MCP_EDIT_EXPIRED');
});
