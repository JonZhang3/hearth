import { execFileSync } from 'node:child_process';
import { TurnChangeCapture } from './turn-change-capture.ts';
import test from 'node:test';
import { PluginRegistry } from './plugin-registry.ts';
import { bundledPluginFiles } from './bundled-plugins.ts';
import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, mkdirSync, writeFileSync, readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { randomUUID } from 'node:crypto';
import {
  ChatCommandIdSchema,
  ChatMessageIdSchema,
  ChatMessageSchema,
  ChatThreadSchema,
  ChatTurnConfigurationSchema,
  ProjectIdSchema,
  ProviderInstanceIdSchema,
  ProviderSessionSchema,
  RuntimeInstanceIdSchema,
  ThreadIdSchema,
  TurnIdSchema,
  WorkspaceIdSchema,
  ChatAgentDescriptorSchema,
  type ChatSendInput,
  type ChatDraftDocument,
  type ProviderRuntimeEvent,
} from '@hearth/contracts';
import { RuntimeStorage } from './storage.ts';
import { RuntimeEventBus } from './event-bus.ts';
import { ChatManager } from './chat-manager.ts';
import { ChatAttachments } from './chat-attachments.ts';

function fixture(nativePlugins = false, requiresPluginPolicy = false, snapshots = false) {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-message-queue-'));
  const root = snapshots ? join(directory, 'workspace') : directory;
  if (snapshots) mkdirSync(root);
  const databasePath = join(directory, 'runtime.sqlite');
  const storage = new RuntimeStorage(databasePath);
  const threadId = ThreadIdSchema.parse('queue-thread');
  const projectId = ProjectIdSchema.parse('queue-project');
  const workspaceId = WorkspaceIdSchema.parse('queue-workspace');
  const providerInstanceId = ProviderInstanceIdSchema.parse('queue-provider');
  const createdAt = new Date().toISOString();
  storage.saveProject({
    id: projectId,
    name: 'Queue',
    rootPath: directory,
    vcs: 'git',
    createdAt,
    updatedAt: createdAt,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: root,
      branch: 'main',
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  storage.createChatThread(
    ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Queue',
      providerInstanceId,
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: true,
      status: 'running',
      activeTurnId: 'initial-turn',
      agentTurn: { logicalTurnId: 'initial-turn', phase: 'provider-running' },
      draft: '',
      createdAt,
      updatedAt: createdAt,
    }),
  );
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('queue-runtime'));
  const attachments = new ChatAttachments(join(directory, 'attachments'));
  const adapter = {
    kind: 'codex',
    hasSession: () => false,
    ...(nativePlugins ? { chatPlugins: {} } : {}),
    capabilities: { features: ['session.compact'] },
    compact: async () => {},
    cancelCompaction: async () => {},
  };
  let disabledPlugins: string[] = [];
  const plugins = new PluginRegistry(
    () => disabledPlugins,
    (ids) => {
      disabledPlugins = ids;
    },
    undefined,
    bundledPluginFiles,
    requiresPluginPolicy,
  );
  const providers = {
    plugins,
    expandSkillPrompt: async (_adapter: unknown, _cwd: string, prompt: string) =>
      nativePlugins ? prompt : plugins.expand(prompt),
    list: () => [
      {
        instanceId: providerInstanceId,
        kind: 'codex',
        status: 'ready',
        supportsPlan: true,
        supportsAutoAcceptPermissions: true,
        runtimeModes: ['provider-default', 'codex-full-access'],
        models: [
          { id: 'model', reasoningEfforts: [], serviceTiers: [], availability: 'available' },
          {
            id: 'next-model',
            supportsAutoReasoning: true,
            variantOptions: ['standard', 'extended'],
            reasoningEfforts: ['high'],
            serviceTiers: ['fast'],
            availability: 'available',
          },
        ],
      },
    ],
    get: () => adapter,
  };
  const manager = new ChatManager(
    storage,
    providers as never,
    events,
    attachments,
    undefined,
    snapshots ? new TurnChangeCapture(storage.turnDiffs) : undefined,
  );
  const sent: string[] = [];
  const turnInputs: Parameters<typeof manager.sessions.sendTurn>[0][] = [];
  manager.sessions.ensureReady = async () =>
    ProviderSessionSchema.parse({
      threadId,
      providerInstanceId,
      provider: 'codex',
      status: 'ready',
      runtimeMode: 'provider-default',
      cwd: directory,
      createdAt,
      updatedAt: createdAt,
    });
  manager.sessions.sendTurn = async (input) => {
    sent.push(input.input);
    turnInputs.push(structuredClone(input));
    return { threadId, turnId: TurnIdSchema.parse(`queued-turn-${sent.length}`) };
  };
  manager.sessions.interrupt = async () => {};
  const submit = (content: string, document?: ChatDraftDocument): ChatSendInput => ({
    commandId: ChatCommandIdSchema.parse(randomUUID()),
    messageId: ChatMessageIdSchema.parse(randomUUID()),
    threadId,
    content,
    document,
    createdAt: new Date().toISOString(),
    allowQueue: true,
  });
  const finish = (
    type: 'turn.completed' | 'turn.failed' | 'turn.interrupted' = 'turn.completed',
  ) => {
    events.publish({
      eventId: randomUUID(),
      type,
      createdAt: new Date().toISOString(),
      provider: 'codex',
      providerInstanceId,
      threadId,
      turnId: storage.getChatThread(threadId)?.activeTurnId ?? TurnIdSchema.parse('initial-turn'),
      payload: {},
    } as ProviderRuntimeEvent);
  };
  const tick = async () => {
    for (let i = 0; i < 5; i++) await new Promise<void>((resolve) => setImmediate(resolve));
  };
  const cleanup = async () => {
    await manager.close();
    events.close();
    await tick();
    storage.close();
    rmSync(directory, { recursive: true, force: true, maxRetries: 3, retryDelay: 10 });
  };
  return {
    plugins,
    directory,
    root,
    databasePath,
    storage,
    threadId,
    workspaceId,
    manager,
    events,
    attachments,
    adapter,
    sent,
    turnInputs,
    submit,
    finish,
    tick,
    cleanup,
  };
}

test('title generation starts after Provider acceptance while the main turn is still running', async () => {
  const f = fixture();
  let accept!: () => void;
  let finishTitle!: (title: string) => void;
  let calls = 0;
  const gate = new Promise<void>((resolve) => {
    accept = resolve;
  });
  try {
    f.finish();
    await f.tick();
    (f.adapter as any).nativeTitleGeneration = 'none';
    (f.manager as any).titleGenerator = {
      generate: async (_session: unknown, user: string) => {
        assert.equal(user, 'Fix login');
        calls++;
        return new Promise<string>((resolve) => {
          finishTitle = resolve;
        });
      },
    };
    const send = f.manager.sessions.sendTurn;
    f.manager.sessions.sendTurn = async (input) => {
      await gate;
      const session = await f.manager.sessions.ensureReady(input as never);
      f.storage.saveSession({
        ...session,
        resumeCursor: { provider: 'codex', threadId: 'native' },
      });
      return send(input);
    };
    await f.manager.send(f.submit('Fix login'));
    await f.tick();
    assert.equal(calls, 0);
    assert.equal(f.storage.getChatThread(f.threadId)?.titleRead?.attempts, 0);
    accept();
    await f.tick();
    assert.equal(calls, 1);
    assert.equal(f.storage.getChatThread(f.threadId)?.status, 'running');
    assert.equal(f.storage.getChatThread(f.threadId)?.titleRead?.status, 'generating');
    const reopened = new RuntimeStorage(f.databasePath);
    try {
      assert.deepEqual(
        reopened.getChatThread(f.threadId)?.titleRead,
        f.storage.getChatThread(f.threadId)?.titleRead,
      );
    } finally {
      reopened.close();
    }
    finishTitle('Fix login flow');
    await f.tick();
    assert.equal(f.storage.getChatThread(f.threadId)?.title, 'Fix login flow');
    assert.equal(f.storage.getChatThread(f.threadId)?.status, 'running');
    f.finish();
    await f.tick();
    assert.equal(calls, 1);
  } finally {
    accept();
    finishTitle?.('');
    await f.cleanup();
  }
});

for (const outcome of ['done', 'failed', 'stopped'] as const) {
  test(`manual compaction queues messages and settles as ${outcome} without losing drafts`, async () => {
    const f = fixture();
    try {
      f.finish();
      await f.tick();
      f.storage.saveChatThread({ ...f.storage.getChatThread(f.threadId)!, messageCount: 1 });
      let resolve!: () => void;
      let reject!: (error: Error) => void;
      f.adapter.compact = () =>
        new Promise<void>((yes, no) => {
          resolve = yes;
          reject = no;
        });
      await f.manager.action(f.threadId, { action: 'session.compact' });
      await assert.rejects(f.manager.action(f.threadId, { action: 'session.compact' }));
      await assert.rejects(f.manager.send({ ...f.submit('No queue'), allowQueue: false }));
      const first = f.submit('First after compaction');
      const [receipt, replay] = await Promise.all([f.manager.send(first), f.manager.send(first)]);
      assert.equal(receipt.disposition, 'queued');
      assert.deepEqual(receipt, replay);
      await f.manager.send(f.submit('Second after compaction'));
      f.storage.updateChatDraft(
        f.threadId,
        f.storage.getChatThread(f.threadId)!.draftRevision,
        'New unsent draft',
      );
      await f.tick();
      assert.deepEqual(f.sent, []);
      if (outcome === 'done') resolve();
      else if (outcome === 'failed') reject(new Error('Compaction failed'));
      else {
        await f.manager.interrupt(f.threadId);
        resolve(); // A late success must not release a queue paused by Stop.
      }
      await f.tick();
      assert.equal(f.storage.getChatThread(f.threadId)?.draft, 'New unsent draft');
      if (outcome !== 'done') {
        assert.deepEqual(f.sent, []);
        assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.items.length, 2);
        assert.equal(
          f.storage.getChatThread(f.threadId)?.messageQueue?.reason,
          outcome === 'failed' ? 'failed' : 'stopped',
        );
        await f.manager.manageMessageQueue({ threadId: f.threadId, action: 'resume' });
        await f.tick();
      }
      assert.deepEqual(f.sent, ['First after compaction']);
      f.finish();
      await f.tick();
      assert.deepEqual(f.sent, ['First after compaction', 'Second after compaction']);
    } finally {
      await f.cleanup();
    }
  });
}

