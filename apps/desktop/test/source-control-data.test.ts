import { afterEach, describe, expect, test } from 'bun:test';
import {
  GitHistoryContextSchema,
  WorkspaceIdSchema,
  type GitBranch,
  type GitHistoryPage,
  type GitStatusResult,
} from '@hearth/contracts';
import type { HearthGitApi } from '../src/preload';
import {
  clearSourceControlData,
  getSourceControlData,
  invalidateInactiveSourceControlData,
  invalidateSourceControlData,
  SourceControlData,
} from '../src/renderer/features/source-control/source-control-data';

const workspaceId = WorkspaceIdSchema.parse('workspace-source-control-data');
const selection = {
  targetBranch: null,
  historyFollowComparison: true,
  historyRefFilter: { mode: 'auto' as const },
};
const status: GitStatusResult = {
  branch: 'main',
  head: 'abc',
  upstream: null,
  ahead: 0,
  behind: 0,
  operation: 'none',
  entries: [],
};
const branch: GitBranch = {
  name: 'main',
  fullName: 'refs/heads/main',
  kind: 'local',
  current: true,
  target: 'abc',
  upstream: null,
  ahead: 0,
  behind: 0,
  subject: '',
  checkedOutWorkspaceId: null,
};
const context = GitHistoryContextSchema.parse({
  scope: {
    mode: 'comparison',
    current: null,
    upstream: null,
    base: null,
    comparison: null,
    heads: [{ fullName: 'refs/heads/main', name: 'main', kind: 'local', revision: 'abc' }],
    refsDigest: null,
  },
  refs: [],
  divergence: null,
});
const filter = { query: '', authorEmails: [] };

/** Allows tests to resolve independent IPC responses in any order. */
function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<T>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}

/** Supplies only the Git readers used by the data owner and records expensive requests. */
function fixture(overrides: Partial<HearthGitApi> = {}) {
  const calls = {
    status: 0,
    branches: 0,
    remotes: 0,
    compare: 0,
    context: 0,
    count: 0,
    history: 0,
    details: [] as string[][],
  };
  const api = {
    status: async () => {
      calls.status++;
      return status;
    },
    branches: async (_id: unknown, includeDivergence?: boolean) => {
      calls.branches++;
      expect(includeDivergence).toBe(false);
      return [branch];
    },
    remotes: async () => {
      calls.remotes++;
      return [];
    },
    compare: async () => {
      calls.compare++;
      return null;
    },
    historyContext: async () => {
      calls.context++;
      return context;
    },
    historyCount: async () => {
      calls.count++;
      return { snapshotScope: context.scope, count: 9000 };
    },
    history: async () => {
      calls.history++;
      return { snapshotScope: context.scope, items: [], nextCursor: null };
    },
    branchDivergence: async ({ refs }: { refs: string[] }) => {
      calls.details.push(refs);
      return refs.map((fullName) => ({
        fullName,
        target: 'abc',
        upstreamTarget: 'base',
        ahead: 1,
        behind: 2,
        unavailable: false,
      }));
    },
    ...overrides,
  } as HearthGitApi;
  return { api, calls, data: new SourceControlData(workspaceId, api) };
}

/** Flushes IPC continuations without using wall-clock delays. */
async function flush() {
  for (let index = 0; index < 12; index++) await Promise.resolve();
}

afterEach(() => clearSourceControlData());

