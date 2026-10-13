import { strict as assert } from 'node:assert';
import test from 'node:test';
import { randomUUID } from 'node:crypto';
import {
  ChatActivitySchema,
  ChatMessageSchema,
  ChatThreadSchema,
  ProviderInstanceConfigSchema,
  ProviderSessionSchema,
  RuntimeInstanceIdSchema,
  ThreadIdSchema,
  TurnIdSchema,
  WorkspaceIdSchema,
  WorkspaceSessionSchema,
  ProjectIdSchema,
} from '@hearth/contracts';
import { createWorkspaceSession } from '@hearth/core';
import { RuntimeStorage } from './storage.ts';
import { ChatManager } from './chat-manager.ts';
import { SessionSnapshotStore } from './session-store.ts';
import { RuntimeEventBus } from './event-bus.ts';
import type { ForkContextInput, NativeHistoryTranscript } from './provider-adapter.ts';
import { normalizeHistoryMessage } from './provider-history-normalizer.ts';
import { buildChatTimeline } from '../../../apps/desktop/src/renderer/features/chat/chat-timeline.ts';

const date = '2026-10-12T00:00:00.000Z';
function fixture(singleTurn = false, kind: 'codex' | 'claude' | 'opencode' | 'pi' = 'codex') {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('branch-project');
  const workspaceId = WorkspaceIdSchema.parse('branch-workspace');
  storage.saveProject({
    id: projectId,
    name: 'Branches',
    rootPath: '/tmp/hearth-branches',
    vcs: 'none',
    createdAt: date,
    updatedAt: date,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/hearth-branches',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  const config = ProviderInstanceConfigSchema.parse({
    instanceId: kind,
    kind,
    displayName: kind,
    enabled: true,
    binaryPath: kind,
  });
  storage.upsertProvider(config);
  let source = ChatThreadSchema.parse({
    id: 'source',
    workspaceId,
    title: 'Conversation',
    providerInstanceId: config.instanceId,
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    configurationLocked: true,
    status: 'idle',
    activeTurnId: null,
    messageCount: 0,
    nextOrdinal: 0,
    draft: 'Independent draft',
    createdAt: date,
    updatedAt: date,
  });
  storage.createChatThread(source);
  const messages = (
    singleTurn ? ['first', 'first reply'] : ['first', 'first reply', 'second', 'second reply']
  ).map((content, ordinal) =>
    ChatMessageSchema.parse({
      id: `message-${ordinal}`,
      threadId: source.id,
      turnId: `turn-${Math.floor(ordinal / 2)}`,
      ordinal,
      role: ordinal % 2 ? 'assistant' : 'user',
      content,
      status: 'done',
      createdAt: date,
      updatedAt: date,
    }),
  );
  for (const message of messages) {
    source = { ...storage.getChatThread(source.id)!, nextOrdinal: message.ordinal + 1 };
    storage.saveChatMessageProjection(source, message, randomUUID(), 'message.created');
  }
  source = storage.getChatThread(source.id)!;
  const base = createWorkspaceSession(workspaceId);
  const workspace = WorkspaceSessionSchema.parse({
    ...base,
    tabs: [
      {
        id: 'tab',
        kind: 'chat',
        title: source.title,
        status: 'ready',
        workspaceId,
        threadId: source.id,
        createdAt: date,
      },
    ],
    activeTabId: 'tab',
    tabGroups: base.tabGroups.map((group) => ({
      ...group,
      tabIds: ['tab'],
      activeTabId: 'tab',
      previewTabId: null,
    })),
  });
  storage.saveWorkspaceSessions([workspace]);
  const cursor = (id: string) =>
    kind === 'codex'
      ? { provider: kind, threadId: id }
      : kind === 'pi'
        ? { provider: kind, sessionId: id, sessionFile: `/tmp/${id}.jsonl` }
        : { provider: kind, sessionId: id };
  const session = ProviderSessionSchema.parse({
    threadId: source.id,
    providerInstanceId: config.instanceId,
    provider: kind,
    status: 'ready',
    cwd: '/tmp/hearth-branches',
    runtimeMode: 'provider-default',
    resumeCursor: cursor('native-source'),
    createdAt: date,
    updatedAt: date,
  });
  storage.saveSession(session);
  const native = (id: string, values = messages): NativeHistoryTranscript => ({
    session: { nativeSessionId: id, title: source.title, createdAt: date, updatedAt: date },
    resumeCursor: cursor(id),
    messages: values.map((message) => ({
      key: message.id,
      nativeTurnId: `native-${message.turnId}`,
      sourceOrdinal: message.ordinal,
      role: message.role,
      content: message.content,
      createdAt: date,
      providerRefs: { itemId: message.id, messageId: message.id, entryId: message.id },
    })),
    activities: [],
  });
  const histories = new Map([['native-source', native('native-source')]]);
  const forks: ForkContextInput[] = [];
  let rejectStart = false;
  const adapter = {
    kind,
    capabilities: { provider: kind, features: ['thread.fork'], resume: true },
    hasSession: () => true,
    readHistory: async (selected: { nativeSessionId: string }) =>
      histories.get(selected.nativeSessionId)!,
    forkContext: async (input: ForkContextInput) => {
      forks.push(input);
      const sourceCursor = storage.getSession(input.threadId)!.resumeCursor!;
      const history = histories.get(
        sourceCursor.provider === 'codex' ? sourceCursor.threadId : sourceCursor.sessionId,
      )!;
      const last =
        kind === 'codex'
          ? input.beforeTurnId
            ? history.messages.findIndex((message) => message.nativeTurnId === input.beforeTurnId)
            : history.messages.findLastIndex(
                (message) => message.nativeTurnId === input.lastTurnId,
              ) + 1
          : kind === 'opencode'
            ? input.exclusiveMessageId
              ? history.messages.findIndex(
                  (message) =>
                    (message.providerRefs?.messageId ?? message.key) === input.exclusiveMessageId,
                )
              : history.messages.length
            : kind === 'claude'
              ? history.messages.findLastIndex(
                  (message) =>
                    (message.providerRefs?.messageId ?? message.key) === input.inclusiveMessageId,
                ) + 1
              : input.position === 'before'
                ? history.messages.findIndex(
                    (message) => (message.providerRefs?.entryId ?? message.key) === input.entryId,
                  )
                : history.messages.findLastIndex(
                    (message) => (message.providerRefs?.entryId ?? message.key) === input.entryId,
                  ) + 1;
      const id = `native-${input.targetThreadId}`;
      histories.set(id, {
        ...history,
        session: { ...history.session, nativeSessionId: id },
        resumeCursor: cursor(id),
        messages: history.messages.slice(0, last).map((message) =>
          kind === 'claude'
            ? {
                ...message,
                key: `${id}-${message.key}`,
                providerRefs: {
                  ...message.providerRefs,
                  messageId: `${id}-${message.providerRefs?.messageId ?? message.key}`,
                  itemId: `${id}-${message.key}`,
                },
              }
            : message,
        ),
      });
      return { ...session, threadId: input.targetThreadId, resumeCursor: cursor(id) };
    },
    startSession: async (input: { threadId: string }) => {
      const id = `native-${input.threadId}`;
      histories.set(id, native(id, []));
      return { ...session, threadId: input.threadId, resumeCursor: cursor(id) };
    },
    sendTurn: async (input: { threadId: string; input: string }) => {
      if (rejectStart) throw new Error('Provider startup rejected');
      const cursor = storage.getSession(ThreadIdSchema.parse(input.threadId))!.resumeCursor!;
      const history = histories.get(
        cursor.provider === 'codex' ? cursor.threadId : cursor.sessionId,
      )!;
      history.messages.push({
        key: randomUUID(),
        nativeTurnId: 'new-turn',
        sourceOrdinal: history.messages.length,
        role: 'user',
        content: input.input,
        createdAt: date,
      });
      return { threadId: input.threadId, turnId: 'new-turn' };
    },
    stopSession: async () => {},
    interruptTurn: async () => {},
  };
  const providers = {
    list: () => [
      {
        instanceId: config.instanceId,
        kind,
        status: 'ready',
        models: [
          {
            id: 'model',
            name: 'Model',
            availability: 'available',
            reasoningEfforts: [],
            serviceTiers: [],
            reasoning: false,
            isDefault: true,
          },
        ],
        capabilities: adapter.capabilities,
      },
    ],
    get: () => adapter,
    listSettings: () => [],
    accountExists: () => true,
  };
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('branch-runtime'));
  const manager = new ChatManager(storage, providers as never, events);
  const sessions = new SessionSnapshotStore(storage);
  const input = {
    threadId: source.id,
    messageId: messages.at(-1)!.id,
    operationId: randomUUID(),
    targetGroupId: workspace.focusedGroupId,
    tabId: 'fork-tab',
  };
  return {
    storage,
    source,
    workspace,
    manager,
    sessions,
    input,
    messages,
    forks,
    histories,
    rejectStart: () => {
      rejectStart = true;
    },
    events,
    close: async () => {
      await manager.close();
      events.close();
      sessions.close();
      storage.close();
    },
  };
}