test('successful manual compaction preserves an existing queue pause and allows taking messages back', async () => {
  const f = fixture();
  try {
    await f.manager.send(f.submit('Take back'));
    const retained = f.submit('Keep queued');
    await f.manager.send(retained);
    await f.manager.interrupt(f.threadId);
    f.finish('turn.interrupted');
    await f.tick();
    f.storage.saveChatThread({ ...f.storage.getChatThread(f.threadId)!, messageCount: 1 });
    let resolve!: () => void;
    f.adapter.compact = () =>
      new Promise<void>((yes) => {
        resolve = yes;
      });
    await f.manager.action(f.threadId, { action: 'session.compact' });
    const item = f.storage.getChatThread(f.threadId)!.messageQueue!.items[0]!;
    await f.manager.manageMessageQueue({
      threadId: f.threadId,
      action: 'edit',
      messageId: item.messageId,
      expectedDraftRevision: f.storage.getChatThread(f.threadId)!.draftRevision,
    });
    assert.equal(f.storage.getChatThread(f.threadId)?.draft, 'Take back');
    await assert.rejects(
      f.manager.manageMessageQueue({
        threadId: f.threadId,
        action: 'edit',
        messageId: retained.messageId,
        expectedDraftRevision: f.storage.getChatThread(f.threadId)!.draftRevision,
      }),
    );
    resolve();
    await f.tick();
    assert.deepEqual(f.sent, []);
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.reason, 'stopped');
    assert.equal(f.storage.getChatThread(f.threadId)?.draft, 'Take back');
  } finally {
    await f.cleanup();
  }
});

test('automatic compaction completion does not drain the queue before its turn finishes', async () => {
  const f = fixture();
  try {
    for (const type of ['context.compaction.started', 'context.compaction.completed'] as const) {
      f.events.publish({
        eventId: randomUUID(),
        type,
        createdAt: new Date().toISOString(),
        provider: 'codex',
        providerInstanceId: ProviderInstanceIdSchema.parse('queue-provider'),
        threadId: f.threadId,
        turnId: TurnIdSchema.parse('initial-turn'),
        payload: { trigger: 'auto' },
      });
      if (type.endsWith('.started'))
        assert.equal(
          (await f.manager.send(f.submit('After automatic compaction'))).disposition,
          'queued',
        );
      await assert.rejects(f.manager.action(f.threadId, { action: 'session.compact' }));
      await f.tick();
      assert.deepEqual(f.sent, []);
      assert.equal(f.storage.getChatThread(f.threadId)?.status, 'running');
    }
    f.finish();
    await f.tick();
    assert.deepEqual(f.sent, ['After automatic compaction']);
  } finally {
    await f.cleanup();
  }
});

test('manual compaction rejects active native or logical turns even with an idle status', async () => {
  const f = fixture();
  try {
    await assert.rejects(f.manager.action(f.threadId, { action: 'session.compact' }));
    f.storage.saveChatThread({ ...f.storage.getChatThread(f.threadId)!, status: 'idle' });
    await assert.rejects(f.manager.action(f.threadId, { action: 'session.compact' }));
    f.storage.saveChatThread({ ...f.storage.getChatThread(f.threadId)!, activeTurnId: null });
    await assert.rejects(f.manager.action(f.threadId, { action: 'session.compact' }));
    assert.equal((await f.manager.send(f.submit('Wait for logical turn'))).disposition, 'queued');
    await f.tick();
    assert.deepEqual(f.sent, []);
  } finally {
    await f.cleanup();
  }
});

test('accepts multiple queued messages idempotently and dispatches FIFO without clearing a newer draft', async () => {
  const f = fixture();
  try {
    const first = f.submit('First');
    const second = f.submit('Second');
    const [receipt, replay] = await Promise.all([f.manager.send(first), f.manager.send(first)]);
    assert.deepEqual(receipt, replay);
    assert.equal(receipt.disposition, 'queued');
    await f.manager.send(second);
    assert.equal(f.storage.getChatSnapshot(f.threadId)?.messages.length, 0);
    assert.equal(f.storage.getChatThread(f.threadId)?.status, 'running');
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.items.length, 2);
    f.storage.updateChatDraft(
      f.threadId,
      f.storage.getChatThread(f.threadId)!.draftRevision,
      'Unsent new draft',
    );
    f.finish();
    await f.tick();
    assert.deepEqual(f.sent, ['First']);
    assert.equal(f.storage.getChatThread(f.threadId)?.draft, 'Unsent new draft');
    assert.equal(
      f.storage.getChatThread(f.threadId)?.messageQueue?.items[0]?.messageId,
      second.messageId,
    );
    f.finish();
    await f.tick();
    assert.deepEqual(f.sent, ['First', 'Second']);
    assert.deepEqual(
      f.manager.get(f.threadId).messages.map((message) => message.id),
      [first.messageId, second.messageId],
    );
    assert.equal((await f.manager.send(first)).disposition, 'queued');
    assert.deepEqual(f.sent, ['First', 'Second']);
  } finally {
    await f.cleanup();
  }
});

test('pauses before interrupting even if completion races the stop and resumes explicitly', async () => {
  const f = fixture();
  try {
    await f.manager.send(f.submit('Next'));
    f.manager.sessions.interrupt = async () => {
      f.finish();
    };
    await f.manager.interrupt(f.threadId);
    await f.tick();
    assert.equal(f.sent.length, 0);
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.reason, 'stopped');
    await f.manager.manageMessageQueue({ threadId: f.threadId, action: 'resume' });
    await f.tick();
    assert.deepEqual(f.sent, ['Next']);
  } finally {
    await f.cleanup();
  }
});

test('turn failure retains pending messages and allows a manual resume', async () => {
  const f = fixture();
  try {
    await f.manager.send(f.submit('Next'));
    f.finish('turn.failed');
    await f.tick();
    assert.equal(f.sent.length, 0);
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.reason, 'failed');
    await f.manager.send(f.submit('Last'));
    await f.tick();
    assert.equal(f.sent.length, 0);
    await f.manager.manageMessageQueue({ threadId: f.threadId, action: 'resume' });
    await f.tick();
    assert.deepEqual(f.sent, ['Next']);
  } finally {
    await f.cleanup();
  }
});

test('blocked acceptance keeps the message pending and reports a recoverable queue error', async () => {
  const f = fixture();
  try {
    await f.manager.send(f.submit('Next'));
    f.storage.saveChatThread({
      ...f.storage.getChatThread(f.threadId)!,
      composerBlock: 'active-writer',
    });
    f.finish();
    await f.tick();
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.reason, 'blocked');
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.items.length, 1);
    assert.equal(f.storage.getChatSnapshot(f.threadId)?.messages.length, 0);
    f.storage.saveChatThread({ ...f.storage.getChatThread(f.threadId)!, composerBlock: undefined });
    await f.manager.manageMessageQueue({ threadId: f.threadId, action: 'resume' });
    await f.tick();
    assert.deepEqual(f.sent, ['Next']);
  } finally {
    await f.cleanup();
  }
});

test('edits transfer full documents atomically and reject occupied or changed drafts', async () => {
  const f = fixture();
  try {
    const image = await f.attachments.import(
      f.threadId,
      'image.gif',
      Buffer.from('GIF89a').toString('base64'),
    );
    const item = f.submit('/skill:test', {
      version: 1,
      images: [image],
      contexts: [],
      nativeCommand: 'skill:test',
    });
    await f.manager.send(item);
    f.storage.updateChatDraft(
      f.threadId,
      f.storage.getChatThread(f.threadId)!.draftRevision,
      'Keep me',
    );
    await assert.rejects(
      f.manager.manageMessageQueue({
        threadId: f.threadId,
        action: 'edit',
        messageId: item.messageId,
        expectedDraftRevision: f.storage.getChatThread(f.threadId)!.draftRevision,
      }),
      /current draft/,
    );
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.items.length, 1);
    const empty = f.storage.updateChatDraft(
      f.threadId,
      f.storage.getChatThread(f.threadId)!.draftRevision,
      '',
    );
    await assert.rejects(
      f.manager.manageMessageQueue({
        threadId: f.threadId,
        action: 'edit',
        messageId: item.messageId,
        expectedDraftRevision: empty.draftRevision - 1,
      }),
      /current draft/,
    );
    await f.manager.manageMessageQueue({
      threadId: f.threadId,
      action: 'edit',
      messageId: item.messageId,
      expectedDraftRevision: empty.draftRevision,
    });
    assert.equal(f.storage.getChatThread(f.threadId)?.draft, item.content);
    assert.deepEqual(f.storage.getChatThread(f.threadId)?.draftDocument, item.document);
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.items.length, 0);
    await assert.rejects(
      f.manager.manageMessageQueue({
        threadId: f.threadId,
        action: 'remove',
        messageId: item.messageId,
      }),
      /already been removed/,
    );
  } finally {
    await f.cleanup();
  }
});

