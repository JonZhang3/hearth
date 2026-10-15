import { expect, test } from 'bun:test';
import { ChatManager } from './chat-manager';
import type { StoredTurnDiff } from './turn-diff-store';

function fixture() {
  const files = new Map<string, StoredTurnDiff>();
  const activities: unknown[] = [];
  const writes: StoredTurnDiff[][] = [];
  const reads = { activities: 0 };
  const thread = { id: 'thread', workspaceId: 'workspace' };
  const manager = Object.assign(Object.create(ChatManager.prototype), {
    diffWrites: new Map(),
    diffEvidenceIds: new Set(),
    nativeDiffs: new Map(),
    turnSummaryCache: new Map(),
    readDiffFile: async () => ({ kind: 'text', content: 'new\n' }),
    storage: {
      getWorkspace: () => ({ path: '/work' }),
      getChatThread: () => thread,
      getChatThreadSequence: () => activities.length,
      listLogicalTurnActivities: () => {
        reads.activities++;
        return activities;
      },
      turnDiffs: {
        read: async (_thread: string, _turn: string, path: string) => files.get(path) ?? null,
        list: async () => [...files.values()],
        recordMany: async (
          _workspace: string,
          _thread: string,
          _turn: string,
          next: StoredTurnDiff[],
        ) => {
          writes.push(next);
          for (const file of next) files.set(file.path, file);
        },
      },
    },
  });
  const activity = (payload: unknown, id = 'edit') => ({
    id,
    turnId: 'turn',
    status: 'done',
    createdAt: new Date().toISOString(),
    payload,
  });
  return { manager, thread, files, writes, activities, activity, reads };
}

test('captures normalized Claude edits while excluding read-only tool inputs', async () => {
  const f = fixture();
  const payload = {
    toolName: 'Edit',
    itemType: 'file-change',
    action: 'edit',
    status: 'completed',
    input: { file_path: '/work/a.ts', old_string: 'old', new_string: 'new' },
    data: { item: { type: 'tool_result' } },
  };
  f.manager.captureDiffEvidence(f.thread, f.activity(payload));
  f.manager.captureDiffEvidence(
    f.thread,
    f.activity(
      {
        ...payload,
        toolName: 'Read',
        itemType: 'file-read',
        action: 'read',
        input: { file_path: '/work/read.ts' },
      },
      'read',
    ),
  );
  await Promise.all(f.manager.diffWrites.values());
  expect([...f.files.keys()]).toEqual(['a.ts']);
  expect(f.files.get('a.ts')).toMatchObject({
    state: 'text',
    original: 'old\n',
    modified: 'new\n',
  });
});

test('materializes one native version once across concurrent file reads and refreshes on change', async () => {
  const f = fixture();
  const patch = (path: string) => `--- a/${path}\n+++ b/${path}\n@@ -1 +1 @@\n-old\n+new\n`;
  f.activities.push({
    ...f.activity({ params: { diff: patch('a.ts') + patch('b.ts') } }),
    eventType: 'codex.diff.updated',
  });
  const read = (path: string) =>
    f.manager.turnDiff('workspace', {
      kind: 'chat-activity',
      threadId: 'thread',
      turnId: 'turn',
      activityId: 'net',
      path,
    });
  await Promise.all([read('a.ts'), read('b.ts'), read('a.ts')]);
  expect(f.writes).toHaveLength(1);
  expect(f.writes[0]).toHaveLength(2);
  const initialReads = f.reads.activities;
  await read('b.ts');
  expect(f.reads.activities).toBe(initialReads);
  f.activities.push({
    ...f.activity({ params: { diff: patch('b.ts') } }, 'updated'),
    eventType: 'codex.diff.updated',
  });
  expect(await read('a.ts')).toMatchObject({ state: 'missing' });
  expect(f.writes).toHaveLength(2);
  await read('b.ts');
  expect(f.writes).toHaveLength(2);
});