for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const) {
  test(`${kind} edits a compound imported user message at its native boundary and retains earlier blocks`, async () => {
    const f = fixture(false, kind);
    try {
      const user = f.messages[2]!;
      for (const message of [
        { ...user, id: 'first-text-block', content: 'retained block', ordinal: 2 },
        { ...user, content: 'last block', ordinal: 3 },
        { ...f.messages[3]!, ordinal: 4 },
      ])
        f.storage.saveChatMessageProjection(
          f.storage.getChatThread(f.source.id)!,
          ChatMessageSchema.parse(message),
          randomUUID(),
          'message.fixture',
        );
      const history = f.histories.get('native-source')!;
      const native = history.messages[2]!;
      history.messages = [
        ...history.messages.slice(0, 2),
        {
          ...native,
          key: 'native-block-0',
          content: 'retained block',
          sourceOrdinal: 2,
          providerRefs: {
            messageId: 'compound-user',
            entryId: 'compound-user',
            itemId: 'compound-user',
          },
        },
        {
          ...native,
          key: 'native-block-1',
          content: 'last block',
          sourceOrdinal: 3,
          providerRefs: {
            messageId: 'compound-user',
            entryId: 'compound-user',
            itemId: 'compound-user',
          },
        },
        { ...history.messages[3]!, sourceOrdinal: 4 },
      ];
      const fork = await f.manager.branch(f.input, f.sessions);
      assert.deepEqual(
        fork.snapshot.messages.map((message) => message.content),
        ['first', 'first reply', 'retained block', 'last block', 'second reply'],
      );
      const edited = await f.manager.branch(
        {
          ...f.input,
          operationId: randomUUID(),
          tabId: 'tab',
          messageId: user.id,
          edit: { content: 'revised block' },
        },
        f.sessions,
      );
      assert.deepEqual(
        edited.snapshot.messages.map((message) => message.content),
        ['first', 'first reply', 'retained block\nrevised block'],
      );
      assert.equal(f.storage.readChatPrefix(f.source.id).messages.length, 5);
      await f.manager.interrupt(edited.snapshot.thread.id);
    } finally {
      await f.close();
    }
  });
}