describe('Source Control query ownership', () => {
  test('publishes status before branches and context before a slow total', async () => {
    const branches = deferred<GitBranch[]>();
    const count = deferred<{ snapshotScope: typeof context.scope; count: number }>();
    const { data } = fixture({
      branches: () => branches.promise,
      historyCount: () => count.promise,
    });
    const refresh = data.refresh(selection);
    await flush();
    expect(data.getSnapshot().status).toEqual(status);
    expect(data.getSnapshot().branches).toBeUndefined();
    expect(data.getSnapshot().validated).toBe(false);
    branches.resolve([branch]);
    await refresh;
    expect(data.getSnapshot().historyContext).toEqual(context);
    expect(data.getSnapshot().count).toBeUndefined();
    expect(data.getSnapshot().validated).toBe(true);
    expect(data.getSnapshot().pending.has('count')).toBe(true);
    count.resolve({ snapshotScope: context.scope, count: 9000 });
    await flush();
    expect(data.getSnapshot().count).toBe(9000);
  });

  test('a slow history context does not block comparison readiness', async () => {
    const history = deferred<typeof context>();
    const { data } = fixture({ historyContext: () => history.promise });
    const refresh = data.refresh(selection);
    await flush();
    expect(data.getSnapshot().validated).toBe(true);
    expect(data.getSnapshot().historyContext).toBeUndefined();
    history.resolve(context);
    await refresh;
  });

  test('ordinary file changes do not enumerate refs or recount history', async () => {
    const { data, calls } = fixture();
    await data.refresh(selection);
    await data.refresh(selection, 'files');
    expect(calls).toMatchObject({ status: 2, branches: 1, remotes: 1, context: 1, count: 1 });
  });

  test('valid cached data skips activation and target-picker refreshes', async () => {
    const { data, calls } = fixture();
    await data.refresh(selection);
    await data.refreshIfNeeded(selection, 'full', 30_000);
    await data.refreshIfNeeded(selection, 'refs', 30_000);
    expect(calls).toMatchObject({
      status: 1,
      branches: 1,
      remotes: 1,
      compare: 0,
      context: 1,
      count: 1,
    });
  });

  test('duplicate activation effects reuse the in-flight validation', async () => {
    const pending = deferred<GitStatusResult>();
    let requests = 0;
    const { data, calls } = fixture({
      status: () => {
        requests++;
        return pending.promise;
      },
    });
    const first = data.refreshIfNeeded(selection, 'full');
    await flush();
    const second = data.refreshIfNeeded(selection, 'full');
    expect(second).toBe(first);
    pending.resolve(status);
    await first;
    expect(requests).toBe(1);
    expect(calls.branches).toBe(1);
  });

  test('a stale target picker refreshes refs without recounting history', async () => {
    const { data, calls } = fixture();
    await data.refresh(selection);
    data.invalidate('refs');
    await data.refreshIfNeeded(selection, 'refs');
    expect(calls).toMatchObject({
      status: 2,
      branches: 2,
      remotes: 2,
      compare: 0,
      context: 1,
      count: 1,
    });
    expect(data.getSnapshot().stale.size).toBe(0);
  });

  test('a refs refresh revalidates history metadata when it discovers a moved HEAD', async () => {
    let currentStatus = status;
    let currentBranch = branch;
    const currentContext = () => ({
      ...context,
      scope: {
        ...context.scope,
        current: null,
        heads: [{ ...context.scope.heads[0]!, revision: currentStatus.head! }],
      },
    });
    const { data, calls } = fixture({
      status: async () => {
        calls.status++;
        return currentStatus;
      },
      branches: async () => {
        calls.branches++;
        return [currentBranch];
      },
      historyContext: async () => {
        calls.context++;
        return currentContext();
      },
      historyCount: async () => {
        calls.count++;
        return { snapshotScope: currentContext().scope, count: 9001 };
      },
    });
    await data.refresh(selection);
    currentStatus = { ...status, head: 'def' };
    currentBranch = { ...branch, target: 'def' };
    data.invalidate('refs');
    await data.refreshIfNeeded(selection, 'refs');
    await flush();
    expect(calls).toMatchObject({ status: 2, branches: 2, remotes: 2, context: 2, count: 2 });
    expect(data.getSnapshot().count).toBe(9001);
    expect(data.getSnapshot().historyContext?.scope.heads[0]?.revision).toBe('def');
    expect(data.getSnapshot().stale.has('history')).toBe(false);
  });

  test('a visible refs refresh preserves history invalidation for the next activation', async () => {
    const { data, calls } = fixture();
    await data.refresh(selection);
    data.invalidate('full');
    await data.refreshIfNeeded(selection, 'refs');
    expect(data.getSnapshot().stale.has('history')).toBe(true);
    await data.refreshIfNeeded(selection, 'full');
    await flush();
    expect(calls.context).toBe(2);
    expect(data.getSnapshot().stale.has('history')).toBe(false);
  });

  test('file invalidations remain stale when they arrive during an in-flight refresh', async () => {
    const pending = deferred<GitStatusResult>();
    let request = 0;
    const { data } = fixture({
      status: () => (++request === 1 ? pending.promise : Promise.resolve(status)),
    });
    const refresh = data.refreshIfNeeded(selection, 'full');
    await flush();
    data.invalidate('files');
    pending.resolve(status);
    await refresh;
    expect(data.getSnapshot().stale.has('files')).toBe(true);
    await data.refreshIfNeeded(selection, 'files');
    expect(request).toBe(2);
    expect(data.getSnapshot().stale.has('files')).toBe(false);
  });

  test('a full invalidation during an in-flight refresh is covered by one queued reconciliation', async () => {
    const pending = deferred<GitStatusResult>();
    let requests = 0;
    const { data, calls } = fixture({
      status: () => {
        calls.status++;
        return ++requests === 1 ? pending.promise : Promise.resolve(status);
      },
    });
    const first = data.refreshIfNeeded(selection, 'full');
    await flush();
    data.invalidate('full');
    const second = data.refreshIfNeeded(selection, 'full');
    expect(second).toBe(first);
    pending.resolve(status);
    await first;
    await flush();
    expect(calls.status).toBe(2);
    expect(data.getSnapshot().stale.size).toBe(0);
    expect(data.getSnapshot().count).toBe(9000);
  });

  test('a HEAD change found during a file refresh requires complete revalidation', async () => {
    let current = status;
    const { data, calls } = fixture({ status: async () => current });
    await data.refresh(selection);
    current = { ...status, head: 'new-head' };
    await data.refresh(selection, 'files');
    expect(calls.branches).toBe(2);
    expect(data.getSnapshot().status?.head).toBe('new-head');
  });

  test('refresh bursts coalesce to one follow-up and retain cached data', async () => {
    const pending = deferred<GitStatusResult>();
    let request = 0;
    const { data, calls } = fixture({
      status: () => (++request === 1 ? pending.promise : Promise.resolve(status)),
    });
    const first = data.refresh(selection);
    const second = data.refresh(selection);
    const third = data.refresh(selection, 'files');
    expect(second).toBe(first);
    expect(third).toBe(first);
    pending.resolve(status);
    await first;
    expect(request).toBe(2);
    expect(calls.branches).toBe(2);
    expect(data.getSnapshot().validated).toBe(true);
  });

  test('failed readers retain prior results and expose only the affected error', async () => {
    let fail = false;
    const { data } = fixture({
      branches: async () => {
        if (fail) throw new Error('refs unavailable');
        return [branch];
      },
    });
    await data.refresh(selection);
    fail = true;
    await data.refresh(selection);
    expect(data.getSnapshot().branches).toEqual([branch]);
    expect(data.getSnapshot().errors).toEqual({ branches: 'refs unavailable' });
    expect(data.getSnapshot().status).toEqual(status);
    expect(data.getSnapshot().validated).toBe(false);
  });

  test('comparison failures remain retryable without blocking core Git operations', async () => {
    let fail = true;
    const { data } = fixture({
      compare: async () => {
        if (fail) throw new Error('comparison unavailable');
        return null;
      },
    });
    const selected = { ...selection, targetBranch: 'main' };
    await data.refresh(selected);
    expect(data.getSnapshot().status).toEqual(status);
    expect(data.getSnapshot().validated).toBeTrue();
    expect(data.getSnapshot().errors.compare).toBe('comparison unavailable');
    expect(data.needsRefresh('files')).toBeTrue();
    fail = false;
    await data.refresh(selected, 'files');
    expect(data.getSnapshot().validated).toBeTrue();
    expect(data.getSnapshot().errors.compare).toBeUndefined();
    expect(data.needsRefresh('files')).toBeFalse();
  });

  test('clearing an entry rejects late completion and cannot repopulate its cache', async () => {
    const pending = deferred<GitStatusResult>();
    const { data } = fixture({ status: () => pending.promise });
    const refresh = data.refresh(selection);
    data.clear();
    pending.resolve(status);
    await refresh;
    expect(data.getSnapshot().status).toBeUndefined();
    expect(data.getSnapshot().branches).toBeUndefined();
  });

  test('history first pages are deduplicated and isolated by scope and filter', async () => {
    const pending = deferred<GitHistoryPage>();
    const { data } = fixture({ history: () => pending.promise });
    await data.refresh(selection);
    const first = data.history(context.scope, filter);
    expect(data.history(context.scope, filter)).toBe(first);
    pending.resolve({ snapshotScope: context.scope, items: [], nextCursor: 'next' });
    await first;
    expect(data.cachedPage(context.scope, filter)?.nextCursor).toBe('next');
    expect(data.cachedPage(context.scope, { ...filter, query: 'different' })).toBeUndefined();
    expect(data.cachedPage({ ...context.scope, heads: [] }, filter)).toBeUndefined();
  });

  test('a history invalidation prevents an older first page from entering the cache', async () => {
    const pending = deferred<GitHistoryPage>();
    const { data } = fixture({ history: () => pending.promise });
    await data.refresh(selection);
    const page = data.history(context.scope, filter);
    data.invalidate('full');
    pending.resolve({ snapshotScope: context.scope, items: [], nextCursor: 'stale' });
    await page;
    expect(data.cachedPage(context.scope, filter)).toBeUndefined();
  });

  test('only visible tracking branches request graph details, in bounded batches', async () => {
    const { data, calls } = fixture();
    await data.refresh(selection);
    expect(calls.details).toEqual([]);
    const visible = Array.from({ length: 70 }, (_, index) => ({
      ...branch,
      name: `branch-${index}`,
      fullName: `refs/heads/branch-${index}`,
      upstream: 'origin/main',
      ahead: null,
      behind: null,
    }));
    await data.loadDivergence([branch, ...visible]);
    expect(calls.details.map((batch) => batch.length)).toEqual([64, 6]);
    await data.loadDivergence(visible);
    expect(calls.details).toHaveLength(2);
  });

  test('detail results from a replaced refs snapshot are ignored', async () => {
    const pending = deferred<Awaited<ReturnType<HearthGitApi['branchDivergence']>>>();
    const { data } = fixture({ branchDivergence: () => pending.promise });
    await data.refresh(selection);
    const detail = data.loadDivergence([
      { ...branch, upstream: 'origin/main', ahead: null, behind: null },
    ]);
    await data.refresh(selection);
    pending.resolve([
      {
        fullName: branch.fullName,
        target: 'abc',
        upstreamTarget: 'base',
        ahead: 99,
        behind: 0,
        unavailable: false,
      },
    ]);
    await detail;
    expect(data.getSnapshot().divergence.size).toBe(0);
  });

  test('LRU reuse is bounded and workspaces remain isolated', async () => {
    const { api } = fixture();
    const first = getSourceControlData(workspaceId, api);
    await first.refresh(selection);
    expect(getSourceControlData(workspaceId, api)).toBe(first);
    for (let index = 0; index < 5; index++)
      getSourceControlData(WorkspaceIdSchema.parse(`workspace-${index}`), api);
    expect(first.getSnapshot().status).toBeUndefined();
    expect(getSourceControlData(workspaceId, api)).not.toBe(first);
  });
});

