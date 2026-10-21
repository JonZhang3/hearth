import { expect, test } from 'bun:test';
import {
  WorkspaceAgentSummarySchema,
  WorkspaceIdSchema,
  type AgentHistoryResult,
  type AgentNavigationEnvelope,
  type AgentNavigationSnapshot,
  type WorkspaceAgentSummary,
} from '@hearth/contracts';
import {
  AgentNavigationClient,
  COLLAPSED_AGENT_GROUP_LIMIT,
  agentNavigationEstimatedRowCount,
  agentNavigationRowCount,
  agentNavigationRows,
  agentNavigationSummaries,
  agentNavigationVisibleSummaries,
  collapsedAgentGroups,
  workspaceAgentNavigationSummaries,
  type WorkspaceAgentNavigation,
} from '../src/renderer/store/agent-navigation';

/** Provides explicit control over IPC response order without timer-dependent assertions. */
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((accept) => {
    resolve = accept;
  });
  return { promise, resolve };
}

const workspaceId = WorkspaceIdSchema.parse('navigation-workspace');
const timestamp = '2026-09-10T00:00:00.000Z';

function summary(
  id: string,
  title = id,
  overrides: Partial<WorkspaceAgentSummary> = {},
): WorkspaceAgentSummary {
  return WorkspaceAgentSummarySchema.parse({
    kind: 'chat',
    threadId: id,
    workspaceId,
    tabId: null,
    title,
    providerKind: 'codex',
    providerInstanceId: 'codex',
    modelId: 'model',
    activity: 'idle',
    createdAt: timestamp,
    updatedAt: timestamp,
    sortAt: timestamp,
    lastResponseAt: timestamp,
    completionId: null,
    sequence: 1,
    ...overrides,
  });
}

function result(
  items: WorkspaceAgentSummary[] = [summary('thread-1')],
  sequence = 1,
): AgentHistoryResult {
  return { workspaceId, runtimeInstanceId: 'runtime-1', sequence, items, nextCursor: null };
}

function event(
  sequence: number,
  item: WorkspaceAgentSummary = summary('thread-1'),
  active = true,
): AgentNavigationEnvelope {
  return {
    runtimeInstanceId: 'runtime-1',
    sequence,
    event: {
      type: 'agent.navigation.changed',
      eventId: String(sequence),
      createdAt: timestamp,
      changes: [{ operation: 'upsert', summary: item, active }],
    },
  };
}

async function until(predicate: () => boolean): Promise<void> {
  for (let attempt = 0; attempt < 100 && !predicate(); attempt++) await Bun.sleep(1);
  expect(predicate()).toBe(true);
}

test('defers unselected host history without starting IPC and resumes it once selected', async () => {
  let selected = false;
  let snapshots = 0;
  let reads = 0;
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: async () => {
        snapshots++;
        return { runtimeInstanceId: 'runtime-1', sequence: 1, items: [] };
      },
      getAgentHistory: async () => {
        reads++;
        return result();
      },
    }),
    (next) => {
      state = next;
    },
  );
  client.setHistoryLoadPolicy(() => selected);
  await client.load(workspaceId);
  client.resumeHistoryLoads();
  await Promise.resolve();
  expect(snapshots).toBe(0);
  expect(reads).toBe(0);
  selected = true;
  client.resumeHistoryLoads();
  await until(() => state[workspaceId]?.loaded === true);
  expect(reads).toBe(1);
  selected = false;
  client.receive({
    ...event(2),
    event: { ...event(2).event, changes: [{ operation: 'invalidate', workspaceId }] },
  });
  await Promise.resolve();
  expect(reads).toBe(1);
  expect(state[workspaceId]?.items[0]?.title).toBe('thread-1');
  selected = true;
  client.resumeHistoryLoads();
  await until(() => reads === 2);
});

test('rechecks host selection after awaiting the shared navigation snapshot', async () => {
  let selected = true;
  let reads = 0;
  const snapshot = deferred<AgentNavigationSnapshot>();
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: () => snapshot.promise,
      getAgentHistory: async () => {
        reads++;
        return result();
      },
    }),
    () => undefined,
  );
  client.setHistoryLoadPolicy(() => selected);
  const loading = client.load(workspaceId);
  selected = false;
  snapshot.resolve({ runtimeInstanceId: 'runtime-1', sequence: 1, items: [] });
  await loading;
  expect(reads).toBe(0);
  expect(client.diagnostics().requests).toBe(0);
  selected = true;
  client.resumeHistoryLoads();
  await until(() => reads === 1);
});

test('snapshot callers share one request and newer events survive snapshot replacement', async () => {
  const snapshot = deferred<AgentNavigationSnapshot>();
  let calls = 0;
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: () => {
        calls++;
        return snapshot.promise;
      },
      getAgentHistory: async () => result(),
    }),
    (next) => {
      state = next;
    },
  );
  const first = client.refresh();
  const second = client.refresh();
  expect(first).toBe(second);
  client.receive(event(2, summary('thread-1', 'Live title')));
  snapshot.resolve({
    runtimeInstanceId: 'runtime-1',
    sequence: 1,
    items: [summary('thread-1', 'Old title')],
  });
  await first;
  expect(calls).toBe(1);
  expect(state[workspaceId]!.active[0]!.title).toBe('Live title');
});

