import { strict as assert } from 'node:assert';
import test from 'node:test';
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
    list: () => threads.map(row),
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
    assert.equal(navigation.snapshot().items.length, 20);
    const listed = navigation.list({ workspaceId });
    assert.equal(listed.items.length, 20);
    reads = 0; responseWrites = 0; globalReads = 0; workspaceReads = 0;
    for (let index = 0; index < 10_000; index++) {
      const thread = threads[index % threads.length]!;
      thread.revision++;
      events.publish({ type: 'chat.updated', eventId: `delta-${index}`, createdAt, workspaceId, threadId: thread.id, revision: thread.revision, status: 'running', summaryChange: 'response' });
    }
    assert.equal(reads, 0);
    assert.equal(navigation.diagnostics().dirty, 20);
    await new Promise((resolve) => setTimeout(resolve, 320));
    assert.equal(reads, 20);
    assert.equal(responseWrites, 20);
    assert.equal(globalReads, 0);
    assert.equal(workspaceReads, 0);
    assert.equal(batches, 1);
    const completed = threads[0]!;
    completed.status = 'idle';
    events.publish({ type: 'chat.updated', eventId: 'settled', createdAt, workspaceId, threadId: completed.id, revision: ++completed.revision, status: 'idle', summaryChange: 'immediate' });
    assert.equal(navigation.diagnostics().active, 19);
    assert.equal(batches, 2);
  } finally { unsubscribe(); navigation.close(); chat.close(); events.close(); }
});

test('lists all eligible Chat summaries in one ordered result and retains bounded runtime projections', () => {
  const workspaceId = WorkspaceIdSchema.parse('list-workspace');
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('list-runtime'));
  const createdAt = new Date(0).toISOString();
  const workspace = createWorkspaceSession(workspaceId);
  const rows = Array.from({ length: 700 }, (_, index) => ({ thread: { id: `list-${index}`, workspaceId }, permission: false, input: false, planReady: false, lastResponseAt: createdAt, sortAt: createdAt }));
  const navigation = new AgentNavigation({ navigation: {
    listActive: () => [], list: () => rows, setOpen: () => undefined, version: () => 1,
  } } as never, events, { listWorkspaces: () => [workspace], getWorkspace: () => workspace, onWorkspaceChanged: () => () => undefined } as never,
  { projectAgentSummary: ({ thread }: { thread: { id: string } }) => ({ kind: 'chat', threadId: thread.id, workspaceId, tabId: null, title: thread.id, providerKind: null, providerInstanceId: null, modelId: null, activity: 'idle', createdAt, updatedAt: createdAt, sortAt: createdAt, lastResponseAt: createdAt, completionId: null, revision: 1 } as WorkspaceAgentSummary) } as never,
  { listAgentSummaries: () => [] } as never);
  try {
    const result = navigation.list({ workspaceId });
    assert.equal(result.items.length, 700);
    assert.equal(navigation.diagnostics().recent, 500);
  } finally { navigation.close(); events.close(); }
});
