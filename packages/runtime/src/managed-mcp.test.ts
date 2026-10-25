import { test, expect } from 'bun:test';
import { randomUUID, createCipheriv, createDecipheriv, randomBytes } from 'node:crypto';
import { ProviderInstanceConfigSchema } from '@hearth/contracts';
import {
  managedMcpAlias,
  allocateSessionMcpAliases,
  ManagedMcp,
  type ManagedMcpStore,
  type McpSecretVault,
} from './managed-mcp.ts';

const provider = ProviderInstanceConfigSchema.parse({
  instanceId: 'pi',
  kind: 'pi',
  binaryPath: 'pi',
  displayName: 'Pi',
  enabled: true,
});
function setup() {
  const rows = new Map<string, string>();
  const events: string[] = [];
  const opened: string[] = [];
  const key = randomBytes(32);
  const store: ManagedMcpStore = {
    listManagedMcp: () => [...rows].map(([id, encrypted]) => ({ id, encrypted })),
    saveManagedMcp: (id, encrypted) => {
      rows.set(id, encrypted);
    },
    removeManagedMcp: (id) => {
      rows.delete(id);
    },
  };
  const vault: McpSecretVault = {
    encrypt: async (value) => {
      const iv = randomBytes(12);
      const cipher = createCipheriv('aes-256-gcm', key, iv);
      const data = Buffer.concat([cipher.update(value), cipher.final()]);
      return Buffer.concat([iv, cipher.getAuthTag(), data]).toString('base64');
    },
    decrypt: async (value) => {
      const bytes = Buffer.from(value, 'base64');
      const cipher = createDecipheriv('aes-256-gcm', key, bytes.subarray(0, 12));
      cipher.setAuthTag(bytes.subarray(12, 28));
      return Buffer.concat([cipher.update(bytes.subarray(28)), cipher.final()]).toString();
    },
    openAuthorization: async (url) => {
      opened.push(url);
    },
  };
  const service = new ManagedMcp(
    store,
    (id) => (id === provider.instanceId ? provider : undefined),
    (_id, state) => events.push(state),
  );
  service.setVault(vault);
  return { service, store, vault, rows, events, opened };
}
async function until(condition: () => boolean) {
  const end = Date.now() + 10_000;
  while (!condition()) {
    if (Date.now() > end) throw new Error('timeout');
    await Bun.sleep(10);
  }
}

test('managed config encrypts secrets, edits atomically, rejects stale snapshots, restores and never writes native files', async () => {
  const { service, store, vault, rows } = setup();
  const id = randomUUID();
  try {
    await service.add({
      providerInstanceId: provider.instanceId,
      name: 'docs',
      groupId: id,
      config: {
        type: 'http',
        url: 'https://example.com/mcp',
        headers: { Authorization: 'Bearer secret' },
      },
    });
    expect([...rows.values()].join()).not.toContain('secret');
    expect([...rows.values()].join()).not.toContain('example.com');
    const record = await service.get(id);
    const edit = await service.read(record);
    const stale = await service.read(record);
    const canceled = await service.read(record);
    service.releaseEdit(canceled.editId);
    service.releaseEdit(canceled.editId);
    expect(service.ownsEdit(canceled.editId)).toBe(false);
    expect((await service.get(id)).config.url).toBe('https://example.com/mcp');
    await service.update(edit.editId, { type: 'http', url: 'https://example.com/new' });
    expect(service.ownsEdit(edit.editId)).toBe(false);
    await expect(
      service.update(stale.editId, { type: 'http', url: 'https://example.com/stale' }),
    ).rejects.toThrow('MCP_EDIT_CONFLICT');
    const restored = new ManagedMcp(
      store,
      () => provider,
      () => undefined,
    );
    restored.setVault(vault);
    expect((await restored.inventory(provider.instanceId)).servers[0]?.endpoint).toBe(
      'https://example.com/new',
    );
    const snapshot = await restored.read(await restored.get(id));
    await restored.remove(snapshot.editId);
    expect(restored.ownsEdit(snapshot.editId)).toBe(false);
    expect(rows.size).toBe(0);
    await restored.close();
  } finally {
    await service.close();
  }
});