test('loads the initial Workspace page in one request', async () => {
  let calls = 0;
  let inputWorkspace: string | undefined;
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const items = Array.from({ length: 8 }, (_, index) => summary(`history-${index}`));
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: async () => ({
        runtimeInstanceId: 'runtime-1',
        sequence: 1,
        items: [],
      }),
      getAgentHistory: async (input) => {
        calls++;
        inputWorkspace = input.workspaceId;
        return result(items);
      },
    }),
    (next) => {
      state = next;
    },
  );
  await client.load(workspaceId);
  expect(calls).toBe(1);
  expect(inputWorkspace).toBe(workspaceId);
  expect(state[workspaceId]!.items).toHaveLength(8);
  expect(state[workspaceId]!.loaded).toBe(true);
  expect(state[workspaceId]!.visibleCount).toBe(8);
});

test('default projection shows recent eight and active Chats outside the window', async () => {
  const recent = Array.from({ length: 8 }, (_, index) =>
    summary(`recent-${index}`, `Recent ${index}`, {
      sortAt: `2026-09-${String(10 - index).padStart(2, '0')}T00:00:00.000Z`,
    }),
  );
  const olderActive = summary('old-active', 'Old active', {
    sortAt: '2026-09-01T00:00:00.000Z',
    activity: 'working',
  });
  const olderHidden = summary('old-hidden', 'Old hidden', { sortAt: '2026-08-01T00:00:00.000Z' });
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: async () => ({
        runtimeInstanceId: 'runtime-1',
        sequence: 1,
        items: [olderActive],
      }),
      getAgentHistory: async () => result([...recent, olderHidden]),
    }),
    (next) => {
      state = next;
    },
  );
  await client.load(workspaceId);
  const navigation = state[workspaceId]!;
  expect(
    agentNavigationVisibleSummaries(navigation)
      .filter((item) => item.kind === 'chat')
      .map((item) => item.threadId),
  ).toEqual(
    [...recent, olderActive]
      .sort((left, right) => (left.sortAt < right.sortAt ? 1 : -1))
      .map((item) => item.threadId),
  );
  expect(agentNavigationRows(navigation).at(-1)?.footer).toBe(true);
  await client.expand(workspaceId);
  expect(
    agentNavigationSummaries(state[workspaceId]!).filter((item) => item.kind === 'chat'),
  ).toHaveLength(10);
  expect(agentNavigationRowCount(state[workspaceId]!)).toBe(11);
  client.collapse(workspaceId);
  expect(state[workspaceId]!.visibleCount).toBe(8);
  expect(agentNavigationRows(state[workspaceId]!).at(-1)?.footer).toBe(true);
});

test('live Chat updates are de-duplicated and sorted by the new sortAt', () => {
  const history = summary('shared', 'History title', {
    sequence: 1,
    sortAt: '2026-09-01T00:00:00.000Z',
  });
  const live = summary('shared', 'Live title', {
    sequence: 2,
    activity: 'waiting-input',
    tabId: 'chat-tab',
    sortAt: '2026-09-12T00:00:00.000Z',
  });
  const navigation: WorkspaceAgentNavigation = {
    active: [live],
    items: [history],
    loaded: true,
    visibleCount: 16,
    nextCursor: null,
    loading: false,
  };
  expect(agentNavigationSummaries(navigation)).toEqual([live]);
  const older = summary('older', 'Older', { sortAt: '2026-09-01T00:00:00.000Z' });
  navigation.items = [older, history];
  expect(
    agentNavigationSummaries({
      ...navigation,
      active: [{ ...live, sortAt: '2026-09-12T00:00:00.000Z' }],
    }).map((item) => item.threadId),
  ).toEqual(['shared', 'older']);
});

test('row estimates include active Chat rows before the first page loads', () => {
  const active = summary('active', 'Active', { activity: 'working' });
  const navigation: WorkspaceAgentNavigation = { ...EMPTY_NAVIGATION_FIXTURE(), active: [active] };
  expect(agentNavigationEstimatedRowCount(navigation)).toBe(10);
});

test('collapsed active Agents follow status priority and recent activity', () => {
  const prioritySummaries = [
    summary('waiting-permission', 'Waiting permission', { activity: 'waiting-permission' }),
    summary('waiting-input', 'Waiting input', { activity: 'waiting-input' }),
    summary('plan-ready', 'Plan ready', { activity: 'plan-ready' }),
    summary('failed', 'Failed', { activity: 'failed' }),
    summary('interrupted', 'Interrupted', { activity: 'interrupted' }),
    summary('working', 'Working', { activity: 'working' }),
    summary('connecting', 'Connecting', { activity: 'connecting' }),
    summary('done', 'Done', { activity: 'done', completionId: 'done-1' }),
    summary('unknown', 'Unknown', { activity: 'unknown' }),
  ];
  expect(collapsedAgentGroups(prioritySummaries, {}).map(({ activity }) => activity)).toEqual([
    'waiting-permission',
    'waiting-input',
    'plan-ready',
    'failed',
    'interrupted',
    'working',
    'connecting',
    'done',
    'unknown',
  ]);

  const idleSummaries = [
    summary('idle-old', 'Idle old', { sortAt: '2026-09-01T00:00:00.000Z' }),
    summary('idle-new', 'Idle new', { tabId: 'idle-new-tab', sortAt: '2026-09-09T00:00:00.000Z' }),
  ];
  expect(collapsedAgentGroups(idleSummaries, {}, 'chat:idle-old')[0]?.keys).toEqual([
    'chat:idle-old',
    'chat:idle-new',
  ]);
});

