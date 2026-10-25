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
  type ProviderSession,
} from '@hearth/contracts';
import { createWorkspaceSession } from '@hearth/core';
import { RuntimeStorage } from './storage.ts';
import { ChatManager } from './chat-manager.ts';
import { PluginRegistry } from './plugin-registry.ts';
import { bundledPluginFiles } from './bundled-plugins.ts';
import { SessionSnapshotStore } from './session-store.ts';
import { RuntimeEventBus } from './event-bus.ts';
import type { ForkContextInput, NativeHistoryTranscript } from './provider-adapter.ts';
import { normalizeHistoryMessage } from './provider-history-normalizer.ts';
import {
  branchImageDigest,
  chatUserGroups,
  nativeUserGroups,
  remapInheritedUserRefs,
} from './chat-branch-boundary.ts';
import { buildChatTimeline } from '../../../apps/desktop/src/renderer/features/chat/chat-timeline.ts';

const date = '2026-10-12T00:00:00.000Z';

for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const) {
  for (const changedPrefix of [false, true]) {
    test(`${kind} ${changedPrefix ? 'rejects a changed inherited prefix' : 'forks an inherited response with attached context'} after editing`, async () => {
      const f = fixture(false, kind);
      try {
        const original = ChatMessageSchema.parse({
          ...f.messages[0]!,
          nativeRefs: {
            provider: kind,
            sessionId: 'native-source',
            ...(kind === 'codex'
              ? { itemId: f.messages[0]!.id, turnId: 'native-turn-0' }
              : kind === 'pi'
                ? { entryId: f.messages[0]!.id }
                : { messageId: f.messages[0]!.id }),
          },
          document: {
            version: 1,
            images: [],
            contexts: [
              { id: randomUUID(), kind: 'terminal', label: 'Terminal', text: 'build output' },
            ],
          },
        });
        f.storage.saveChatMessageProjection(f.source, original, randomUUID(), 'message.fixture');
        f.histories.get('native-source')!.messages[0]!.content = 'first\n\nbuild output';
        let reads = 0;
        const read = f.adapter.readHistory;
        f.adapter.readHistory = async (session) => {
          reads++;
          return read(session);
        };
        const edited = await f.manager.branch(
          {
            ...f.input,
            tabId: 'tab',
            messageId: f.messages[2]!.id,
            edit: { content: 'revised' },
          },
          f.sessions,
        );
        assert.equal(reads, 0);
        await (f.manager as any).providerOperations.get(edited.snapshot.thread.id);
        await f.manager.interrupt(edited.snapshot.thread.id);
        const inherited = f.storage.readChatPrefix(edited.snapshot.thread.id).messages;
        assert.deepEqual(inherited[0]!.nativeRefs, original.nativeRefs);
        const session = f.storage.getSession(edited.snapshot.thread.id)!;
        const cursor = session.resumeCursor!;
        const nativeId = cursor.provider === 'codex' ? cursor.threadId : cursor.sessionId;
        if (changedPrefix)
          f.histories.get(nativeId)!.messages[0] = {
            ...f.histories.get(nativeId)!.messages[0]!,
            content: 'changed native context',
          };
        const branching = f.manager.branch(
          {
            ...f.input,
            operationId: randomUUID(),
            threadId: edited.snapshot.thread.id,
            messageId: inherited.find((message) => message.role === 'assistant')!.id,
          },
          f.sessions,
        );
        if (changedPrefix) {
          await assert.rejects(branching, /unexpected conversation prefix/);
          assert.equal(f.forks.length, 1);
        } else {
          const result = await branching;
          assert.deepEqual(
            result.snapshot.messages.map((message) => message.content),
            ['first\n\nbuild output', 'first reply'],
          );
          assert.equal(result.snapshot.messages[0]!.document?.contexts[0]?.text, 'build output');
          assert.equal(
            result.snapshot.messages[0]!.nativeRefs?.sessionId,
            result.snapshot.messages[0]!.editBoundary?.sessionId,
          );
          assert.notEqual(result.snapshot.messages[0]!.nativeRefs?.sessionId, 'native-source');
        }
      } finally {
        await f.close();
      }
    });
  }
}