test('a changed selection cannot publish an old history context', async () => {
  const pending = deferred<typeof context>();
  let calls = 0;
  const newer = {
    ...context,
    scope: { ...context.scope, mode: 'all' as const, refsDigest: 'new-refs' },
  };
  const { data } = fixture({
    historyContext: () => (++calls === 1 ? pending.promise : Promise.resolve(newer)),
  });
  const first = data.refresh(selection);
  await flush();
  const second = data.refresh({
    ...selection,
    historyFollowComparison: false,
    historyRefFilter: { mode: 'all' },
  });
  pending.resolve(context);
  await first;
  await second;
  await flush();
  expect(data.getSnapshot().historyContext).toEqual(newer);
});

test('a pending count is deduplicated across repeated same-scope refreshes', async () => {
  const pending = deferred<{ snapshotScope: typeof context.scope; count: number }>();
  let calls = 0;
  const { data } = fixture({
    historyCount: () => {
      calls++;
      return pending.promise;
    },
  });
  await data.refresh(selection);
  await data.refresh(selection);
  expect(calls).toBe(1);
  pending.resolve({ snapshotScope: context.scope, count: 42 });
  await flush();
  expect(data.getSnapshot().count).toBe(42);
  expect(data.getSnapshot().stale.has('history')).toBe(false);
});