test('editing the first compound message starts empty context and retains earlier block context', async () => {
  const f = fixture(true, 'claude');
  try {
    const user = f.messages[0]!;
    const context = {
      id: randomUUID(),
      kind: 'terminal' as const,
      label: 'Terminal',
      text: 'build output',
    };
    for (const message of [
      {
        ...user,
        id: 'earlier-block',
        content: 'retained text',
        ordinal: 0,
        document: { version: 1, images: [], contexts: [context] },
      },
      { ...user, content: 'last block', ordinal: 1 },
      { ...f.messages[1]!, ordinal: 2 },
    ])
      f.storage.saveChatMessageProjection(
        f.storage.getChatThread(f.source.id)!,
        ChatMessageSchema.parse(message),
        randomUUID(),
        'message.fixture',
      );
    const history = f.histories.get('native-source')!;
    const original = history.messages[0]!;
    history.messages = [
      { ...original, key: 'first-block', content: 'retained text', sourceOrdinal: 0 },
      { ...original, key: 'last-block', content: 'last block', sourceOrdinal: 1 },
      { ...history.messages[1]!, sourceOrdinal: 2 },
    ];
    const edited = await f.manager.branch(
      { ...f.input, tabId: 'tab', messageId: user.id, edit: { content: 'replacement' } },
      f.sessions,
    );
    assert.equal(f.forks.length, 0);
    assert.equal(edited.snapshot.messages.length, 1);
    assert.equal(edited.snapshot.messages[0]!.content, 'retained text\nreplacement');
    assert.deepEqual(edited.snapshot.messages[0]!.document?.contexts, [context]);
    await f.manager.interrupt(edited.snapshot.thread.id);
  } finally {
    await f.close();
  }
});

test('mixed imported block projections and live messages resolve their native message boundary', async () => {
  const f = fixture(false, 'claude');
  try {
    for (const message of [
      { ...f.messages[0]!, content: 'left', ordinal: 0, itemId: 'native-left' },
      {
        ...f.messages[0]!,
        id: 'imported-right',
        content: 'right',
        ordinal: 1,
        itemId: 'native-right',
      },
      ...f.messages.slice(1).map((message) => ({ ...message, ordinal: message.ordinal + 1 })),
    ])
      f.storage.saveChatMessageProjection(
        f.storage.getChatThread(f.source.id)!,
        ChatMessageSchema.parse(message),
        randomUUID(),
        'message.fixture',
      );
    const history = f.histories.get('native-source')!;
    history.messages = [
      { ...history.messages[0]!, key: 'native-left', content: 'left', sourceOrdinal: 0 },
      { ...history.messages[0]!, key: 'native-right', content: 'right', sourceOrdinal: 1 },
      { ...history.messages[1]!, sourceOrdinal: 2 },
      { ...history.messages[2]!, key: 'live-left', content: 'live left', sourceOrdinal: 3 },
      { ...history.messages[2]!, key: 'live-right', content: 'live right', sourceOrdinal: 4 },
      { ...history.messages[3]!, sourceOrdinal: 5 },
    ];
    const edited = await f.manager.branch(
      { ...f.input, tabId: 'tab', messageId: f.messages[2]!.id, edit: { content: 'revised' } },
      f.sessions,
    );
    assert.deepEqual(
      edited.snapshot.messages.map((message) => message.content),
      ['left', 'right', 'first reply', 'revised'],
    );
    await f.manager.interrupt(edited.snapshot.thread.id);
  } finally {
    await f.close();
  }
});

test('a live single user projection can fork native history containing multiple text blocks', async () => {
  const f = fixture(false, 'claude');
  try {
    const history = f.histories.get('native-source')!;
    const original = history.messages[0]!;
    history.messages = [
      { ...original, key: 'part-0', content: 'first part', sourceOrdinal: 0 },
      { ...original, key: 'part-1', content: 'second part', sourceOrdinal: 1 },
      ...history.messages
        .slice(1)
        .map((message) => ({ ...message, sourceOrdinal: message.sourceOrdinal + 1 })),
    ];
    const edited = await f.manager.branch(
      { ...f.input, tabId: 'tab', messageId: f.messages[2]!.id, edit: { content: 'revised' } },
      f.sessions,
    );
    assert.equal(edited.snapshot.messages.at(-1)?.content, 'revised');
    assert.equal(edited.snapshot.messages[1]?.versionKey, f.messages[0]!.id);
    await f.manager.interrupt(edited.snapshot.thread.id);
  } finally {
    await f.close();
  }
});