test('persists pending content, protects its attachments, and pauses when Runtime restarts', async () => {
  const f = fixture();
  try {
    const image = await f.attachments.import(
      f.threadId,
      'image.gif',
      Buffer.from('GIF89a').toString('base64'),
    );
    await f.manager.send(f.submit('', { version: 1, images: [image], contexts: [] }));
    await f.attachments.collect(
      await f.storage.collectChatAttachmentReferences(new AbortController().signal),
    );
    assert.equal((await f.attachments.read(f.threadId, image.id)).mimeType, 'image/gif');
    const reopened = new RuntimeStorage(f.databasePath);
    assert.equal(
      reopened.getChatThread(f.threadId)?.messageQueue?.items[0]?.document?.images[0]?.id,
      image.id,
    );
    reopened.close();
    f.storage.saveChatThread({
      ...f.storage.getChatThread(f.threadId)!,
      status: 'idle',
      activeTurnId: null,
      agentTurn: null,
    });
    await f.manager.start();
    await f.tick();
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.reason, 'restarted');
    assert.equal(f.sent.length, 0);
    assert.equal((await f.attachments.read(f.threadId, image.id)).mimeType, 'image/gif');
  } finally {
    await f.cleanup();
  }
});

test('waits for a logical Turn with active Provider children instead of consuming on native completion', async () => {
  const f = fixture();
  try {
    await f.manager.send(f.submit('Next'));
    f.storage.saveChatProviderAgentProjection(
      ChatAgentDescriptorSchema.parse({
        id: 'child',
        kind: 'provider',
        workspaceId: f.workspaceId,
        parentThreadId: f.threadId,
        originTurnId: 'initial-turn',
        threadId: null,
        providerKind: 'codex',
        providerInstanceId: ProviderInstanceIdSchema.parse('queue-provider'),
        modelId: 'model',
        title: 'Child',
        detailMode: 'provider-summary',
        status: 'running',
        createdAt: new Date().toISOString(),
        updatedAt: new Date().toISOString(),
      }),
      randomUUID(),
      'agent.updated',
    );
    f.finish();
    await f.tick();
    assert.equal(f.storage.getChatThread(f.threadId)?.agentTurn?.phase, 'waiting-agents');
    assert.equal(f.sent.length, 0);
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.items.length, 1);
    f.events.publish({
      eventId: randomUUID(),
      type: 'agent.completed',
      provider: 'codex',
      providerInstanceId: ProviderInstanceIdSchema.parse('queue-provider'),
      threadId: f.threadId,
      turnId: TurnIdSchema.parse('initial-turn'),
      agentId: 'child',
      createdAt: new Date().toISOString(),
      payload: { status: 'completed' },
    });
    await f.tick();
    assert.deepEqual(f.sent, ['Next']);
  } finally {
    await f.cleanup();
  }
});

test('keeps a proposed Plan pending until it is dismissed and the queue is resumed', async () => {
  const f = fixture();
  try {
    const current = f.storage.getChatThread(f.threadId)!;
    f.storage.saveChatThread({
      ...current,
      turnConfiguration: ChatTurnConfigurationSchema.parse({ ...current, interactionMode: 'plan' }),
    });
    await f.manager.send(f.submit('Next'));
    f.storage.saveChatMessageProjection(
      f.storage.getChatThread(f.threadId)!,
      ChatMessageSchema.parse({
        id: 'plan',
        threadId: f.threadId,
        turnId: 'initial-turn',
        role: 'assistant',
        content: 'A proposed plan',
        proposedPlan: true,
        status: 'done',
        createdAt: new Date().toISOString(),
        updatedAt: new Date().toISOString(),
      }),
      randomUUID(),
      'message.completed',
    );
    f.finish();
    await f.tick();
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.reason, 'plan');
    assert.equal(f.sent.length, 0);
    const request = f.storage.getChatThread(f.threadId)!.pendingPlanRequest!;
    assert.ok(request);
    await f.manager.action(f.threadId, {
      action: 'plan.dismiss',
      messageId: request.messageId,
      requestId: request.id,
    });
    await f.manager.manageMessageQueue({ threadId: f.threadId, action: 'resume' });
    await f.tick();
    assert.deepEqual(f.sent, ['Next']);
  } finally {
    await f.cleanup();
  }
});

test('serializes deletion against completion without dispatching the removed message', async () => {
  const f = fixture();
  try {
    const first = f.submit('Remove');
    await f.manager.send(first);
    await f.manager.send(f.submit('Keep'));
    const remove = f.manager.manageMessageQueue({
      threadId: f.threadId,
      action: 'remove',
      messageId: first.messageId,
    });
    f.finish();
    await remove;
    await f.tick();
    assert.deepEqual(f.sent, ['Keep']);
    assert.equal(f.storage.getChatMessage(first.messageId), undefined);
  } finally {
    await f.cleanup();
  }
});

test('serializes completion against submission without bypassing existing queued messages', async () => {
  const f = fixture();
  try {
    await f.manager.send(f.submit('First'));
    const send = f.manager.send(f.submit('Second'));
    f.finish();
    await send;
    await f.tick();
    assert.deepEqual(f.sent, ['First']);
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.items[0]?.content, 'Second');
  } finally {
    await f.cleanup();
  }
});

test('a Provider failure after acceptance leaves a failed history message and pauses the remaining queue', async () => {
  const f = fixture();
  try {
    await f.manager.send(f.submit('First'));
    await f.manager.send(f.submit('Second'));
    f.manager.sessions.sendTurn = async () => {
      throw new Error('Provider unavailable');
    };
    f.finish();
    await f.tick();
    assert.equal(f.storage.getChatSnapshot(f.threadId)?.messages[0]?.status, 'failed');
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.items[0]?.content, 'Second');
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.reason, 'failed');
  } finally {
    await f.cleanup();
  }
});

test('enqueuing an earlier draft revision preserves a concurrently saved draft', async () => {
  const f = fixture();
  try {
    const previous = f.storage.getChatThread(f.threadId)!.draftRevision;
    f.storage.updateChatDraft(f.threadId, previous, 'Newer draft');
    await f.manager.send({ ...f.submit('Earlier submission'), expectedDraftRevision: previous });
    assert.equal(f.storage.getChatThread(f.threadId)?.draft, 'Newer draft');
    assert.equal(
      f.storage.getChatThread(f.threadId)?.messageQueue?.items[0]?.content,
      'Earlier submission',
    );
  } finally {
    await f.cleanup();
  }
});

test('archiving preserves the queue and restoring does not authorize automatic execution', async () => {
  const f = fixture();
  try {
    await f.manager.send(f.submit('Next'));
    f.storage.saveChatThread({
      ...f.storage.getChatThread(f.threadId)!,
      archivedAt: new Date().toISOString(),
      status: 'idle',
      activeTurnId: null,
      agentTurn: null,
    });
    assert.equal(f.storage.getChatThread(f.threadId)?.messageQueue?.reason, 'archived');
    f.storage.saveChatThread({ ...f.storage.getChatThread(f.threadId)!, archivedAt: null });
    await f.tick();
    assert.equal(f.sent.length, 0);
    await f.manager.manageMessageQueue({ threadId: f.threadId, action: 'resume' });
    await f.tick();
    assert.deepEqual(f.sent, ['Next']);
  } finally {
    await f.cleanup();
  }
});

test('freezes configuration before async setup and adopts saved choices only for the next queued turn', async () => {
  const f = fixture();
  try {
    f.finish();
    await f.tick();
    const originalEnsure = f.manager.sessions.ensureReady.bind(f.manager.sessions);
    let release!: () => void;
    const setupGate = new Promise<void>((resolve) => {
      release = resolve;
    });
    f.manager.sessions.ensureReady = async (...args) => {
      await setupGate;
      return originalEnsure(...args);
    };
    await f.manager.send(f.submit('Current'));
    const original = f.storage.getChatThread(f.threadId)!.turnConfiguration!;
    assert.equal(original.modelId, 'model');
    const saved = f.manager.updateConfiguration({
      threadId: f.threadId,
      providerInstanceId: original.providerInstanceId!,
      modelId: 'next-model',
      modelOptions: {
        reasoningEffort: 'high',
        fastMode: 'fast',
        reasoningAuto: true,
        variant: 'extended',
      },
      runtimeMode: 'codex-full-access',
      interactionMode: 'plan',
      autoAcceptPermissions: true,
    });
    assert.equal(saved.thread.modelId, 'next-model');
    assert.deepEqual(saved.thread.turnConfiguration, original);
    await f.manager.send(f.submit('Next'));
    release();
    await f.tick();
    assert.equal(f.turnInputs.length, 1);
    assert.equal(f.turnInputs[0]?.modelSelection?.model, 'model');
    assert.equal(f.turnInputs[0]?.runtimeMode, 'provider-default');
    assert.equal(f.turnInputs[0]?.interactionMode, 'default');
    assert.equal(f.turnInputs[0]?.autoAcceptPermissions, false);
    f.finish();
    await f.tick();
    assert.equal(f.turnInputs.length, 2);
    assert.equal(f.turnInputs[1]?.modelSelection?.model, 'next-model');
    assert.deepEqual(f.turnInputs[1]?.modelSelection?.options, {
      reasoningEffort: 'high',
      fastMode: 'fast',
      reasoningAuto: true,
      variant: 'extended',
    });
    assert.equal(f.turnInputs[1]?.runtimeMode, 'codex-full-access');
    assert.equal(f.turnInputs[1]?.interactionMode, 'plan');
    assert.equal(f.turnInputs[1]?.autoAcceptPermissions, true);
    assert.equal(f.storage.getChatSnapshot(f.threadId)?.messages.at(-1)?.interactionMode, 'plan');
  } finally {
    await f.cleanup();
  }
});

