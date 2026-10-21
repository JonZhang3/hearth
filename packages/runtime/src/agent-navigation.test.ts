import { strict as assert } from 'node:assert';
import test from 'node:test';
import {
  ChatThreadSchema,
  RuntimeInstanceIdSchema,
  WorkspaceIdSchema,
  type BrowserTab,
  type WorkspaceAgentSummary,
  type WorkspaceSession,
} from '@hearth/contracts';
import { activateWorkspaceTab, createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';
import { AgentNavigation } from './agent-navigation';
import { RuntimeEventBus } from './event-bus';
import { ChatManager } from './chat-manager';

test('10,000 streamed deltas across 20 active threads never trigger global summary reads', async () => {
  const workspaceId = WorkspaceIdSchema.parse('stream-workspace');
  const workspace = createWorkspaceSession(workspaceId);
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('stream-runtime'));
  const createdAt = new Date(0).toISOString();
  const threads = Array.from({ length: 20 }, (_, index) =>
    ChatThreadSchema.parse({
      id: `stream-thread-${index}`,
      workspaceId,
      title: 'Stream',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    }),
  );
  let reads = 0;
  let responseWrites = 0;
  let globalReads = 0;
  let workspaceReads = 0;
  const sequences = new Map<string, number>();
  const row = (thread: (typeof threads)[number]) => ({
    thread,
    permission: false,
    input: false,
    planReady: false,
    lastResponseAt: createdAt,
    sortAt: createdAt,
  });
  const storage = {
    getChatThreadSequence: (threadId: string) => sequences.get(threadId) ?? 0,
    navigation: {
      listActive: () => {
        globalReads++;
        return threads.map(row);
      },
      listPage: () => ({ rows: threads.map(row).slice(0, 8), nextCursor: null }),
      get: (id: string) => {
        reads++;
        const thread = threads.find((thread) => thread.id === id);
        return thread ? row(thread) : undefined;
      },
      setOpen: () => undefined,
      version: () => 1,
      refreshFacts: () => undefined,
      refreshResponse: () => {
        responseWrites++;
      },
    },
  };
  const chat = new ChatManager(storage as never, { listSettings: () => [] } as never, events);
  const navigation = new AgentNavigation(
    storage as never,
    events,
    {
      listWorkspaces: () => {
        workspaceReads++;
        return [workspace];
      },
      getWorkspace: () => workspace,
      onWorkspaceChanged: () => () => undefined,
    } as never,
    chat,
    { listAgentSummaries: () => [] } as never,
  );
  let batches = 0;
  const unsubscribe = events.on(({ event }) => {
    if (event.type === 'agent.navigation.changed') batches++;
  });
  try {
    navigation.start();
    assert.equal(navigation.snapshot().items.length, 20);
    const listed = navigation.list({ workspaceId });
    assert.equal(listed.items.length, 8);
    reads = 0;
    responseWrites = 0;
    globalReads = 0;
    workspaceReads = 0;
    for (let index = 0; index < 10_000; index++) {
      const thread = threads[index % threads.length]!;
      sequences.set(thread.id, index + 1);
      events.publish({
        type: 'chat.updated',
        eventId: `delta-${index}`,
        createdAt,
        workspaceId,
        threadId: thread.id,
        sequence: index + 1,
        thread,
        summaryChange: 'response',
      });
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
    sequences.set(completed.id, 10_001);
    events.publish({
      type: 'chat.updated',
      eventId: 'settled',
      createdAt,
      workspaceId,
      threadId: completed.id,
      sequence: 10_001,
      thread: completed,
      summaryChange: 'immediate',
    });
    assert.equal(navigation.diagnostics().active, 19);
    assert.equal(batches, 2);
    threads.splice(threads.indexOf(completed), 1);
    events.publish({
      type: 'chat.removed',
      eventId: 'remove-closed',
      createdAt,
      workspaceId,
      threadId: completed.id,
    });
    assert.equal(
      navigation
        .list({ workspaceId })
        .items.some((item) => item.kind === 'chat' && item.threadId === completed.id),
      false,
    );
    assert.equal(batches, 3);
  } finally {
    unsubscribe();
    navigation.close();
    chat.close();
    events.close();
  }
});

test('unrelated Workspace layout and Tab activation changes skip Agent reconciliation', () => {
  const workspaceId = WorkspaceIdSchema.parse('unrelated-workspace-update');
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('unrelated-runtime'));
  const createdAt = new Date(0).toISOString();
  const first: BrowserTab = {
    id: 'browser-first',
    kind: 'browser',
    title: 'First',
    status: 'ready',
    workspaceId,
    url: 'about:blank',
    profileId: 'default',
    viewport: { mode: 'fill' },
    zoom: 1,
    colorScheme: 'system',
    createdAt,
  };
  const second: BrowserTab = { ...first, id: 'browser-second', title: 'Second' };
  const workspace = insertWorkspaceTab(
    insertWorkspaceTab(createWorkspaceSession(workspaceId), first),
    second,
  );
  let onWorkspaceChanged: ((session: WorkspaceSession) => void) | undefined;
  let terminalReconciliations = 0;
  let navigationEvents = 0;
  const navigation = new AgentNavigation(
    {
      navigation: {
        listActive: () => [],
        list: () => [],
        setOpen: () => undefined,
        version: () => 1,
      },
    } as never,
    events,
    {
      listWorkspaces: () => [workspace],
      getWorkspace: () => workspace,
      onWorkspaceChanged: (listener: (session: WorkspaceSession) => void) => {
        onWorkspaceChanged = listener;
        return () => undefined;
      },
    } as never,
    { projectAgentSummary: () => undefined } as never,
    {
      listAgentSummaries: () => {
        terminalReconciliations += 1;
        return [];
      },
    } as never,
  );
  const unsubscribe = events.on(({ event }) => {
    if (event.type === 'agent.navigation.changed') navigationEvents += 1;
  });
  try {
    navigation.start();
    onWorkspaceChanged?.(activateWorkspaceTab(workspace, first.id));
    onWorkspaceChanged?.({
      ...workspace,
      sidebar: { ...workspace.sidebar, width: workspace.sidebar.width + 20 },
    });

    assert.equal(terminalReconciliations, 1);
    assert.equal(navigationEvents, 0);
  } finally {
    unsubscribe();
    navigation.close();
    events.close();
  }
});