test('collapsed completion receipts move acknowledged results to idle and expose a three-item limit', () => {
  const completed = summary('completed', 'Completed', {
    activity: 'done',
    completionId: 'completion-1',
  });
  const idle = Array.from({ length: 4 }, (_, index) =>
    summary(`idle-${index}`, `Idle ${index}`, { sortAt: `2026-09-0${index + 1}T00:00:00.000Z` }),
  );
  const unread = collapsedAgentGroups([completed, ...idle], {});
  expect(unread.map(({ activity }) => activity)).toEqual(['done', 'idle']);
  const acknowledged = collapsedAgentGroups([completed, ...idle], {
    'chat:completed': 'completion-1',
  });
  expect(acknowledged.map(({ activity }) => activity)).toEqual(['idle']);
  expect(acknowledged[0]!.keys).toHaveLength(5);
  expect(acknowledged[0]!.keys.slice(0, COLLAPSED_AGENT_GROUP_LIMIT)).toHaveLength(3);
  expect(acknowledged[0]!.keys.length - COLLAPSED_AGENT_GROUP_LIMIT).toBe(2);
});

test('history replay preserves a rename received while the first page is in flight', async () => {
  const response = deferred<AgentHistoryResult>();
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: async () => ({
        runtimeInstanceId: 'runtime-1',
        sequence: 1,
        items: [],
      }),
      getAgentHistory: () => response.promise,
    }),
    (next) => {
      state = next;
    },
  );
  await client.refresh();
  const request = client.load(workspaceId);
  await Promise.resolve();
  client.receive(event(2, summary('thread-1', 'Renamed'), false));
  response.resolve(result([summary('thread-1', 'Old')]));
  await request;
  expect(state[workspaceId]!.items[0]!.title).toBe('Renamed');
});

test('history refresh replaces archived rows after an invalidation', async () => {
  let state: Record<string, WorkspaceAgentNavigation> = {};
  let reads = 0;
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: async () => ({
        runtimeInstanceId: 'runtime-1',
        sequence: reads,
        items: [],
      }),
      getAgentHistory: async () => {
        reads++;
        return result(reads === 1 ? [summary('old')] : [summary('new')], reads);
      },
    }),
    (next) => {
      state = next;
    },
  );
  await client.load(workspaceId);
  client.receive({
    ...event(2),
    event: { ...event(2).event, changes: [{ operation: 'invalidate', workspaceId }] },
  });
  await until(() => state[workspaceId]!.items[0]?.threadId === 'new');
  expect(reads).toBe(2);
});

test('a mismatched history Runtime clears loading and retries automatically', async () => {
  let calls = 0;
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: async () => ({
        runtimeInstanceId: 'runtime-1',
        sequence: 1,
        items: [],
      }),
      getAgentHistory: async () => {
        calls++;
        return calls === 1
          ? { ...result([summary('stale')]), runtimeInstanceId: 'runtime-2' }
          : result([summary('fresh')]);
      },
    }),
    (next) => {
      state = next;
    },
  );
  await client.refresh();
  await client.load(workspaceId);
  await until(() => calls === 2 && state[workspaceId]?.loaded === true);
  expect(state[workspaceId]!.loading).toBe(false);
  expect(state[workspaceId]!.items.map((item) => item.threadId)).toEqual(['fresh']);
});

test('a restarted Runtime cannot overwrite the new snapshot with an older history response', async () => {
  const oldResult = deferred<AgentHistoryResult>();
  let instance = 'runtime-1';
  let reads = 0;
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: async () => ({
        runtimeInstanceId: instance,
        sequence: 1,
        items: [summary('active-thread', instance)],
      }),
      getAgentHistory: () =>
        ++reads === 1
          ? oldResult.promise
          : Promise.resolve({ ...result([summary('fresh-thread')]), runtimeInstanceId: instance }),
    }),
    (next) => {
      state = next;
    },
  );
  await client.refresh();
  const request = client.load(workspaceId);
  await Promise.resolve();
  instance = 'runtime-2';
  await client.restart();
  oldResult.resolve(result([summary('stale-thread')]));
  await request;
  expect(state[workspaceId]!.active[0]!.title).toBe('runtime-2');
  await until(() => state[workspaceId]!.loaded);
  expect(state[workspaceId]!.items.map((item) => item.threadId)).toEqual(['fresh-thread']);
});

test('snapshot buffer overflow triggers one fresh snapshot with a bounded journal', async () => {
  const first = deferred<AgentNavigationSnapshot>();
  let calls = 0;
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: () =>
        ++calls === 1
          ? first.promise
          : Promise.resolve({
              runtimeInstanceId: 'runtime-1',
              sequence: 1000,
              items: [summary('thread-1', 'Final')],
            }),
      getAgentHistory: async () => result(),
    }),
    (next) => {
      state = next;
    },
  );
  const request = client.refresh();
  for (let index = 2; index < 602; index++) {
    client.receive(event(index, summary('thread-1', `Title ${index}`)));
    expect(client.diagnostics().buffered).toBeLessThanOrEqual(512);
  }
  first.resolve({ runtimeInstanceId: 'runtime-1', sequence: 1, items: [] });
  await request;
  await client.refresh();
  expect(calls).toBe(2);
  expect(state[workspaceId]!.active[0]!.title).toBe('Final');
});

test('summary projections share one de-duplicated list', () => {
  const history = summary('shared', 'History');
  const live = { ...history, title: 'Live', sequence: 2, activity: 'working' as const };
  const navigation: WorkspaceAgentNavigation = {
    active: [live],
    items: [history],
    loaded: true,
    visibleCount: 8,
    nextCursor: null,
    loading: false,
  };
  expect(workspaceAgentNavigationSummaries({ [workspaceId]: navigation })).toEqual([live]);
  expect(agentNavigationRowCount(navigation)).toBe(1);
});