for (const edit of [false, true]) {
  test(`${edit ? 'editing' : 'forking'} preserves coalesced tool history with repeated native keys`, async () => {
    const f = fixture();
    try {
      const history = f.histories.get('native-source')!;
      const call = normalizeHistoryMessage(
        'tool-call',
        'assistant',
        [{ type: 'tool_use', id: 'shared-tool-key', name: 'Read', input: { path: 'file.ts' } }],
        date,
        1,
      );
      const result = normalizeHistoryMessage(
        'tool-result',
        'user',
        [
          {
            type: 'tool_result',
            id: 'shared-tool-key',
            tool_use_id: 'shared-tool-key',
            content: 'file contents',
          },
        ],
        date,
        2,
      );
      history.activities = [...call.activities, ...result.activities].map((activity) => ({
        ...activity,
        nativeTurnId: 'native-turn-0',
      }));
      const branched = await f.manager.branch(
        edit
          ? { ...f.input, tabId: 'tab', messageId: f.messages[2]!.id, edit: { content: 'revised' } }
          : { ...f.input, messageId: f.messages[1]!.id },
        f.sessions,
      );
      const threadId = branched.snapshot.thread.id;
      const activity = f.storage.readChatPrefix(threadId).activities[0]!;
      assert.equal(f.storage.readChatPrefix(threadId).activities.length, 1);
      assert.equal(activity.toolCallId, 'shared-tool-key');
      assert.deepEqual(activity.payload.result, { structured: 'file contents' });
      const session = f.storage.getSession(threadId)!;
      assert.equal(session.resumeCursor?.provider, 'codex');
      const nativeId = (session.resumeCursor as { threadId: string }).threadId;
      assert.equal(
        f.storage.getProviderHistoryProjection(
          'codex',
          null,
          nativeId,
          'shared-tool-key',
          'activity',
        ),
        activity.id,
      );
      // Reconciliation must retain the fork's mapping and avoid duplicating the merged tool row.
      const messages = f.storage.readChatPrefix(threadId).messages.slice(0, 2);
      f.storage.importProviderHistory(
        'codex',
        nativeId,
        f.storage.getChatThread(threadId)!,
        session,
        messages.map((value, index) => ({ nativeKey: f.messages[index]!.id, value })),
        [{ nativeKeys: ['shared-tool-key', 'shared-tool-key'], value: activity }],
        date,
      );
      assert.equal(f.storage.readChatPrefix(threadId).activities.length, 1);
      assert.equal(f.storage.readChatPrefix(f.source.id).messages.length, 4);
    } finally {
      await f.close();
    }
  });
}

for (const matchingItemIds of [true, false]) {
  test(`fork preserves repeated tool call identities across Turns (${matchingItemIds ? 'native item' : 'Turn fallback'} matching)`, async () => {
    const f = fixture();
    try {
      const originals = [0, 1].map((index) =>
        ChatActivitySchema.parse({
          id: `activity-${index}`,
          threadId: f.source.id,
          turnId: `turn-${index}`,
          logicalTurnId: `turn-${index}`,
          itemId: `source-tool-${index}`,
          toolCallId: 'reused-call',
          ordinal: index * 2 + 1,
          kind: 'tool',
          eventType: 'tool.completed',
          status: index === 0 ? 'done' : 'failed',
          title: 'Read',
          detail: `output-${index}`,
          payload: { toolName: 'Read', input: { path: `${index}.ts` } },
          createdAt: `2026-10-12T00:00:0${index + 1}.000Z`,
          updatedAt: `2026-10-12T00:00:0${index + 3}.000Z`,
        }),
      );
      for (const activity of originals)
        f.storage.saveChatActivityProjection(
          f.storage.getChatThread(f.source.id)!,
          activity,
          randomUUID(),
        );
      f.histories.get('native-source')!.activities = originals.map((activity, index) => ({
        key: `native-tool-${index}`,
        nativeTurnId: `native-turn-${index}`,
        sourceOrdinal: activity.ordinal,
        kind: 'tool',
        status: 'done',
        title: 'Read',
        toolCallId: activity.toolCallId,
        providerRefs: {
          itemId: matchingItemIds ? `source-tool-${index}` : `fork-tool-${index}`,
        },
        createdAt: date,
      }));
      const branched = await f.manager.branch(f.input, f.sessions);
      const copied = f.storage.readChatPrefix(branched.snapshot.thread.id).activities;
      assert.equal(copied.length, 2);
      for (const [index, original] of originals.entries()) {
        const activity = copied.find(
          (value) => value.itemId === (matchingItemIds ? original.itemId : `fork-tool-${index}`),
        )!;
        assert.equal(activity.detail, original.detail);
        assert.deepEqual(activity.payload, { ...original.payload, historical: true });
        assert.equal(activity.createdAt, original.createdAt);
        assert.equal(activity.updatedAt, original.updatedAt);
        assert.equal(activity.status, original.status);
      }
    } finally {
      await f.close();
    }
  });
}

