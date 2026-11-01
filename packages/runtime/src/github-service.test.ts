import { describe, expect, test } from 'bun:test';
import { GitHubService } from './github-service';
import type {
  GitRemote,
  GitRemoteActionInput,
  GitStatusResult,
  WorkspaceId,
} from '@hearth/contracts';
const workspaceId = 'workspace-test' as WorkspaceId;
const upstream = {
  id: 1,
  full_name: 'team/app',
  default_branch: 'main',
  fork: false,
  private: false,
  permissions: { push: false },
};
const fork = {
  id: 2,
  full_name: 'alice/app',
  default_branch: 'main',
  fork: true,
  parent: upstream,
  source: upstream,
  private: false,
  permissions: { push: true },
};
const item = {
  id: 3,
  number: 4,
  title: 'Fix',
  body: 'Description',
  html_url: 'https://github.com/team/app/pull/4',
  state: 'open',
  updated_at: '2026-11-01T00:00:00Z',
  user: { login: 'alice' },
  labels: [],
  head: { repo: { id: 2 } },
};
function fixture(
  handler: (path: string, init?: RequestInit) => unknown | Promise<unknown>,
  overrides: Record<string, unknown> = {},
) {
  let stored: unknown = { enabled: true, token: 'encrypted', login: 'alice', ...overrides };
  const calls: Array<{ path: string; init?: RequestInit }> = [];
  const mutations: GitRemoteActionInput[] = [];
  const remotes: GitRemote[] = [
    {
      name: 'origin',
      fetchUrl: 'git@github.com:alice/app.git',
      pushUrl: 'git@github.com:alice/app.git',
      headBranch: 'main',
      branches: [],
    },
  ];
  const status: GitStatusResult = {
    branch: 'feature',
    head: 'abc',
    upstream: 'origin/feature',
    ahead: 1,
    behind: 0,
    operation: 'none',
    entries: [],
  };
  const fetcher = (async (url: string | URL | Request, init?: RequestInit) => {
    const path = String(url).replace('https://api.github.com', '');
    calls.push({ path, init });
    const result = await handler(path, init);
    return result instanceof Response ? result : Response.json(result);
  }) as typeof fetch;
  const service = new GitHubService(
    {
      read: () => stored,
      save: (value) => {
        stored = structuredClone(value);
      },
      exists: () => true,
      identity: () => 'binding',
      remotes: async () => remotes,
      status: async () => status,
      remote: async (input) => {
        mutations.push(input);
        return null;
      },
    },
    fetcher,
    'public-client',
  );
  service.setVault({
    encrypt: async () => 'encrypted',
    decrypt: async () => 'secret-token',
    openAuthorization: async () => {},
  });
  return { service, calls, mutations, read: () => stored, remotes, status };
}
describe('GitHub integration', () => {
  test('discovers an existing fork without changing remotes and scopes upstream queries', async () => {
    const f = fixture((path) =>
      path === '/repos/alice/app'
        ? fork
        : path === '/repos/team/app'
          ? upstream
          : { items: [], total_count: 0, incomplete_results: false },
    );
    const result = await f.service.execute({ action: 'discover', workspaceId });
    expect(result.mapping?.target).toBe('team/app');
    expect(result.mapping?.pushRepository).toBe('alice/app');
    expect(f.mutations).toEqual([]);
    await f.service.execute({
      action: 'search',
      workspaceIds: [workspaceId],
      scope: 'target',
      kind: 'issue',
      query: 'is:open assignee:@me',
      page: 1,
    });
    const search = f.calls.find((c) => c.path.startsWith('/search'))!;
    expect(decodeURIComponent(search.path)).toContain('repo:team/app');
    expect(decodeURIComponent(search.path)).toContain('assignee:alice');
    await expect(
      f.service.execute({
        action: 'search',
        workspaceIds: [workspaceId],
        scope: 'target',
        kind: 'issue',
        query: 'repo:other/private',
        page: 1,
      }),
    ).rejects.toThrow('GITHUB_QUERY_OUTSIDE_PROJECT');
  });
  test('requires explicit selection for multiple remote repositories', async () => {
    const f = fixture(() => fork);
    f.remotes.push({
      ...f.remotes[0]!,
      name: 'upstream',
      fetchUrl: 'https://github.com/team/app.git',
      pushUrl: 'https://github.com/team/app.git',
    });
    expect((await f.service.execute({ action: 'discover', workspaceId })).candidates).toHaveLength(
      2,
    );
    expect(f.calls).toHaveLength(0);
  });
  test('reuses a current PR instead of pushing or creating another', async () => {
    const f = fixture((path) =>
      path === '/repos/alice/app' ? fork : path.includes('/pulls?') ? [item] : upstream,
    );
    await f.service.execute({ action: 'discover', workspaceId });
    const result = await f.service.execute({
      action: 'createPull',
      workspaceId,
      expectedBranch: 'feature',
      expectedHead: 'abc',
      base: 'main',
      title: 'Fix',
      body: '',
      draft: false,
      push: true,
    });
    expect(result.item?.number).toBe(4);
    expect(f.mutations).toEqual([]);
    expect(f.calls.some((c) => c.init?.method === 'POST')).toBe(false);
  });
  test('pushes to fork and creates PR on upstream, honoring Draft', async () => {
    const f = fixture((path, init) =>
      path === '/repos/alice/app'
        ? fork
        : path.includes('/pulls?')
          ? []
          : path.includes('/compare/')
            ? { ahead_by: 1 }
            : init?.method === 'POST'
              ? item
              : upstream,
    );
    await f.service.execute({ action: 'discover', workspaceId });
    await f.service.execute({
      action: 'createPull',
      workspaceId,
      expectedBranch: 'feature',
      expectedHead: 'abc',
      base: 'main',
      title: 'Fix',
      body: '',
      draft: true,
      push: true,
    });
    expect(f.mutations).toEqual([
      {
        workspaceId,
        action: 'push-to',
        remote: 'origin',
        branch: 'feature',
        setUpstream: true,
        expectedSource: { branch: 'feature', head: 'abc' },
      },
    ]);
    const post = f.calls.find((c) => c.init?.method === 'POST')!;
    expect(post.path).toBe('/repos/team/app/pulls');
    expect(JSON.parse(String(post.init?.body))).toMatchObject({
      head: 'alice:feature',
      base: 'main',
      draft: true,
    });
  });
  test('rejects an unrelated push repository', async () => {
    const f = fixture((path) =>
      path === '/repos/alice/app'
        ? fork
        : { ...upstream, id: 9, full_name: 'alice/unrelated', permissions: { push: true } },
    );
    await f.service.execute({ action: 'discover', workspaceId });
    await expect(
      f.service.execute({
        action: 'mapping',
        workspaceId,
        target: 'alice/unrelated',
        pushRepository: null,
      }),
    ).rejects.toThrow('GITHUB_UNRELATED_REPOSITORY');
  });
  test('disconnect invalidates in-flight reads and never returns a token', async () => {
    let release!: (value: unknown) => void;
    const f = fixture(
      () =>
        new Promise((resolve) => {
          release = resolve;
        }),
    );
    const pending = f.service.execute({ action: 'discover', workspaceId });
    await new Promise((resolve) => setTimeout(resolve, 0));
    const status = await f.service.execute({ action: 'disconnect' });
    release(fork);
    await expect(pending).rejects.toThrow('GITHUB_CANCELLED');
    expect(status.connection?.connectedAt).toBeNull();
    expect(JSON.stringify(status)).not.toContain('encrypted');
    expect(JSON.stringify(f.read())).not.toContain('encrypted');
  });
  test('rate limit blocks repeated requests until retry time', async () => {
    const f = fixture(() => new Response('', { status: 429, headers: { 'retry-after': '60' } }));
    await expect(f.service.execute({ action: 'discover', workspaceId })).rejects.toThrow(
      'GITHUB_RATE_LIMIT',
    );
    await expect(f.service.execute({ action: 'discover', workspaceId })).rejects.toThrow(
      'GITHUB_RATE_LIMIT',
    );
    expect(f.calls).toHaveLength(1);
  });
  test('device cancellation rejects a late authorization response', async () => {
    let release!: (value: unknown) => void;
    const f = fixture(
      () =>
        new Promise((resolve) => {
          release = resolve;
        }),
    );
    const pending = f.service.execute({ action: 'authorize' });
    await new Promise((resolve) => setTimeout(resolve, 0));
    await f.service.execute({ action: 'cancel' });
    release({
      device_code: 'private',
      user_code: 'ABCD',
      verification_uri: 'https://github.com/login/device',
      expires_in: 900,
      interval: 5,
    });
    await expect(pending).rejects.toThrow('GITHUB_CANCELLED');
  });
});

