import { expect, test } from 'bun:test';
import { WorkspaceAgentSummarySchema, WorkspaceIdSchema, type AgentHistoryPage, type AgentNavigationEnvelope, type AgentNavigationSnapshot } from '@hearth/contracts';
import { AgentNavigationClient, type WorkspaceAgentNavigation } from '../src/renderer/store/agent-navigation';

/** Provides explicit control over IPC response order without timer-dependent assertions. */
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((accept) => { resolve = accept; });
  return { promise, resolve };
}
const workspaceId = WorkspaceIdSchema.parse('navigation-workspace');
const timestamp = '2026-09-10T00:00:00.000Z';
function summary(id: string, title = id) {
  return WorkspaceAgentSummarySchema.parse({ kind: 'chat', threadId: id, workspaceId, tabId: null, title, providerKind: 'codex', providerInstanceId: 'codex', modelId: 'model', activity: 'idle', createdAt: timestamp, updatedAt: timestamp, lastResponseAt: timestamp, completionId: null, revision: 1 });
}
function event(sequence: number, title: string, active = true): AgentNavigationEnvelope {
  return { runtimeInstanceId: 'runtime-1', sequence, event: { type: 'agent.navigation.changed', eventId: String(sequence), createdAt: timestamp, changes: [{ operation: 'upsert', summary: summary('thread-1', title), active }] } };
}
function page(items = [summary('thread-1')], version = 1): AgentHistoryPage {
  return { workspaceId, runtimeInstanceId: 'runtime-1', sequence: 1, items, version, reset: false, startCursor: null, nextCursor: null };
}

test('snapshot callers share one request and newer events survive snapshot replacement', async () => {
  const snapshot = deferred<AgentNavigationSnapshot>();
  let calls = 0;
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(() => ({ getAgentNavigationSnapshot: () => { calls++; return snapshot.promise; }, getAgentHistory: async () => page() }), (next) => { state = next; });
  const first = client.refresh();
  const second = client.refresh();
  expect(first).toBe(second);
  client.receive(event(2, 'Live title'));
  snapshot.resolve({ runtimeInstanceId: 'runtime-1', sequence: 1, items: [summary('thread-1', 'Old title')] });
  await first;
  expect(calls).toBe(1);
  expect(state[workspaceId]!.active[0]!.title).toBe('Live title');
});

test('history replay preserves a rename received while its page was in flight', async () => {
  const response = deferred<AgentHistoryPage>();
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(() => ({ getAgentNavigationSnapshot: async () => ({ runtimeInstanceId: 'runtime-1', sequence: 1, items: [] }), getAgentHistory: () => response.promise }), (next) => { state = next; });
  await client.refresh();
  const request = client.load(workspaceId);
  await Promise.resolve();
  client.receive(event(2, 'Renamed', false));
  response.resolve(page([summary('thread-1', 'Old')]));
  await request;
  expect(state[workspaceId]!.pages[0]!.items![0]!.title).toBe('Renamed');
});

test.each(['working', 'connecting', 'waiting-input', 'waiting-permission', 'plan-ready'] as const)('active navigation retains a closed Chat in %s until Runtime deactivates it', async (activity) => {
  const pending = { ...summary('thread-1'), activity };
  let state: Record<string, WorkspaceAgentNavigation> = {};
  let historyReads = 0;
  const client = new AgentNavigationClient(() => ({
    getAgentNavigationSnapshot: async () => ({ runtimeInstanceId: 'runtime-1', sequence: 1, items: [pending] }),
    getAgentHistory: async () => { historyReads++; return page(); },
  }), (next) => { state = next; });

  // Restored active entries must remain accessible without opening their history page.
  await client.refresh();
  expect(state[workspaceId]!.active).toEqual([pending]);
  expect(state[workspaceId]!.active[0]!.tabId).toBeNull();

  // Live updates must preserve Runtime membership even without a Tab binding.
  const update = event(2, 'Pending operation');
  update.event.changes = [{ operation: 'upsert', summary: { ...pending, title: 'Pending operation' }, active: true }];
  client.receive(update);
  expect(state[workspaceId]!.active).toHaveLength(1);
  expect(state[workspaceId]!.active[0]!.activity).toBe(activity);

  client.receive(event(3, 'Settled', false));
  expect(state[workspaceId]!.active).toHaveLength(0);
  expect(historyReads).toBe(0);
});

test('invalidated history never appends a page from the previous generation', async () => {
  const response = deferred<AgentHistoryPage>();
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(() => ({ getAgentNavigationSnapshot: async () => ({ runtimeInstanceId: 'runtime-1', sequence: 1, items: [] }), getAgentHistory: () => response.promise }), (next) => { state = next; });
  await client.refresh();
  const request = client.load(workspaceId);
  await Promise.resolve();
  client.receive({ ...event(2, 'Invalidated'), event: { ...event(2, 'Invalidated').event, changes: [{ operation: 'invalidate', workspaceId, version: 2 }] } });
  response.resolve(page());
  await request;
  expect(state[workspaceId]!.pages).toHaveLength(0);
  expect(state[workspaceId]!.version).toBe(2);
});