test('keeps logical turn continuations and assistant messages on the original configuration', async () => {
  const f = fixture();
  try {
    const thread = f.storage.getChatThread(f.threadId)!;
    f.storage.saveChatThread({
      ...thread,
      interactionMode: 'plan',
      turnConfiguration: ChatTurnConfigurationSchema.parse({ ...thread, interactionMode: 'plan' }),
      activeTurnId: null,
      agentTurn: { logicalTurnId: TurnIdSchema.parse('initial-turn'), phase: 'waiting-agents' },
    });
    f.manager.updateConfiguration({
      threadId: f.threadId,
      providerInstanceId: thread.providerInstanceId!,
      modelId: 'next-model',
      interactionMode: 'default',
      runtimeMode: 'codex-full-access',
      autoAcceptPermissions: true,
    });
    await f.manager.send({ ...f.submit('Agent result'), source: 'agent-notification' });
    await f.tick();
    assert.equal(f.turnInputs[0]?.modelSelection?.model, 'model');
    assert.equal(f.turnInputs[0]?.interactionMode, 'plan');
    assert.equal(f.turnInputs[0]?.runtimeMode, 'provider-default');
    assert.equal(f.turnInputs[0]?.autoAcceptPermissions, false);
    assert.equal(f.storage.getChatSnapshot(f.threadId)?.messages[0]?.interactionMode, 'plan');
    f.events.publish({
      eventId: randomUUID(),
      type: 'content.delta',
      provider: 'codex',
      providerInstanceId: thread.providerInstanceId!,
      threadId: f.threadId,
      turnId: f.storage.getChatThread(f.threadId)!.activeTurnId!,
      createdAt: new Date().toISOString(),
      payload: { delta: 'Still planning' },
    } as ProviderRuntimeEvent);
    await f.tick();
    const assistant = f.storage
      .getChatSnapshot(f.threadId)
      ?.messages.find((m) => m.role === 'assistant');
    assert.equal(assistant?.interactionMode, 'plan');
    const reopened = new RuntimeStorage(f.databasePath);
    assert.equal(reopened.getChatThread(f.threadId)?.turnConfiguration?.interactionMode, 'plan');
    assert.equal(reopened.getChatThread(f.threadId)?.interactionMode, 'default');
    reopened.close();
  } finally {
    await f.cleanup();
  }
});

test('inherits the active turn settings when creating a managed child without reverting Composer choices', async () => {
  const f = fixture();
  try {
    const thread = f.storage.getChatThread(f.threadId)!;
    f.manager.updateConfiguration({
      threadId: f.threadId,
      providerInstanceId: thread.providerInstanceId!,
      modelId: 'next-model',
      runtimeMode: 'codex-full-access',
      autoAcceptPermissions: true,
    });
    const child = f.manager.createAgent({
      parentThreadId: f.threadId,
      title: 'Child',
      prompt: 'Task',
    });
    const childThread = f.storage.getChatThread(child.threadId!)!;
    assert.equal(childThread.modelId, 'model');
    assert.equal(childThread.runtimeMode, 'provider-default');
    assert.equal(childThread.autoAcceptPermissions, false);
    assert.equal(f.storage.getChatThread(f.threadId)?.modelId, 'next-model');
    await f.tick();
  } finally {
    await f.cleanup();
  }
});

test('Composer registration is durable and idempotent before Provider work, and cancellation fences acceptance', async () => {
  const f = fixture();
  try {
    const input = { ...f.submit('Draft'), composerDraft: { text: '  Draft  ' } };
    const first = f.storage.registerComposerSubmission(input);
    assert.equal(first.submission.status, 'preparing');
    assert.equal(f.storage.registerComposerSubmission(input).replayed, true);
    assert.throws(
      () => f.storage.registerComposerSubmission({ ...input, content: 'Other' }),
      /different/,
    );
    f.storage.updateComposerSubmission(input.commandId, {
      status: 'cancelled',
      recovery: 'pending',
    });
    const restored = f.storage.restoreComposerSubmission({
      threadId: f.threadId,
      commandId: input.commandId,
      expectedDraftRevision: f.storage.getChatThread(f.threadId)!.draftRevision,
    });
    assert.equal(restored.draft, '  Draft  ');
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.recovery, 'restored');
    assert.equal((await f.manager.send(input)).disposition, 'preparing');
    await f.tick();
    assert.deepEqual(f.sent, []);
  } finally {
    await f.cleanup();
  }
});

test('Composer queue startup failures retain a recoverable original draft across database reopen', async () => {
  const f = fixture();
  try {
    const input = { ...f.submit('Queued'), composerDraft: { text: '  Queued  ' } };
    assert.equal((await f.manager.send(input)).disposition, 'preparing');
    await f.tick();
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'queued');
    f.manager.sessions.sendTurn = async () => {
      throw new Error('Startup rejected');
    };
    f.finish();
    await f.tick();
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'failed');
    const reopened = new RuntimeStorage(f.databasePath);
    try {
      const restored = reopened.restoreComposerSubmission({
        threadId: f.threadId,
        commandId: input.commandId,
        expectedDraftRevision: reopened.getChatThread(f.threadId)!.draftRevision,
      });
      assert.equal(restored.draft, '  Queued  ');
      assert.deepEqual(restored.failedComposerMessageIds, [input.messageId]);
    } finally {
      reopened.close();
    }
  } finally {
    await f.cleanup();
  }
});

for (const action of ['edit', 'remove'] as const) {
  test(`settles Composer ownership when a queued message is ${action}`, async () => {
    const f = fixture();
    try {
      const input = { ...f.submit('Queued'), composerDraft: { text: 'Queued' } };
      await f.manager.send(input);
      await f.tick();
      const thread = f.storage.getChatThread(f.threadId)!;
      f.storage.manageChatMessageQueue({
        threadId: f.threadId,
        messageId: input.messageId,
        action,
        expectedDraftRevision: thread.draftRevision,
      });
      assert.equal(f.storage.getComposerSubmission(input.commandId)?.recovery, 'retained');
      assert.deepEqual(f.storage.listComposerSubmissions(f.threadId), []);
      assert.equal(f.storage.getChatThread(f.threadId)?.draft, action === 'edit' ? 'Queued' : '');
    } finally {
      await f.cleanup();
    }
  });
}

test('Stop during Provider preparation fences dispatch even after the draft has been restored', async () => {
  const f = fixture();
  try {
    f.storage.saveChatThread({
      ...f.storage.getChatThread(f.threadId)!,
      status: 'idle',
      activeTurnId: null,
      agentTurn: null,
    });
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const original = f.manager.sessions.ensureReady.bind(f.manager.sessions);
    f.manager.sessions.ensureReady = async (...args) => {
      await gate;
      return original(...args);
    };
    const input = { ...f.submit('Original'), composerDraft: { text: '  Original  ' } };
    await f.manager.send(input);
    await f.tick();
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'starting');
    await f.manager.interrupt(f.threadId);
    f.manager.restoreSubmission({
      threadId: f.threadId,
      commandId: input.commandId,
      expectedDraftRevision: f.storage.getChatThread(f.threadId)!.draftRevision,
    });
    release();
    await f.tick();
    assert.deepEqual(f.sent, []);
    assert.equal(f.storage.getChatThread(f.threadId)?.draft, '  Original  ');
  } finally {
    await f.cleanup();
  }
});

test('restoration cannot overwrite a newer durable draft and does not hide its failed message', async () => {
  const f = fixture();
  try {
    const input = { ...f.submit('Original'), composerDraft: { text: 'Original' } };
    await f.manager.send(input);
    await f.tick();
    f.manager.sessions.sendTurn = async () => {
      throw new Error('Rejected');
    };
    f.finish();
    await f.tick();
    const revision = f.storage.getChatThread(f.threadId)!.draftRevision;
    f.storage.updateChatDraft(f.threadId, revision, 'Newer');
    assert.throws(
      () =>
        f.manager.restoreSubmission({
          threadId: f.threadId,
          commandId: input.commandId,
          expectedDraftRevision: revision,
        }),
      /newer draft/,
    );
    assert.equal(f.storage.getChatThread(f.threadId)?.draft, 'Newer');
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.recovery, 'pending');
    assert.equal(f.storage.getChatThread(f.threadId)?.failedComposerMessageIds, undefined);
  } finally {
    await f.cleanup();
  }
});

test('startup cancels an unstarted durable submission without unattended dispatch', async () => {
  const f = fixture();
  try {
    const input = { ...f.submit('Unstarted'), composerDraft: { text: 'Unstarted' } };
    f.storage.registerComposerSubmission(input);
    f.manager.sessions.prepareForStartup = async () => {};
    await f.manager.start();
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'cancelled');
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.recovery, 'pending');
    assert.deepEqual(f.sent, []);
  } finally {
    await f.cleanup();
  }
});

