import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash, randomUUID } from 'node:crypto';
import {
  chmod,
  mkdir,
  mkdtemp,
  writeFile,
  readFile,
  readdir,
  rm,
  stat,
  truncate,
  utimes,
} from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { execFileSync } from 'node:child_process';
import {
  ChatThreadSchema,
  ChatMessageSchema,
  TurnIdSchema,
  ThreadIdSchema,
  ProjectIdSchema,
  WorkspaceIdSchema,
  type ChatMessageId,
} from '@hearth/contracts';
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
    storage.saveProject({
      id: projectId,
      name: 'Checkpoint',
      rootPath: workspace,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: workspace,
        branch: null,
        head: null,
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const thread = storage.createChatThread(
      ChatThreadSchema.parse({
        id: 'checkpoint-thread',
        workspaceId,
        title: 'Test',
        providerInstanceId: null,
        modelId: null,
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 0,
        configurationLocked: false,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt: now,
        updatedAt: now,
      }),
    );
    const checkpoints = new ChatCheckpoints(join(root, 'blobs'), storage);
    const messageId = 'checkpoint-message' as ChatMessageId;
    await checkpoints.begin(
      { messageId, threadId: thread.id, workspaceId, ordinal: 0, native: {} },
      workspace,
    );
    await writeFile(join(workspace, 'file.txt'), 'agent change');
    await writeFile(join(workspace, 'added.txt'), 'created by agent');
    await checkpoints.finish(messageId, workspace);
    const storedCheckpoint = storage.getChatCheckpoint(messageId);
    assert.equal((storedCheckpoint?.before as { kind?: string }).kind, 'git');
    assert.equal((storedCheckpoint?.after as { kind?: string }).kind, 'git');
    assert.match(
      execFileSync(
        'git',
        ['-C', workspace, 'for-each-ref', '--format=%(refname)', 'refs/hearth/checkpoints/'],
        { encoding: 'utf8' },
      ),
      /\/before\n[\s\S]*\/after\n|\/after\n[\s\S]*\/before\n/,
    );
    assert.deepEqual(storage.getChatCheckpoint(messageId)?.files, [
      { path: 'added.txt', kind: 'added', additions: 1, deletions: 0 },
      { path: 'file.txt', kind: 'modified', additions: 1, deletions: 1 },
    ]);
    assert.deepEqual(await checkpoints.diff(workspaceId, thread.id, messageId, 'file.txt'), {
      path: 'file.txt',
      state: 'text',
      original: 'before',
      modified: 'agent change',
    });
    await writeFile(join(workspace, 'unrelated.txt'), 'user change');
    const preview = await checkpoints.preview(messageId, workspace);
    assert.deepEqual(preview.paths, ['added.txt', 'file.txt']);
    assert.deepEqual(preview.conflicts, []);
    assert.ok(preview.checkpoint.operation);
    preview.checkpoint.operation.phase = 'native-done';
    storage.saveChatCheckpoint(preview.checkpoint);
    await checkpoints.restoreFiles(workspace, preview.checkpoint);
    await checkpoints.restoreFiles(workspace, preview.checkpoint);
    assert.equal(await readFile(join(workspace, 'file.txt'), 'utf8'), 'before');
    assert.equal(await readFile(join(workspace, 'unrelated.txt'), 'utf8'), 'user change');
    await assert.rejects(readFile(join(workspace, 'added.txt')), { code: 'ENOENT' });
    assert.deepEqual(await readFile(join(workspace, '.git/index')), indexBefore);
    await writeFile(join(workspace, 'file.txt'), 'new user change');
    await assert.rejects(
      checkpoints.restoreFiles(workspace, preview.checkpoint),
      /changed after confirmation/,
    );
    assert.deepEqual((await checkpoints.preview(messageId, workspace)).conflicts, ['file.txt']);
    // A later turn must not absorb an unrelated edit made between the two turns.
    storage.saveChatCheckpoint({ ...preview.checkpoint, operation: undefined });
    await writeFile(join(workspace, 'file.txt'), 'agent change');
    await writeFile(join(workspace, 'added.txt'), 'created by agent');
    await writeFile(join(workspace, 'between.txt'), 'user baseline');
    const laterId = 'later-checkpoint' as ChatMessageId;
    await checkpoints.begin(
      { messageId: laterId, threadId: thread.id, workspaceId, ordinal: 2, native: {} },
      workspace,
    );
    await writeFile(join(workspace, 'between.txt'), 'later agent edit');
    await checkpoints.finish(laterId, workspace);
    const aggregate = await checkpoints.preview(messageId, workspace);
    assert.deepEqual(aggregate.conflicts, []);
    assert.ok(aggregate.checkpoint.operation);
    aggregate.checkpoint.operation.phase = 'native-done';
    await checkpoints.restoreFiles(workspace, aggregate.checkpoint);
    assert.equal(await readFile(join(workspace, 'between.txt'), 'utf8'), 'user baseline');
    const historicalTurn = TurnIdSchema.parse('historical-turn');
    storage.saveChatMessageProjection(
      thread,
      ChatMessageSchema.parse({
        id: messageId,
        threadId: thread.id,
        turnId: historicalTurn,
        role: 'user',
        source: 'user',
        stream: 'assistant',
        ordinal: 0,
        content: 'Edit',
        status: 'done',
        createdAt: now,
        updatedAt: now,
      }),
      'checkpoint-message',
      'content.completed',
    );
    assert.equal(storage.getChatCheckpointForTurn(thread.id, historicalTurn)?.messageId, messageId);
    assert.equal(
      storage.getChatCheckpointForTurn(ThreadIdSchema.parse('other-thread'), historicalTurn),
      undefined,
    );

    assert.equal(await readFile(join(workspace, 'unrelated.txt'), 'utf8'), 'user change');
  } finally {
    storage.close();
    await rm(root, { recursive: true, force: true });
  }
});