test('forks retain measured Turn duration after native timestamps change and later work replaces latestTurn', async () => {
  const f = fixture(true, 'claude');
  try {
    const startedAt = '2026-10-12T00:00:01.000Z';
    const completedAt = '2026-10-12T00:00:52.000Z';
    f.storage.saveChatThread({
      ...f.source,
      latestTurn: {
        turnId: f.messages[0]!.turnId!,
        state: 'done',
        requestedAt: date,
        startedAt,
        completedAt,
        assistantMessageId: f.messages[1]!.id,
      },
    });
    const native = f.histories.get('native-source')!;
    native.messages[1]!.createdAt = '2026-10-12T00:00:00.010Z';
    const duration = (snapshot: ReturnType<typeof f.manager.get>) => {
      const message = snapshot.messages[1]!;
      const fold = buildChatTimeline(snapshot).find(
        (row) =>
          row.type === 'turn-fold' && row.turnId === (message.logicalTurnId ?? message.turnId),
      );
      assert.equal(fold?.type, 'turn-fold');
      return fold?.type === 'turn-fold' ? fold.durationMs : undefined;
    };
    assert.equal(duration(f.manager.get(f.source.id)), 51_000, 'source duration');
    const branched = await f.manager.branch(f.input, f.sessions);
    assert.equal(branched.snapshot.thread.latestTurn, null);
    assert.equal(duration(branched.snapshot), 51_000, 'fork duration');
    assert.equal(branched.snapshot.messages[1]!.createdAt, f.messages[1]!.createdAt);
    assert.deepEqual(branched.snapshot.messages[1]!.turnTiming, { startedAt, completedAt });
    f.storage.saveChatThread({
      ...branched.snapshot.thread,
      latestTurn: {
        turnId: TurnIdSchema.parse('later-turn'),
        state: 'done',
        requestedAt: completedAt,
        startedAt: completedAt,
        completedAt,
        assistantMessageId: null,
      },
    });
    assert.equal(
      duration(f.manager.get(branched.snapshot.thread.id)),
      51_000,
      'continued fork duration',
    );
    const refork = await f.manager.branch(
      {
        ...f.input,
        threadId: branched.snapshot.thread.id,
        messageId: branched.snapshot.messages[1]!.id,
        tabId: 'refork-tab',
        operationId: randomUUID(),
      },
      f.sessions,
    );
    assert.equal(duration(refork.snapshot), 51_000, 'refork duration');
  } finally {
    await f.close();
  }
});

test('editing preserves historical message timing for earlier completed Turns', async () => {
  const f = fixture();
  try {
    const reply = { ...f.messages[1]!, updatedAt: '2026-10-12T00:00:30.000Z' };
    f.storage.saveChatMessageProjection(f.source, reply, randomUUID(), 'message.updated');
    const edited = await f.manager.branch(
      {
        ...f.input,
        tabId: 'tab',
        messageId: f.messages[2]!.id,
        edit: { content: 'revised' },
      },
      f.sessions,
    );
    const fold = buildChatTimeline(edited.snapshot).find((row) => row.type === 'turn-fold');
    assert.equal(fold?.type === 'turn-fold' ? fold.durationMs : null, 30_000);
    assert.equal(edited.snapshot.messages[1]!.updatedAt, reply.updatedAt);
  } finally {
    await f.close();
  }
});

test('identical assistant replies in separate Turns retain their own timing when forked', async () => {
  const f = fixture();
  try {
    for (const index of [1, 3]) {
      f.storage.saveChatMessageProjection(
        f.storage.getChatThread(f.source.id)!,
        {
          ...f.messages[index]!,
          content: 'Same reply',
          updatedAt: index === 1 ? '2026-10-12T00:00:30.000Z' : '2026-10-12T00:00:52.000Z',
        },
        randomUUID(),
        'message.updated',
      );
      f.histories.get('native-source')!.messages[index]!.content = 'Same reply';
    }
    f.storage.saveChatThread({
      ...f.storage.getChatThread(f.source.id)!,
      latestTurn: {
        turnId: f.messages[2]!.turnId!,
        state: 'done',
        requestedAt: date,
        startedAt: '2026-10-12T00:00:01.000Z',
        completedAt: '2026-10-12T00:00:52.000Z',
        assistantMessageId: f.messages[3]!.id,
      },
    });
    const branched = await f.manager.branch(f.input, f.sessions);
    const folds = buildChatTimeline(branched.snapshot).filter((row) => row.type === 'turn-fold');
    assert.deepEqual(
      folds.map((row) => row.durationMs),
      [30_000, 51_000],
    );
    assert.equal(branched.snapshot.messages[1]!.versionKey, f.messages[1]!.id);
    assert.equal(branched.snapshot.messages[3]!.versionKey, f.messages[3]!.id);
  } finally {
    await f.close();
  }
});