test('Provider transport timeout stays unresolved instead of restoring a possibly executed message', async () => {
  const f = fixture();
  try {
    f.storage.saveChatThread({
      ...f.storage.getChatThread(f.threadId)!,
      status: 'idle',
      activeTurnId: null,
      agentTurn: null,
    });
    f.manager.sessions.sendTurn = async () => {
      throw new Error('Codex request turn/start timed out.');
    };
    const input = { ...f.submit('Once'), composerDraft: { text: 'Once' } };
    await f.manager.send(input);
    await f.tick();
    const submission = f.storage.getComposerSubmission(input.commandId)!;
    assert.equal(submission.status, 'starting');
    assert.equal(submission.dispatched, true);
    assert.equal(submission.recovery, undefined);
    assert.equal(f.storage.getChatThread(f.threadId)?.draft, '');
    await f.manager.send(input);
    await f.tick();
    assert.equal(f.storage.getChatSnapshot(f.threadId)?.messages.length, 1);
  } finally {
    await f.cleanup();
  }
});

test('a turn finishing before command acceptance changes a predicted queue submission into a direct send', async () => {
  const f = fixture();
  let release!: () => void;
  try {
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const original = f.manager.sessions.ensureReady.bind(f.manager.sessions);
    f.manager.sessions.ensureReady = async (...args) => {
      await gate;
      return original(...args);
    };
    const input = { ...f.submit('Next'), composerDraft: { text: 'Next' } };
    const accepted = f.manager.send(input);
    f.finish();
    await accepted;
    await f.tick();
    const submission = f.storage.getComposerSubmission(input.commandId)!;
    assert.equal(submission.status, 'starting');
    assert.equal(submission.wasQueued, false);
    release();
    await f.tick();
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'started');
  } finally {
    release?.();
    await f.cleanup();
  }
});

test('retaining a pre-acceptance failure preserves its message alongside a newer draft', async () => {
  const f = fixture();
  try {
    const input = { ...f.submit('Original'), composerDraft: { text: 'Original' } };
    f.storage.registerComposerSubmission(input);
    f.storage.updateComposerSubmission(input.commandId, { status: 'failed', recovery: 'pending' });
    const thread = f.storage.getChatThread(f.threadId)!;
    f.storage.updateChatDraft(f.threadId, thread.draftRevision, 'Newer');
    f.storage.restoreComposerSubmission({
      threadId: f.threadId,
      commandId: input.commandId,
      expectedDraftRevision: thread.draftRevision,
      retain: true,
    });
    assert.equal(f.storage.getChatThread(f.threadId)?.draft, 'Newer');
    assert.equal(f.storage.getChatMessage(input.messageId)?.content, 'Original');
    assert.equal(f.storage.getChatMessage(input.messageId)?.status, 'failed');
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.recovery, 'retained');
  } finally {
    await f.cleanup();
  }
});

for (const exitBeforeRejection of [false, true])
  test(`Provider exit settles Composer ownership (exit before rejection: ${exitBeforeRejection})`, async () => {
    const f = fixture();
    try {
      f.storage.saveChatThread({
        ...f.storage.getChatThread(f.threadId)!,
        status: 'idle',
        activeTurnId: null,
        agentTurn: null,
      });
      let rejectStartup!: (reason: Error) => void;
      f.manager.sessions.sendTurn = () =>
        new Promise((_, reject) => {
          rejectStartup = reject;
        });
      const input = { ...f.submit('Once'), composerDraft: { text: 'Once' } };
      await f.manager.send(input);
      await f.tick();
      assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'starting');
      if (!exitBeforeRejection) {
        rejectStartup(new Error('Codex app-server exited with code 1.'));
        await f.tick();
      }
      f.events.publish({
        eventId: randomUUID(),
        type: 'session.exited',
        createdAt: new Date().toISOString(),
        provider: 'codex',
        providerInstanceId: ProviderInstanceIdSchema.parse('queue-provider'),
        threadId: f.threadId,
        payload: { reason: 'crashed' },
      } as ProviderRuntimeEvent);
      await f.tick();
      if (exitBeforeRejection) {
        rejectStartup(new Error('Codex app-server exited with code 1.'));
        await f.tick();
      }
      assert.equal(f.storage.getChatThread(f.threadId)?.status, 'interrupted');
      assert.equal(f.storage.getComposerSubmission(input.commandId)?.recovery, 'retained');
      await f.manager.interrupt(f.threadId);
      assert.deepEqual(f.storage.listComposerSubmissions(f.threadId), []);
      assert.equal(f.storage.getChatMessage(input.messageId)?.content, 'Once');
    } finally {
      await f.cleanup();
    }
  });

test('three-level managed tasks settle original ownership after notification continuations', async () => {
  const f = fixture();
  try {
    const root = f.storage.getChatThread(f.threadId)!;
    const childId = ThreadIdSchema.parse('nested-child');
    const grandchildId = ThreadIdSchema.parse('nested-grandchild');
    const childTurn = TurnIdSchema.parse('child-turn');
    const grandchildTurn = TurnIdSchema.parse('grandchild-turn');
    const rootTurn = TurnIdSchema.parse('initial-turn');
    for (const [id, parentId, turnId] of [
      [childId, f.threadId, childTurn],
      [grandchildId, childId, grandchildTurn],
    ] as const) {
      f.storage.createChatThread(
        ChatThreadSchema.parse({
          ...root,
          id,
          parentThreadId: parentId,
          activeTurnId: turnId,
          agentTurn: { logicalTurnId: turnId, phase: 'provider-running' },
        }),
      );
      f.storage.enqueueChatAgentCommand({
        id: `task-${id}`,
        parentThreadId: parentId,
        threadId: id,
        rootThreadId: f.threadId,
        rootTurnId: rootTurn,
        ownerTurnId: parentId === f.threadId ? rootTurn : childTurn,
        kind: 'task',
        prompt: 'Inspect',
        status: 'running',
        createdAt: root.createdAt,
        updatedAt: root.updatedAt,
      });
    }
    const finishThread = (threadId: typeof childId) =>
      f.events.publish({
        eventId: randomUUID(),
        type: 'turn.completed',
        threadId,
        turnId: f.storage.getChatThread(threadId)!.activeTurnId!,
        provider: 'codex',
        providerInstanceId: root.providerInstanceId!,
        createdAt: new Date().toISOString(),
        payload: {},
      });
    f.finish();
    finishThread(childId);
    assert.equal(f.storage.getChatThread(f.threadId)?.agentTurn?.phase, 'waiting-agents');
    assert.equal(f.storage.getChatThread(childId)?.agentTurn?.phase, 'waiting-agents');
    finishThread(grandchildId);
    await f.tick();
    assert.equal(f.storage.getChatThread(childId)?.agentTurn?.phase, 'continuation-running');
    assert.equal(f.storage.activeChatAgentCommand(childId, 'task')?.id, `task-${childId}`);
    finishThread(childId);
    await f.tick();
    assert.equal(f.storage.getChatThread(childId)?.status, 'idle');
    assert.equal(f.storage.activeChatAgentCommand(childId, 'task'), undefined);
    assert.equal(f.storage.getChatThread(f.threadId)?.agentTurn?.phase, 'continuation-running');
    f.finish();
    await f.tick();
    assert.equal(f.storage.getChatThread(f.threadId)?.status, 'idle');
    assert.deepEqual(f.storage.listActiveChatAgentCommands(f.threadId, rootTurn), []);
    assert.deepEqual(f.storage.listActiveChatAgentCommands(childId, childTurn), []);
    assert.equal(f.sent.length, 2);
  } finally {
    await f.cleanup();
  }
});

