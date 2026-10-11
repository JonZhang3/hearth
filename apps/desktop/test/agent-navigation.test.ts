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
  return { workspaceId, runtimeInstanceId: 'runtime-1', sequence, items };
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

test('loads the complete Workspace history in one request', async () => {
  let calls = 0;
  let inputWorkspace: string | undefined;
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const items = Array.from({ length: 65 }, (_, index) => summary(`history-${index}`));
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
  expect(state[workspaceId]!.items).toHaveLength(65);
  expect(state[workspaceId]!.loaded).toBe(true);
  expect(state[workspaceId]!.showAll).toBe(false);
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
  client.setShowAll(workspaceId, true);
  expect(
    agentNavigationSummaries(state[workspaceId]!).filter((item) => item.kind === 'chat'),
  ).toHaveLength(10);
  expect(agentNavigationRowCount(state[workspaceId]!)).toBe(10);
  client.setShowAll(workspaceId, false);
  expect(state[workspaceId]!.showAll).toBe(false);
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
    showAll: true,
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

test('row estimates include active Chat rows before the complete list loads', () => {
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

test('history replay preserves a rename received while the complete request is in flight', async () => {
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
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(
    () => ({
      getAgentNavigationSnapshot: async () => ({
        runtimeInstanceId: instance,
        sequence: 1,
        items: [summary('active-thread', instance)],
      }),
      getAgentHistory: () => oldResult.promise,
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
  expect(state[workspaceId]!.items).toHaveLength(0);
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
    showAll: false,
    loading: false,
  };
  expect(workspaceAgentNavigationSummaries({ [workspaceId]: navigation })).toEqual([live]);
  expect(agentNavigationRowCount(navigation)).toBe(1);
});

function EMPTY_NAVIGATION_FIXTURE(): WorkspaceAgentNavigation {
  return { active: [], items: [], loaded: false, showAll: false, loading: false };
}