test('lists one bounded Chat page without retaining the complete Workspace projection', () => {
  const workspaceId = WorkspaceIdSchema.parse('list-workspace');
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('list-runtime'));
  const createdAt = new Date(0).toISOString();
  const workspace = createWorkspaceSession(workspaceId);
  const rows = Array.from({ length: 700 }, (_, index) => ({
    thread: { id: `list-${index}`, workspaceId },
    permission: false,
    input: false,
    planReady: false,
    lastResponseAt: createdAt,
    sortAt: createdAt,
  }));
  const navigation = new AgentNavigation(
    {
      navigation: {
        listActive: () => [],
        listPage: () => ({
          rows: rows.slice(0, 8),
          nextCursor: { sortAt: createdAt, threadId: rows[7]!.thread.id },
        }),
        setOpen: () => undefined,
        version: () => 1,
      },
    } as never,
    events,
    {
      listWorkspaces: () => [workspace],
      getWorkspace: () => workspace,
      onWorkspaceChanged: () => () => undefined,
    } as never,
    {
      projectAgentSummary: ({ thread }: { thread: { id: string } }) =>
        ({
          kind: 'chat',
          threadId: thread.id,
          workspaceId,
          tabId: null,
          title: thread.id,
          providerKind: null,
          providerInstanceId: null,
          modelId: null,
          activity: 'idle',
          createdAt,
          updatedAt: createdAt,
          sortAt: createdAt,
          lastResponseAt: createdAt,
          completionId: null,
          sequence: 1,
        }) as WorkspaceAgentSummary,
    } as never,
    { listAgentSummaries: () => [] } as never,
  );
  try {
    const result = navigation.list({ workspaceId });
    assert.equal(result.items.length, 8);
    assert.deepEqual(result.nextCursor, { sortAt: createdAt, threadId: rows[7]!.thread.id });
    assert.equal(navigation.diagnostics().recent, 8);
  } finally {
    navigation.close();
    events.close();
  }
});