test('new refs invalidate cached decorations even when history heads are unchanged', async () => {
  let current = context;
  const { data } = fixture({ historyContext: async () => current });
  await data.refresh(selection);
  await data.history(context.scope, filter);
  const revision = data.getSnapshot().historyRevision;
  current = {
    ...context,
    refs: [{ name: 'v1', fullName: 'refs/tags/v1', kind: 'tag', revision: 'abc' }],
  };
  await data.refresh(selection);
  expect(data.cachedPage(context.scope, filter)).toBeUndefined();
  expect(data.getSnapshot().historyRevision).toBe(revision + 1);
});

test('empty repositories finish without requesting history counts', async () => {
  const empty = { ...context, scope: { ...context.scope, heads: [] } };
  const { data, calls } = fixture({ historyContext: async () => empty, branches: async () => [] });
  await data.refresh(selection);
  expect(data.getSnapshot().count).toBe(0);
  expect(data.getSnapshot().pending.size).toBe(0);
  expect(calls.count).toBe(0);
});

test('Runtime replacement clears active entries without disconnecting their subscribers', async () => {
  const { api } = fixture();
  const data = getSourceControlData(workspaceId, api);
  const unsubscribe = data.subscribe(() => undefined);
  await data.refresh(selection);
  clearSourceControlData();
  expect(data.getSnapshot().status).toBeUndefined();
  expect(getSourceControlData(workspaceId, api)).toBe(data);
  await data.refresh(selection);
  expect(data.getSnapshot().status).toEqual(status);
  unsubscribe();
});