function EMPTY_NAVIGATION_FIXTURE(): WorkspaceAgentNavigation {
  return {
    active: [],
    items: [],
    loaded: false,
    visibleCount: 8,
    nextCursor: null,
    loading: false,
  };
}

/** Uses distinct descending identities so client ordering matches Runtime keyset ordering. */
function historyItems(count = 19) {
  return Array.from({ length: count }, (_, index) =>
    summary(`page-${String(count - index).padStart(3, '0')}`),
  );
}

function paginationFixture() {
  const items = historyItems();
  const reads: Array<import('@hearth/contracts').AgentHistoryRead> = [];
  let state: Record<string, WorkspaceAgentNavigation> = {};
  let historySequence = 1;
  const readPage = async (
    input: import('@hearth/contracts').AgentHistoryRead,
  ): Promise<AgentHistoryResult> => {
    const start = input.cursor
      ? items.findIndex((item) => item.threadId === input.cursor!.threadId) + 1
      : 0;
    const page = items.slice(start, start + 8);
    const last = page.at(-1)!;
    return {
      ...result(page, historySequence),
      nextCursor:
        start + 8 < items.length ? { sortAt: last.sortAt, threadId: last.threadId } : null,
    };
  };
  let read = readPage;
  const snapshots: WorkspaceAgentNavigation[] = [];
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: async () => ({
        runtimeInstanceId: 'runtime-1',
        sequence: 1,
        items: [],
      }),
      getAgentHistory: (input) => {
        reads.push(input);
        return read(input);
      },
    }),
    (next) => {
      state = next;
      if (next[workspaceId]) snapshots.push(next[workspaceId]);
    },
  );
  return {
    client,
    reads,
    readPage,
    snapshots,
    setSequence: (sequence: number) => {
      historySequence = sequence;
    },
    items,
    state: () => state[workspaceId]!,
    setRead: (next: typeof read) => {
      read = next;
    },
  };
}

test('expands one eight-row page, reaches the end, and reuses pages after collapse', async () => {
  const fixture = paginationFixture();
  const { client, reads, state } = fixture;
  await client.load(workspaceId);
  expect(state().items).toHaveLength(8);
  expect(reads[0]!.cursor).toBeUndefined();
  await client.expand(workspaceId);
  expect(state().items).toHaveLength(16);
  expect(reads[1]!.cursor?.threadId).toBe(fixture.items[7]!.threadId);
  await client.expand(workspaceId);
  expect(state().items).toHaveLength(19);
  expect(state().nextCursor).toBeNull();
  expect(agentNavigationRows(state()).at(-1)?.footer).toBe(true);
  await client.expand(workspaceId);
  expect(reads).toHaveLength(3);
  client.collapse(workspaceId);
  expect(agentNavigationVisibleSummaries(state())).toHaveLength(8);
  expect(state().items).toHaveLength(19);
  await client.expand(workspaceId);
  expect(agentNavigationVisibleSummaries(state())).toHaveLength(16);
  expect(reads).toHaveLength(3);
});

test('coalesces next-page clicks and never reopens after collapsing an in-flight page', async () => {
  const { client, reads, state, items, setRead } = paginationFixture();
  await client.load(workspaceId);
  const response = deferred<AgentHistoryResult>();
  setRead(() => response.promise);
  const first = client.expand(workspaceId);
  const repeated = client.expand(workspaceId);
  expect(first).toBe(repeated);
  await until(() => reads.length === 2);
  client.collapse(workspaceId);
  response.resolve({
    ...result(items.slice(8, 16)),
    nextCursor: { sortAt: timestamp, threadId: items[15]!.threadId },
  });
  await first;
  expect(state().visibleCount).toBe(8);
  expect(state().items).toHaveLength(16);
  expect(agentNavigationVisibleSummaries(state())).toHaveLength(8);
  await client.expand(workspaceId);
  expect(agentNavigationVisibleSummaries(state())).toHaveLength(16);
  expect(reads).toHaveLength(2);
});

test('next-page failure preserves rows and retry uses the same cursor and expansion count', async () => {
  const { client, reads, state, items, setRead } = paginationFixture();
  await client.load(workspaceId);
  setRead(async () => {
    throw new Error('Offline');
  });
  await client.expand(workspaceId);
  expect(state().items).toHaveLength(8);
  expect(state().error).toBe('Offline');
  setRead(async () => ({
    ...result(items.slice(8, 16)),
    nextCursor: { sortAt: timestamp, threadId: items[15]!.threadId },
  }));
  await client.retry(workspaceId);
  expect(reads[2]!.cursor).toEqual(reads[1]!.cursor);
  expect(state().visibleCount).toBe(16);
  expect(state().items).toHaveLength(16);
  expect(state().error).toBeUndefined();
});

test('appending preserves cached renames and removals already included in the next-page watermark', async () => {
  const { client, state, items, reads, setRead } = paginationFixture();
  await client.load(workspaceId);
  const response = deferred<AgentHistoryResult>();
  setRead(() => response.promise);
  const loading = client.expand(workspaceId);
  await until(() => reads.length === 2);
  client.receive(event(2, { ...items[0]!, title: 'Renamed', sequence: 2 }, false));
  client.receive({
    ...event(3),
    event: {
      ...event(3).event,
      changes: [{ operation: 'remove', workspaceId, key: `chat:${items[1]!.threadId}` }],
    },
  });
  response.resolve({ ...result(items.slice(8), 3), nextCursor: null });
  await loading;
  expect(state().items.find((item) => item.threadId === items[0]!.threadId)?.title).toBe('Renamed');
  expect(state().items.some((item) => item.threadId === items[1]!.threadId)).toBe(false);
});

