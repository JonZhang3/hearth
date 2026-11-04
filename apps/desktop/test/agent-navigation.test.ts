import { type AgentNavigationEnvelope, type WorkspaceAgentSummary } from '@hearth/contracts';
import { type WorkspaceAgentNavigation } from '../src/renderer/store/agent-navigation';

/** Provides explicit control over IPC response order without timer-dependent assertions. */
import { expect, test } from 'bun:test';
import {
  WorkspaceAgentSummarySchema,
  WorkspaceIdSchema,
  type AgentHistoryResult,
  type AgentNavigationSnapshot,
} from '@hearth/contracts';
import { AgentNavigationClient } from '../src/renderer/store/agent-navigation';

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