for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const) {
  test(`${kind} forks a revised response after continuing and editing a later prompt`, async () => {
    const f = fixture(false, kind);
    try {
      let turn = 0;
      const send = f.adapter.sendTurn;
      f.adapter.sendTurn = async (input) => {
        const result = await send(input);
        const turnId = `revision-turn-${++turn}`;
        const cursor = f.storage.getSession(input.threadId as never)!.resumeCursor!;
        const nativeId = cursor.provider === 'codex' ? cursor.threadId : cursor.sessionId;
        f.histories.get(nativeId)!.messages.at(-1)!.nativeTurnId = `native-${turnId}`;
        return { ...result, turnId };
      };
      const finish = async (threadId: typeof f.source.id) => {
        await (f.manager as any).providerOperations.get(threadId);
        const session = f.storage.getSession(threadId)!;
        const cursor = session.resumeCursor!;
        const nativeId = cursor.provider === 'codex' ? cursor.threadId : cursor.sessionId;
        const history = f.histories.get(nativeId)!;
        const nativeUser = history.messages.at(-1)!;
        const user = f.storage.readChatPrefix(threadId).messages.at(-1)!;
        const refs = {
          sessionId: nativeId,
          ...(kind === 'codex'
            ? { itemId: nativeUser.key, turnId: nativeUser.nativeTurnId }
            : kind === 'pi'
              ? { entryId: nativeUser.key }
              : { messageId: nativeUser.key }),
        };
        (f.manager as any).applyProviderEvent({
          eventId: randomUUID(),
          type: 'message.user.bound',
          provider: kind,
          threadId,
          turnId: user.turnId,
          providerRefs: refs,
          payload: {},
          createdAt: date,
        });
        const reply = ChatMessageSchema.parse({
          id: randomUUID(),
          threadId,
          turnId: user.turnId,
          role: 'assistant',
          content: `Reply to ${user.content}`,
          ordinal: f.storage.getChatThread(threadId)!.nextOrdinal,
          status: 'done',
          createdAt: date,
          updatedAt: date,
        });
        history.messages.push({
          key: reply.id,
          nativeTurnId: nativeUser.nativeTurnId,
          role: 'assistant',
          content: reply.content,
          sourceOrdinal: history.messages.length,
          providerRefs: { messageId: reply.id, itemId: reply.id, entryId: reply.id },
          createdAt: date,
        });
        f.storage.saveChatMessageProjection(
          { ...f.storage.getChatThread(threadId)!, nextOrdinal: reply.ordinal + 1 },
          reply,
          randomUUID(),
          'message.fixture',
        );
        if (cursor.provider === 'claude')
          f.storage.saveSession({
            ...session,
            resumeCursor: { ...cursor, resumeSessionAt: reply.id },
          });
        await f.manager.interrupt(threadId);
        return { user: f.storage.getChatMessage(user.id)!, reply };
      };
      const first = await f.manager.branch(
        {
          ...f.input,
          tabId: 'tab',
          messageId: f.messages[2]!.id,
          edit: { content: 'revised second' },
        },
        f.sessions,
      );
      const completed = await finish(first.snapshot.thread.id);
      assert.equal(completed.user.editBoundary?.sourceThreadId, f.source.id);
      assert.notEqual(completed.user.nativeRefs?.sessionId, completed.user.editBoundary?.sessionId);
      const thirdId = randomUUID() as (typeof f.messages)[0]['id'];
      await f.manager.send({
        commandId: randomUUID() as never,
        threadId: first.snapshot.thread.id,
        messageId: thirdId,
        content: 'third',
        createdAt: date,
      });
      await finish(first.snapshot.thread.id);
      const second = await f.manager.branch(
        {
          ...f.input,
          operationId: randomUUID(),
          tabId: 'tab',
          threadId: first.snapshot.thread.id,
          messageId: thirdId,
          edit: { content: 'revised third' },
        },
        f.sessions,
      );
      await finish(second.snapshot.thread.id);
      const target = f.storage
        .readChatPrefix(second.snapshot.thread.id)
        .messages.find((message) => message.versionKey === completed.reply.id)!;
      const result = await f.manager.branch(
        {
          ...f.input,
          operationId: randomUUID(),
          threadId: second.snapshot.thread.id,
          messageId: target.id,
        },
        f.sessions,
      );
      assert.deepEqual(
        result.snapshot.messages.map((message) => message.content),
        ['first', 'first reply', 'revised second', 'Reply to revised second'],
      );
    } finally {
      await f.close();
    }
  });
}