test('device flow stores only an encrypted token and publishes account metadata', async () => {
  const f = fixture((path) =>
    path.endsWith('/device/code')
      ? {
          device_code: 'private-device',
          user_code: 'ABCD',
          verification_uri: 'https://github.com/login/device',
          expires_in: 900,
          interval: 0.001,
        }
      : path.endsWith('/oauth/access_token')
        ? { access_token: 'raw-access', refresh_token: 'raw-refresh', expires_in: 3600 }
        : path === '/user'
          ? { login: 'alice' }
          : {},
  );
  const authorization = (await f.service.execute({ action: 'authorize' })).authorization!;
  expect(JSON.stringify(authorization)).not.toContain('private-device');
  await new Promise((resolve) => setTimeout(resolve, 4));
  const result = await f.service.execute({ action: 'poll', sessionId: authorization.sessionId });
  expect(result.connection?.login).toBe('alice');
  expect(result.connection?.connectedAt).toBeGreaterThan(0);
  expect((f.read() as { connectedAt: number }).connectedAt).toBe(result.connection!.connectedAt!);
  expect(result.connection?.expiresAt).toBeGreaterThan(Date.now());
  expect(JSON.stringify(f.read())).not.toContain('raw-access');
  expect(JSON.stringify(f.read())).not.toContain('raw-refresh');
  expect(JSON.stringify(result)).not.toContain('encrypted');
});

