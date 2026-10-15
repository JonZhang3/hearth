import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { TurnDiffStore } from './turn-diff-store.ts';

test('persists immutable content, distinguishes missing and empty, and isolates turns', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-turn-diff-'));
  const path = join(directory, 'diff.sqlite');
  let store = new TurnDiffStore(path);
  try {
    await store.record(
      'workspace',
      'thread',
      'one',
      { path: 'empty', state: 'text', original: '', modified: '', additions: 0, deletions: 0 },
      Date.now(),
    );
    await store.record(
      'workspace',
      'thread',
      'one',
      { path: 'missing', state: 'missing' },
      Date.now(),
    );
    await store.record(
      'workspace',
      'thread',
      'two',
      { path: 'empty', state: 'text', original: '', modified: 'new\n', additions: 1, deletions: 0 },
      Date.now(),
    );
    await store.close();
    store = new TurnDiffStore(path);
    assert.equal((await store.read('thread', 'one', 'empty'))?.modified, '');
    assert.equal((await store.read('thread', 'one', 'missing'))?.state, 'missing');
    assert.equal((await store.read('thread', 'two', 'empty'))?.modified, 'new\n');
    assert.equal(await store.read('other-thread', 'two', 'empty'), null);
    assert.equal((await store.list('thread', 'one')).length, 2);
    await store.delete('thread');
    assert.deepEqual(await store.list('thread', 'one'), []);
  } finally {
    await store.close();
    await rm(directory, { recursive: true, force: true });
  }
});