test('invalidation rebuilds only visible pages and refreshes the pagination boundary', async () => {
  const { client, state, items, reads } = paginationFixture();
  await client.load(workspaceId);
  await client.expand(workspaceId);
  await client.expand(workspaceId);
  client.collapse(workspaceId);
  await client.expand(workspaceId);
  items.splice(0, 1);
  client.receive({
    ...event(2),
    event: { ...event(2).event, changes: [{ operation: 'invalidate', workspaceId }] },
  });
  await until(() => reads.length === 5 && !state().loading);
  expect(reads[3]!.cursor).toBeUndefined();
  expect(state().visibleCount).toBe(16);
  expect(state().items).toHaveLength(16);
  expect(state().items[0]!.threadId).toBe(items[0]!.threadId);
  expect(state().nextCursor?.threadId).toBe(items[15]!.threadId);
});

test('empty and exactly eight-row results expose no expansion footer', async () => {
  for (const count of [0, 8]) {
    const { client, setRead, state, items, reads } = paginationFixture();
    setRead(async () => result(items.slice(0, count)));
    await client.load(workspaceId);
    expect(agentNavigationRows(state()).filter((row) => row.footer)).toHaveLength(0);
    await client.expand(workspaceId);
    expect(reads).toHaveLength(1);
  }
});

test('initial-page failure retries from the first page without increasing the display window', async () => {
  const { client, state, reads, setRead, items } = paginationFixture();
  setRead(async () => {
    throw new Error('Unavailable');
  });
  await client.load(workspaceId);
  expect(state().loaded).toBe(false);
  expect(state().loading).toBe(false);
  expect(agentNavigationRows(state()).at(-1)?.footer).toBe(true);
  setRead(async () => result(items.slice(0, 8)));
  await client.retry(workspaceId);
  expect(reads.map((read) => read.cursor)).toEqual([undefined, undefined]);
  expect(state().visibleCount).toBe(8);
  expect(state().loaded).toBe(true);
  expect(state().error).toBeUndefined();
});

test('a repeated cursor stops pagination and preserves the previous page for retry', async () => {
  const { client, state, reads, setRead } = paginationFixture();
  await client.load(workspaceId);
  const boundary = state().nextCursor;
  setRead(async () => ({ ...result([]), nextCursor: boundary }));
  await client.expand(workspaceId);
  expect(reads).toHaveLength(2);
  expect(state().items).toHaveLength(8);
  expect(state().nextCursor).toEqual(boundary);
  expect(state().loading).toBe(false);
  expect(state().errorOperation).toBe('more');
});

test('Terminal rows do not consume Chat page slots and active older Chats remain visible', async () => {
  const { client, state, items } = paginationFixture();
  await client.load(workspaceId);
  const terminal = WorkspaceAgentSummarySchema.parse({
    ...summary('terminal'),
    kind: 'terminal',
    tabId: 'terminal-tab',
    paneId: 'pane',
    sessionId: null,
    statusSequence: 1,
  });
  client.receive(event(2, terminal));
  client.receive(event(3, { ...items.at(-1)!, activity: 'working' }));
  expect(
    agentNavigationVisibleSummaries(state()).filter((item) => item.kind === 'chat'),
  ).toHaveLength(9);
  expect(
    agentNavigationVisibleSummaries(state()).filter((item) => item.kind === 'terminal'),
  ).toHaveLength(1);
  await client.expand(workspaceId);
  expect(
    agentNavigationVisibleSummaries(state()).filter((item) => item.kind === 'chat'),
  ).toHaveLength(17);
  expect(state().visibleCount).toBe(16);
  client.collapse(workspaceId);
  expect(
    agentNavigationVisibleSummaries(state()).filter((item) => item.kind === 'chat'),
  ).toHaveLength(9);
});

test('older live events outside the loaded prefix cannot substitute for the next history page', async () => {
  const { client, state, reads, items } = paginationFixture();
  await client.load(workspaceId);
  for (let index = 0; index < 12; index++) {
    client.receive(
      event(
        index + 2,
        summary(`older-${index}`, 'Outside page', { sortAt: '2026-01-01T00:00:00.000Z' }),
        false,
      ),
    );
  }
  expect(state().items).toHaveLength(8);
  await client.expand(workspaceId);
  expect(reads).toHaveLength(2);
  expect(state().items.map((item) => item.threadId)).toEqual(
    items.slice(0, 16).map((item) => item.threadId),
  );
});

function invalidateHistory(sequence: number): AgentNavigationEnvelope {
  return {
    ...event(sequence),
    event: { ...event(sequence).event, changes: [{ operation: 'invalidate', workspaceId }] },
  };
}

function promoteHistoryChat(
  fixture: ReturnType<typeof paginationFixture>,
  index: number,
  sequence: number,
) {
  const previous = fixture.items.splice(index, 1)[0]!;
  const promoted = { ...previous, sortAt: '2026-10-22T00:00:00.000Z', sequence };
  fixture.items.unshift(promoted);
  fixture.setSequence(sequence);
  const upsert = event(sequence, promoted, true);
  fixture.client.receive({
    ...upsert,
    event: {
      ...upsert.event,
      changes: [...upsert.event.changes, { operation: 'invalidate', workspaceId }],
    },
  });
  return promoted;
}

