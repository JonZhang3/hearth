import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, writeFile, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { execFileSync } from 'node:child_process';
import { ChatThreadSchema, ProjectIdSchema, WorkspaceIdSchema, type ChatMessageId } from '@hearth/contracts';
import { RuntimeStorage } from './storage.ts';
import { ChatCheckpoints } from './chat-checkpoints.ts';
import { ChatAttachments } from './chat-attachments.ts';

test('checkpoint rollback preserves the index and unrelated edits, and retries restored files safely', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-checkpoint-test-'));
  const storage = new RuntimeStorage(':memory:');
  try {
    const workspace = join(root, 'workspace');
    execFileSync('git', ['init', workspace]);
    await writeFile(join(workspace, 'file.txt'), 'before');
    execFileSync('git', ['-C', workspace, 'add', 'file.txt']);
    const indexBefore = await readFile(join(workspace, '.git/index'));
    const projectId = ProjectIdSchema.parse('checkpoint-project');
    const workspaceId = WorkspaceIdSchema.parse('checkpoint-workspace');
    const now = new Date().toISOString();
    storage.saveProject({ id: projectId, name: 'Checkpoint', rootPath: workspace, vcs: 'git', createdAt: now, updatedAt: now });
    storage.syncWorkspaces(projectId, [{ id: workspaceId, projectId, path: workspace, branch: null, head: null, isMainWorktree: true, availability: 'available' }]);
    const thread = storage.createChatThread(ChatThreadSchema.parse({ id: 'checkpoint-thread', workspaceId, title: 'Test', providerInstanceId: null, modelId: null, runtimeMode: 'approval-required', interactionMode: 'default', messageCount: 0, configurationLocked: false, status: 'idle', activeTurnId: null, revision: 0, draft: '', createdAt: now, updatedAt: now }));
    const checkpoints = new ChatCheckpoints(join(root, 'blobs'), storage);
    const messageId = 'checkpoint-message' as ChatMessageId;
    await checkpoints.begin({ messageId, threadId: thread.id, workspaceId, ordinal: 0, native: {} }, workspace);
    await writeFile(join(workspace, 'file.txt'), 'agent change');
    await writeFile(join(workspace, 'added.txt'), 'created by agent');
    await checkpoints.finish(messageId, workspace);
    await writeFile(join(workspace, 'unrelated.txt'), 'user change');
    const preview = await checkpoints.preview(messageId, workspace);
    assert.deepEqual(preview.paths, ['added.txt', 'file.txt']);
    assert.deepEqual(preview.conflicts, []);
    preview.checkpoint.operation = { phase: 'native-done', paths: preview.paths, backup: preview.current };
    storage.saveChatCheckpoint(preview.checkpoint);
    await checkpoints.restoreFiles(workspace, preview.checkpoint);
    await checkpoints.restoreFiles(workspace, preview.checkpoint);
    assert.equal(await readFile(join(workspace, 'file.txt'), 'utf8'), 'before');
    assert.equal(await readFile(join(workspace, 'unrelated.txt'), 'utf8'), 'user change');
    await assert.rejects(readFile(join(workspace, 'added.txt')), { code: 'ENOENT' });
    assert.deepEqual(await readFile(join(workspace, '.git/index')), indexBefore);
    await writeFile(join(workspace, 'file.txt'), 'new user change');
    await assert.rejects(checkpoints.restoreFiles(workspace, preview.checkpoint), /changed after confirmation/);
    assert.deepEqual((await checkpoints.preview(messageId, workspace)).conflicts, ['file.txt']);
    // A later turn must not absorb an unrelated edit made between the two turns.
    storage.saveChatCheckpoint({ ...preview.checkpoint, operation: undefined });
    await writeFile(join(workspace, 'file.txt'), 'agent change');
    await writeFile(join(workspace, 'added.txt'), 'created by agent');
    await writeFile(join(workspace, 'between.txt'), 'user baseline');
    const laterId = 'later-checkpoint' as ChatMessageId;
    await checkpoints.begin({ messageId: laterId, threadId: thread.id, workspaceId, ordinal: 2, native: {} }, workspace);
    await writeFile(join(workspace, 'between.txt'), 'later agent edit');
    await checkpoints.finish(laterId, workspace);
    const aggregate = await checkpoints.preview(messageId, workspace);
    assert.deepEqual(aggregate.conflicts, []);
    aggregate.checkpoint.operation = { phase: 'native-done', paths: aggregate.paths, backup: aggregate.current, restore: aggregate.restore };
    await checkpoints.restoreFiles(workspace, aggregate.checkpoint);
    assert.equal(await readFile(join(workspace, 'between.txt'), 'utf8'), 'user baseline');
    assert.equal(await readFile(join(workspace, 'unrelated.txt'), 'utf8'), 'user change');
  } finally { storage.close(); await rm(root, { recursive: true, force: true }); }
});

test('image storage validates signatures and cannot read another conversation attachment', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-images-test-'));
  try {
    const store = new ChatAttachments(root);
    const png = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aKuoAAAAASUVORK5CYII=';
    const first = 'first' as never;
    const image = await store.import(first, '../../image.png', png);
    assert.equal(image.mimeType, 'image/png');
    assert.equal((await store.read(first, image.id)).data, png);
    await assert.rejects(store.read('second' as never, image.id), { code: 'ENOENT' });
    await assert.rejects(store.read(first, '../outside'));
    await assert.rejects(store.import(first, 'fake.png', Buffer.from('not an image').toString('base64')), /PNG/);
  } finally { await rm(root, { recursive: true, force: true }); }
});