test('proxy preserves streaming and opaque MCP bodies, isolates sessions and never retries a failed tool request', async () => {
  const { service } = setup();
  let calls = 0;
  const sessions = new Set<string>();
  const upstream = Bun.serve({
    port: 0,
    fetch: async (request) => {
      expect(request.headers.get('authorization')).toBe('Bearer upstream-only');
      if (request.method === 'DELETE') return new Response(null, { status: 204 });
      const rpc = (await request.json()) as { id: number; method: string };
      if (rpc.method === 'initialize') {
        const id = randomUUID();
        sessions.add(id);
        return Response.json(
          {
            jsonrpc: '2.0',
            id: rpc.id,
            result: {
              protocolVersion: '2025-03-26',
              capabilities: { tools: {}, resources: { subscribe: true }, prompts: {} },
              serverInfo: { name: 'test', version: '1' },
            },
          },
          { headers: { 'mcp-session-id': id } },
        );
      }
      expect(sessions.has(request.headers.get('mcp-session-id')!)).toBe(true);
      calls++;
      if (rpc.method === 'tools/call') return new Response('no', { status: 503 });
      return new Response(
        'event: message\ndata: {"jsonrpc":"2.0","method":"notifications/resources/updated","params":{"uri":"test://a"}}\n\n',
        { headers: { 'content-type': 'text/event-stream' } },
      );
    },
  });
  try {
    const id = randomUUID();
    await service.add({
      providerInstanceId: provider.instanceId,
      name: 'docs',
      groupId: id,
      config: {
        type: 'http',
        url: upstream.url.href,
        headers: { Authorization: 'Bearer upstream-only' },
      },
    });
    const [a] = await service.prepare(provider, 'chat-a');
    const [b] = await service.prepare(provider, 'chat-b');
    expect(a!.alias).toBe('hearth_managed_docs');
    expect(b!.alias).toBe(a!.alias);
    expect(a!.url).not.toBe(b!.url);
    expect((await fetch(a!.url, { method: 'POST', body: '{}' })).status).toBe(403);
    expect(
      (await fetch(a!.url, { headers: { ...a!.headers, Origin: 'https://evil.example' } })).status,
    ).toBe(403);
    const init = await fetch(a!.url, {
      method: 'POST',
      headers: { ...a!.headers, 'Content-Type': 'application/json' },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'initialize' }),
    });
    const sid = init.headers.get('mcp-session-id')!;
    expect((await init.json()).result.capabilities.resources.subscribe).toBe(true);
    expect(
      (
        await fetch(b!.url, {
          method: 'POST',
          headers: { ...b!.headers, 'mcp-session-id': sid },
          body: '{}',
        })
      ).status,
    ).toBe(404);
    const stream = await fetch(a!.url, {
      method: 'POST',
      headers: { ...a!.headers, 'mcp-session-id': sid },
      body: JSON.stringify({ id: 2, method: 'resources/subscribe' }),
    });
    expect(await stream.text()).toContain('notifications/resources/updated');
    const failed = await fetch(a!.url, {
      method: 'POST',
      headers: { ...a!.headers, 'mcp-session-id': sid },
      body: JSON.stringify({ id: 3, method: 'tools/call' }),
    });
    expect(failed.status).toBe(503);
    expect(calls).toBe(2);
    service.release('chat-a');
    expect((await fetch(a!.url, { headers: a!.headers })).status).toBe(403);
  } finally {
    await service.close();
    upstream.stop(true);
  }
}, 15000);