test('fails before browser authorization when secure storage is unavailable', async () => {
  const f = fixture(() => ({}));
  f.service.setVault({
    encrypt: async () => {
      throw new Error('secure unavailable');
    },
    decrypt: async () => '',
    openAuthorization: async () => {
      throw new Error('must not open');
    },
  });
  await expect(f.service.execute({ action: 'authorize' })).rejects.toThrow('secure unavailable');
  expect(f.calls).toHaveLength(0);
});

test('rejects a changed branch before pushing', async () => {
  const f = fixture(() => fork);
  await f.service.execute({ action: 'discover', workspaceId });
  f.status.branch = 'another-branch';
  await expect(
    f.service.execute({
      action: 'createPull',
      workspaceId,
      expectedBranch: 'feature',
      expectedHead: 'abc',
      base: 'main',
      title: 'Fix',
      body: '',
      draft: false,
      push: true,
    }),
  ).rejects.toThrow('GITHUB_BRANCH_CHANGED');
  expect(f.mutations).toHaveLength(0);
});

test('binding mapping is shared while Issue links remain Workspace-owned', async () => {
  const f = fixture((path) => (path === '/repos/alice/app' ? fork : item));
  await f.service.execute({ action: 'discover', workspaceId });
  const other = 'workspace-other' as WorkspaceId;
  expect(
    (await f.service.execute({ action: 'discover', workspaceId: other })).mapping?.target,
  ).toBe('team/app');
  await f.service.execute({
    action: 'link',
    workspaceId,
    item: {
      id: 3,
      number: 4,
      repository: 'team/app',
      title: 'untrusted title',
      body: '',
      url: item.html_url,
      state: 'open',
      author: '',
      updatedAt: '',
      labels: [],
      draft: false,
      kind: 'issue',
    },
  });
  const linked = await f.service.execute({ action: 'links', workspaceId });
  expect(linked.items?.[0]?.title).toBe('Fix');
  expect((await f.service.execute({ action: 'links', workspaceId: other })).items).toEqual([]);
});