test('an invalidation before the append request rebuilds from the first page', async () => {
  const fixture = paginationFixture();
  const { client, items, state, reads } = fixture;
  await client.load(workspaceId);
  const pending = client.expand(workspaceId);
  const archived = items.splice(2, 1)[0]!;
  const added = summary('newest', 'New offline Chat', { sortAt: '2026-10-22T00:00:00.000Z' });
  items.unshift(added);
  fixture.setSequence(2);
  client.receive(invalidateHistory(2));
  await pending;
  await until(() => !state().loading && state().items[0]?.threadId === added.threadId);
  expect(reads[1]!.cursor).toBeUndefined();
  expect(state().visibleCount).toBe(16);
  expect(state().items.some((item) => item.threadId === archived.threadId)).toBe(false);
  expect(state().items.map((item) => item.threadId)).toEqual(
    items.slice(0, 16).map((item) => item.threadId),
  );
});

test('second-page Chat promotion rebuilds two pages and preserves expansion without duplicates', async () => {
  const fixture = paginationFixture();
  const { client, reads, state } = fixture;
  await client.load(workspaceId);
  await client.expand(workspaceId);
  const promoted = promoteHistoryChat(fixture, 10, 2);
  expect(agentNavigationVisibleSummaries(state())[0]?.threadId).toBe(promoted.threadId);
  await until(() => reads.length === 4 && !state().loading);
  expect(reads[2]!.cursor).toBeUndefined();
  expect(state().visibleCount).toBe(16);
  expect(state().items.map((item) => item.threadId)).toEqual(
    fixture.items.slice(0, 16).map((item) => item.threadId),
  );
  expect(new Set(state().items.map((item) => item.threadId)).size).toBe(16);
  expect(state().nextCursor?.threadId).toBe(fixture.items[15]!.threadId);
  await client.expand(workspaceId);
  expect(state().items.map((item) => item.threadId)).toEqual(
    fixture.items.map((item) => item.threadId),
  );
});

test('promotion during an append discards the obsolete page before publishing and rebuilds the boundary', async () => {
  const fixture = paginationFixture();
  const { client, reads, readPage, state, snapshots } = fixture;
  await client.load(workspaceId);
  const response = deferred<AgentHistoryResult>();
  let pendingRead = true;
  fixture.setRead((input) => {
    if (!pendingRead) return readPage(input);
    pendingRead = false;
    return response.promise;
  });
  const loading = client.expand(workspaceId);
  await until(() => reads.length === 2);
  promoteHistoryChat(fixture, 10, 2);
  // This marker proves that the entire obsolete response is discarded, rather than merged then repaired.
  response.resolve({ ...result([summary('stale-page-only')]), nextCursor: null });
  await loading;
  await until(() => reads.length === 4 && !state().loading);
  expect(
    snapshots.some((snapshot) =>
      snapshot.items.some((item) => item.threadId === 'stale-page-only'),
    ),
  ).toBe(false);
  expect(reads[2]!.cursor).toBeUndefined();
  expect(state().visibleCount).toBe(16);
  expect(state().items.map((item) => item.threadId)).toEqual(
    fixture.items.slice(0, 16).map((item) => item.threadId),
  );
  expect(state().nextCursor?.threadId).toBe(fixture.items[15]!.threadId);
});

test('promoting a cached Chat after collapse refreshes one page and resumes at the new boundary', async () => {
  const fixture = paginationFixture();
  const { client, reads, state } = fixture;
  await client.load(workspaceId);
  await client.expand(workspaceId);
  client.collapse(workspaceId);
  const promoted = promoteHistoryChat(fixture, 10, 2);
  expect(agentNavigationVisibleSummaries(state())[0]?.threadId).toBe(promoted.threadId);
  await until(() => reads.length === 3 && !state().loading);
  expect(state().visibleCount).toBe(8);
  expect(state().items).toHaveLength(8);
  expect(state().nextCursor?.threadId).toBe(fixture.items[7]!.threadId);
  await client.expand(workspaceId);
  expect(reads[3]!.cursor?.threadId).toBe(fixture.items[7]!.threadId);
  expect(state().items.map((item) => item.threadId)).toEqual(
    fixture.items.slice(0, 16).map((item) => item.threadId),
  );
});

test('a second invalidation during a multi-page rebuild cannot publish mixed generations', async () => {
  const fixture = paginationFixture();
  const { client, reads, readPage, state, snapshots } = fixture;
  await client.load(workspaceId);
  await client.expand(workspaceId);
  const response = deferred<AgentHistoryResult>();
  let refreshPages = 0;
  fixture.setRead((input) => (++refreshPages === 2 ? response.promise : readPage(input)));
  promoteHistoryChat(fixture, 10, 2);
  await until(() => reads.length === 4);
  const removed = fixture.items.splice(3, 1)[0]!;
  fixture.setSequence(3);
  client.receive(invalidateHistory(3));
  response.resolve({ ...result([summary('mixed-generation-only')], 2), nextCursor: null });
  await until(() => reads.length === 6 && !state().loading);
  expect(
    snapshots.some((snapshot) =>
      snapshot.items.some((item) => item.threadId === 'mixed-generation-only'),
    ),
  ).toBe(false);
  expect(state().items.some((item) => item.threadId === removed.threadId)).toBe(false);
  expect(state().items.map((item) => item.threadId)).toEqual(
    fixture.items.slice(0, 16).map((item) => item.threadId),
  );
  expect(state().visibleCount).toBe(16);
});

