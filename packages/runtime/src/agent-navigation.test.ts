import { expect, test } from 'bun:test';
import { ChatThreadSchema, RuntimeInstanceIdSchema, WorkspaceIdSchema, type WorkspaceAgentSummary } from '@hearth/contracts';
import { createWorkspaceSession } from '@hearth/core';
import { AgentNavigation } from './agent-navigation';
import { RuntimeEventBus } from './event-bus';
import { ChatManager } from './chat-manager';

test('10,000 streamed deltas across 20 active threads never trigger global summary reads', async () => {
  const workspaceId = WorkspaceIdSchema.parse('stream-workspace');
  const workspace = createWorkspaceSession(workspaceId);
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('stream-runtime'));
  const createdAt = new Date(0).toISOString();
  const threads = Array.from({ length: 20 }, (_, index) => ChatThreadSchema.parse({ id: `stream-thread-${index}`, workspaceId, title: 'Stream', providerInstanceId: null, modelId: null, runtimeMode: 'approval-required', interactionMode: 'default', messageCount: 1, configurationLocked: true, status: 'running', activeTurnId: null, revision: 0, draft: '', createdAt, updatedAt: createdAt }));
  let reads = 0;
  let responseWrites = 0;
  let globalReads = 0;
  let workspaceReads = 0;
  const row = (thread: typeof threads[number]) => ({ thread, permission: false, input: false, planReady: false, lastResponseAt: createdAt, sortAt: createdAt });
  const storage = { navigation: {
    listActive: () => { globalReads++; return threads.map(row); },
    get: (id: string) => { reads++; return row(threads.find((thread) => thread.id === id)!); },
    setOpen: () => undefined, version: () => 1, refreshFacts: () => undefined,
    refreshResponse: () => { responseWrites++; },
  } };
  const chat = new ChatManager(storage as never, { listSettings: () => [] } as never, events);
  const navigation = new AgentNavigation(storage as never, events, {
    listWorkspaces: () => { workspaceReads++; return [workspace]; }, getWorkspace: () => workspace, onWorkspaceChanged: () => () => undefined,
  } as never, chat, { listAgentSummaries: () => [] } as never);
  let batches = 0;
  const unsubscribe = events.on(({ event }) => { if (event.type === 'agent.navigation.changed') batches++; });
  try {
    navigation.start();
    expect(navigation.snapshot().items.length).toBe(20);
    reads = 0; responseWrites = 0; globalReads = 0; workspaceReads = 0;
    for (let index = 0; index < 10_000; index++) {
      const thread = threads[index % threads.length]!;
      thread.revision++;
      events.publish({ type: 'chat.updated', eventId: `delta-${index}`, createdAt, workspaceId, threadId: thread.id, revision: thread.revision, status: 'running', summaryChange: 'response' });
    }
    expect(reads).toBe(0);
    expect(navigation.diagnostics().dirty).toBe(20);
    await Bun.sleep(320);
    expect(reads).toBe(20);
    expect(responseWrites).toBe(20);
    expect(globalReads).toBe(0);
    expect(workspaceReads).toBe(0);
    expect(batches).toBe(1);
    const completed = threads[0]!;
    completed.status = 'idle';
    events.publish({ type: 'chat.updated', eventId: 'settled', createdAt, workspaceId, threadId: completed.id, revision: ++completed.revision, status: 'idle', summaryChange: 'immediate' });
    expect(navigation.diagnostics().active).toBe(19);
    expect(batches).toBe(2);
  } finally { unsubscribe(); navigation.close(); chat.close(); events.close(); }
});

test('Runtime history cache keeps 500 recent projections independently from active entries', () => {
  const workspaceId = WorkspaceIdSchema.parse('cache-workspace');
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('cache-runtime'));
  const createdAt = new Date(0).toISOString();
  const workspace = createWorkspaceSession(workspaceId);
  let offset = 0;
  const navigation = new AgentNavigation({ navigation: {
    listActive: () => [], setOpen: () => undefined, version: () => 1,
    page: () => ({ rows: Array.from({ length: 50 }, () => ({ thread: { id: `cache-${offset++}`, workspaceId }, sortAt: createdAt })), version: 1, reset: false, startCursor: null }),
  } } as never, events, { listWorkspaces: () => [workspace], getWorkspace: () => workspace, onWorkspaceChanged: () => () => undefined } as never,
  { projectAgentSummary: ({ thread }: { thread: { id: string } }) => ({ kind: 'chat', threadId: thread.id, workspaceId, tabId: null } as WorkspaceAgentSummary) } as never,
  { listAgentSummaries: () => [] } as never);
  try {
    for (let index = 0; index < 40; index++) navigation.page({ workspaceId, limit: 50 });
    expect(navigation.diagnostics()).toEqual({ active: 0, recent: 500, dirty: 0 });
  } finally { navigation.close(); events.close(); }
});