test('official OAuth SDK uses state and PKCE, saves encrypted tokens, rejects forged callbacks and cancels browser login', async () => {
  const { service, opened, rows, events, store, vault } = setup();
  let verifier = '';
  let refreshes = 0;
  let registrations = 0;
  let codeChallenge = '';
  const upstream = Bun.serve({
    port: 0,
    fetch: async (request): Promise<Response> => {
      const url = new URL(request.url);
      const base = upstream.url.href.replace(/\/$/, '');
      if (
        url.pathname === '/mcp' &&
        request.headers.get('authorization') === 'Bearer top-secret-access'
      )
        return Response.json({ jsonrpc: '2.0', id: 1, result: { ok: true } });
      if (url.pathname === '/mcp')
        return new Response(null, {
          status: 401,
          headers: { 'WWW-Authenticate': `Bearer resource_metadata="${base}/resource"` },
        });
      if (url.pathname === '/resource')
        return Response.json({ resource: `${base}/mcp`, authorization_servers: [base] });
      if (url.pathname === '/.well-known/oauth-authorization-server')
        return Response.json({
          issuer: base,
          authorization_endpoint: `${base}/authorize`,
          token_endpoint: `${base}/token`,
          registration_endpoint: `${base}/register`,
          response_types_supported: ['code'],
          grant_types_supported: ['authorization_code', 'refresh_token'],
          code_challenge_methods_supported: ['S256'],
          token_endpoint_auth_methods_supported: ['none'],
        });
      if (url.pathname === '/register') {
        const metadata = await request.json();
        return Response.json({ ...metadata, client_id: `client-${++registrations}` });
      }
      if (url.pathname === '/token') {
        const form = await request.formData();
        if (form.get('grant_type') === 'refresh_token') refreshes++;
        else verifier = String(form.get('code_verifier'));
        return Response.json({
          access_token: 'top-secret-access',
          refresh_token: 'top-secret-refresh',
          token_type: 'Bearer',
          expires_in: 3600,
        });
      }
      return new Response(null, { status: 404 });
    },
  });
  try {
    const id = randomUUID();
    await service.add({
      providerInstanceId: provider.instanceId,
      name: 'oauth',
      groupId: id,
      config: { type: 'http', url: new URL('/mcp', upstream.url).href },
    });
    await service.authorize(id, 'start');
    await until(() => opened.length === 1);
    const authorization = new URL(opened[0]!);
    codeChallenge = authorization.searchParams.get('code_challenge')!;
    expect(codeChallenge.length).toBeGreaterThan(30);
    const callback = new URL(authorization.searchParams.get('redirect_uri')!);
    callback.searchParams.set('code', 'code-test');
    callback.searchParams.set('state', 'wrong');
    expect((await fetch(callback)).status).toBe(400);
    callback.searchParams.set('state', authorization.searchParams.get('state')!);
    expect((await fetch(callback)).status).toBe(200);
    expect(verifier.length).toBeGreaterThan(30);
    expect(events).toContain('authorized');
    expect([...rows.values()].join()).not.toContain('top-secret');
    expect(refreshes).toBe(0);
    const record = await service.get(id);
    await service.saveOAuth(record, { ...record.oauth, expiresAt: Date.now() - 1 });
    const [first] = await service.prepare(provider, 'refresh-a');
    const [second] = await service.prepare(provider, 'refresh-b');
    const responses = await Promise.all(
      [first!, second!].map((binding) =>
        fetch(binding.url, { method: 'POST', headers: binding.headers, body: '{}' }),
      ),
    );
    expect(responses.map((response) => response.status)).toEqual([200, 200]);
    expect(refreshes).toBe(1);
    const restored = new ManagedMcp(
      store,
      () => provider,
      () => undefined,
    );
    restored.setVault(vault);
    try {
      await restored.authorize(id, 'start');
      await until(() => opened.length === 2);
      expect(new URL(opened[1]!).searchParams.get('client_id')).toBe('client-2');
      await restored.authorize(id, 'cancel');
      expect((await restored.get(id)).oauth?.client?.client_id).toBe('client-1');
      expect((await restored.get(id)).oauth?.tokens?.access_token).toBe('top-secret-access');
    } finally {
      await restored.close();
    }
    const beforeRevocation = await service.read(await service.get(id));
    await service.authorize(id, 'revoke');
    expect((await service.get(id)).oauth).toBeUndefined();
    expect((await service.get(id)).revision).toBe(beforeRevocation.members[0]!.revision!);
    await expect(
      service.saveOAuth(record, { ...record.oauth, expiresAt: Date.now() + 100_000 }),
    ).rejects.toThrow('MCP_EDIT_CONFLICT');
    await service.authorize(id, 'start');
    await until(() => opened.length === 3);
    await service.authorize(id, 'cancel');
    const canceled = new URL(new URL(opened[2]!).searchParams.get('redirect_uri')!);
    canceled.searchParams.set('code', 'late');
    canceled.searchParams.set('state', new URL(opened[2]!).searchParams.get('state')!);
    expect((await fetch(canceled)).status).toBe(400);
  } finally {
    await service.close();
    upstream.stop(true);
  }
}, 15000);