test('an obsolete page error rebuilds the latest history instead of exposing a stale retry operation', async () => {
  const fixture = paginationFixture();
  const { client, reads, state, readPage } = fixture;
  await client.load(workspaceId);
  let fail!: (reason: Error) => void;
  const failure = new Promise<AgentHistoryResult>((_, reject) => {
    fail = reject;
  });
  let pendingRead = true;
  fixture.setRead((input) => {
    if (!pendingRead) return readPage(input);
    pendingRead = false;
    return failure;
  });
  const loading = client.expand(workspaceId);
  await until(() => reads.length === 2);
  promoteHistoryChat(fixture, 10, 2);
  fail(new Error('Old cursor was rejected'));
  await loading;
  await until(() => reads.length === 4 && !state().loading);
  expect(state().error).toBeUndefined();
  expect(state().errorOperation).toBeUndefined();
  expect(state().items.map((item) => item.threadId)).toEqual(
    fixture.items.slice(0, 16).map((item) => item.threadId),
  );
});

test('an obsolete page failure releases loading while a remote Workspace is unselected and resumes on return', async () => {
  const fixture = paginationFixture();
  const { client, reads, readPage, state } = fixture;
  let selected = true;
  client.setHistoryLoadPolicy(() => selected);
  await client.load(workspaceId);
  let rejectPage!: (reason: Error) => void;
  const failure = new Promise<AgentHistoryResult>((_, reject) => {
    rejectPage = reject;
  });
  let pendingRead = true;
  fixture.setRead((input) => {
    if (!pendingRead) return readPage(input);
    pendingRead = false;
    return failure;
  });
  const loading = client.expand(workspaceId);
  await until(() => reads.length === 2);
  promoteHistoryChat(fixture, 10, 2);
  selected = false;
  rejectPage(new Error('Disconnected'));
  await loading;
  expect(client.diagnostics().requests).toBe(0);
  expect(state().loading).toBe(false);
  expect(state().error).toBeUndefined();
  expect(reads).toHaveLength(2);
  selected = true;
  client.resumeHistoryLoads();
  await until(() => reads.length === 4 && !state().loading);
  expect(state().visibleCount).toBe(16);
  expect(state().items.map((item) => item.threadId)).toEqual(
    fixture.items.slice(0, 16).map((item) => item.threadId),
  );
});

test('switching away during a multi-page rebuild preserves the previous projection and resumes the full visible range', async () => {
  const fixture = paginationFixture();
  const { client, reads, state, readPage, snapshots } = fixture;
  let selected = true;
  client.setHistoryLoadPolicy(() => selected);
  await client.load(workspaceId);
  await client.expand(workspaceId);
  const response = deferred<AgentHistoryResult>();
  let pendingRead = true;
  fixture.setRead((input) => {
    if (!pendingRead) return readPage(input);
    pendingRead = false;
    return response.promise;
  });
  const archived = fixture.items.splice(3, 1)[0]!;
  fixture.setSequence(2);
  client.receive(invalidateHistory(2));
  await until(() => reads.length === 3);
  const pauseStart = snapshots.length;
  selected = false;
  response.resolve(await readPage({ workspaceId }));
  await until(() => client.diagnostics().requests === 0);
  expect(state().loading).toBe(false);
  expect(state().items).toHaveLength(16);
  expect(snapshots.slice(pauseStart).every((snapshot) => snapshot.items.length === 16)).toBe(true);
  expect(reads).toHaveLength(3);
  selected = true;
  client.resumeHistoryLoads();
  await until(() => reads.length === 5 && !state().loading);
  expect(reads[3]!.cursor).toBeUndefined();
  expect(state().visibleCount).toBe(16);
  expect(state().items.some((item) => item.threadId === archived.threadId)).toBe(false);
  expect(state().items.map((item) => item.threadId)).toEqual(
    fixture.items.slice(0, 16).map((item) => item.threadId),
  );
});

test('holds removed recent Chat space until a replacement page arrives without keeping it actionable', async () => {
  const fixture = paginationFixture();
  await fixture.client.load(workspaceId);
  const response = deferred<AgentHistoryResult>();
  fixture.setRead(() => response.promise);
  const removed = fixture.items.shift()!;
  fixture.setSequence(2);
  fixture.client.receive({
    runtimeInstanceId: 'runtime-1',
    sequence: 2,
    event: {
      type: 'agent.navigation.changed',
      eventId: 'remove-preview',
      createdAt: timestamp,
      changes: [
        { operation: 'remove', workspaceId, key: `chat:${removed.threadId}` },
        { operation: 'invalidate', workspaceId },
      ],
    },
  });
  const pending = fixture.state();
  expect(agentNavigationVisibleSummaries(pending)).toHaveLength(7);
  expect(agentNavigationRows(pending)).toHaveLength(9);
  expect(agentNavigationRows(pending).filter((row) => !row.summary && !row.footer)).toHaveLength(1);
  expect(agentNavigationSummaries(pending).some((item) => item.threadId === removed.threadId)).toBe(
    false,
  );
  await until(() => fixture.reads.length === 2);
  response.resolve(await fixture.readPage({ workspaceId }));
  await until(() => !fixture.state().loading);
  expect(agentNavigationVisibleSummaries(fixture.state())).toHaveLength(8);
  expect(agentNavigationRows(fixture.state())).toHaveLength(9);
  expect(fixture.state().pendingHistoryCount).toBeUndefined();
});

test('releases refill space after failure or exhaustion instead of retaining empty rows', async () => {
  for (const fail of [true, false]) {
    const fixture = paginationFixture();
    await fixture.client.load(workspaceId);
    const removed = fixture.items.shift()!;
    fixture.items.splice(7);
    fixture.setSequence(2);
    fixture.setRead(async () => {
      if (fail) throw new Error('offline');
      return fixture.readPage({ workspaceId });
    });
    fixture.client.receive({
      runtimeInstanceId: 'runtime-1',
      sequence: 2,
      event: {
        type: 'agent.navigation.changed',
        eventId: 'remove-preview',
        createdAt: timestamp,
        changes: [
          { operation: 'remove', workspaceId, key: `chat:${removed.threadId}` },
          { operation: 'invalidate', workspaceId },
        ],
      },
    });
    await until(() => fixture.reads.length === 2 && !fixture.state().loading);
    expect(fixture.state().pendingHistoryCount).toBeUndefined();
    expect(
      agentNavigationRows(fixture.state()).filter((row) => !row.summary && !row.footer),
    ).toHaveLength(0);
    expect(agentNavigationVisibleSummaries(fixture.state())).toHaveLength(7);
    expect(Boolean(fixture.state().error)).toBe(fail);
  }
});