test('global events invalidate a cache even while a Source Control subscriber is mounting', async () => {
  const { api } = fixture();
  const data = getSourceControlData(workspaceId, api);
  const unsubscribe = data.subscribe(() => undefined);
  await data.refresh(selection);
  invalidateSourceControlData(workspaceId, 'full');
  expect(data.getSnapshot().stale).toEqual(new Set(['files', 'refs', 'history']));
  unsubscribe();
});

test('global mutation events defer to an active Source Control mutation owner', async () => {
  const { api } = fixture();
  const data = getSourceControlData(workspaceId, api);
  const unsubscribe = data.subscribe(() => undefined);
  await data.refresh(selection);
  invalidateInactiveSourceControlData(workspaceId, 'full');
  expect(data.getSnapshot().stale.size).toBe(0);
  unsubscribe();
  invalidateInactiveSourceControlData(workspaceId, 'full');
  expect(data.getSnapshot().stale).toEqual(new Set(['files', 'refs', 'history']));
});

test('slow history context never delays a subsequent working-tree refresh', async () => {
  const pending = deferred<typeof context>();
  let current = status;
  const { data } = fixture({ status: async () => current, historyContext: () => pending.promise });
  await data.refresh(selection);
  current = { ...status, entries: [{ path: 'new.txt', area: 'untracked', status: 'untracked' }] };
  await data.refresh(selection, 'files');
  expect(data.getSnapshot().status?.entries).toEqual(current.entries);
  expect(data.getSnapshot().pending.has('historyContext')).toBe(true);
  pending.resolve(context);
  await flush();
  expect(data.getSnapshot().historyContext).toEqual(context);
});