test('service projects managed edits without rereading CLI config and restores retained native entries on uninstall', async () => {
  const { mkdtemp, writeFile, readFile, rm } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const { McpService } = await import('./mcp-service.ts');
  const root = await mkdtemp(join(tmpdir(), 'hearth-managed-inventory-'));
  const config = ProviderInstanceConfigSchema.parse({ ...provider, agentDir: root });
  const { store, vault } = setup();
  let resourceChanges = 0;
  const service = new McpService(
    () => config,
    undefined,
    undefined,
    undefined,
    undefined,
    store,
    undefined,
    () => {
      resourceChanges++;
    },
  );
  service.setSecretVault(vault);
  const native = JSON.stringify({
    mcpServers: {
      docs: { type: 'http', url: 'https://example.com/native', enabled: false },
      sibling: { type: 'http', url: 'https://example.com/sibling' },
    },
  });
  const path = join(root, 'mcp.json');
  await writeFile(path, native);
  try {
    await service.list(config.instanceId);
    const adopted = await service.adopt({ providerInstanceId: config.instanceId, name: 'docs' });
    expect(adopted.managedId).toBeDefined();
    expect(resourceChanges).toBe(1);
    expect([...(service as any).editor.snapshots.entries()]).toHaveLength(0);
    expect(
      (await service.list(config.instanceId)).servers.find((s) => s.name === 'docs')?.enabled,
    ).toBe(false);
    const edited = await service.editUpdate({
      editId: adopted.editId,
      config: { type: 'http', url: 'https://example.com/new' },
    });
    expect(edited.inventories[0]!.servers.map((s) => s.name).sort()).toEqual(['docs', 'sibling']);
    expect(resourceChanges).toBe(2);
    await service.setEnabled({
      providerInstanceId: config.instanceId,
      name: 'docs',
      enabled: true,
    });
    expect(resourceChanges).toBe(3);
    expect(await readFile(path, 'utf8')).toBe(native);
    const snapshot = await service.editRead({
      providerInstanceId: config.instanceId,
      name: 'docs',
    });
    const removed = await service.remove({ editId: snapshot.editId });
    expect(resourceChanges).toBe(4);
    await service.list(config.instanceId);
    expect(resourceChanges).toBe(4);
    expect(removed.inventories[0]!.servers.find((s) => s.name === 'docs')?.endpoint).toBe(
      'https://example.com/native',
    );
    expect(await readFile(path, 'utf8')).toBe(native);
  } finally {
    await service.close();
    await rm(root, { recursive: true, force: true });
  }
});

test('proxy bounds concurrency and queues without replaying calls, and released routes cannot be reused', async () => {
  const { service } = setup();
  let active = 0;
  let maximum = 0;
  let calls = 0;
  const upstream = Bun.serve({
    port: 0,
    fetch: async () => {
      calls++;
      active++;
      maximum = Math.max(maximum, active);
      await Bun.sleep(20);
      active--;
      return Response.json({ ok: true });
    },
  });
  try {
    await service.add({
      providerInstanceId: provider.instanceId,
      name: 'bounded',
      config: { type: 'http', url: upstream.url.href },
    });
    const bindings = (
      await Promise.all(
        Array.from({ length: 8 }, (_, i) => service.prepare(provider, `queue-${i}`)),
      )
    ).flat();
    const responses = await Promise.all(
      bindings.map((binding) =>
        fetch(binding.url, { method: 'POST', headers: binding.headers, body: '{}' }),
      ),
    );
    expect(responses.map((r) => r.status)).toEqual(Array(8).fill(200));
    expect(maximum).toBeLessThanOrEqual(4);
    expect(calls).toBe(8);
    for (let i = 0; i < 8; i++) service.release(`queue-${i}`);
    expect((await fetch(bindings[0]!.url, { headers: bindings[0]!.headers })).status).toBe(403);
  } finally {
    await service.close();
    upstream.stop(true);
  }
});

test('startup gate delays the listener until after paint and shutdown cancels a pending start', async () => {
  const { service } = setup();
  let release!: () => void;
  service.setStartupGate(
    new Promise<void>((resolve) => {
      release = resolve;
    }),
  );
  await service.add({
    providerInstanceId: provider.instanceId,
    name: 'lazy',
    config: { type: 'http', url: 'https://example.com/mcp' },
  });
  const preparing = service.prepare(provider, 'before-paint');
  await Bun.sleep(20);
  expect((service as any).proxy).toBeUndefined();
  release();
  expect((await preparing)[0]!.url).toContain('127.0.0.1');
  await service.close();
  const pending = setup().service;
  pending.setStartupGate(new Promise(() => undefined));
  await pending.add({
    providerInstanceId: provider.instanceId,
    name: 'pending',
    config: { type: 'http', url: 'https://example.com/mcp' },
  });
  const outcome = pending.prepare(provider, 'closing').catch((error) => error.code);
  await Bun.sleep(20);
  await pending.close();
  expect(await outcome).toBe('MCP_CLOSED');
});

test('proxy decodes compressed responses with the same message limits and never forwards upstream cookies', async () => {
  const { gzipSync } = await import('node:zlib');
  const { service } = setup();
  const upstream = Bun.serve({
    port: 0,
    fetch: (request) => {
      expect(request.headers.get('Accept-Encoding')).toBe('identity');
      return new Response(gzipSync('{"ok":true}'), {
        headers: {
          'Content-Type': 'application/json',
          'Content-Encoding': 'gzip',
          'Set-Cookie': 'upstream-secret',
        },
      });
    },
  });
  try {
    await service.add({
      providerInstanceId: provider.instanceId,
      name: 'compressed',
      config: { type: 'http', url: upstream.url.href },
    });
    const [binding] = await service.prepare(provider, 'gzip');
    const response = await fetch(binding!.url, {
      method: 'POST',
      headers: binding!.headers,
      body: '{}',
    });
    expect(await response.json()).toEqual({ ok: true });
    expect(response.headers.get('set-cookie')).toBeNull();
  } finally {
    await service.close();
    upstream.stop(true);
  }
});