test('inherited identities distinguish repeated prompts and remap every imported block', () => {
  const source: NativeHistoryTranscript = {
    session: { nativeSessionId: 'source', title: 'Source', createdAt: date, updatedAt: date },
    resumeCursor: { provider: 'claude', sessionId: 'source' },
    messages: ['same', 'same', 'same'].map((content, index) => ({
      key: `source-block-${index}`,
      role: 'user',
      content,
      sourceOrdinal: index,
      createdAt: date,
      providerRefs: { sessionId: 'source', messageId: index ? 'compound' : 'first' },
    })),
    activities: [],
  };
  const target: NativeHistoryTranscript = {
    ...source,
    resumeCursor: { provider: 'claude', sessionId: 'target' },
    messages: source.messages.map((row, index) => ({
      ...row,
      key: `target-block-${index}`,
      providerRefs: { sessionId: 'target', messageId: index ? 'new-compound' : 'new-first' },
    })),
  };
  const local = source.messages.map((row, index) =>
    ChatMessageSchema.parse({
      id: `local-${index}`,
      threadId: 'child',
      role: 'user',
      content: 'same',
      ordinal: index,
      status: 'done',
      createdAt: date,
      updatedAt: date,
      nativeRefs: { ...row.providerRefs, provider: 'claude' },
    }),
  );
  const remapped = remapInheritedUserRefs(local, source, target);
  assert.deepEqual(
    chatUserGroups(remapped, nativeUserGroups(target.messages, 'claude')).map((group) =>
      group.map((message) => message.id),
    ),
    [['local-0'], ['local-1', 'local-2']],
  );
  assert.equal(local[0]!.nativeRefs?.sessionId, 'source');
});

for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const) {
  for (const [localCount, nativeCount] of kind === 'claude'
    ? [
        [34, 26],
        [171, 47],
      ]
    : [[34, 26]]) {
    test(`${kind} edits compacted history (${localCount} local users, ${nativeCount} native users) without losing display history`, async () => {
      const f = fixture(false, kind);
      try {
        const extra = localCount! - 2;
        const values = [
          ...Array.from({ length: extra * 2 }, (_, ordinal) =>
            ChatMessageSchema.parse({
              ...f.messages[ordinal % 2]!,
              id: `old-${ordinal}`,
              ordinal,
              turnId: `old-turn-${Math.floor(ordinal / 2)}`,
              content: `older content ${ordinal}`,
            }),
          ),
          ...f.messages.map((message) => ({ ...message, ordinal: message.ordinal + extra * 2 })),
        ];
        for (const message of values)
          f.storage.saveChatMessageProjection(
            f.storage.getChatThread(f.source.id)!,
            message,
            randomUUID(),
            'message.fixture',
          );
        const history = f.histories.get('native-source')!;
        const kept = values.slice(-(nativeCount! - 1) * 2);
        history.messages = [
          ...['Compacted context', 'Context summary'].map((content, ordinal) => ({
            key: `summary-${ordinal}`,
            sourceOrdinal: ordinal,
            role: ordinal ? ('assistant' as const) : ('user' as const),
            content,
            createdAt: date,
            nativeTurnId: 'summary-turn',
            providerRefs: {
              messageId: `summary-${ordinal}`,
              entryId: `summary-${ordinal}`,
              itemId: `summary-${ordinal}`,
            },
          })),
          ...kept.map((message, index) => ({
            key: message.id,
            sourceOrdinal: index + 2,
            role: message.role,
            content: message.content,
            createdAt: date,
            nativeTurnId: `native-${message.turnId}`,
            providerRefs: { messageId: message.id, entryId: message.id, itemId: message.id },
          })),
        ];
        f.adapter.readHistory = async () => {
          throw new Error('Editing must not hydrate native history');
        };
        const edited = await f.manager.branch(
          {
            ...f.input,
            tabId: 'tab',
            messageId: f.messages[2]!.id,
            edit: { content: 'revision after compaction' },
          },
          f.sessions,
        );
        assert.equal(f.forks.length, 1);
        const childId = edited.snapshot.thread.id;
        const expected = [
          ...values.slice(0, -2).map((message) => message.content),
          'revision after compaction',
        ];
        assert.deepEqual(
          f.storage.readChatPrefix(childId).messages.map((message) => message.content),
          expected,
        );
        await f.manager.interrupt(childId);
        assert.ok(f.storage.getProviderHistoryBinding(childId)?.activatedAt);
        const revised = f.storage.readChatPrefix(childId).messages.at(-1)!;
        const again = await f.manager.branch(
          {
            ...f.input,
            threadId: childId,
            tabId: 'tab',
            operationId: randomUUID(),
            messageId: revised.id,
            edit: { content: 'second revision' },
          },
          f.sessions,
        );
        assert.deepEqual(
          f.storage
            .readChatPrefix(again.snapshot.thread.id)
            .messages.map((message) => message.content),
          [...expected.slice(0, -1), 'second revision'],
        );
        await f.manager.interrupt(again.snapshot.thread.id);
      } finally {
        await f.close();
      }
    });
  }
}