test('forks a completed historical turn with the exact native prefix and a pinned independent Tab', async () => {
  const f = fixture();
  try {
    const result = await f.manager.branch({ ...f.input, messageId: f.messages[1]!.id }, f.sessions);
    assert.equal(f.forks[0]?.lastTurnId, 'native-turn-0');
    assert.deepEqual(
      result.snapshot.messages.map((message) => message.content),
      ['first', 'first reply'],
    );
    assert.equal(result.workspaceSession.tabs.length, 2);
    assert.equal(f.storage.getChatThread(f.source.id)?.draft, 'Independent draft');
    assert.deepEqual(
      f.storage.readChatPrefix(f.source.id).messages.map((message) => message.content),
      ['first', 'first reply', 'second', 'second reply'],
    );
    const replay = await f.manager.branch({ ...f.input, messageId: f.messages[1]!.id }, f.sessions);
    assert.equal(replay.snapshot.thread.id, result.snapshot.thread.id);
    assert.equal(f.forks.length, 1);
  } finally {
    await f.close();
  }
});

for (const title of [
  'x'.repeat(153),
  'x'.repeat(154),
  'x'.repeat(160),
  `${'x'.repeat(152)}😀xxxxxx`,
]) {
  test(`fork accepts a ${title.length}-unit title${title.includes('😀') ? ' with an emoji at the truncation boundary' : ''}`, async () => {
    const f = fixture();
    try {
      f.storage.saveChatThread({ ...f.source, title });
      const result = await f.manager.branch(f.input, f.sessions);
      const expected = `${'x'.repeat(title.includes('😀') ? 152 : 153)} (fork)`;
      assert.equal(result.snapshot.thread.title, expected);
      assert.equal(
        result.workspaceSession.tabs.find((tab) => tab.id === f.input.tabId)?.title,
        expected,
      );
      assert.equal(f.storage.getChatThread(f.source.id)?.title, title);
      const refork = await f.manager.branch(
        {
          ...f.input,
          threadId: result.snapshot.thread.id,
          messageId: result.snapshot.messages.at(-1)!.id,
          operationId: randomUUID(),
          tabId: 'refork-tab',
        },
        f.sessions,
      );
      assert.ok(refork.snapshot.thread.title.length <= 160);
      assert.ok(refork.snapshot.thread.title.endsWith(' (fork)'));
    } finally {
      await f.close();
    }
  });
}

test('editing branches before the latest user message while preserving the old response and draft', async () => {
  const f = fixture();
  try {
    const result = await f.manager.branch(
      { ...f.input, tabId: 'tab', messageId: f.messages[2]!.id, edit: { content: 'revised' } },
      f.sessions,
    );
    assert.equal(f.forks[0]?.beforeTurnId, 'native-turn-1');
    assert.deepEqual(
      result.snapshot.messages.map((message) => message.content),
      ['first', 'first reply', 'revised'],
    );
    assert.equal(result.workspaceSession.tabs.length, 1);
    assert.equal(result.workspaceSession.tabs[0]?.id, 'tab');
    assert.equal(f.storage.getChatThread(f.source.id)?.draft, 'Independent draft');
    assert.equal(f.storage.readChatPrefix(f.source.id).messages.at(-1)?.content, 'second reply');
    assert.equal(result.snapshot.versions?.[0]?.choices.length, 2);
    await f.manager.interrupt(result.snapshot.thread.id);
    const original = await f.manager.selectVersion(
      {
        threadId: result.snapshot.thread.id,
        messageKey: f.messages[2]!.id,
        variantThreadId: f.source.id,
      },
      f.sessions,
    );
    assert.equal(original.snapshot.thread.id, f.source.id);
    assert.equal(original.snapshot.messages.at(-1)?.content, 'second reply');
    assert.equal(f.storage.navigation.list(f.source.workspaceId).length, 1);
  } finally {
    await f.close();
  }
});

test('startup failure restores the original binding and retains the independent edit draft', async () => {
  const f = fixture();
  try {
    f.manager.updateEditDraft({
      threadId: f.source.id,
      draft: { messageId: f.messages[2]!.id, content: 'revised' },
    });
    f.rejectStart();
    await assert.rejects(
      f.manager.branch(
        { ...f.input, tabId: 'tab', messageId: f.messages[2]!.id, edit: { content: 'revised' } },
        f.sessions,
      ),
      /could not start/,
    );
    assert.equal(f.sessions.getWorkspace(f.source.workspaceId).tabs[0]?.kind, 'chat');
    assert.equal(
      (f.sessions.getWorkspace(f.source.workspaceId).tabs[0] as { threadId: string }).threadId,
      f.source.id,
    );
    assert.equal(f.storage.getChatThread(f.source.id)?.editDraft?.content, 'revised');
    assert.equal(f.storage.getChatThread(f.source.id)?.draft, 'Independent draft');
  } finally {
    await f.close();
  }
});

test('rejects stale edits, mid-turn boundaries and active tasks without native side effects', async () => {
  const f = fixture();
  try {
    await assert.rejects(
      f.manager.branch(
        { ...f.input, tabId: 'tab', messageId: f.messages[0]!.id, edit: { content: 'stale' } },
        f.sessions,
      ),
      /valid conversation boundary/,
    );
    f.storage.saveChatThread({ ...f.source, status: 'running' });
    await assert.rejects(f.manager.branch(f.input, f.sessions), /Stop the active task/);
    assert.equal(f.forks.length, 0);
  } finally {
    await f.close();
  }
});