test('stored credentials are not decrypted before paint and a closing service never retains a late load', async () => {
  const { service, store, vault } = setup();
  await service.add({
    providerInstanceId: provider.instanceId,
    name: 'stored',
    config: { type: 'http', url: 'https://example.com/mcp' },
  });
  const restored = new ManagedMcp(
    store,
    () => provider,
    () => undefined,
  );
  let paint!: () => void;
  let decrypts = 0;
  restored.setStartupGate(
    new Promise((resolve) => {
      paint = resolve;
    }),
  );
  restored.setVault({
    ...vault,
    decrypt: async (value) => {
      decrypts++;
      return vault.decrypt(value);
    },
  });
  const inventory = restored.inventory(provider.instanceId);
  await Bun.sleep(20);
  expect(decrypts).toBe(0);
  paint();
  await inventory;
  expect(decrypts).toBe(1);
  await restored.close();
  const closing = new ManagedMcp(
    store,
    () => provider,
    () => undefined,
  );
  let finish!: () => void;
  closing.setVault({
    ...vault,
    decrypt: async (value) => {
      await new Promise<void>((resolve) => {
        finish = resolve;
      });
      return vault.decrypt(value);
    },
  });
  const late = closing.inventory(provider.instanceId).catch((error) => error.code);
  await until(() => !!finish);
  await closing.close();
  finish();
  expect(await late).toBe('MCP_CLOSED');
  expect((closing as any).records).toBeUndefined();
  await service.close();
});

test('a public HTTP MCP becomes configured after its first successful initialization', async () => {
  const { service, events } = setup();
  const server = Bun.serve({
    port: 0,
    fetch: () =>
      Response.json({
        jsonrpc: '2.0',
        id: 1,
        result: {
          protocolVersion: '2025-03-26',
          capabilities: {},
          serverInfo: { name: 'public', version: '1' },
        },
      }),
  });
  try {
    const id = randomUUID();
    await service.add({
      providerInstanceId: provider.instanceId,
      name: 'public',
      groupId: id,
      config: { type: 'http', url: server.url.href },
    });
    const [binding] = await service.prepare(provider, 'public');
    const response = await fetch(binding!.url, {
      method: 'POST',
      headers: binding!.headers,
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'initialize' }),
    });
    await response.text();
    await until(() => events.includes('configured'));
    expect((await service.get(id)).connectionVerified).toBe(true);
  } finally {
    await service.close();
    server.stop(true);
  }
});

test('manual OAuth setup is exposed only when discovery explicitly lacks dynamic registration', async () => {
  const { service, events, opened } = setup();
  let unavailable = false;
  const upstream = Bun.serve({
    port: 0,
    fetch(request): Response {
      const base = upstream.url.href.replace(/\/$/, '');
      const path = new URL(request.url).pathname;
      if (unavailable) return new Response(null, { status: 503 });
      if (path === '/mcp')
        return new Response(null, {
          status: 401,
          headers: { 'WWW-Authenticate': `Bearer resource_metadata="${base}/resource"` },
        });
      if (path === '/resource')
        return Response.json({ resource: `${base}/mcp`, authorization_servers: [base] });
      if (path === '/.well-known/oauth-authorization-server')
        return Response.json({
          issuer: base,
          authorization_endpoint: `${base}/authorize`,
          token_endpoint: `${base}/token`,
          response_types_supported: ['code'],
          code_challenge_methods_supported: ['S256'],
        });
      return new Response(null, { status: 404 });
    },
  });
  try {
    const id = randomUUID();
    await service.add({
      providerInstanceId: provider.instanceId,
      name: 'manual-client',
      groupId: id,
      config: { type: 'http', url: new URL('/mcp', upstream.url).href },
    });
    await service.authorize(id, 'start');
    await until(() => events.includes('client_required'));
    expect(opened).toHaveLength(0);
    expect((await service.inventory(provider.instanceId)).servers[0]!.authState).toBe(
      'client_required',
    );
    // Wait for cleanup by issuing a serialized cancellation before retrying.
    await service.authorize(id, 'cancel');
    unavailable = true;
    events.length = 0;
    await service.authorize(id, 'start');
    await until(() => events.includes('failed'));
    expect(events).not.toContain('client_required');
    await service.authorize(id, 'cancel');
    unavailable = false;
    const record = await service.get(id);
    const snapshot = await service.read(record);
    await service.update(snapshot.editId, record.config, { clientId: 'registered-client' });
    expect((await service.read(await service.get(id))).oauthClient?.clientId).toBe(
      'registered-client',
    );
    await service.authorize(id, 'start');
    await until(() => opened.length === 1);
    expect(new URL(opened[0]!).searchParams.get('client_id')).toBe('registered-client');
    await service.authorize(id, 'cancel');
    expect(service.state(await service.get(id))).toBe('unauthorized');
  } finally {
    await service.close();
    upstream.stop(true);
  }
});