for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const) {
  test(`${kind} acknowledges a durable edit before a delayed provider starts`, async () => {
    const f = fixture(false, kind);
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const send = f.adapter.sendTurn;
    f.adapter.sendTurn = async (input) => {
      await gate;
      return send(input);
    };
    f.adapter.readHistory = async () => {
      throw new Error('Unexpected history hydration');
    };
    try {
      const result = await f.manager.branch(
        { ...f.input, tabId: 'tab', messageId: f.messages[2]!.id, edit: { content: 'revised' } },
        f.sessions,
      );
      assert.equal(result.snapshot.messages.at(-1)?.content, 'revised');
      assert.equal(result.snapshot.messages.at(-1)?.turnId, undefined);
      assert.ok(result.snapshot.thread.branchSubmission);
      release();
      await (f.manager as any).providerOperations.get(result.snapshot.thread.id);
      await new Promise((resolve) => setImmediate(resolve));
      assert.equal(f.storage.getChatThread(result.snapshot.thread.id)?.branchSubmission, undefined);
      assert.ok(f.storage.readChatPrefix(result.snapshot.thread.id).messages.at(-1)?.editBoundary);
      await f.manager.interrupt(result.snapshot.thread.id);
    } finally {
      release();
      await f.close();
    }
  });
}

test('Claude captures the preceding context before submitting a new user prompt', async () => {
  const f = fixture(false, 'claude');
  try {
    const session = f.storage.getSession(f.source.id)!;
    f.storage.saveSession({
      ...session,
      resumeCursor: {
        provider: 'claude',
        sessionId: 'native-source',
        resumeSessionAt: 'previous-answer',
      },
    });
    const send = f.adapter.sendTurn;
    f.adapter.sendTurn = async (input) => {
      f.storage.saveSession({
        ...session,
        resumeCursor: {
          provider: 'claude',
          sessionId: 'native-source',
          resumeSessionAt: 'new-answer',
        },
      });
      return send(input);
    };
    const id = 'next-user' as never;
    await f.manager.send({
      commandId: randomUUID() as never,
      threadId: f.source.id,
      messageId: id,
      content: 'next',
      createdAt: date,
    });
    await (f.manager as any).providerOperations.get(f.source.id);
    assert.equal(f.storage.getChatMessage(id)?.editBoundary?.nativeId, 'previous-answer');
    await f.manager.interrupt(f.source.id);
  } finally {
    await f.close();
  }
});

test('missing edit boundaries fail without reading history or preparing a native fork', async () => {
  const f = fixture();
  try {
    const message = { ...f.messages[2]!, editBoundary: undefined };
    f.storage.saveChatMessageProjection(f.source, message, randomUUID(), 'message.fixture');
    f.adapter.readHistory = async () => {
      throw new Error('Unexpected history hydration');
    };
    await assert.rejects(
      f.manager.branch(
        { ...f.input, tabId: 'tab', messageId: message.id, edit: { content: 'revised' } },
        f.sessions,
      ),
      /confirmed native edit boundary/,
    );
    assert.equal(f.forks.length, 0);
  } finally {
    await f.close();
  }
});