for (const exitType of ['session.exited', 'turn.interrupted'] as const)
  test(`canceling nested tasks does not dispatch continuations on ${exitType}`, async () => {
    const f = fixture();
    try {
      const root = f.storage.getChatThread(f.threadId)!;
      const childId = ThreadIdSchema.parse('cancel-child');
      const grandchildId = ThreadIdSchema.parse('cancel-grandchild');
      const childTurn = TurnIdSchema.parse('cancel-child-turn');
      const grandchildTurn = TurnIdSchema.parse('cancel-grandchild-turn');
      const rootTurn = root.agentTurn!.logicalTurnId;
      for (const [id, parentId, turnId] of [
        [childId, f.threadId, childTurn],
        [grandchildId, childId, grandchildTurn],
      ] as const) {
        f.storage.createChatThread(
          ChatThreadSchema.parse({
            ...root,
            id,
            parentThreadId: parentId,
            activeTurnId: id === childId ? null : turnId,
            agentTurn: {
              logicalTurnId: turnId,
              phase: id === childId ? 'waiting-agents' : 'provider-running',
            },
          }),
        );
        f.storage.enqueueChatAgentCommand({
          id: `task-${id}`,
          parentThreadId: parentId,
          threadId: id,
          rootThreadId: f.threadId,
          rootTurnId: rootTurn,
          ownerTurnId: parentId === f.threadId ? rootTurn : childTurn,
          kind: 'task',
          prompt: 'Inspect',
          status: 'running',
          createdAt: root.createdAt,
          updatedAt: root.updatedAt,
        });
      }
      if (exitType === 'session.exited') {
        Object.assign(f.adapter, { hasSession: () => true });
        f.storage.saveSession(
          ProviderSessionSchema.parse({
            threadId: grandchildId,
            providerInstanceId: root.providerInstanceId,
            provider: 'codex',
            status: 'running',
            activeTurnId: grandchildTurn,
            runtimeMode: 'provider-default',
            cwd: f.directory,
            createdAt: root.createdAt,
            updatedAt: root.updatedAt,
          }),
        );
        f.storage.saveChatProviderAgentProjection(
          ChatAgentDescriptorSchema.parse({
            id: 'native-child',
            kind: 'provider',
            workspaceId: f.workspaceId,
            parentThreadId: grandchildId,
            originTurnId: grandchildTurn,
            threadId: null,
            providerKind: 'codex',
            providerInstanceId: root.providerInstanceId,
            modelId: 'model',
            title: 'Native child',
            detailMode: 'provider-summary',
            status: 'running',
            createdAt: root.createdAt,
            updatedAt: root.updatedAt,
          }),
          randomUUID(),
          'agent.started',
        );
      }
      const stopped: string[] = [];
      const exit = async (threadId: typeof grandchildId) => {
        stopped.push(threadId);
        if (threadId !== grandchildId) return;
        f.events.publish({
          eventId: randomUUID(),
          type: exitType,
          threadId,
          ...(exitType === 'turn.interrupted' ? { turnId: grandchildTurn } : {}),
          provider: 'codex',
          providerInstanceId: root.providerInstanceId!,
          createdAt: new Date().toISOString(),
          payload: { reason: 'stopped' },
        });
        // Allow an incorrectly queued continuation to reach the Provider before teardown resumes.
        await f.tick();
      };
      f.manager.sessions.stop = exit;
      f.manager.sessions.interrupt = exit;
      await f.manager.interrupt(f.threadId);
      await f.tick();
      assert.ok(stopped.includes(grandchildId));
      assert.deepEqual(f.sent, []);
      for (const id of [f.threadId, childId, grandchildId]) {
        assert.equal(f.storage.getChatThread(id)?.status, 'interrupted');
        assert.equal(f.storage.getChatThread(id)?.activeTurnId, null);
        assert.equal(f.storage.nextChatAgentCommand(id), undefined);
      }
      assert.deepEqual(f.storage.listActiveChatAgentCommands(f.threadId, rootTurn), []);
      assert.deepEqual(f.storage.listActiveChatAgentCommands(childId, childTurn), []);
    } finally {
      await f.cleanup();
    }
  });

test('disabled plugin admission preserves an unsent draft and blocks retry', async () => {
  const f = fixture();
  try {
    const content = '/hearth-code-simplifier:code-simplifier src';
    f.storage.updateChatDraft(
      f.threadId,
      f.storage.getChatThread(f.threadId)!.draftRevision,
      content,
    );
    f.plugins.setEnabled('hearth.code-simplifier', false);
    const input = { ...f.submit(content), composerDraft: { text: content } };
    assert.throws(() => f.manager.send(input), /Enable its plugin/);
    assert.throws(() => f.manager.send(input), /Enable its plugin/);
    assert.equal(f.storage.getChatThread(f.threadId)!.draft, content);
    assert.deepEqual(f.sent, []);
  } finally {
    await f.cleanup();
  }
});

test('disabling a plugin while queued preserves a recoverable submission and never dispatches it', async () => {
  const f = fixture();
  try {
    const content = '/hearth-code-simplifier:code-simplifier src';
    const input = { ...f.submit(content), composerDraft: { text: content } };
    await f.manager.send(input);
    await f.tick();
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'queued');
    f.plugins.setEnabled('hearth.code-simplifier', false);
    f.finish();
    await f.tick();
    assert.deepEqual(f.sent, []);
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'failed');
    const restored = f.storage.restoreComposerSubmission({
      threadId: f.threadId,
      commandId: input.commandId,
      expectedDraftRevision: f.storage.getChatThread(f.threadId)!.draftRevision,
    });
    assert.equal(restored.draft, content);
  } finally {
    await f.cleanup();
  }
});

test('disabling a plugin during session setup prevents dispatch after expansion', async () => {
  const f = fixture();
  try {
    f.finish();
    await f.tick();
    const ensure = f.manager.sessions.ensureReady;
    let release!: () => void;
    f.manager.sessions.ensureReady = async (...args) => {
      await new Promise<void>((resolve) => {
        release = resolve;
      });
      return ensure(...args);
    };
    await f.manager.send(f.submit('/hearth-code-simplifier:code-simplifier'));
    await f.tick();
    f.plugins.setEnabled('hearth.code-simplifier', false);
    release();
    await f.tick();
    assert.deepEqual(f.sent, []);
  } finally {
    await f.cleanup();
  }
});

test('native plugin submissions preserve original content and pass stable component identities', async () => {
  const f = fixture(true);
  try {
    f.finish();
    await f.tick();
    const content = '/hearth-code-simplifier:code-simplifier src';
    await f.manager.send(f.submit(content));
    await f.tick();
    assert.deepEqual(f.sent, [content]);
    assert.deepEqual(f.turnInputs[0]!.pluginCalls, f.plugins.calls(content));
  } finally {
    await f.cleanup();
  }
});

for (const enabled of [true, false])
  test(`remote queued plugins retain their submitting desktop policy when enabled=${enabled}`, async () => {
    const f = fixture(false, true);
    try {
      const owner = { owner: 'submitting-desktop', revision: 1, disabled: [] };
      const drainer = {
        owner: 'other-desktop',
        revision: 1,
        disabled: enabled ? ['hearth.code-simplifier'] : [],
      };
      const content = '/hearth-code-simplifier:code-simplifier src';
      const input = { ...f.submit(content), composerDraft: { text: content } };
      await f.plugins.run(owner, () => f.manager.send(input));
      await f.tick();
      assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'queued');
      f.plugins.sync({
        ...owner,
        revision: 2,
        disabled: enabled ? [] : ['hearth.code-simplifier'],
      });
      f.plugins.run(drainer, () => f.finish());
      await f.tick();
      if (enabled) {
        assert.equal(f.sent.length, 1);
        assert.ok(f.sent[0]?.includes(f.plugins.read('hearth.code-simplifier').markdown));
      } else {
        assert.deepEqual(f.sent, []);
        assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'failed');
      }
    } finally {
      await f.cleanup();
    }
  });

test('native plugin command metadata resolves as a managed invocation', async () => {
  const f = fixture(true);
  try {
    f.finish();
    await f.tick();
    const content = '/hearth-code-simplifier:code-simplifier src';
    await f.manager.send(
      f.submit(content, {
        version: 1,
        images: [],
        contexts: [],
        nativeCommand: 'hearth-code-simplifier:code-simplifier',
      }),
    );
    await f.tick();
    assert.deepEqual(f.sent, [content]);
    assert.equal(f.turnInputs[0]?.command, undefined);
    assert.deepEqual(f.turnInputs[0]?.pluginCalls, f.plugins.calls(content));
  } finally {
    await f.cleanup();
  }
});

test('a separate native command cannot carry a plugin alias as arguments', async () => {
  const f = fixture(true);
  try {
    f.finish();
    await f.tick();
    const content = '/review /hearth-code-simplifier:code-simplifier';
    const input = {
      ...f.submit(content, { version: 1, images: [], contexts: [], nativeCommand: 'review' }),
      composerDraft: { text: content },
    };
    await f.manager.send(input);
    await f.tick();
    assert.deepEqual(f.sent, []);
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'failed');
  } finally {
    await f.cleanup();
  }
});

test('workspace capture survives completion before send acknowledgement and publishes only settled results', async () => {
  const f = fixture(false, false, true);
  try {
    f.finish();
    await f.tick();
    await Promise.allSettled((f.manager as any).diffFinalizations);
    writeFileSync(join(f.root, 'script.txt'), 'before\n');
    const updates: any[] = [];
    const unsubscribe = f.events.on(({ event }) => {
      if (event.type === 'chat.updated' && event.turnChanges) updates.push(event);
    });
    f.manager.sessions.sendTurn = async () => {
      writeFileSync(join(f.root, 'script.txt'), 'after\n');
      f.events.publish({
        eventId: randomUUID(),
        type: 'turn.completed',
        createdAt: new Date().toISOString(),
        provider: 'codex',
        providerInstanceId: ProviderInstanceIdSchema.parse('queue-provider'),
        threadId: f.threadId,
        turnId: 'early',
        payload: {},
      } as ProviderRuntimeEvent);
      return { threadId: f.threadId, turnId: TurnIdSchema.parse('early') };
    };
    await f.manager.send(f.submit('edit file'));
    await (f.manager as any).providerOperations.get(f.threadId);
    await Promise.allSettled((f.manager as any).diffFinalizations);
    const [summary] = await f.manager.turnChanges({
      workspaceId: f.workspaceId,
      threadId: f.threadId,
      turnIds: [TurnIdSchema.parse('early')],
    });
    assert.equal(summary?.phase, 'settled');
    assert.equal(summary?.state, 'ready');
    assert.deepEqual(summary?.files, [
      { path: 'script.txt', state: 'text', additions: 1, deletions: 1 },
    ]);
    assert.equal(updates.filter((event) => event.turnChanges.turnId === 'early').length, 1);
    const exported = await f.manager.exportTurnPatch({
      workspaceId: f.workspaceId,
      collection: 'turn',
      source: {
        kind: 'chat-activity',
        threadId: f.threadId,
        turnId: TurnIdSchema.parse('early'),
        activityId: 'turn:early',
        path: 'script.txt',
      },
    });
    assert.equal(exported.state, 'ready');
    if (exported.state === 'ready') {
      assert.match(exported.patch, /-before\n\+after/);
      writeFileSync(join(f.root, 'script.txt'), 'before\n');
      execFileSync('git', ['apply', '--check', '-'], { cwd: f.root, input: exported.patch });
    }
    unsubscribe();
  } finally {
    await f.cleanup();
  }
});