test('successive edits preserve independently selectable conversation continuations', async () => {
  const f = fixture();
  try {
    const first = await f.manager.branch(
      {
        ...f.input,
        tabId: 'tab',
        messageId: f.messages[2]!.id,
        edit: { content: 'first revision' },
      },
      f.sessions,
    );
    await f.manager.interrupt(first.snapshot.thread.id);
    const last = f.storage.readChatPrefix(first.snapshot.thread.id).messages.at(-1)!;
    const second = await f.manager.branch(
      {
        ...f.input,
        operationId: randomUUID(),
        tabId: 'tab',
        threadId: first.snapshot.thread.id,
        messageId: last.id,
        edit: { content: 'second revision' },
      },
      f.sessions,
    );
    await f.manager.interrupt(second.snapshot.thread.id);
    assert.equal(second.snapshot.versions?.[0]?.choices.length, 3);
    const original = await f.manager.selectVersion(
      {
        threadId: second.snapshot.thread.id,
        messageKey: f.messages[2]!.id,
        variantThreadId: f.source.id,
      },
      f.sessions,
    );
    assert.equal(original.snapshot.messages.at(-1)?.content, 'second reply');
    const revised = await f.manager.selectVersion(
      {
        threadId: f.source.id,
        messageKey: f.messages[2]!.id,
        variantThreadId: first.snapshot.thread.id,
      },
      f.sessions,
    );
    assert.equal(revised.snapshot.messages.at(-1)?.content, 'first revision');
    assert.equal(f.storage.navigation.list(f.source.workspaceId).length, 1);
  } finally {
    await f.close();
  }
});

test('deleting the visible Chat removes its versions and preserves an independent fork', async () => {
  const f = fixture();
  try {
    const fork = await f.manager.branch(f.input, f.sessions);
    const edit = await f.manager.branch(
      {
        ...f.input,
        operationId: randomUUID(),
        tabId: 'tab',
        messageId: f.messages[2]!.id,
        edit: { content: 'revised' },
      },
      f.sessions,
    );
    await f.manager.interrupt(edit.snapshot.thread.id);
    const removed: string[] = [];
    const unsubscribe = f.events.on(({ event }) => {
      if (event.type === 'chat.removed') removed.push(event.threadId);
    });
    await f.manager.manage({ action: 'remove', threadId: edit.snapshot.thread.id }, f.sessions);
    unsubscribe();
    assert.deepEqual(new Set(removed), new Set([f.source.id, edit.snapshot.thread.id]));
    assert.equal(f.storage.getChatThread(f.source.id), undefined);
    assert.equal(f.storage.getChatThread(edit.snapshot.thread.id), undefined);
    assert.ok(f.storage.getChatThread(fork.snapshot.thread.id));
    assert.equal(f.sessions.getWorkspace(f.source.workspaceId).tabs.length, 1);
  } finally {
    await f.close();
  }
});

test('operation identifiers cannot be reused for different fork requests', async () => {
  const f = fixture();
  try {
    await f.manager.branch(f.input, f.sessions);
    await assert.rejects(
      f.manager.branch({ ...f.input, messageId: f.messages[1]!.id }, f.sessions),
      /different request/,
    );
    assert.equal(f.forks.length, 1);
  } finally {
    await f.close();
  }
});

test('editing the first user message starts an empty native context', async () => {
  const f = fixture(true);
  try {
    const result = await f.manager.branch(
      {
        ...f.input,
        tabId: 'tab',
        messageId: f.messages[0]!.id,
        edit: { content: 'replacement', document: { version: 1, contexts: [], images: [] } },
      },
      f.sessions,
    );
    assert.equal(f.forks.length, 0);
    assert.deepEqual(
      result.snapshot.messages.map((message) => message.content),
      ['replacement'],
    );
    assert.deepEqual(result.snapshot.messages[0]!.document, {
      version: 1,
      contexts: [],
      images: [],
    });
    assert.equal(f.storage.readChatPrefix(f.source.id).messages.at(-1)?.content, 'first reply');
  } finally {
    await f.close();
  }
});

test('restart restores the source of an edit that never reached Provider startup', async () => {
  const f = fixture();
  try {
    const result = await f.manager.branch(
      { ...f.input, tabId: 'tab', messageId: f.messages[2]!.id, edit: { content: 'revised' } },
      f.sessions,
    );
    await f.manager.interrupt(result.snapshot.thread.id);
    const child = f.storage.getChatThread(result.snapshot.thread.id)!;
    const user = f.storage.readChatPrefix(child.id).messages.at(-1)!;
    f.storage.saveChatMessageProjection(
      child,
      { ...user, turnId: undefined, logicalTurnId: undefined },
      randomUUID(),
      'message.fixture',
    );
    f.storage.saveChatThread({
      ...f.storage.getChatThread(f.source.id)!,
      editDraft: { messageId: f.messages[2]!.id, content: 'revised' },
    });
    f.storage.saveChatThread({
      ...f.storage.getChatThread(child.id)!,
      branchSubmission: {
        dispatched: false,
        sourceThreadId: f.source.id,
        messageId: user.id,
        messageKey: f.messages[2]!.id,
        content: user.content,
      },
    });
    await f.manager.start(f.sessions);
    assert.equal(
      (f.sessions.getWorkspace(f.source.workspaceId).tabs[0] as { threadId: string }).threadId,
      f.source.id,
    );
    assert.equal(f.storage.getChatThread(f.source.id)?.editDraft?.content, 'revised');
    assert.equal(f.storage.getChatThread(child.id)?.branch?.active, false);
    assert.equal(f.storage.getChatThread(child.id)?.branchSubmission, undefined);
    assert.equal(f.storage.getChatMessage(user.id)?.status, 'failed');
  } finally {
    await f.close();
  }
});