test('live Chats extend a full window, survive refresh, and expand relative to its current size', async () => {
  const fixture = paginationFixture();
  await fixture.client.load(workspaceId);
  const original = agentNavigationVisibleSummaries(fixture.state()).map((item) => item.threadId);
  for (let sequence = 2; sequence <= 3; sequence++) {
    const created = summary(`new-${sequence}`, 'New Chat', {
      tabId: `tab-${sequence}`,
      sortAt: `2026-09-${10 + sequence}T00:00:00.000Z`,
    });
    fixture.items.unshift(created);
    fixture.setSequence(sequence);
    const envelope = event(sequence, created);
    envelope.event.changes.push({ operation: 'invalidate', workspaceId });
    fixture.client.receive(envelope);
    expect(fixture.state().visibleCount).toBe(8 + sequence - 1);
    await until(() => !fixture.state().loading && fixture.reads.length >= 1 + (sequence - 1) * 2);
    const visible = agentNavigationVisibleSummaries(fixture.state());
    expect(visible).toHaveLength(8 + sequence - 1);
    for (const id of original) expect(visible.some((item) => item.threadId === id)).toBe(true);
    expect(fixture.state().liveHistoryKeys).toHaveLength(sequence - 1);
  }
  const promoted = { ...fixture.items[5]!, sequence: 4, sortAt: '2026-10-01T00:00:00.000Z' };
  fixture.items.splice(5, 1);
  fixture.items.unshift(promoted);
  fixture.setSequence(4);
  const envelope = event(4, promoted);
  envelope.event.changes.push({ operation: 'invalidate', workspaceId });
  fixture.client.receive(envelope);
  await until(() => fixture.reads.length === 7 && !fixture.state().loading);
  expect(fixture.state().visibleCount).toBe(10);
  expect(agentNavigationVisibleSummaries(fixture.state())[0]!.threadId).toBe(promoted.threadId);
  await fixture.client.expand(workspaceId);
  expect(agentNavigationVisibleSummaries(fixture.state())).toHaveLength(18);
  fixture.client.collapse(workspaceId);
  expect(agentNavigationVisibleSummaries(fixture.state())).toHaveLength(8);
  expect(fixture.state().liveHistoryKeys).toBeUndefined();
});

test('removing a live preview releases its extra row without holding or refilling that slot', async () => {
  const fixture = paginationFixture();
  await fixture.client.load(workspaceId);
  const original = agentNavigationVisibleSummaries(fixture.state()).map((item) => item.threadId);
  const created = summary('temporary', 'New Chat', {
    tabId: 'preview',
    sortAt: '2026-10-01T00:00:00.000Z',
  });
  fixture.items.unshift(created);
  fixture.setSequence(2);
  const arrival = event(2, created);
  arrival.event.changes.push({ operation: 'invalidate', workspaceId });
  fixture.client.receive(arrival);
  await until(() => fixture.reads.length === 3 && !fixture.state().loading);
  expect(agentNavigationVisibleSummaries(fixture.state())).toHaveLength(9);
  fixture.items.shift();
  fixture.setSequence(3);
  fixture.client.receive({
    ...event(3),
    event: {
      ...event(3).event,
      changes: [
        { operation: 'remove', workspaceId, key: 'chat:temporary' },
        { operation: 'invalidate', workspaceId },
      ],
    },
  });
  expect(fixture.state().visibleCount).toBe(8);
  expect(fixture.state().pendingHistoryCount).toBeUndefined();
  expect(agentNavigationVisibleSummaries(fixture.state()).map((item) => item.threadId)).toEqual(
    original,
  );
  await until(() => fixture.reads.length === 4 && !fixture.state().loading);
  expect(
    agentNavigationRows(fixture.state()).filter((row) => !row.summary && !row.footer),
  ).toHaveLength(0);
});

test('promoting an already-visible active Chat preserves its extra visible row without growing on metadata updates', async () => {
  const fixture = paginationFixture();
  await fixture.client.load(workspaceId);
  const older = summary('older-active', 'Older Chat', {
    tabId: 'older-tab',
    sortAt: '2026-09-01T00:00:00.000Z',
  });
  fixture.client.receive(event(2, older));
  expect(fixture.state().visibleCount).toBe(8);
  expect(agentNavigationVisibleSummaries(fixture.state())).toHaveLength(9);
  fixture.client.receive(event(3, { ...older, sequence: 2, activity: 'working' }));
  fixture.client.receive(event(4, { ...fixture.items[0]!, sequence: 2 }));
  expect(fixture.state().visibleCount).toBe(8);
  fixture.client.receive(
    event(5, {
      ...older,
      sequence: 3,
      sortAt: '2026-10-01T00:00:00.000Z',
    }),
  );
  expect(fixture.state().visibleCount).toBe(9);
  expect(agentNavigationVisibleSummaries(fixture.state())).toHaveLength(9);
  expect(agentNavigationVisibleSummaries(fixture.state())[0]!.threadId).toBe('older-active');
});