test('refreshes existing account avatar and verified primary email without reauthorization', async () => {
  const f = fixture((path) =>
    path === '/user'
      ? { login: 'alice', avatar_url: 'https://avatars.githubusercontent.com/u/1', email: null }
      : [
          { email: 'other@example.com', primary: false, verified: true },
          { email: 'alice@example.com', primary: true, verified: true },
        ],
  );
  const result = await f.service.execute({ action: 'profile' });
  expect(result.connection?.avatarUrl).toBe('https://avatars.githubusercontent.com/u/1');
  expect(result.connection?.email).toBe('alice@example.com');
  expect((f.read() as { email: string }).email).toBe('alice@example.com');
  const disconnected = await f.service.execute({ action: 'disconnect' });
  expect(disconnected.connection?.email).toBeNull();
  expect(disconnected.connection?.avatarUrl).toBeNull();
});

test('missing email permission keeps account connected and rejects untrusted avatar hosts', async () => {
  const f = fixture((path) =>
    path === '/user'
      ? { login: 'alice', avatar_url: 'https://example.com/tracker.svg', email: null }
      : new Response('', { status: 403 }),
  );
  const result = await f.service.execute({ action: 'profile' });
  expect(result.connection?.login).toBe('alice');
  expect(result.connection?.email).toBeNull();
  expect(result.connection?.avatarUrl).toBeNull();
});

test('late profile refresh cannot restore disconnected account metadata', async () => {
  let release!: (value: unknown) => void;
  const f = fixture(
    () =>
      new Promise((resolve) => {
        release = resolve;
      }),
  );
  const pending = f.service.execute({ action: 'profile' });
  await new Promise((resolve) => setTimeout(resolve, 0));
  await f.service.execute({ action: 'disconnect' });
  release({ login: 'alice', email: 'alice@example.com' });
  await expect(pending).rejects.toThrow('GITHUB_CANCELLED');
  expect((await f.service.execute({ action: 'status' })).connection?.email).toBeNull();
});

test('repository qualifiers match whole tokens and preserve quoted labels', async () => {
  const f = fixture(() => fork);
  const mapping = (await f.service.execute({ action: 'discover', workspaceId })).mapping!;
  const service = new GitHubService(
    {
      read: () => ({
        enabled: true,
        token: 'encrypted',
        login: 'alice',
        mappings: {
          short: { ...mapping, workspaceId: 'short', target: 'team/app' },
          long: { ...mapping, workspaceId: 'long', target: 'team/app-web' },
        },
      }),
      save: () => {},
      exists: () => true,
      identity: (id) => id,
      remotes: async () => [],
      status: async () => f.status,
      remote: async () => null,
    },
    (async (url) => {
      const path = new URL(String(url)).pathname;
      if (path === '/repos/team/app') return new Response('', { status: 404 });
      if (path === '/repos/team/app-web')
        return Response.json({ ...upstream, id: 9, full_name: 'team/app-web' });
      queries.push(new URL(String(url)).searchParams.get('q')!);
      return Response.json({ items: [], total_count: 0, incomplete_results: false });
    }) as typeof fetch,
    'client',
  );
  const queries: string[] = [];
  service.setVault({
    encrypt: async (x) => x,
    decrypt: async (x) => x,
    openAuthorization: async () => {},
  });
  for (const query of ['repo:team/app-web label:"needs review"', 'label:"needs review"'])
    await service.execute({
      action: 'search',
      workspaceIds: ['short', 'long'] as WorkspaceId[],
      scope: 'target',
      kind: 'issue',
      query,
      page: 1,
    });
  expect(queries).toEqual(['is:issue repo:team/app-web label:"needs review"']);
});