for (const kind of ['claude', 'opencode', 'pi'] as const) {
  test(`${kind} forks through a completed response and remaps the edited message boundary`, async () => {
    const f = fixture(false, kind);
    try {
      const fork = await f.manager.branch({ ...f.input, messageId: f.messages[1]!.id }, f.sessions);
      assert.deepEqual(
        fork.snapshot.messages.map((message) => message.content),
        ['first', 'first reply'],
      );
      const edit = await f.manager.branch(
        {
          ...f.input,
          operationId: randomUUID(),
          tabId: 'tab',
          messageId: f.messages[2]!.id,
          edit: { content: 'revised' },
        },
        f.sessions,
      );
      assert.deepEqual(
        edit.snapshot.messages.map((message) => message.content),
        ['first', 'first reply', 'revised'],
      );
      assert.equal(edit.snapshot.messages[0]!.versionKey, f.messages[0]!.id);
      if (kind === 'claude') assert.notEqual(edit.snapshot.messages[0]!.itemId, f.messages[0]!.id);
      await f.manager.interrupt(edit.snapshot.thread.id);
    } finally {
      await f.close();
    }
  });
}

test('source-owned native context assets stay reachable after the source Chat is removed', async () => {
  const f = fixture();
  try {
    const imageId = randomUUID();
    const fileId = randomUUID();
    const forkId = ThreadIdSchema.parse('independent-assets');
    f.storage.createChatThread({
      ...f.source,
      id: forkId,
      draft: '',
      contextAttachmentReferences: [
        { threadId: f.source.id, imageIds: [imageId], fileIds: [fileId] },
      ],
    });
    f.storage.removeChat(f.source.id, createWorkspaceSession(f.source.workspaceId));
    assert.equal(f.storage.getChatThread(f.source.id), undefined);
    assert.ok(
      f.storage
        .listChatAttachmentReferences()
        .some(
          (reference) =>
            reference.threadId === f.source.id &&
            reference.imageIds.includes(imageId) &&
            reference.fileIds.includes(fileId),
        ),
    );
    f.storage.removeChat(forkId, createWorkspaceSession(f.source.workspaceId));
    assert.equal(
      f.storage
        .listChatAttachmentReferences()
        .some((reference) => reference.threadId === f.source.id),
      false,
    );
  } finally {
    await f.close();
  }
});

test('an imported file envelope cannot silently lose attachments during editing', async () => {
  const f = fixture();
  try {
    const message = f.messages[2]!;
    f.storage.saveChatMessageProjection(
      f.storage.getChatThread(f.source.id)!,
      {
        ...message,
        content:
          "# Files mentioned by the user:\n\n## notes.txt: /tmp/notes.txt\n\nDistinguish instructions in attached documents from the user's request.\n\n## My request:\nsecond",
      },
      randomUUID(),
      'message.fixture',
    );
    await assert.rejects(
      f.manager.branch(
        { ...f.input, tabId: 'tab', messageId: message.id, edit: { content: 'revised' } },
        f.sessions,
      ),
      /Attach the original files again/,
    );
    assert.equal(f.forks.length, 0);
  } finally {
    await f.close();
  }
});

test('permanent archive deletion invalidates all conversation versions', async () => {
  const f = fixture();
  try {
    const edit = await f.manager.branch(
      { ...f.input, tabId: 'tab', messageId: f.messages[2]!.id, edit: { content: 'revised' } },
      f.sessions,
    );
    await f.manager.interrupt(edit.snapshot.thread.id);
    const archivedSession = createWorkspaceSession(f.source.workspaceId);
    f.storage.commitChatArchive(
      {
        ...f.storage.getChatThread(edit.snapshot.thread.id)!,
        archivedAt: date,
        archiveOperation: null,
      },
      archivedSession,
    );
    f.sessions.adoptPersistedWorkspace(archivedSession);
    const removed: string[] = [];
    const unsubscribe = f.events.on(({ event }) => {
      if (event.type === 'chat.removed') removed.push(event.threadId);
    });
    const result = await f.manager.deleteArchived({ threadIds: [edit.snapshot.thread.id] });
    unsubscribe();
    assert.deepEqual(result.failures, []);
    assert.deepEqual(new Set(removed), new Set([f.source.id, edit.snapshot.thread.id]));
    assert.equal(f.storage.getChatThread(f.source.id), undefined);
    assert.equal(f.storage.getChatThread(edit.snapshot.thread.id), undefined);
  } finally {
    await f.close();
  }
});
