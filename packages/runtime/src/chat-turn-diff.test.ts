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

test('settled snapshots use native patches only for unavailable captured files', async () => {
  const f = fixture();
  let meta = {
    phase: 'settled',
    source: 'snapshot',
    reasons: [] as string[],
    revision: 1,
    overlap: false,
    startedAt: Date.now(),
  };
  Object.assign(f.manager.storage.turnDiffs, {
    metadata: async () => meta,
    fillMissing: async (
      _workspace: string,
      _thread: string,
      _turn: string,
      files: StoredTurnDiff[],
    ) => {
      f.writes.push(files);
      for (const file of files) {
        if (f.files.get(file.path)?.state === 'missing') f.files.set(file.path, file);
      }
      meta = { ...meta, revision: meta.revision + 1, reasons: ['provider-fallback'] };
    },
  });
  f.files.set('large.ts', { path: 'large.ts', state: 'missing' });
  f.files.set('complete.ts', {
    path: 'complete.ts',
    state: 'text',
    original: 'snapshot before\n',
    modified: 'snapshot after\n',
    additions: 1,
    deletions: 1,
  });
  const patch = (path: string) => `--- a/${path}\n+++ b/${path}\n@@ -1 +1 @@\n-old\n+new\n`;
  f.activities.push({
    ...f.activity({
      params: {
        diff: patch('large.ts') + patch('complete.ts') + patch('reverted.ts'),
      },
    }),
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
      source: 'snapshot',
      reasons: ['provider-fallback'],
      files: [
        { path: 'large.ts', state: 'patch', additions: 1, deletions: 1 },
        { path: 'complete.ts', state: 'text' },
      ],
    },
  ]);
  expect(f.writes).toHaveLength(1);
  expect(f.writes[0]?.map((file) => file.path)).toEqual(['large.ts']);
  expect(
    await f.manager.turnDiff('workspace', {
      kind: 'chat-activity',
      threadId: 'thread',
      turnId: 'turn',
      activityId: 'net',
      path: 'large.ts',
    }),
  ).toMatchObject({ state: 'patch', patch: expect.stringContaining('-old\n+new\n') });
  expect(f.files.get('complete.ts')?.modified).toBe('snapshot after\n');
  expect(f.files.has('reverted.ts')).toBe(false);
  expect(f.writes).toHaveLength(1);
});

test('physical continuation patches cannot fill a logical snapshot with the wrong baseline', async () => {
  const f = fixture();
  Object.assign(f.manager.storage.turnDiffs, {
    metadata: async () => ({
      phase: 'settled',
      source: 'snapshot',
      reasons: [],
      revision: 1,
      overlap: false,
      startedAt: Date.now(),
    }),
  });
  f.files.set('large.ts', { path: 'large.ts', state: 'missing' });
  f.activities.push(f.activity({}));
  f.activities.push({
    ...f.activity({
      params: {
        diff: '--- a/large.ts\n+++ b/large.ts\n@@ -1 +1 @@\n-old\n+new\n',
      },
    }),
    turnId: 'continuation',
    eventType: 'codex.diff.updated',
  });
  expect(
    await f.manager.turnChanges({
      workspaceId: 'workspace',
      threadId: 'thread',
      turnIds: ['turn'],
    }),
  ).toMatchObject([{ state: 'partial', files: [{ path: 'large.ts', state: 'missing' }] }]);
  expect(f.writes).toHaveLength(0);
});

for (const remaining of [false, true]) {
  test(`historical net patches exclude reverted tool paths with remaining changes=${remaining}`, async () => {
    const f = fixture();
    f.files.set('reverted.ts', {
      path: 'reverted.ts',
      state: 'text',
      original: 'old\n',
      modified: 'intermediate\n',
      additions: 1,
      deletions: 1,
    });
    f.activities.push(
      f.activity({
        toolName: 'Edit',
        itemType: 'file-change',
        action: 'edit',
        status: 'completed',
        changedFiles: ['reverted.ts', 'only-tool-path.ts'],
      }),
    );
    f.activities.push({
      ...f.activity(
        {
          params: {
            diff: remaining
              ? '--- a/remaining.ts\n+++ b/remaining.ts\n@@ -1 +1 @@\n-old\n+new\n'
              : '',
          },
        },
        'final-net',
      ),
      eventType: 'codex.diff.updated',
    });
    const [summary] = await f.manager.turnChanges({
      workspaceId: 'workspace',
      threadId: 'thread',
      turnIds: ['turn'],
    });
    expect(summary.files.map((file: StoredTurnDiff) => file.path)).toEqual(
      remaining ? ['remaining.ts'] : [],
    );
    expect(
      await f.manager.turnDiff('workspace', {
        kind: 'chat-activity',
        threadId: 'thread',
        turnId: 'turn',
        activityId: 'final-net',
        path: 'reverted.ts',
      }),
    ).toEqual({ path: 'reverted.ts', state: 'missing' });
  });
}
