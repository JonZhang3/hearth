import { test, expect } from 'bun:test';
import { mkdtemp, mkdir, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, dirname } from 'node:path';
import { ChatThreadSchema, ChatMessageSchema, RuntimeInstanceIdSchema } from '@hearth/contracts';
import { ChatManager } from './chat-manager';
import { RuntimeEventBus } from './event-bus';

test('file undo validates shared workspaces, drafts and sequence and publishes without changing history', async () => {
  const cwd = await mkdtemp(join(tmpdir(), 'hearth-undo-action-'));
  try {
    const at = new Date().toISOString();
    const thread = ChatThreadSchema.parse({
      id: 'thread',
      workspaceId: 'workspace',
      title: 'Undo',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt: at,
      updatedAt: at,
    });
    const user = ChatMessageSchema.parse({
      id: 'user',
      threadId: thread.id,
      turnId: 'turn',
      role: 'user',
      stream: 'assistant',
      content: 'Keep me',
      status: 'done',
      createdAt: at,
      updatedAt: at,
    });
    const workspace = { id: thread.workspaceId, path: cwd, availability: 'available' };
    const shared = { ...workspace, id: 'shared' };
    let point = {
      messageId: user.id,
      threadId: thread.id,
      workspaceId: thread.workspaceId,
      turnId: user.turnId,
      before: {},
      after: {},
      files: [{ path: 'edit.txt', kind: 'modified', additions: 1, deletions: 1 }],
      ordinal: 0,
      createdAt: at,
      overlapped: false,
    };
    let sequence = 1;
    let running = false;
    let dirty = false;
    let executions = 0;
    const storage = {
      getChatThread: () => thread,
      getChatMessage: () => user,
      getWorkspace: () => workspace,
      listProjects: () => [{ workspaces: [workspace, shared] }],
      listChatThreads: (id: string) =>
        id === 'shared' && running ? [{ ...thread, status: 'running' }] : [],
      getChatCheckpointForTurn: () => point,
      getChatCheckpoint: () => point,
      listChatCheckpoints: () => [point],
      getChatThreadSequence: () => sequence,
      getWorkspaceSession: (id: string) => ({
        tabs:
          id === 'shared' && dirty
            ? [{ kind: 'file', relativePath: 'edit.txt', dirtyDraftContent: 'draft' }]
            : [],
      }),
      getChatSnapshot: () => ({
        thread,
        messages: [user],
        activities: [],
        snapshotSequence: sequence,
      }),
      saveChatThread: () => {
        sequence++;
        return thread;
      },
      listPendingChatActivities: () => [],
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('undo-runtime'));
    const updates: Array<{ type: string; turnFileChanges?: Array<{ undoState?: string }> }> = [];
    bus.on(({ event }) => updates.push(event));
    const checkpoints = {
      previewFileUndo: async () => ({ checkpoint: point, paths: ['edit.txt'], conflicts: [] }),
      undoFiles: async () => {
        executions++;
        point = { ...point, fileUndo: { phase: 'done' } } as typeof point;
      },
    };
    const manager = new ChatManager(
      storage as never,
      {} as never,
      bus,
      undefined,
      checkpoints as never,
    );
    const preview = () =>
      manager.action(thread.id, { action: 'turn.files.undo.preview', turnId: user.turnId! });
    await mkdir(join(cwd, 'nested'));
    running = true;
    for (const path of [cwd, dirname(cwd), join(cwd, 'nested')]) {
      shared.path = path;
      await expect(preview()).rejects.toThrow('Stop running conversations');
    }
    shared.path = cwd;
    running = false;
    dirty = true;
    const blocked = await preview();
    expect(blocked).toMatchObject({ conflicts: ['edit.txt'] });
    await expect(
      manager.action(thread.id, {
        action: 'turn.files.undo.execute',
        turnId: user.turnId!,
        basedOnSequence: sequence,
      }),
    ).rejects.toThrow('Files changed');
    dirty = false;
    const old = await preview();
    if (old.action !== 'turn.files.undo.preview') throw new Error('Unexpected preview');
    sequence++;
    await expect(
      manager.action(thread.id, {
        action: 'turn.files.undo.execute',
        turnId: user.turnId!,
        basedOnSequence: old.basedOnSequence,
      }),
    ).rejects.toThrow('Review the file undo again');
    point = { ...point, fileUndo: { phase: 'prepared' } } as typeof point;
    await expect(
      manager.send({
        threadId: thread.id,
        commandId: 'blocked' as never,
        messageId: 'blocked-message' as never,
        createdAt: at,
        content: 'New work',
      }),
    ).rejects.toThrow('pending Workspace rollback');
    point = { ...point, fileUndo: undefined } as typeof point;
    const result = await manager.action(thread.id, {
      action: 'turn.files.undo.execute',
      turnId: user.turnId!,
      basedOnSequence: sequence,
    });
    expect(result).toMatchObject({ summary: { undoState: 'done', canUndo: false } });
    expect(executions).toBe(1);
    expect(manager.get(thread.id).messages).toEqual([
      expect.objectContaining({ content: 'Keep me' }),
    ]);
    expect(
      updates.some(
        (event) =>
          event.type === 'chat.updated' && event.turnFileChanges?.[0]?.undoState === 'done',
      ),
    ).toBe(true);
    expect(updates.some((event) => event.type === 'files.changed')).toBe(true);
    expect(updates.some((event) => event.type === 'git.changed')).toBe(true);
  } finally {
    await rm(cwd, { recursive: true, force: true });
  }
});