test('late startup failure does not take back a tab that has already moved to another version', async () => {
  const f = fixture();
  let reject!: (reason: Error) => void;
  f.adapter.sendTurn = () =>
    new Promise((_, fail) => {
      reject = fail;
    });
  try {
    const result = await f.manager.branch(
      { ...f.input, tabId: 'tab', messageId: f.messages[2]!.id, edit: { content: 'revised' } },
      f.sessions,
    );
    while (!reject) await new Promise((resolve) => setImmediate(resolve));
    const workspace = f.sessions.getWorkspace(f.source.workspaceId);
    f.sessions.adoptPersistedWorkspace({
      ...workspace,
      tabs: workspace.tabs.map((tab) =>
        tab.kind === 'chat' ? { ...tab, threadId: f.source.id } : tab,
      ),
    });
    const child = f.storage.getChatThread(result.snapshot.thread.id)!;
    f.storage.saveChatThread({ ...child, branch: { ...child.branch!, active: false } });
    reject(new Error('Provider startup rejected'));
    await (f.manager as any).providerOperations.get(child.id);
    await new Promise((resolve) => setImmediate(resolve));
    assert.equal(
      (f.sessions.getWorkspace(f.source.workspaceId).tabs[0] as any).threadId,
      f.source.id,
    );
    assert.equal(f.storage.getChatThread(child.id)?.branchSubmission, undefined);
    assert.equal(f.storage.getChatThread(f.source.id)?.editDraft?.content, 'revised');
  } finally {
    await f.close();
  }
});

test('an uncertain provider start retains the accepted version without replaying the fork', async () => {
  const f = fixture();
  try {
    f.adapter.sendTurn = async () => {
      throw new Error('Connection timed out');
    };
    const input = {
      ...f.input,
      tabId: 'tab',
      messageId: f.messages[2]!.id,
      edit: { content: 'revised' },
    };
    const result = await f.manager.branch(input, f.sessions);
    await (f.manager as any).providerOperations.get(result.snapshot.thread.id);
    assert.equal(f.storage.getChatThread(result.snapshot.thread.id)?.branch?.active, true);
    assert.equal(
      f.storage.getChatThread(result.snapshot.thread.id)?.branchSubmission?.dispatched,
      true,
    );
    await f.manager.branch(input, f.sessions);
    assert.equal(f.forks.length, 1);
    await f.manager.interrupt(result.snapshot.thread.id);
  } finally {
    await f.close();
  }
});

test('ambiguous legacy prompts and foreign native identities never become positional matches', () => {
  const message = ChatMessageSchema.parse({
    id: 'a',
    threadId: 'thread',
    role: 'user',
    content: 'same',
    status: 'done',
    createdAt: date,
    updatedAt: date,
  });
  const group = [
    {
      key: 'native',
      role: 'user' as const,
      content: 'same',
      sourceOrdinal: 0,
      createdAt: date,
      providerRefs: { sessionId: 'current', messageId: 'native' },
    },
  ];
  assert.deepEqual(
    chatUserGroups([message, { ...message, id: 'b' as typeof message.id }], [group]),
    [[]],
  );
  assert.deepEqual(
    chatUserGroups(
      [
        {
          ...message,
          nativeRefs: { provider: 'claude', sessionId: 'foreign', messageId: 'native' },
        },
      ],
      [group],
    ),
    [[]],
  );
});

test('legacy image boundaries require identical attachment bytes', () => {
  const message = ChatMessageSchema.parse({
    id: 'image-message',
    threadId: 'thread',
    role: 'user',
    content: 'same',
    status: 'done',
    createdAt: date,
    updatedAt: date,
    document: {
      version: 1,
      contexts: [],
      images: [
        {
          id: randomUUID(),
          name: 'local.png',
          mimeType: 'image/png',
          sizeBytes: 3,
        },
      ],
    },
  });
  const group = [
    {
      key: 'native',
      role: 'user' as const,
      content: 'same',
      sourceOrdinal: 0,
      createdAt: date,
      images: [{ name: 'native.png', data: 'YWJj' }],
    },
  ];
  assert.deepEqual(chatUserGroups([message], [group]), [[]]);
  assert.deepEqual(
    chatUserGroups([message], [group], new Map([[message.id, [branchImageDigest('ZGVm')]]])),
    [[]],
  );
  assert.deepEqual(
    chatUserGroups([message], [group], new Map([[message.id, [branchImageDigest('YWJj')]]])),
    [[message]],
  );
});