test('OpenCode cumulative notifications update one unscoped activity rather than appending turn rows', async () => {
  const f = fixture();
  try {
    for (const files of [[{ file: 'a', additions: 1 }], [{ file: 'b', additions: 2 }], []]) {
      f.events.publish({
        eventId: randomUUID(),
        type: 'opencode.diff.updated',
        createdAt: new Date().toISOString(),
        provider: 'opencode',
        providerInstanceId: ProviderInstanceIdSchema.parse('queue-provider'),
        threadId: f.threadId,
        itemId: 'session:native:diff',
        payload: {
          diffScope: 'session:native:diff',
          properties: { sessionID: 'native', diff: files },
        },
      } as ProviderRuntimeEvent);
    }
    const activities = f.storage
      .getChatSnapshot(f.threadId)!
      .activities.filter((activity) => activity.eventType === 'opencode.diff.updated');
    assert.equal(activities.length, 1);
    assert.equal(activities[0]!.turnId, undefined);
    assert.equal(activities[0]!.logicalTurnId, undefined);
    assert.deepEqual((activities[0]!.payload.properties as any).diff, []);
  } finally {
    await f.cleanup();
  }
});

test('a continuation acknowledgement cannot rebind a settled logical snapshot to its physical turn', async () => {
  const f = fixture(false, false, true);
  try {
    f.finish();
    await f.tick();
    await Promise.allSettled((f.manager as any).diffFinalizations);
    const logical = TurnIdSchema.parse('logical');
    writeFileSync(join(f.root, 'file'), 'original\n');
    await (f.manager as any).turnCapture.begin(f.workspaceId, f.threadId, logical, f.root, false);
    writeFileSync(join(f.root, 'file'), 'intermediate\n');
    const current = f.storage.getChatThread(f.threadId)!;
    f.storage.saveChatThread({
      ...current,
      status: 'running',
      activeTurnId: null,
      agentTurn: { logicalTurnId: logical, phase: 'waiting-agents' },
      latestTurn: { ...current.latestTurn!, turnId: logical, state: 'running', completedAt: null },
    });
    f.manager.sessions.sendTurn = async () => {
      writeFileSync(join(f.root, 'file'), 'final\n');
      f.events.publish({
        eventId: randomUUID(),
        type: 'turn.completed',
        createdAt: new Date().toISOString(),
        provider: 'codex',
        providerInstanceId: ProviderInstanceIdSchema.parse('queue-provider'),
        threadId: f.threadId,
        turnId: 'physical',
        payload: {},
      } as ProviderRuntimeEvent);
      return { threadId: f.threadId, turnId: TurnIdSchema.parse('physical') };
    };
    await f.manager.send({ ...f.submit('continue'), source: 'agent-notification' });
    await (f.manager as any).providerOperations.get(f.threadId);
    await Promise.allSettled((f.manager as any).diffFinalizations);
    assert.equal((await f.storage.turnDiffs.metadata(f.threadId, logical))?.phase, 'settled');
    assert.equal(await f.storage.turnDiffs.metadata(f.threadId, 'physical'), null);
    const file = await f.storage.turnDiffs.read(f.threadId, logical, 'file');
    assert.equal(file?.original, 'original\n');
    assert.equal(file?.modified, 'final\n');
  } finally {
    await f.cleanup();
  }
});

test('session exit without a physical turn settles the logical snapshot after owned writers stop', async () => {
  const f = fixture(false, false, true);
  let release!: () => void;
  try {
    f.finish();
    await f.tick();
    await Promise.allSettled((f.manager as any).diffFinalizations);
    const logical = TurnIdSchema.parse('waiting-logical');
    writeFileSync(join(f.root, 'file'), 'before\n');
    await (f.manager as any).turnCapture.begin(f.workspaceId, f.threadId, logical, f.root, false);
    const current = f.storage.getChatThread(f.threadId)!;
    f.storage.saveChatThread({
      ...current,
      status: 'running',
      activeTurnId: null,
      agentTurn: { logicalTurnId: logical, phase: 'waiting-agents' },
    });
    let entered!: () => void;
    const stopping = new Promise<void>((resolve) => {
      entered = resolve;
    });
    const stopped = new Promise<void>((resolve) => {
      release = resolve;
    });
    (f.manager as any).cancelOwnedAgentWork = async () => {
      entered();
      await stopped;
    };
    f.events.publish({
      eventId: randomUUID(),
      type: 'session.exited',
      createdAt: new Date().toISOString(),
      provider: 'codex',
      providerInstanceId: ProviderInstanceIdSchema.parse('queue-provider'),
      threadId: f.threadId,
      payload: {},
    } as ProviderRuntimeEvent);
    await stopping;
    assert.equal((await f.storage.turnDiffs.metadata(f.threadId, logical))?.phase, 'collecting');
    writeFileSync(join(f.root, 'file'), 'last child write\n');
    release();
    await Promise.allSettled((f.manager as any).diffFinalizations);
    assert.equal((await f.storage.turnDiffs.metadata(f.threadId, logical))?.phase, 'settled');
    assert.equal(
      (await f.storage.turnDiffs.read(f.threadId, logical, 'file'))?.modified,
      'last child write\n',
    );
    assert.equal(f.storage.getChatThread(f.threadId)?.status, 'interrupted');
  } finally {
    release?.();
    await f.cleanup();
  }
});

test('disabling a plugin during baseline capture prevents dispatch and preserves recovery', async () => {
  const f = fixture(false, false, true);
  let release!: () => void;
  try {
    f.finish();
    await f.tick();
    await Promise.allSettled((f.manager as any).diffFinalizations);
    let entered!: () => void;
    const capturing = new Promise<void>((resolve) => {
      entered = resolve;
    });
    const blocked = new Promise<void>((resolve) => {
      release = resolve;
    });
    const begin = f.storage.turnDiffs.begin.bind(f.storage.turnDiffs);
    f.storage.turnDiffs.begin = async (...args) => {
      await begin(...args);
      entered();
      await blocked;
    };
    const content = '/hearth-code-simplifier:code-simplifier src';
    const input = { ...f.submit(content), composerDraft: { text: content } };
    await f.manager.send(input);
    await capturing;
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.dispatched, false);
    f.plugins.setEnabled('hearth.code-simplifier', false);
    release();
    await (f.manager as any).providerOperations.get(f.threadId);
    await Promise.allSettled((f.manager as any).diffFinalizations);
    assert.deepEqual(f.sent, []);
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.status, 'failed');
    assert.equal(f.storage.getComposerSubmission(input.commandId)?.dispatched, false);
    const restored = f.storage.restoreComposerSubmission({
      threadId: f.threadId,
      commandId: input.commandId,
      expectedDraftRevision: f.storage.getChatThread(f.threadId)!.draftRevision,
    });
    assert.equal(restored.draft, content);
  } finally {
    release?.();
    await f.cleanup();
  }
});

test('turn patch export applies exact filenames including control characters and UTF-8', async () => {
  const f = fixture(false, false, true);
  const target = mkdtempSync(join(tmpdir(), 'hearth-turn-patch-target-'));
  try {
    f.finish();
    await f.tick();
    await Promise.allSettled((f.manager as any).diffFinalizations);
    const names = [
      'bell\u0007.txt',
      'tab\t.txt',
      'line\n.txt',
      'quote".txt',
      'back\\slash.txt',
      '中文.txt',
      'space name.txt',
    ];
    const turn = TurnIdSchema.parse('quoted-paths');
    await (f.manager as any).turnCapture.begin(f.workspaceId, f.threadId, turn, f.root, false);
    for (const name of names) writeFileSync(join(f.root, name), 'new\n');
    await (f.manager as any).turnCapture.finish(f.threadId, turn);
    const result = await f.manager.exportTurnPatch({
      workspaceId: f.workspaceId,
      collection: 'turn',
      source: {
        kind: 'chat-activity',
        threadId: f.threadId,
        turnId: turn,
        activityId: 'turn:quoted-paths',
        path: names[0]!,
      },
    });
    assert.equal(result.state, 'ready');
    if (result.state !== 'ready') return;
    execFileSync('git', ['apply', '--check', '-'], { cwd: target, input: result.patch });
    execFileSync('git', ['apply', '-'], { cwd: target, input: result.patch });
    assert.deepEqual(readdirSync(target).sort(), [...names].sort());
    for (const name of names) assert.equal(readFileSync(join(target, name), 'utf8'), 'new\n');
  } finally {
    await f.cleanup();
    rmSync(target, { recursive: true, force: true });
  }
});