test('checkpoint rollback preserves raw filtered bytes and complete file permissions', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-checkpoint-raw-'));
  const storage = new RuntimeStorage(':memory:');
  try {
    const workspace = join(root, 'workspace');
    execFileSync('git', ['init', workspace]);
    execFileSync('git', [
      '-C',
      workspace,
      'config',
      'filter.rewrite.clean',
      'sed s/original/FILTERED/g',
    ]);
    execFileSync('git', ['-C', workspace, 'config', 'filter.rewrite.smudge', 'cat']);
    await writeFile(join(workspace, '.gitattributes'), '*.txt filter=rewrite\n');
    await writeFile(join(workspace, 'file.txt'), 'original\r\nbytes\r\n');
    await chmod(join(workspace, 'file.txt'), 0o600);
    await writeFile(join(workspace, 'mode-only.txt'), 'stable\n');
    await chmod(join(workspace, 'mode-only.txt'), 0o700);

    const projectId = ProjectIdSchema.parse('checkpoint-raw-project');
    const workspaceId = WorkspaceIdSchema.parse('checkpoint-raw-workspace');
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Checkpoint',
      rootPath: workspace,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: workspace,
        branch: null,
        head: null,
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const thread = storage.createChatThread(
      ChatThreadSchema.parse({
        id: 'checkpoint-raw-thread',
        workspaceId,
        title: 'Test',
        providerInstanceId: null,
        modelId: null,
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 0,
        configurationLocked: false,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt: now,
        updatedAt: now,
      }),
    );
    const checkpoints = new ChatCheckpoints(join(root, 'blobs'), storage);
    const messageId = 'checkpoint-raw-message' as ChatMessageId;

    await checkpoints.begin(
      { messageId, threadId: thread.id, workspaceId, ordinal: 0, native: {} },
      workspace,
    );
    await writeFile(join(workspace, 'file.txt'), 'changed\n');
    await chmod(join(workspace, 'file.txt'), 0o664);
    await chmod(join(workspace, 'mode-only.txt'), 0o755);
    await checkpoints.finish(messageId, workspace);

    assert.deepEqual(await checkpoints.diff(workspaceId, thread.id, messageId, 'file.txt'), {
      path: 'file.txt',
      state: 'text',
      original: 'original\r\nbytes\r\n',
      modified: 'changed\n',
    });
    assert.deepEqual(storage.getChatCheckpoint(messageId)?.files, [
      { path: 'file.txt', kind: 'modified', additions: 1, deletions: 2 },
      { path: 'mode-only.txt', kind: 'modified', additions: 0, deletions: 0 },
    ]);

    const preview = await checkpoints.preview(messageId, workspace);
    assert.deepEqual(preview.conflicts, []);
    assert.ok(preview.checkpoint.operation);
    preview.checkpoint.operation.phase = 'native-done';
    await checkpoints.restoreFiles(workspace, preview.checkpoint);

    assert.deepEqual(
      await readFile(join(workspace, 'file.txt')),
      Buffer.from('original\r\nbytes\r\n'),
    );
    assert.equal((await stat(join(workspace, 'file.txt'))).mode & 0o777, 0o600);
    assert.equal((await stat(join(workspace, 'mode-only.txt'))).mode & 0o777, 0o700);
  } finally {
    storage.close();
    await rm(root, { recursive: true, force: true });
  }
});