test('a stale native item cannot fall back to a matching turn or text', () => {
  const message = ChatMessageSchema.parse({
    id: 'a',
    threadId: 'thread',
    role: 'user',
    content: 'same',
    status: 'done',
    createdAt: date,
    updatedAt: date,
    nativeRefs: { provider: 'codex', sessionId: 'session', itemId: 'old', turnId: 'turn' },
  });
  assert.deepEqual(
    chatUserGroups(
      [message],
      [
        [
          {
            key: 'new',
            role: 'user',
            content: 'same',
            sourceOrdinal: 0,
            createdAt: date,
            nativeTurnId: 'turn',
            providerRefs: { sessionId: 'session', itemId: 'new' },
          },
        ],
      ],
    ),
    [[]],
  );
});

for (const provider of ['codex', 'claude', 'opencode', 'pi'] as const) {
  test(`${provider} persists a session-scoped user boundary and ignores later user items in the same Turn`, async () => {
    const f = fixture(false, provider);
    try {
      const refs = {
        sessionId: 'native-source',
        turnId: 'native-turn-1',
        messageId: 'message-2',
        entryId: 'message-2',
        itemId: 'message-2',
      };
      if (provider !== 'claude')
        f.storage.saveChatMessageProjection(
          f.source,
          { ...f.messages[2]!, editBoundary: undefined },
          randomUUID(),
          'message.fixture',
        );
      const event = {
        type: 'message.user.bound',
        eventId: randomUUID(),
        provider,
        threadId: f.source.id,
        turnId: f.messages[2]!.turnId,
        providerRefs: refs,
        payload: {},
        createdAt: date,
      };
      (f.manager as any).applyProviderEvent(event);
      (f.manager as any).applyProviderEvent({
        ...event,
        eventId: randomUUID(),
        providerRefs: { ...refs, messageId: 'injected' },
      });
      assert.equal(f.storage.getChatMessage(f.messages[2]!.id)?.nativeRefs?.messageId, 'message-2');
      assert.ok(f.storage.getChatMessage(f.messages[2]!.id)?.editBoundary);
      const edited = await f.manager.branch(
        {
          ...f.input,
          tabId: 'tab',
          messageId: f.messages[2]!.id,
          edit: { content: 'replacement' },
        },
        f.sessions,
      );
      assert.equal(edited.snapshot.messages.at(-1)?.content, 'replacement');
      await f.manager.interrupt(edited.snapshot.thread.id);
    } finally {
      await f.close();
    }
  });

  test(`${provider} rejects changed native identity after preparing a branch`, async () => {
    const f = fixture(false, provider);
    try {
      const fork = f.adapter.forkContext;
      f.adapter.forkContext = async (input) => {
        const child = await fork(input);
        const source = f.storage.getSession(f.source.id)!;
        f.storage.saveSession({
          ...source,
          resumeCursor:
            source.resumeCursor?.provider === 'codex'
              ? { ...source.resumeCursor, threadId: 'another-session' }
              : { ...source.resumeCursor!, sessionId: 'another-session' },
        });
        return child;
      };
      await assert.rejects(
        f.manager.branch(
          {
            ...f.input,
            tabId: 'tab',
            messageId: f.messages[2]!.id,
            edit: { content: 'replacement' },
          },
          f.sessions,
        ),
        { code: 'CHAT_EDIT_STALE' },
      );
      assert.deepEqual(
        f.storage.readChatPrefix(f.source.id).messages.map((message) => message.content),
        f.messages.map((message) => message.content),
      );
      assert.equal(f.sessions.getWorkspace(f.workspace.workspaceId).tabs[0]?.id, 'tab');
    } finally {
      await f.close();
    }
  });
}