test('old first-page promises cannot satisfy a refreshed refs generation', async () => {
  const pending = deferred<GitHistoryPage>();
  let requests = 0;
  const { data } = fixture({
    history: () =>
      ++requests === 1
        ? pending.promise
        : Promise.resolve({ snapshotScope: context.scope, items: [], nextCursor: 'new' }),
  });
  await data.refresh(selection);
  const old = data.history(context.scope, filter);
  await data.refresh(selection);
  const fresh = data.history(context.scope, filter);
  expect(fresh).not.toBe(old);
  expect((await fresh).nextCursor).toBe('new');
  pending.resolve({ snapshotScope: context.scope, items: [], nextCursor: 'old' });
  await old;
  expect(data.cachedPage(context.scope, filter)?.nextCursor).toBe('new');
});

test('fast scrolling discards intermediate viewport batches', async () => {
  const pending = deferred<Awaited<ReturnType<HearthGitApi['branchDivergence']>>>();
  const requests: string[][] = [];
  const { data } = fixture({
    branchDivergence: ({ refs }) => {
      requests.push(refs);
      return requests.length === 1
        ? pending.promise
        : Promise.resolve(
            refs.map((fullName) => ({
              fullName,
              target: 'abc',
              upstreamTarget: 'base',
              ahead: 0,
              behind: 0,
              unavailable: false,
            })),
          );
    },
  });
  await data.refresh(selection);
  const visible = (name: string): GitBranch[] => [
    {
      ...branch,
      fullName: `refs/heads/${name}`,
      upstream: 'origin/main',
      ahead: null,
      behind: null,
    },
  ];
  const first = data.loadDivergence(visible('first'));
  void data.loadDivergence(visible('skipped'));
  void data.loadDivergence(visible('latest'));
  pending.resolve([
    {
      fullName: 'refs/heads/first',
      target: 'abc',
      upstreamTarget: 'base',
      ahead: 0,
      behind: 0,
      unavailable: false,
    },
  ]);
  await first;
  expect(requests).toEqual([['refs/heads/first'], ['refs/heads/latest']]);
});

test('a viewport arriving in the completion microtask is not stranded', async () => {
  const pending = deferred<Awaited<ReturnType<HearthGitApi['branchDivergence']>>>();
  const requests: string[][] = [];
  const { data } = fixture({
    branchDivergence: ({ refs }) => {
      requests.push(refs);
      return requests.length === 1
        ? pending.promise
        : Promise.resolve(
            refs.map((fullName) => ({
              fullName,
              target: 'abc',
              upstreamTarget: 'base',
              ahead: 0,
              behind: 0,
              unavailable: false,
            })),
          );
    },
  });
  await data.refresh(selection);
  const visible = (name: string): GitBranch[] => [
    {
      ...branch,
      fullName: `refs/heads/${name}`,
      upstream: 'origin/main',
      ahead: null,
      behind: null,
    },
  ];
  const first = data.loadDivergence(visible('first'));
  void pending.promise.then(() => data.loadDivergence(visible('latest')));
  pending.resolve([
    {
      fullName: 'refs/heads/first',
      target: 'abc',
      upstreamTarget: 'base',
      ahead: 0,
      behind: 0,
      unavailable: false,
    },
  ]);
  await first;
  await flush();
  expect(requests).toEqual([['refs/heads/first'], ['refs/heads/latest']]);
  expect(data.getSnapshot().pending.has('divergence')).toBe(false);
});