test('managed MCP aliases use readable names and safely retain imported names', () => {
  expect(managedMcpAlias('supabase')).toBe('hearth_managed_supabase');
  expect(managedMcpAlias('my-server')).toBe('hearth_managed_my-server');
  expect(managedMcpAlias('Supabase')).not.toBe(managedMcpAlias('supabase'));
  expect(managedMcpAlias('docs/team')).not.toBe(managedMcpAlias('docs_team'));
  expect(managedMcpAlias('docs/team')).toMatch(/^hearth_managed_docs_team_[a-f0-9]{8}$/);
  const long = 'a'.repeat(128);
  expect(managedMcpAlias(long).length).toBeLessThanOrEqual(64);
  expect(managedMcpAlias(long)).not.toBe(managedMcpAlias(long + 'b'));
});

test('failed binding batches roll back new routes and preserve reused routes', async () => {
  const { service } = setup();
  try {
    for (let i = 0; i < 10; i++)
      await service.add({
        providerInstanceId: provider.instanceId,
        name: `m${i}`,
        config: { type: 'http', url: 'https://example.com/mcp' },
      });
    const first = await service.prepare(provider, 's0');
    for (let i = 1; i < 12; i++) await service.prepare(provider, `s${i}`);
    await expect(service.prepare(provider, 'failed')).rejects.toThrow('MCP_LIMIT_EXCEEDED');
    expect((service as any).proxy.bindings.size).toBe(120);
    for (let i = 10; i < 19; i++)
      await service.add({
        providerInstanceId: provider.instanceId,
        name: `m${i}`,
        config: { type: 'http', url: 'https://example.com/mcp' },
      });
    await expect(service.prepare(provider, 's0')).rejects.toThrow('MCP_LIMIT_EXCEEDED');
    expect((service as any).proxy.bindings.size).toBe(120);
    expect(
      [...(service as any).proxy.bindings.keys()].some((id) =>
        first[0]!.url.endsWith(id as string),
      ),
    ).toBe(true);
    for (let i = 0; i < 12; i++) service.release(`s${i}`);
    expect((service as any).proxy.bindings.size).toBe(0);
  } finally {
    await service.close();
  }
});

test('native mutations retain managed inventory and export retries preserve existing config', async () => {
  const { mkdtemp, readFile, rm } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const { McpService } = await import('./mcp-service.ts');
  const root = await mkdtemp(join(tmpdir(), 'hearth-native-projection-'));
  const config = ProviderInstanceConfigSchema.parse({ ...provider, agentDir: root });
  const { store, vault } = setup();
  const service = new McpService(() => config, undefined, undefined, undefined, undefined, store);
  service.setSecretVault(vault);
  const input = {
    providerInstanceId: config.instanceId,
    name: 'native',
    config: { type: 'http' as const, url: 'https://example.com/native' },
  };
  try {
    await service.add({ ...input, name: 'shared', management: 'hearth' });
    expect((await service.add(input)).servers.map((s) => s.name).sort()).toEqual([
      'native',
      'shared',
    ]);
    expect(
      (
        await service.setEnabled({
          providerInstanceId: config.instanceId,
          name: 'native',
          enabled: false,
        })
      ).servers,
    ).toHaveLength(2);
    expect(
      (
        await service.setEnabled({
          providerInstanceId: config.instanceId,
          name: 'shared',
          enabled: false,
        })
      ).servers.find((s) => s.name === 'native')?.enabled,
    ).toBe(false);
    const path = join(root, 'mcp.json');
    const before = await readFile(path, 'utf8');
    await service.add({ ...input, allowExisting: true });
    await expect(
      service.add({
        ...input,
        allowExisting: true,
        config: { type: 'http', url: 'https://example.com/different' },
      }),
    ).rejects.toThrow('MCP_NAME_EXISTS');
    expect(await readFile(path, 'utf8')).toBe(before);
    const snapshot = await service.editRead({
      providerInstanceId: config.instanceId,
      name: 'native',
    });
    const edited = await service.editUpdate({
      editId: snapshot.editId,
      config: { type: 'http', url: 'https://example.com/edited' },
    });
    expect(edited.inventories[0]!.servers).toHaveLength(2);
    const remove = await service.editRead({
      providerInstanceId: config.instanceId,
      name: 'native',
    });
    expect(
      (await service.remove({ editId: remove.editId })).inventories[0]!.servers.map((s) => s.name),
    ).toEqual(['shared']);
    expect(
      (
        await service.setEnabled({
          providerInstanceId: config.instanceId,
          name: 'shared',
          enabled: true,
        })
      ).servers.map((s) => s.name),
    ).toEqual(['shared']);
  } finally {
    await service.close();
    await rm(root, { recursive: true, force: true });
  }
});