for (const provider of ['codex', 'claude', 'opencode', 'pi'] as const) {
  for (const order of ['fork-first', 'fork-fails', 'cleanup-first'] as const) {
    test(`${provider} serializes ancestor reclamation with editing (${order})`, async () => {
      const f = fixture(false, provider);
      let release!: () => void;
      const gate = new Promise<void>((resolve) => {
        release = resolve;
      });
      let entered!: () => void;
      const started = new Promise<void>((resolve) => {
        entered = resolve;
      });
      let editing: ReturnType<ChatManager['branch']> | undefined;
      let cleanup: Promise<number> | undefined;
      try {
        // Make the native boundary owner a non-root ancestor of the selected version.
        const root = ThreadIdSchema.parse('version-root');
        f.storage.createChatThread({ ...f.source, id: root });
        f.storage.saveChatThread({
          ...f.source,
          branch: { rootThreadId: root, path: {}, active: true, selectedAt: date },
        });
        const first = await f.manager.branch(
          { ...f.input, tabId: 'tab', messageId: f.messages[2]!.id, edit: { content: 'revision' } },
          f.sessions,
        );
        await (f.manager as any).providerOperations.get(first.snapshot.thread.id);
        await f.manager.interrupt(first.snapshot.thread.id);
        (f.manager as any).workspaceSnapshots = f.sessions;
        const current = f.storage.readChatPrefix(first.snapshot.thread.id).messages.at(-1)!;
        assert.equal(current.editBoundary?.sourceThreadId, f.source.id);
        const now = Date.now();
        await f.manager.cleanupIdleSessions(now);
        let stops = 0;
        let stopped = false;
        const adapter = f.adapter as any;
        adapter.hasSession = (id: string) => id !== f.source.id || !stopped;
        adapter.recoverSession = async ({ session }: { session: ProviderSession }) => {
          assert.equal(stopped, true);
          stopped = false;
          return { ...session, status: 'ready' };
        };
        adapter.stopSession = async (id: string) => {
          if (id !== f.source.id) return;
          stops++;
          if (order === 'cleanup-first') {
            entered();
            await gate;
          }
          stopped = true;
        };
        const fork = f.adapter.forkContext;
        f.adapter.forkContext = async (input) => {
          assert.equal(stopped, false);
          if (order !== 'cleanup-first') {
            entered();
            await gate;
            if (order === 'fork-fails') throw new Error('Fork rejected');
          }
          return fork(input);
        };
        if (order === 'cleanup-first') {
          cleanup = f.manager.cleanupIdleSessions(now + 60_000);
          await started;
        }
        editing = f.manager.branch(
          {
            ...f.input,
            threadId: first.snapshot.thread.id,
            tabId: 'tab',
            messageId: current.id,
            operationId: randomUUID(),
            edit: { content: 'another revision' },
          },
          f.sessions,
        );
        if (order === 'cleanup-first') {
          await new Promise((resolve) => setImmediate(resolve));
          assert.equal(f.forks.length, 1);
        } else {
          await started;
          assert.equal(await f.manager.cleanupIdleSessions(now + 60_000), 0);
          assert.equal(stops, 0);
        }
        release();
        if (cleanup) assert.equal(await cleanup, 1);
        if (order === 'fork-fails') await assert.rejects(editing, /Fork rejected/);
        else {
          const result = await editing;
          await (f.manager as any).providerOperations.get(result.snapshot.thread.id);
          await f.manager.interrupt(result.snapshot.thread.id);
        }
        // Both success and failure release the source queue for subsequent reclamation.
        const previousStops = stops;
        await f.manager.cleanupIdleSessions(now + 120_000);
        await f.manager.cleanupIdleSessions(now + 180_000);
        assert.equal(stops, previousStops + 1);
      } finally {
        release();
        await editing?.catch(() => undefined);
        await cleanup?.catch(() => undefined);
        await f.close();
      }
    });
  }
}