test('legacy checkpoint blobs migrate to hidden Git refs without reading current content', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-checkpoint-migration-'));
  const storage = new RuntimeStorage(':memory:');
  try {
    const workspace = join(root, 'workspace');
    const blobs = join(root, 'blobs');
    execFileSync('git', ['init', workspace]);
    await mkdir(blobs);
    await writeFile(join(workspace, 'file.txt'), 'unrelated current content');
    const before = Buffer.from('legacy before');
    const after = Buffer.from('legacy after');
    const beforeHash = createHash('sha256').update(before).digest('hex');
    const afterHash = createHash('sha256').update(after).digest('hex');
    await writeFile(join(blobs, beforeHash), before);
    await writeFile(join(blobs, afterHash), after);
    const projectId = ProjectIdSchema.parse('migration-project');
    const workspaceId = WorkspaceIdSchema.parse('migration-workspace');
    const messageId = 'migration-message' as ChatMessageId;
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Migration',
      rootPath: workspace,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: workspace,
        branch: null,
        head: null,
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const thread = storage.createChatThread(
      ChatThreadSchema.parse({
        id: 'migration-thread',
        workspaceId,
        title: 'Migration',
        providerInstanceId: null,
        modelId: null,
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 0,
        configurationLocked: false,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt: now,
        updatedAt: now,
      }),
    );
    storage.saveChatCheckpoint({
      messageId,
      threadId: thread.id,
      workspaceId,
      ordinal: 0,
      native: {},
      before: { 'file.txt': { hash: beforeHash, mode: 0o644, kind: 'file' } },
      after: { 'file.txt': { hash: afterHash, mode: 0o644, kind: 'file' } },
    });
    const checkpoints = new ChatCheckpoints(blobs, storage);
    await checkpoints.backfill();
    const migrated = storage.getChatCheckpoint(messageId)!;
    assert.equal((migrated.before as { kind?: string }).kind, 'git');
    assert.deepEqual(await checkpoints.diff(workspaceId, thread.id, messageId, 'file.txt'), {
      path: 'file.txt',
      state: 'text',
      original: 'legacy before',
      modified: 'legacy after',
    });
    storage.saveChatCheckpoint({
      ...migrated,
      operation: {
        phase: 'prepared',
        paths: ['file.txt'],
        backup: migrated.after!,
        restore: { 'file.txt': { hash: beforeHash, mode: 0o644, kind: 'file' } },
      },
    });
    await checkpoints.backfill();
    const restored = storage.getChatCheckpoint(messageId)?.operation?.restore?.['file.txt'];
    assert.ok(restored && 'oid' in restored);
    assert.match(restored.oid, /^[a-f0-9]{40,64}$/);
  } finally {
    storage.close();
    await rm(root, { recursive: true, force: true });
  }
});