test('captures Pi and OpenCode edits with provider-specific path and replacement fields', async () => {
  for (const input of [
    { path: 'src/pi.ts', oldText: 'old', newText: 'new' },
    { filePath: 'src/open.ts', oldString: 'old', newString: 'new' },
    {
      path: 'src/batch.ts',
      edits: [
        { oldText: 'old', newText: 'new' },
        { oldText: 'before', newText: 'after' },
      ],
    },
  ]) {
    const f = fixture();
    const batch = 'edits' in input;
    f.manager.readDiffFile = async () => ({
      kind: 'text',
      content: batch ? 'prefix new after suffix\n' : 'prefix new suffix\n',
    });
    f.manager.captureDiffEvidence(
      f.thread,
      f.activity({
        toolName: 'edit',
        itemType: 'file-change',
        action: 'edit',
        status: 'completed',
        input,
      }),
    );
    await Promise.all(f.manager.diffWrites.values());
    expect([...f.files.values()]).toMatchObject([
      { state: 'text', original: batch ? 'prefix old before suffix\n' : 'prefix old suffix\n' },
    ]);
  }
});

test('records write paths without inventing an unavailable pre-image', async () => {
  const f = fixture();
  f.manager.captureDiffEvidence(
    f.thread,
    f.activity({
      toolName: 'write',
      itemType: 'file-change',
      action: 'edit',
      status: 'completed',
      input: { path: 'new.ts', content: 'new\n' },
    }),
  );
  await Promise.all(f.manager.diffWrites.values());
  expect([...f.files.values()]).toEqual([{ path: 'new.ts', state: 'missing' }]);
});

test('retains complete text evidence beside empty and binary files in native turns', async () => {
  const f = fixture();
  const patch =
    'diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -1 +1 @@\n-old\n+new\n' +
    'diff --git a/empty.txt b/empty.txt\nnew file mode 100644\nindex 0000000..e69de29\n' +
    'diff --git a/image.png b/image.png\nBinary files a/image.png and b/image.png differ\n';
  f.activities.push({
    ...f.activity({ params: { diff: patch } }),
    eventType: 'codex.diff.updated',
  });
  expect(
    await f.manager.turnChanges({
      workspaceId: 'workspace',
      threadId: 'thread',
      turnIds: ['turn'],
    }),
  ).toMatchObject([
    {
      state: 'partial',
      files: [
        { path: 'a.ts', state: 'patch', additions: 1, deletions: 1 },
        { path: 'empty.txt', state: 'patch' },
        { path: 'image.png', state: 'missing' },
      ],
    },
  ]);
  expect(
    await f.manager.turnDiff('workspace', {
      kind: 'chat-activity',
      threadId: 'thread',
      turnId: 'turn',
      activityId: 'net',
      path: 'a.ts',
    }),
  ).toMatchObject({ state: 'patch', path: 'a.ts' });
});

test('retries native materialization after a failed write instead of caching success', async () => {
  const f = fixture();
  f.activities.push({
    ...f.activity({ params: { diff: '--- a/a.ts\n+++ b/a.ts\n@@ -1 +1 @@\n-old\n+new\n' } }),
    eventType: 'codex.diff.updated',
  });
  const write = f.manager.storage.turnDiffs.recordMany;
  f.manager.storage.turnDiffs.recordMany = async () => {
    throw new Error('Write failed');
  };
  const input = { workspaceId: 'workspace', threadId: 'thread', turnIds: ['turn'] };
  await expect(f.manager.turnChanges(input)).rejects.toThrow('Write failed');
  f.manager.storage.turnDiffs.recordMany = write;
  expect(await f.manager.turnChanges(input)).toMatchObject([
    { state: 'ready', files: [{ path: 'a.ts' }] },
  ]);
});

test('includes Git-quoted Unicode paths in historical summaries and file reads', async () => {
  const f = fixture();
  f.activities.push({
    ...f.activity({
      params: {
        diff: '--- "a/\\344\\270\\255.txt"\n+++ "b/\\344\\270\\255.txt"\n@@ -1 +1 @@\n-old\n+new\n',
      },
    }),
    eventType: 'codex.diff.updated',
  });
  expect(
    await f.manager.turnDiff('workspace', {
      kind: 'chat-activity',
      threadId: 'thread',
      turnId: 'turn',
      activityId: 'net',
      path: '中.txt',
    }),
  ).toMatchObject({ state: 'patch', path: '中.txt' });
});