test('completion waits for pending tool evidence before finalizing oversized UTF-8 text', async () => {
  const f = fixture(false, false, true);
  let release!: () => void;
  try {
    f.finish();
    await f.tick();
    await Promise.allSettled((f.manager as any).diffFinalizations);
    const turn = TurnIdSchema.parse('pending-evidence');
    const original = '中'.repeat(400_000) + 'old\n';
    const modified = '中'.repeat(400_000) + 'new\n';
    writeFileSync(join(f.root, 'large.txt'), original);
    await (f.manager as any).turnCapture.begin(f.workspaceId, f.threadId, turn, f.root, false);
    writeFileSync(join(f.root, 'large.txt'), modified);
    const thread = f.storage.getChatThread(f.threadId)!;
    f.storage.saveChatThread({
      ...thread,
      status: 'running',
      activeTurnId: turn,
      agentTurn: { logicalTurnId: turn, phase: 'provider-running' },
    });
    let entered!: () => void;
    const reading = new Promise<void>((resolve) => {
      entered = resolve;
    });
    const blocked = new Promise<void>((resolve) => {
      release = resolve;
    });
    (f.manager as any).readDiffFile = async () => {
      entered();
      await blocked;
      return { kind: 'text', content: modified };
    };
    (f.manager as any).captureDiffEvidence(f.storage.getChatThread(f.threadId)!, {
      id: 'edit-large',
      turnId: turn,
      status: 'done',
      createdAt: new Date().toISOString(),
      payload: {
        toolName: 'Edit',
        itemType: 'file-change',
        action: 'edit',
        status: 'completed',
        input: { file_path: join(f.root, 'large.txt'), old_string: 'old', new_string: 'new' },
      },
    });
    await reading;
    f.finish();
    await f.tick();
    assert.equal((await f.storage.turnDiffs.metadata(f.threadId, turn))?.phase, 'collecting');
    release();
    await Promise.allSettled((f.manager as any).diffFinalizations);
    const [summary] = await f.manager.turnChanges({
      workspaceId: f.workspaceId,
      threadId: f.threadId,
      turnIds: [turn],
    });
    assert.equal(summary?.phase, 'settled');
    assert.equal(summary?.state, 'ready');
    assert.deepEqual(summary?.files, [
      { path: 'large.txt', state: 'text', additions: 1, deletions: 1 },
    ]);
    const file = await f.storage.turnDiffs.read(f.threadId, turn, 'large.txt');
    assert.equal(file?.original, original);
    assert.equal(file?.modified, modified);
  } finally {
    release?.();
    await f.cleanup();
  }
});

test('failed continuation captures the last child write before allowing the next baseline', async () => {
  const f = fixture(false, false, true);
  let release!: () => void;
  let cancellation: Promise<void> | undefined;
  try {
    f.finish();
    await f.tick();
    await Promise.allSettled((f.manager as any).diffFinalizations);
    const turn = TurnIdSchema.parse('failed-continuation');
    writeFileSync(join(f.root, 'file'), 'before\n');
    await (f.manager as any).turnCapture.begin(f.workspaceId, f.threadId, turn, f.root, false);
    writeFileSync(join(f.root, 'file'), 'middle\n');
    const current = f.storage.getChatThread(f.threadId)!;
    f.storage.saveChatThread({
      ...current,
      status: 'running',
      activeTurnId: null,
      agentTurn: { logicalTurnId: turn, phase: 'waiting-agents' },
      latestTurn: { ...current.latestTurn!, turnId: turn, state: 'running', completedAt: null },
    });
    let entered!: () => void;
    const stopping = new Promise<void>((resolve) => {
      entered = resolve;
    });
    const stopped = new Promise<void>((resolve) => {
      release = resolve;
    });
    (f.manager as any).cancelOwnedAgentWork = () =>
      (cancellation = (async () => {
        entered();
        await stopped;
        writeFileSync(join(f.root, 'file'), 'last child write\n');
      })());
    f.manager.sessions.sendTurn = async () => {
      throw new Error('request rejected');
    };
    await f.manager.send({ ...f.submit('continue'), source: 'agent-notification' });
    await (f.manager as any).providerOperations.get(f.threadId);
    await stopping;
    assert.equal((await f.storage.turnDiffs.metadata(f.threadId, turn))?.phase, 'collecting');
    let nextStarted = false;
    const next = (f.manager as any).turnCapture
      .begin(f.workspaceId, f.threadId, 'next', f.root, false)
      .then(() => {
        nextStarted = true;
      });
    await f.tick();
    assert.equal(nextStarted, false);
    release();
    await cancellation;
    await Promise.allSettled((f.manager as any).diffFinalizations);
    await next;
    assert.equal(
      (await f.storage.turnDiffs.read(f.threadId, turn, 'file'))?.modified,
      'last child write\n',
    );
    writeFileSync(join(f.root, 'file'), 'next turn\n');
    await (f.manager as any).turnCapture.finish(f.threadId, 'next');
    assert.equal(
      (await f.storage.turnDiffs.read(f.threadId, 'next', 'file'))?.original,
      'last child write\n',
    );
  } finally {
    release?.();
    await cancellation;
    await f.cleanup();
  }
});

test('directory replacement exports an applicable patch with complete deletion statistics', async () => {
  const f = fixture(false, false, true);
  const target = mkdtempSync(join(tmpdir(), 'hearth-directory-patch-'));
  try {
    f.finish();
    await f.tick();
    await Promise.allSettled((f.manager as any).diffFinalizations);
    for (const root of [f.root, target]) {
      mkdirSync(join(root, 'dir', 'nested'), { recursive: true });
      writeFileSync(join(root, 'dir', 'nested', 'child.txt'), 'old\nsecond\n');
    }
    const turn = TurnIdSchema.parse('directory-replacement');
    await (f.manager as any).turnCapture.begin(f.workspaceId, f.threadId, turn, f.root, false);
    rmSync(join(f.root, 'dir'), { recursive: true });
    writeFileSync(join(f.root, 'dir'), 'replacement\n');
    await (f.manager as any).turnCapture.finish(f.threadId, turn);
    const [summary] = await f.manager.turnChanges({
      workspaceId: f.workspaceId,
      threadId: f.threadId,
      turnIds: [turn],
    });
    assert.equal(summary?.state, 'ready');
    assert.deepEqual(summary?.files, [
      { path: 'dir', state: 'text', additions: 1, deletions: 0 },
      { path: 'dir/nested/child.txt', state: 'text', additions: 0, deletions: 2 },
    ]);
    const result = await f.manager.exportTurnPatch({
      workspaceId: f.workspaceId,
      collection: 'turn',
      source: {
        kind: 'chat-activity',
        threadId: f.threadId,
        turnId: turn,
        activityId: 'turn:directory-replacement',
        path: 'dir',
      },
    });
    assert.equal(result.state, 'ready');
    if (result.state !== 'ready') return;
    execFileSync('git', ['apply', '--check', '-'], { cwd: target, input: result.patch });
    execFileSync('git', ['apply', '-'], { cwd: target, input: result.patch });
    assert.deepEqual(readdirSync(target), ['dir']);
    assert.equal(readFileSync(join(target, 'dir'), 'utf8'), 'replacement\n');
  } finally {
    await f.cleanup();
    rmSync(target, { recursive: true, force: true });
  }
});

test('submodule summary, file Diff and exported patch share one settled boundary', async () => {
  const f = fixture(false, false, true);
  const target = mkdtempSync(join(tmpdir(), 'hearth-submodule-patch-'));
  try {
    f.finish();
    await f.tick();
    await Promise.allSettled((f.manager as any).diffFinalizations);
    const module = join(f.root, 'module');
    mkdirSync(module);
    const git = (cwd: string, ...args: string[]) =>
      execFileSync('git', ['-C', cwd, ...args], { stdio: 'pipe' });
    git(f.root, 'init', '-q');
    git(module, 'init', '-q');
    writeFileSync(join(module, 'file.txt'), 'before\n');
    git(module, 'add', '.');
    git(
      module,
      '-c',
      'user.name=Test',
      '-c',
      'user.email=test@example.com',
      'commit',
      '-qm',
      'initial',
    );
    git(f.root, 'add', 'module');
    mkdirSync(join(target, 'module'));
    writeFileSync(join(target, 'module', 'file.txt'), 'before\n');
    const turn = TurnIdSchema.parse('submodule-boundary');
    await (f.manager as any).turnCapture.begin(f.workspaceId, f.threadId, turn, f.root, false);
    writeFileSync(join(module, 'file.txt'), 'after\nsecond\n');
    writeFileSync(join(module, 'empty.txt'), '');
    await (f.manager as any).turnCapture.finish(f.threadId, turn);
    const [summary] = await f.manager.turnChanges({
      workspaceId: f.workspaceId,
      threadId: f.threadId,
      turnIds: [turn],
    });
    assert.equal(summary?.state, 'ready');
    assert.deepEqual(summary?.files, [
      { path: 'module/empty.txt', state: 'text', additions: 0, deletions: 0 },
      { path: 'module/file.txt', state: 'text', additions: 2, deletions: 1 },
    ]);
    const source = {
      kind: 'chat-activity' as const,
      threadId: f.threadId,
      turnId: turn,
      activityId: 'turn:submodule-boundary',
      path: 'module/file.txt',
    };
    assert.deepEqual(await f.manager.turnDiff(f.workspaceId, source), {
      path: 'module/file.txt',
      state: 'text',
      original: 'before\n',
      modified: 'after\nsecond\n',
    });
    const result = await f.manager.exportTurnPatch({
      workspaceId: f.workspaceId,
      collection: 'turn',
      source,
    });
    assert.equal(result.state, 'ready');
    if (result.state !== 'ready') return;
    execFileSync('git', ['apply', '--check', '-'], { cwd: target, input: result.patch });
    execFileSync('git', ['apply', '-'], { cwd: target, input: result.patch });
    assert.equal(readFileSync(join(target, 'module', 'file.txt'), 'utf8'), 'after\nsecond\n');
    assert.equal(readFileSync(join(target, 'module', 'empty.txt'), 'utf8'), '');
  } finally {
    await f.cleanup();
    rmSync(target, { recursive: true, force: true });
  }
});
