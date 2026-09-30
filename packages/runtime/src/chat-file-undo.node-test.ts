import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, readFile, writeFile, rename, rm, chmod, stat } from 'node:fs/promises';
import { execFileSync } from 'node:child_process';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { ChatThreadSchema, ChatMessageSchema, type ChatMessageId } from '@hearth/contracts';
import { RuntimeStorage } from './storage.ts';
import { ChatCheckpoints } from './chat-checkpoints.ts';

async function fixture(
  run: (value: {
    root: string;
    workspace: string;
    storage: RuntimeStorage;
    checkpoints: ChatCheckpoints;
    messageId: ChatMessageId;
  }) => Promise<void>,
) {
  const root = await mkdtemp(join(tmpdir(), 'hearth-file-undo-'));
  const workspace = join(root, 'workspace');
  const storage = new RuntimeStorage(':memory:');
  try {
    execFileSync('git', ['init', '-q', workspace]);
    await writeFile(join(workspace, 'edit.txt'), 'before\n');
    await writeFile(join(workspace, 'delete.txt'), 'deleted content\n');
    await writeFile(join(workspace, 'rename.txt'), 'renamed content\n');
    await chmod(join(workspace, 'edit.txt'), 0o640);
    execFileSync('git', ['-C', workspace, 'add', '.']);
    const at = new Date().toISOString();
    storage.saveProject({
      id: 'project' as never,
      name: 'Undo',
      rootPath: workspace,
      vcs: 'git',
      createdAt: at,
      updatedAt: at,
    });
    storage.syncWorkspaces('project' as never, [
      {
        id: 'workspace' as never,
        projectId: 'project' as never,
        path: workspace,
        branch: null,
        head: null,
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const thread = storage.createChatThread(
      ChatThreadSchema.parse({
        id: 'thread',
        workspaceId: 'workspace',
        title: 'Undo',
        providerInstanceId: null,
        modelId: null,
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 0,
        configurationLocked: false,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt: at,
        updatedAt: at,
      }),
    );
    const checkpoints = new ChatCheckpoints(join(root, 'objects'), storage);
    const messageId = 'user' as ChatMessageId;
    storage.saveChatMessageProjection(
      thread,
      ChatMessageSchema.parse({
        id: messageId,
        threadId: thread.id,
        turnId: 'turn-1',
        role: 'user',
        content: 'Edit files',
        ordinal: 0,
        status: 'done',
        createdAt: at,
        updatedAt: at,
      }),
      'user-event',
      'message.created',
    );
    await checkpoints.begin(
      { messageId, threadId: thread.id, workspaceId: thread.workspaceId, ordinal: 0, native: {} },
      workspace,
    );
    await writeFile(join(workspace, 'edit.txt'), 'agent\n');
    await chmod(join(workspace, 'edit.txt'), 0o755);
    await rm(join(workspace, 'delete.txt'));
    await rename(join(workspace, 'rename.txt'), join(workspace, 'renamed.txt'));
    await writeFile(join(workspace, 'new.txt'), 'new content\n');
    await checkpoints.finish(messageId, workspace);
    await run({ root, workspace, storage, checkpoints, messageId });
  } finally {
    storage.close();
    await rm(root, { recursive: true, force: true });
  }
}

test('undo restores only this Turn and preserves index, unrelated edits and immutable history', async () =>
  fixture(async ({ workspace, storage, checkpoints, messageId }) => {
    const point = storage.getChatCheckpoint(messageId)!;
    const threadBefore = storage.getChatThread(point.threadId);
    const index = await readFile(join(workspace, '.git/index'));
    await writeFile(join(workspace, 'unrelated.txt'), 'later edit');
    const laterId = 'later' as ChatMessageId;
    await checkpoints.begin(
      {
        messageId: laterId,
        threadId: point.threadId,
        workspaceId: point.workspaceId,
        ordinal: 2,
        native: {},
      },
      workspace,
    );
    await writeFile(join(workspace, 'unrelated.txt'), 'later turn');
    await checkpoints.finish(laterId, workspace);
    const later = storage.getChatCheckpoint(laterId);
    const preview = await checkpoints.previewFileUndo(messageId, workspace);
    assert.equal(preview.conflicts.length, 0);
    assert.ok(preview.paths.includes('new.txt'));
    await checkpoints.undoFiles(messageId, workspace);
    assert.equal(await readFile(join(workspace, 'edit.txt'), 'utf8'), 'before\n');
    assert.equal((await stat(join(workspace, 'edit.txt'))).mode & 0o777, 0o640);
    assert.equal(await readFile(join(workspace, 'delete.txt'), 'utf8'), 'deleted content\n');
    assert.equal(await readFile(join(workspace, 'rename.txt'), 'utf8'), 'renamed content\n');
    await assert.rejects(stat(join(workspace, 'new.txt')));
    await assert.rejects(stat(join(workspace, 'renamed.txt')));
    assert.equal(await readFile(join(workspace, 'unrelated.txt'), 'utf8'), 'later turn');
    assert.deepEqual(await readFile(join(workspace, '.git/index')), index);
    assert.deepEqual(storage.getChatThread(point.threadId), threadBefore);
    assert.deepEqual(storage.getChatCheckpoint(laterId), later);
    assert.deepEqual(storage.getChatCheckpoint(messageId)?.files, point.files);
    assert.equal(storage.getChatCheckpoint(messageId)?.fileUndo?.phase, 'done');
    await assert.rejects(checkpoints.undoFiles(messageId, workspace), /cannot be undone/);
  }));

test('later edits and overlapping checkpoints block undo before writing', async () =>
  fixture(async ({ workspace, storage, checkpoints, messageId }) => {
    await writeFile(join(workspace, 'edit.txt'), 'manual edit');
    assert.deepEqual((await checkpoints.previewFileUndo(messageId, workspace)).conflicts, [
      'edit.txt',
    ]);
    await assert.rejects(checkpoints.undoFiles(messageId, workspace), /Files changed/);
    assert.equal(await readFile(join(workspace, 'edit.txt'), 'utf8'), 'manual edit');
    storage.saveChatCheckpoint({ ...storage.getChatCheckpoint(messageId)!, overlapped: true });
    await assert.rejects(checkpoints.previewFileUndo(messageId, workspace));
  }));

test('a failed partial restore rolls back and can be retried', async () =>
  fixture(async ({ workspace, storage, checkpoints, messageId }) => {
    const restore = checkpoints.restoreFiles.bind(checkpoints);
    let first = true;
    checkpoints.restoreFiles = async (cwd, point) => {
      if (!first) return restore(cwd, point);
      first = false;
      await restore(cwd, {
        ...point,
        operation: { ...point.operation!, paths: point.operation!.paths.slice(0, 1) },
      });
      throw new Error('Injected write failure');
    };
    await assert.rejects(checkpoints.undoFiles(messageId, workspace), /Injected write failure/);
    assert.equal(await readFile(join(workspace, 'edit.txt'), 'utf8'), 'agent\n');
    assert.equal(storage.getChatCheckpoint(messageId)?.fileUndo, undefined);
    await checkpoints.undoFiles(messageId, workspace);
    assert.equal(storage.getChatCheckpoint(messageId)?.fileUndo?.phase, 'done');
  }));

test('an interrupted partial restore retains its journal and recovers on explicit retry', async () =>
  fixture(async ({ root, workspace, storage, checkpoints, messageId }) => {
    const restore = checkpoints.restoreFiles.bind(checkpoints);
    let first = true;
    checkpoints.restoreFiles = async (cwd, point) => {
      if (first) {
        first = false;
        await restore(cwd, {
          ...point,
          operation: { ...point.operation!, paths: point.operation!.paths.slice(0, 1) },
        });
      }
      throw new Error('Injected interruption');
    };
    await assert.rejects(checkpoints.undoFiles(messageId, workspace), /needs recovery/);
    assert.equal(storage.getChatCheckpoint(messageId)?.fileUndo?.phase, 'rolling-back');
    const restarted = new ChatCheckpoints(join(root, 'objects'), storage);
    await restarted.undoFiles(messageId, workspace);
    assert.equal(storage.getChatCheckpoint(messageId)?.fileUndo?.phase, 'done');
    assert.equal(await readFile(join(workspace, 'edit.txt'), 'utf8'), 'before\n');
  }));