test('history cache bounds resident metadata and restores an evicted page by cursor', async () => {
  let state: Record<string, WorkspaceAgentNavigation> = {};
  let calls = 0;
  const client = new AgentNavigationClient(() => ({
    getAgentNavigationSnapshot: async () => ({ runtimeInstanceId: 'runtime-1', sequence: 1, items: [] }),
    getAgentHistory: async (input) => {
      calls++;
      const index = input.cursor ? Number(input.cursor.threadId.split('-').at(-1)) + 1 : 0;
      const items = Array.from({ length: 50 }, (_, offset) => summary(`history-${index + offset}`));
      return { ...page(items), startCursor: input.cursor ?? null, nextCursor: { version: 1, sortAt: timestamp, threadId: items.at(-1)!.kind === 'chat' ? (items.at(-1)! as Extract<typeof items[number], { kind: 'chat' }>).threadId : '' as never } };
    },
  }), (next) => { state = next; });
  await client.load(workspaceId);
  const firstId = state[workspaceId]!.pages[0]!.id;
  client.protect(firstId, true);
  for (let index = 0; index < 24; index++) await client.load(workspaceId, undefined, true);
  expect(client.diagnostics().pages).toBe(20);
  expect(client.diagnostics().rows).toBe(1000);
  expect(state[workspaceId]!.pages).toHaveLength(25);
  expect(state[workspaceId]!.pages[0]!.items).toHaveLength(50);
  const evicted = state[workspaceId]!.pages.find((slot) => !slot.items)!;
  expect(evicted.count).toBe(50);
  client.protect(evicted.id, true);
  await client.load(workspaceId, evicted.id);
  expect(state[workspaceId]!.pages.find((slot) => slot.id === evicted.id)!.items).toHaveLength(50);
  expect(client.diagnostics().pages).toBe(20);
  expect(calls).toBe(26);
});

test('history RPC concurrency stays at two across many Workspaces', async () => {
  const pending: Array<{ id: ReturnType<typeof WorkspaceIdSchema.parse>; result: ReturnType<typeof deferred<AgentHistoryPage>> }> = [];
  const client = new AgentNavigationClient(() => ({
    getAgentNavigationSnapshot: async () => ({ runtimeInstanceId: 'runtime-1', sequence: 1, items: [] }),
    getAgentHistory: (input) => { const result = deferred<AgentHistoryPage>(); pending.push({ id: input.workspaceId, result }); return result.promise; },
  }), () => undefined);
  await client.refresh();
  const requests = Array.from({ length: 8 }, (_, index) => client.load(WorkspaceIdSchema.parse(`workspace-${index}`)));
  await Promise.resolve(); await Promise.resolve();
  expect(pending).toHaveLength(2);
  for (let index = 0; index < requests.length; index++) {
    while (!pending[index]) await Promise.resolve();
    expect(client.diagnostics().requests).toBeLessThanOrEqual(2);
    pending[index]!.result.resolve({ ...page([]), workspaceId: pending[index]!.id });
    await requests[index];
  }
});

test('a restarted Runtime cannot be overwritten by an older history response', async () => {
  const oldPage = deferred<AgentHistoryPage>();
  let instance = 'runtime-1';
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(() => ({
    getAgentNavigationSnapshot: async () => ({ runtimeInstanceId: instance, sequence: 1, items: [summary('active-thread', instance)] }),
    getAgentHistory: () => oldPage.promise,
  }), (next) => { state = next; });
  await client.refresh();
  const request = client.load(workspaceId);
  await Promise.resolve();
  instance = 'runtime-2';
  await client.restart();
  oldPage.resolve(page([summary('stale-thread')]));
  await request;
  expect(state[workspaceId]!.active[0]!.title).toBe('runtime-2');
  expect(state[workspaceId]!.pages).toHaveLength(0);
});

test('snapshot buffer overflow triggers one fresh snapshot with a bounded journal', async () => {
  const first = deferred<AgentNavigationSnapshot>();
  let calls = 0;
  let state: Record<string, WorkspaceAgentNavigation> = {};
  const client = new AgentNavigationClient(() => ({
    getAgentNavigationSnapshot: () => ++calls === 1 ? first.promise : Promise.resolve({ runtimeInstanceId: 'runtime-1', sequence: 1000, items: [summary('thread-1', 'Final')] }),
    getAgentHistory: async () => page(),
  }), (next) => { state = next; });
  const request = client.refresh();
  for (let index = 2; index < 602; index++) {
    client.receive(event(index, `Title ${index}`));
    expect(client.diagnostics().buffered).toBeLessThanOrEqual(512);
  }
  first.resolve({ runtimeInstanceId: 'runtime-1', sequence: 1, items: [] });
  await request;
  await client.refresh();
  expect(calls).toBe(2);
  expect(state[workspaceId]!.active[0]!.title).toBe('Final');
});