test('image storage validates signatures and cannot read another conversation attachment', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-images-test-'));
  try {
    const store = new ChatAttachments(root);
    const png =
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aKuoAAAAASUVORK5CYII=';
    const first = 'first' as never;
    const image = await store.import(first, '../../image.png', png);
    assert.equal(image.mimeType, 'image/png');
    assert.equal((await store.read(first, image.id)).data, png);
    await assert.rejects(store.read('second' as never, image.id), { code: 'ENOENT' });
    await assert.rejects(store.read(first, '../outside'));
    await assert.rejects(
      store.import(first, 'fake.png', Buffer.from('not an image').toString('base64')),
      /PNG/,
    );
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('native attachment import separates images from files and keeps files conversation-owned', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-attachments-test-'));
  try {
    const source = join(root, 'source');
    await mkdir(source);
    const pngPath = join(source, 'pixel.png');
    const textPath = join(source, 'notes?.txt');
    const binaryPath = join(source, 'archive.bin');
    const binary = Buffer.alloc(128 * 1024 * 2 + 17, 0x5a);
    await writeFile(
      pngPath,
      Buffer.from(
        'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aKuoAAAAASUVORK5CYII=',
        'base64',
      ),
    );
    await writeFile(textPath, 'hello attachment');
    await writeFile(binaryPath, binary);
    const store = new ChatAttachments(join(root, 'owned'));
    const threadId = 'first' as never;
    const result = await store.importPaths(threadId, [pngPath, textPath, binaryPath], 1);
    assert.equal(result.images.length, 1);
    assert.deepEqual(
      result.files.map(({ name, mimeType }) => ({ name, mimeType })),
      [
        { name: 'notes_.txt', mimeType: 'text/plain' },
        { name: 'archive.bin', mimeType: 'application/octet-stream' },
      ],
    );
    const [resolvedText, resolvedBinary] = await store.resolveFiles(threadId, result.files);
    assert.equal(await readFile(resolvedText!.path, 'utf8'), 'hello attachment');
    assert.deepEqual(await readFile(resolvedBinary!.path), binary);
    const threadDirectory = createHash('sha256').update(threadId).digest('hex');
    assert.deepEqual(await readdir(join(root, 'owned', threadDirectory, 'uploads')), []);
    await assert.rejects(store.resolveFiles('second' as never, result.files));
    await assert.rejects(store.importPaths(threadId, [pngPath], 0), /Attach up to 8 images/);

    const oversized = join(source, 'large.bin');
    await writeFile(oversized, '');
    await truncate(oversized, 50 * 1024 * 1024 + 1);
    await assert.rejects(store.importPaths(threadId, [oversized], 1), /50 MiB/);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('attachment collection removes incomplete uploads after ten minutes', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-attachment-cleanup-test-'));
  try {
    const threadId = 'first' as never;
    const threadDirectory = createHash('sha256').update(threadId).digest('hex');
    const uploadDirectory = join(root, threadDirectory, 'uploads', randomUUID());
    await mkdir(uploadDirectory, { recursive: true });
    await writeFile(join(uploadDirectory, 'partial.bin'), 'partial');
    const stale = new Date(Date.now() - 10 * 60 * 1000 - 1_000);
    await utimes(uploadDirectory, stale, stale);

    const store = new ChatAttachments(root);
    await store.collect([]);

    await assert.rejects(stat(uploadDirectory), { code: 'ENOENT' });
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('batch summaries preserve special paths and use constant diff invocations', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-summary-'));
  try {
    const workspace = join(root, 'workspace');
    execFileSync('git', ['init', workspace]);
    let point: import('./chat-checkpoints.ts').ChatCheckpoint | undefined;
    const storage = {
      getChatCheckpoint: () => point,
      saveChatCheckpoint: (value: typeof point) => {
        point = value;
      },
    };
    const checkpoints = new ChatCheckpoints(join(root, 'blobs'), storage as never);
    const internal = checkpoints as unknown as { git: (...args: any[]) => Promise<any> };
    const original = internal.git.bind(checkpoints);
    let calls: string[][] = [];
    internal.git = async (...args) => {
      if (args[1][0] === 'diff') calls.push(args[1]);
      return original(...args);
    };
    for (const count of [10, 100, 1000]) {
      const messageId = `batch-${count}` as ChatMessageId;
      await checkpoints.begin(
        {
          messageId,
          threadId: 'batch-thread' as never,
          workspaceId: 'batch-workspace' as never,
          ordinal: count,
          native: {},
        },
        workspace,
      );
      for (let i = 0; i < count; i++)
        await writeFile(join(workspace, `file-${i}.txt`), `version ${count}\n`);
      await writeFile(join(workspace, 'tab\tand\nnewline.txt'), `version ${count}\n`);
      calls = [];
      const started = performance.now();
      await checkpoints.finish(messageId, workspace);
      const elapsed = performance.now() - started;
      assert.equal(calls.filter((args) => args.includes('--numstat')).length, 1);
      assert.equal(calls.filter((args) => args.includes('--name-status')).length, 1);
      assert.equal(point?.truncated, count === 1000);
      assert.equal(point?.files?.length, Math.min(count + 1, 1000));
      if (count < 1000)
        assert.ok(
          point?.files?.some(
            (file) => file.path === 'tab\tand\nnewline.txt' && file.additions === 1,
          ),
        );
      console.log(
        `summary benchmark: files=${count}, diff calls=${calls.length}, finish ms=${Math.round(elapsed)}`,
      );
    }
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('summary retry keeps the captured boundary and preserves rename, binary, deletion and mode changes', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-summary-retry-'));
  try {
    const workspace = join(root, 'workspace');
    execFileSync('git', ['init', workspace]);
    await writeFile(join(workspace, 'old.txt'), 'rename contents\n'.repeat(20));
    await writeFile(join(workspace, 'delete.txt'), 'delete\n');
    await writeFile(join(workspace, 'mode.txt'), 'mode\n');
    await chmod(join(workspace, 'mode.txt'), 0o644);
    let point: import('./chat-checkpoints.ts').ChatCheckpoint | undefined;
    const storage = {
      getChatCheckpoint: () => point,
      saveChatCheckpoint: (value: typeof point) => {
        point = value;
      },
    };
    const checkpoints = new ChatCheckpoints(join(root, 'blobs'), storage as never);
    const id = 'retry' as ChatMessageId;
    await checkpoints.begin(
      {
        messageId: id,
        threadId: 'thread' as never,
        workspaceId: 'workspace' as never,
        ordinal: 0,
        native: {},
      },
      workspace,
    );
    await import('node:fs/promises').then((fs) =>
      fs.rename(join(workspace, 'old.txt'), join(workspace, 'new\tname.txt')),
    );
    await rm(join(workspace, 'delete.txt'));
    await chmod(join(workspace, 'mode.txt'), 0o755);
    await writeFile(join(workspace, 'binary.bin'), Buffer.from([0, 1, 2, 3]));
    const internal = checkpoints as unknown as { summarize: (...args: any[]) => Promise<any> };
    const original = internal.summarize.bind(checkpoints);
    internal.summarize = async () => {
      throw new Error('temporary summary failure');
    };
    await assert.rejects(checkpoints.finish(id, workspace));
    const captured = JSON.stringify(point?.after);
    assert.ok(point?.after);
    await writeFile(join(workspace, 'later.txt'), 'unrelated subsequent edit');
    internal.summarize = original;
    await checkpoints.finish(id, workspace);
    assert.equal(JSON.stringify(point?.after), captured);
    assert.ok(!point?.files?.some((file) => file.path === 'later.txt'));
    assert.ok(
      point?.files?.some(
        (file) => file.path === 'new\tname.txt' && file.previousPath === 'old.txt',
      ),
    );
    assert.ok(point?.files?.some((file) => file.path === 'delete.txt' && file.kind === 'deleted'));
    assert.ok(
      point?.files?.some(
        (file) => file.path === 'binary.bin' && file.additions === null && file.deletions === null,
      ),
    );
    assert.ok(
      point?.files?.some(
        (file) => file.path === 'mode.txt' && file.additions === 0 && file.deletions === 0,
      ),
    );
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