for (const names of [
  ['docs', 'hearth_managed_docs'],
  ['hearth_managed_docs', 'docs'],
]) {
  test(`managed names reject alias conflicts in insertion order ${names.join(', ')}`, async () => {
    const { service, rows } = setup();
    try {
      await service.add({
        providerInstanceId: provider.instanceId,
        name: names[0]!,
        config: { type: 'http', url: 'https://example.com/mcp' },
      });
      await expect(
        service.add({
          providerInstanceId: provider.instanceId,
          name: names[1]!,
          config: { type: 'http', url: 'https://example.com/mcp' },
        }),
      ).rejects.toThrow('MCP_NAME_EXISTS');
      expect(rows.size).toBe(1);
    } finally {
      await service.close();
    }
  });
}

test('persisted alias conflicts fail before binding allocation and disjoint providers may reuse names', async () => {
  const { service, store, vault } = setup();
  const firstId = randomUUID(),
    secondId = randomUUID();
  await service.add({
    providerInstanceId: provider.instanceId,
    name: 'docs',
    groupId: firstId,
    config: { type: 'http', url: 'https://example.com/mcp' },
  });
  const record = await service.get(firstId);
  await service.close();
  await store.saveManagedMcp(
    secondId,
    await vault.encrypt(
      JSON.stringify({
        ...record,
        id: secondId,
        name: 'hearth_managed_docs',
        providers: { other: true },
      }),
    ),
  );
  const restored = new ManagedMcp(
    store,
    (id) => ProviderInstanceConfigSchema.parse({ ...provider, instanceId: id }),
    () => {},
  );
  restored.setVault(vault);
  try {
    expect(await restored.prepare(provider, 'valid')).toHaveLength(1);
    restored.release('valid');
    await expect(
      restored.add({
        providerInstanceId: provider.instanceId,
        groupId: secondId,
        name: 'hearth_managed_docs',
        config: record.config,
      }),
    ).rejects.toThrow('MCP_NAME_EXISTS');
  } finally {
    await restored.close();
  }
  await store.saveManagedMcp(
    secondId,
    await vault.encrypt(JSON.stringify({ ...record, id: secondId, name: 'hearth_managed_docs' })),
  );
  const legacy = new ManagedMcp(
    store,
    () => provider,
    () => {},
  );
  legacy.setVault(vault);
  try {
    await expect(legacy.prepare(provider, 'invalid')).rejects.toThrow('MCP_NAME_EXISTS');
    expect((legacy as any).proxy).toBeUndefined();
  } finally {
    await legacy.close();
  }
});

test('sampling replies and notifications bypass saturated tool slots on the same binding', async () => {
  const { service } = setup();
  const streams = new Map<number, ReadableStreamDefaultController<Uint8Array>>();
  const received: unknown[] = [];
  const encoder = new TextEncoder();
  const upstream = Bun.serve({
    port: 0,
    fetch: async (request) => {
      const message = (await request.json()) as any;
      received.push(message);
      if (message.method === 'tools/call') {
        return new Response(
          new ReadableStream<Uint8Array>({
            start(controller) {
              streams.set(message.id, controller);
              controller.enqueue(
                encoder.encode(
                  `event: message\ndata: ${JSON.stringify({ jsonrpc: '2.0', id: message.id, method: 'sampling/createMessage', params: {} })}\n\n`,
                ),
              );
            },
          }),
          { headers: { 'Content-Type': 'text/event-stream' } },
        );
      }
      if (!message.method) {
        streams
          .get(message.id)!
          .enqueue(
            encoder.encode(
              `event: message\ndata: ${JSON.stringify({ jsonrpc: '2.0', id: message.id, result: { content: [] } })}\n\n`,
            ),
          );
        streams.get(message.id)!.close();
        streams.delete(message.id);
      }
      return new Response(null, { status: 202 });
    },
  });
  try {
    await service.add({
      providerInstanceId: provider.instanceId,
      name: 'sampling',
      config: { type: 'http', url: upstream.url.href },
    });
    const [binding] = await service.prepare(provider, 'bidirectional');
    const post = (message: unknown) =>
      fetch(binding!.url, {
        method: 'POST',
        headers: { ...binding!.headers, 'Content-Type': 'application/json' },
        body: JSON.stringify(message),
        signal: AbortSignal.timeout(3000),
      });
    const tools: Response[] = [];
    for (let id = 0; id < 4; id++)
      tools.push(
        await post({ jsonrpc: '2.0', id, method: 'tools/call', params: { name: 'test' } }),
      );
    expect((await post({ jsonrpc: '2.0', id: 5, method: 'tools/call' })).status).toBe(503);
    const notification = {
      jsonrpc: '2.0',
      method: 'notifications/cancelled',
      params: { requestId: 99 },
    };
    expect((await post(notification)).status).toBe(202);
    for (let id = 0; id < 4; id++) {
      const reply =
        id === 3
          ? { jsonrpc: '2.0', id, error: { code: -32603, message: 'declined' } }
          : {
              jsonrpc: '2.0',
              id,
              result: { role: 'assistant', content: { type: 'text', text: 'answer' } },
            };
      expect((await post(reply)).status).toBe(202);
      expect(await tools[id]!.text()).toContain('content');
      expect(received).toContainEqual(reply);
    }
    expect(received).toContainEqual(notification);
    expect(received).toHaveLength(9);
    const proxy = (service as any).proxy;
    await until(() => proxy.inFlight === 0 && proxy.controls === 0);
    expect(proxy.bodyReaders).toBe(0);
    expect(proxy.bufferedBytes).toBe(0);
  } finally {
    await service.close();
    upstream.stop(true);
  }
});