function fixture(
  singleTurn = false,
  kind: 'codex' | 'claude' | 'opencode' | 'pi' = 'codex',
  plugins?: PluginRegistry,
) {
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
      editBoundary:
        ordinal % 2
          ? undefined
          : {
              provider: kind,
              sourceThreadId: 'source',
              sessionId: 'native-source',
              groupId: `message-${ordinal}`,
              kind:
                ordinal === 0
                  ? 'empty'
                  : kind === 'codex'
                    ? 'before-turn'
                    : kind === 'claude'
                      ? 'through-message'
                      : kind === 'pi'
                        ? 'before-entry'
                        : 'before-message',
              ...(ordinal === 0
                ? {}
                : {
                    nativeId:
                      kind === 'codex'
                        ? `native-turn-${Math.floor(ordinal / 2)}`
                        : `message-${kind === 'claude' ? ordinal - 1 : ordinal}`,
                  }),
            },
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
      const key = randomUUID();
      history.messages.push({
        key,
        providerRefs: { messageId: key, entryId: key, itemId: key },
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
    plugins,
    expandSkillPrompt: async (_adapter: unknown, _cwd: string, prompt: string) =>
      plugins ? plugins.expand(prompt) : prompt,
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
    adapter,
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
  for (const enabled of [true, false]) {
    test(`${kind} edited remote messages use the submitting desktop's latest plugin policy (enabled=${enabled})`, async () => {
      const pluginId = 'hearth.code-simplifier';
      const plugins = new PluginRegistry(
        () => [],
        () => {},
        undefined,
        bundledPluginFiles,
        true,
      );
      const owner = { owner: 'editing-desktop', revision: 0, disabled: [] };
      const f = fixture(false, kind, plugins);
      const fork = f.adapter.forkContext;
      f.adapter.forkContext = async (input) => {
        const session = await fork(input);
        plugins.sync({ ...owner, revision: 1, disabled: enabled ? [] : [pluginId] });
        return session;
      };
      const sent: string[] = [];
      const send = f.adapter.sendTurn;
      f.adapter.sendTurn = async (input) => {
        assert.equal(plugins.read(pluginId).enabled, true);
        sent.push(input.input);
        return send(input);
      };
      try {
        const result = await plugins.run(owner, () =>
          f.manager.branch(
            {
              ...f.input,
              tabId: 'tab',
              messageId: f.messages[2]!.id,
              edit: { content: '/hearth-code-simplifier:code-simplifier src' },
            },
            f.sessions,
          ),
        );
        await (f.manager as any).providerOperations.get(result.snapshot.thread.id);
        const message = f.storage.readChatPrefix(result.snapshot.thread.id).messages.at(-1)!;
        if (enabled) {
          assert.equal(sent.length, 1);
          assert.ok(sent[0]!.includes(plugins.read(pluginId).markdown));
          assert.equal(message.turnId, 'new-turn');
        } else {
          assert.deepEqual(sent, []);
          assert.equal(message.status, 'failed');
          assert.equal(message.turnId, undefined);
        }
      } finally {
        await f.close();
      }
    });
  }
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
    f.storage.saveChatMessageProjection(
      f.storage.getChatThread(f.source.id)!,
      { ...f.storage.getChatMessage(f.messages[2]!.id)!, itemId: f.messages[2]!.id },
      randomUUID(),
      'message.fixture',
    );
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
    f.storage.saveChatMessageProjection(
      f.storage.getChatThread(f.source.id)!,
      { ...f.messages[0]!, itemId: f.messages[0]!.id },
      randomUUID(),
      'message.fixture',
    );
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
    assert.equal(edited.snapshot.messages[0]?.versionKey, f.messages[0]!.id);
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
      if (edit) {
        const projection = await (f.manager as any).projectProviderHistory(
          'codex',
          undefined,
          'native-source',
          f.source.id,
          history,
        );
        for (const item of projection.activities)
          f.storage.saveChatActivityProjection(
            f.storage.getChatThread(f.source.id)!,
            { ...item.value, ordinal: 1 },
            randomUUID(),
          );
      }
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
        edit ? undefined : activity.id,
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
    const accepted = await f.manager.branch(
      { ...f.input, tabId: 'tab', messageId: f.messages[2]!.id, edit: { content: 'revised' } },
      f.sessions,
    );
    await (f.manager as any).providerOperations.get(accepted.snapshot.thread.id);
    await new Promise((resolve) => setImmediate(resolve));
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
      (await f.storage.collectChatAttachmentReferences(new AbortController().signal)).some(
        (reference) =>
          reference.threadId === f.source.id &&
          reference.imageIds.includes(imageId) &&
          reference.fileIds.includes(fileId),
      ),
    );
    f.storage.removeChat(forkId, createWorkspaceSession(f.source.workspaceId));
    assert.equal(
      (await f.storage.collectChatAttachmentReferences(new AbortController().signal)).some(
        (reference) => reference.threadId === f.source.id,
      ),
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