test('control traffic has its own bounded capacity and cannot bypass ordinary request limits', async () => {
  const { service } = setup();
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  let controls = 0;
  const upstream = Bun.serve({
    port: 0,
    fetch: async (request) => {
      const message = (await request.json()) as any;
      if (!Object.hasOwn(message, 'id')) {
        controls++;
        await gate;
      }
      return Response.json({ ok: true });
    },
  });
  const waiting: Promise<Response>[] = [];
  try {
    await service.add({
      providerInstanceId: provider.instanceId,
      name: 'controls',
      config: { type: 'http', url: upstream.url.href },
    });
    const [binding] = await service.prepare(provider, 'controls');
    const post = (message: unknown) =>
      fetch(binding!.url, {
        method: 'POST',
        headers: binding!.headers,
        body: JSON.stringify(message),
        signal: AbortSignal.timeout(3000),
      });
    for (let i = 0; i < 4; i++)
      waiting.push(post({ jsonrpc: '2.0', method: 'notifications/initialized' }));
    await until(() => controls === 4);
    expect((await post({ jsonrpc: '2.0', method: 'notifications/initialized' })).status).toBe(503);
    // A request with an ID stays in the ordinary lane, even if its method looks like a notification.
    expect((await post({ jsonrpc: '2.0', id: 1, method: 'notifications/example' })).status).toBe(
      200,
    );
    expect(controls).toBe(4);
    release();
    const responses = await Promise.all(waiting);
    expect(responses.map((response) => response.status)).toEqual([200, 200, 200, 200]);
    await Promise.all(responses.map((response) => response.body?.cancel()));
    await until(() => (service as any).proxy.controls === 0);
    expect((service as any).proxy.bufferedBytes).toBe(0);
  } finally {
    release();
    await Promise.allSettled(waiting);
    await service.close();
    upstream.stop(true);
  }
});

test('session aliases preserve native and preferred names deterministically without mutating bindings', () => {
  const binding = (name: string, alias = managedMcpAlias(name)) => ({
    name,
    alias,
    enabled: true,
    url: 'http://127.0.0.1:1/mcp',
    headers: { Authorization: 'Bearer test' },
  });
  const bindings = [binding('docs'), binding('docs_3'), binding('other')];
  const originals = structuredClone(bindings);
  const native = new Set(['hearth_managed_docs', 'hearth_managed_docs_2']);
  const result = allocateSessionMcpAliases(bindings, native);
  expect(result.map((b) => b.alias)).toEqual([
    'hearth_managed_docs_4',
    'hearth_managed_docs_3',
    'hearth_managed_other',
  ]);
  expect(bindings).toEqual(originals);
  expect(allocateSessionMcpAliases([...bindings].reverse(), native).reverse()).toEqual(result);
  expect(allocateSessionMcpAliases(bindings, new Set())).toEqual(bindings);
  const long = binding('x'.repeat(100));
  const [allocated] = allocateSessionMcpAliases([long], new Set([long.alias]));
  expect(allocated!.alias.length).toBeLessThanOrEqual(64);
  expect(allocated!.alias).not.toBe(long.alias);
});
