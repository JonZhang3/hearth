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

import { writeFile, mkdir, unlink, symlink, chmod, truncate } from 'node:fs/promises';
import { execFileSync } from 'node:child_process';
import { TurnChangeCapture } from './turn-change-capture.ts';

async function workspaceFixture(
  run: (root: string, store: TurnDiffStore, capture: TurnChangeCapture) => Promise<void>,
) {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-turn-capture-'));
  const root = join(directory, 'work');
  await mkdir(root);
  const store = new TurnDiffStore(join(directory, 'diff.sqlite'));
  const capture = new TurnChangeCapture(store);
  try {
    await run(root, store, capture);
  } finally {
    await store.close();
    await rm(directory, { recursive: true, force: true });
  }
}

test('unrelated unsupported paths cannot revive temporary files or hide known additions', async () => {
  if (process.platform === 'win32') return;
  await workspaceFixture(async (root, store, capture) => {
    await writeFile(join(root, 'C:unsupported'), 'unchanged\n');
    await capture.begin('w', 't', 'turn', root, false);
    await writeFile(join(root, 'temporary.txt'), 'temporary\n');
    await store.record(
      'w',
      't',
      'turn',
      {
        path: 'temporary.txt',
        state: 'text',
        original: '',
        modified: 'temporary\n',
      },
      Date.now(),
    );
    await unlink(join(root, 'temporary.txt'));
    await writeFile(join(root, 'new.txt'), 'new\n');
    await capture.finish('t', 'turn');
    assert.deepEqual(await store.list('t', 'turn'), [
      { path: 'new.txt', state: 'text', additions: 1, deletions: 0 },
    ]);
  });
});

test('captures nested repositories with their own ignore rules and nets shell and tool writes', async () => {
  await workspaceFixture(async (root, store, capture) => {
    const git = (cwd: string, ...args: string[]) =>
      execFileSync('git', ['-C', cwd, ...args], { stdio: 'pipe' });
    git(root, 'init', '-q');
    const module = join(root, 'module');
    await mkdir(module);
    git(module, 'init', '-q');
    await writeFile(join(module, '.gitignore'), 'ignored/\n');
    await writeFile(join(module, 'file.txt'), 'before\n');
    await writeFile(join(module, 'reverted.txt'), 'same\n');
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
    git(root, 'add', 'module');
    await mkdir(join(module, 'ignored'));
    await writeFile(join(module, 'ignored', 'noise.txt'), 'before\n');
    await capture.begin('w', 't', 'turn', root, false);
    await writeFile(join(module, 'file.txt'), 'intermediate\n');
    await store.record(
      'w',
      't',
      'turn',
      {
        path: 'module/file.txt',
        state: 'text',
        original: 'before\n',
        modified: 'intermediate\n',
      },
      Date.now(),
    );
    await writeFile(join(module, 'file.txt'), 'final\nsecond\n');
    await writeFile(join(module, 'shell.txt'), 'generated\n');
    await writeFile(join(module, 'reverted.txt'), 'changed\n');
    await writeFile(join(module, 'reverted.txt'), 'same\n');
    await writeFile(join(module, 'ignored', 'noise.txt'), 'after\n');
    await capture.finish('t', 'turn');
    assert.deepEqual(await store.list('t', 'turn'), [
      { path: 'module/file.txt', state: 'text', additions: 2, deletions: 1 },
      { path: 'module/shell.txt', state: 'text', additions: 1, deletions: 0 },
    ]);
    assert.deepEqual((await store.metadata('t', 'turn'))?.reasons, []);
    assert.equal((await store.read('t', 'turn', 'module/file.txt'))?.original, 'before\n');
    assert.equal((await store.read('t', 'turn', 'module/file.txt'))?.modified, 'final\nsecond\n');
  });
});

for (const pressureAt of ['begin', 'finish']) {
  test(`reclaims old turns before discarding current content at ${pressureAt}`, async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-capture-pressure-'));
    const root = join(directory, 'work');
    await mkdir(root);
    const store = new TurnDiffStore(join(directory, 'diff.sqlite'), {
      maxStorageBytes: 32768,
      gcTargetBytes: 24000,
    });
    const capture = new TurnChangeCapture(store);
    const old = async () =>
      store.record(
        'w',
        'old',
        'old',
        {
          path: 'old.txt',
          state: 'text',
          original: 'x'.repeat(26000),
          modified: '',
        },
        Date.now(),
      );
    const original = 'a'.repeat(8000) + '\n';
    const modified = 'b'.repeat(8000) + '\n';
    try {
      if (pressureAt === 'begin') await old();
      await writeFile(join(root, 'file.txt'), original);
      await capture.begin('w', 't', 'turn', root, false);
      if (pressureAt === 'finish') await old();
      await writeFile(join(root, 'file.txt'), modified);
      await capture.finish('t', 'turn');
      assert.deepEqual(await store.list('old', 'old'), []);
      assert.deepEqual((await store.metadata('t', 'turn'))?.reasons, []);
      assert.deepEqual(await store.list('t', 'turn'), [
        { path: 'file.txt', state: 'text', additions: 1, deletions: 1 },
      ]);
      assert.equal((await store.read('t', 'turn', 'file.txt'))?.original, original);
      assert.equal((await store.read('t', 'turn', 'file.txt'))?.modified, modified);
    } finally {
      await store.close();
      await rm(directory, { recursive: true, force: true });
    }
  });
}

test('storage pressure preserves concurrent live baselines and settled results survive reopening', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-live-baselines-'));
  const dbPath = join(directory, 'diff.sqlite');
  let store = new TurnDiffStore(dbPath, { maxStorageBytes: 52000, gcTargetBytes: 43000 });
  const capture = new TurnChangeCapture(store);
  const original = 'a'.repeat(8000) + '\n';
  const modified = 'b'.repeat(8000) + '\n';
  try {
    await store.record(
      'w',
      'old',
      'old',
      {
        path: 'old.txt',
        state: 'text',
        original: 'x'.repeat(30000),
        modified: '',
      },
      Date.now(),
    );
    for (const thread of ['a', 'b']) {
      const root = join(directory, thread);
      await mkdir(root);
      await writeFile(join(root, 'file.txt'), original);
      await capture.begin('w', thread, 'turn', root, false);
      await writeFile(join(root, 'file.txt'), modified);
    }
    await store.record(
      'w',
      'a',
      'turn',
      {
        path: 'file.txt',
        state: 'text',
        original,
        modified,
      },
      Date.now(),
    );
    assert.deepEqual(await store.list('old', 'old'), []);
    await capture.finish('b', 'turn');
    await capture.finish('a', 'turn');
    const summaries = await Promise.all(['a', 'b'].map((thread) => store.list(thread, 'turn')));
    const metadata = await Promise.all(['a', 'b'].map((thread) => store.metadata(thread, 'turn')));
    assert.deepEqual(
      metadata.map((meta) => meta?.reasons),
      [[], []],
    );
    for (const thread of ['a', 'b']) {
      const file = await store.read(thread, 'turn', 'file.txt');
      assert.equal(file?.original, original);
      assert.equal(file?.modified, modified);
    }
    await store.close();
    store = new TurnDiffStore(dbPath);
    await store.recover();
    assert.deepEqual(
      await Promise.all(['a', 'b'].map((thread) => store.list(thread, 'turn'))),
      summaries,
    );
    assert.deepEqual(
      await Promise.all(['a', 'b'].map((thread) => store.metadata(thread, 'turn'))),
      metadata,
    );
  } finally {
    await store.close();
    await rm(directory, { recursive: true, force: true });
  }
});

test('captures shell writes against dirty staged and untracked baselines without modifying the index', async () => {
  await workspaceFixture(async (root, store, capture) => {
    const git = (...args: string[]) =>
      execFileSync('git', ['-C', root, ...args], { encoding: 'utf8' });
    git('init', '-q');
    await writeFile(join(root, '.gitignore'), 'ignored/\n');
    await writeFile(join(root, 'tracked.ts'), 'committed\n');
    git('add', '.');
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.com', 'commit', '-qm', 'initial');
    await writeFile(join(root, 'tracked.ts'), 'staged\n');
    git('add', 'tracked.ts');
    await writeFile(join(root, 'tracked.ts'), 'dirty before\n');
    await writeFile(join(root, 'untracked.ts'), 'preexisting\n');
    await mkdir(join(root, 'ignored'));
    await writeFile(join(root, 'ignored', 'noise'), 'before');
    const index = git('diff', '--cached');
    await capture.begin('workspace', 'thread', 'command', root, false);
    await capture.bind('thread', 'turn');
    execFileSync(
      process.execPath,
      [
        '-e',
        "require('fs').writeFileSync('tracked.ts','final\\n');require('fs').writeFileSync('script.ts','generated\\n');require('fs').writeFileSync('ignored/noise','after');",
      ],
      { cwd: root },
    );
    await writeFile(join(root, 'untracked.ts'), 'changed\n');
    await capture.finish('thread', 'turn');
    assert.equal(git('diff', '--cached'), index);
    const files = await store.list('thread', 'turn');
    assert.deepEqual(files.map((f) => f.path).sort(), ['script.ts', 'tracked.ts', 'untracked.ts']);
    assert.deepEqual(
      files.map((f) => [f.path, f.additions, f.deletions]),
      [
        ['script.ts', 1, 0],
        ['tracked.ts', 1, 1],
        ['untracked.ts', 1, 1],
      ],
    );
    assert.equal((await store.read('thread', 'turn', 'tracked.ts'))?.original, 'dirty before\n');
    assert.equal((await store.read('thread', 'turn', 'untracked.ts'))?.original, 'preexisting\n');
    assert.equal((await store.metadata('thread', 'turn'))?.phase, 'settled');
    await writeFile(join(root, 'tracked.ts'), 'later\n');
    assert.equal((await store.read('thread', 'turn', 'tracked.ts'))?.modified, 'final\n');
  });
});

test('Git captures ignore regenerated read/write permissions but retain content and executable changes', async () => {
  if (process.platform === 'win32') return;
  await workspaceFixture(async (root, store, capture) => {
    const git = (...args: string[]) =>
      execFileSync('git', ['-C', root, ...args], { encoding: 'utf8', stdio: 'pipe' });
    git('init', '-q');
    git('config', 'core.filemode', 'true');
    const unchanged = [
      ['asset.xml', Buffer.from('<asset/>\n')],
      ['asset.webp', Buffer.from([0, 1, 2])],
      ['empty', Buffer.alloc(0)],
    ] as const;
    for (const [name, content] of unchanged) {
      await writeFile(join(root, name), content);
      await chmod(join(root, name), 0o600);
    }
    for (const name of ['content', 'executable', 'group-only', 'no-longer-executable']) {
      await writeFile(join(root, name), 'before\n');
      await chmod(join(root, name), name === 'no-longer-executable' ? 0o700 : 0o600);
    }
    git('add', '.');
    await capture.begin('w', 't', 'turn', root, false);
    // Asset generators delete and recreate identical text/binary files with default permissions.
    for (const [name, content] of unchanged) {
      await unlink(join(root, name));
      await writeFile(join(root, name), content);
      await chmod(join(root, name), 0o644);
    }
    await writeFile(join(root, 'content'), 'after\n');
    await chmod(join(root, 'content'), 0o644);
    await chmod(join(root, 'executable'), 0o744);
    await chmod(join(root, 'group-only'), 0o610);
    await chmod(join(root, 'no-longer-executable'), 0o644);
    await capture.finish('t', 'turn');
    const paths = (await store.list('t', 'turn')).map((file) => file.path).sort();
    assert.deepEqual(paths, ['content', 'executable', 'no-longer-executable']);
    assert.deepEqual(paths, git('diff', '--name-only').trim().split('\n').sort());
    const content = await store.read('t', 'turn', 'content');
    assert.equal(content?.original, 'before\n');
    assert.equal(content?.modified, 'after\n');
    assert.equal(content?.originalMode, 0o644);
    assert.equal(content?.modifiedMode, 0o644);
    const executable = await store.read('t', 'turn', 'executable');
    assert.equal(executable?.originalMode, 0o644);
    assert.equal(executable?.modifiedMode, 0o755);
    const nonExecutable = await store.read('t', 'turn', 'no-longer-executable');
    assert.equal(nonExecutable?.originalMode, 0o755);
    assert.equal(nonExecutable?.modifiedMode, 0o644);
  });
});

for (const transition of ['init', 'remove'] as const) {
  test(`Git ${transition} mid-turn keeps permission comparisons consistent`, async () => {
    if (process.platform === 'win32') return;
    await workspaceFixture(async (root, store, capture) => {
      const init = () => execFileSync('git', ['-C', root, 'init', '-q'], { stdio: 'pipe' });
      if (transition === 'remove') init();
      for (const name of ['unchanged', 'read-write', 'executable', 'content']) {
        await writeFile(join(root, name), 'before\n');
        await chmod(join(root, name), 0o600);
      }
      await capture.begin('w', 't', 'turn', root, false);
      if (transition === 'init') init();
      else await rm(join(root, '.git'), { recursive: true });
      await chmod(join(root, 'read-write'), 0o644);
      await chmod(join(root, 'executable'), 0o744);
      await writeFile(join(root, 'content'), 'after\n');
      await capture.finish('t', 'turn');
      assert.deepEqual((await store.list('t', 'turn')).map((file) => file.path).sort(), [
        'content',
        'executable',
      ]);
      const executable = await store.read('t', 'turn', 'executable');
      assert.equal(executable?.originalMode, 0o644);
      assert.equal(executable?.modifiedMode, 0o755);
      const content = await store.read('t', 'turn', 'content');
      assert.equal(content?.original, 'before\n');
      assert.equal(content?.modified, 'after\n');
    });
  });
}

test('non-Git captures retain read/write permission changes', async () => {
  if (process.platform === 'win32') return;
  await workspaceFixture(async (root, store, capture) => {
    await writeFile(join(root, 'private.txt'), 'unchanged\n');
    await chmod(join(root, 'private.txt'), 0o600);
    await capture.begin('w', 't', 'turn', root, false);
    await chmod(join(root, 'private.txt'), 0o644);
    await capture.finish('t', 'turn');
    const file = await store.read('t', 'turn', 'private.txt');
    assert.equal(file?.original, file?.modified);
    assert.equal(file?.originalMode, 0o600);
    assert.equal(file?.modifiedMode, 0o644);
  });
});

test('nets repeated edits and reversions, preserves empty files, deletion, permissions and opaque files', async () => {
  await workspaceFixture(async (root, store, capture) => {
    await writeFile(join(root, 'same'), 'before\r\n');
    await writeFile(join(root, 'deleted'), 'old\n');
    await writeFile(join(root, 'mode'), 'content\n');
    await chmod(join(root, 'mode'), 0o644);
    await capture.begin('w', 't', 'one', root, false);
    await writeFile(join(root, 'same'), 'intermediate\n');
    await writeFile(join(root, 'same'), 'before\r\n');
    await writeFile(join(root, 'temporary'), 'temp');
    await unlink(join(root, 'temporary'));
    await unlink(join(root, 'deleted'));
    await writeFile(join(root, '空.txt'), '');
    await writeFile(join(root, 'binary'), Buffer.from([0, 1, 2]));
    await writeFile(join(root, 'large'), 'x'.repeat(1000001));
    await chmod(join(root, 'mode'), 0o755);
    await symlink('/outside/missing', join(root, 'link'));
    await capture.finish('t', 'one');
    const files = await store.list('t', 'one');
    assert.deepEqual(
      files.map((f) => f.path).sort(),
      ['binary', 'deleted', 'large', 'link', 'mode', '空.txt'].sort(),
    );
    assert.equal(files.find((f) => f.path === 'binary')?.state, 'missing');
    assert.equal(files.find((f) => f.path === 'large')?.state, 'missing');
    assert.equal((await store.read('t', 'one', 'deleted'))?.modifiedExists, false);
    assert.equal((await store.read('t', 'one', '空.txt'))?.originalExists, false);
    assert.deepEqual(
      files.find((f) => f.path === 'mode'),
      { path: 'mode', state: 'text', additions: 0, deletions: 0 },
    );
    await capture.begin('w', 't', 'two', root, false);
    await capture.finish('t', 'two');
    assert.deepEqual(await store.list('t', 'two'), []);
  });
});

test('coalesces terminal events, keeps continuations on one baseline and marks overlapping turns', async () => {
  await workspaceFixture(async (root, store, capture) => {
    await writeFile(join(root, 'file'), 'start\n');
    await capture.begin('w', 'a', 'one', root, false);
    await writeFile(join(root, 'file'), 'middle\n');
    await capture.begin('w', 'a', 'continuation', root, true);
    await capture.begin('w', 'b', 'other', root, false);
    await writeFile(join(root, 'file'), 'final\n');
    await Promise.all([
      capture.finish('a', 'one'),
      capture.finish('a', 'one'),
      capture.finish('b', 'other'),
    ]);
    assert.equal((await store.read('a', 'one', 'file'))?.original, 'start\n');
    assert.equal((await store.read('b', 'other', 'file'))?.original, 'middle\n');
    assert.equal((await store.metadata('a', 'one'))?.overlap, true);
    assert.equal((await store.metadata('b', 'other'))?.overlap, true);
    await capture.begin('w', 'a', 'next', root, false);
    await writeFile(join(root, 'file'), 'next\n');
    await capture.finish('a', 'next');
    assert.equal((await store.read('a', 'next', 'file'))?.original, 'final\n');
  });
});

test('recovery never invents an end snapshot from present-day contents', async () => {
  await workspaceFixture(async (root, store, capture) => {
    await writeFile(join(root, 'file'), 'before');
    await capture.begin('w', 't', 'turn', root, false);
    await writeFile(join(root, 'file'), 'after restart');
    await store.recover();
    assert.deepEqual((await store.metadata('t', 'turn'))?.reasons, ['interrupted-capture']);
    assert.equal(await store.finish('t', 'turn'), null);
    assert.deepEqual(await store.list('t', 'turn'), []);
  });
});

test('the next baseline waits for canceled writers and the previous final snapshot', async () => {
  await workspaceFixture(async (root, store, capture) => {
    await writeFile(join(root, 'file'), 'before\n');
    await capture.begin('w', 't', 'one', root, false);
    let stopped!: () => void;
    const finished = capture.finish(
      't',
      'one',
      new Promise<void>((resolve) => {
        stopped = resolve;
      }),
    );
    let nextStarted = false;
    const next = capture.begin('w', 't', 'two', root, false).then(() => {
      nextStarted = true;
    });
    await new Promise((resolve) => setTimeout(resolve, 20));
    assert.equal(nextStarted, false);
    await writeFile(join(root, 'file'), 'last canceled write\n');
    stopped();
    await Promise.all([finished, next]);
    await writeFile(join(root, 'file'), 'next turn\n');
    await capture.finish('t', 'two');
    assert.equal((await store.read('t', 'one', 'file'))?.modified, 'last canceled write\n');
    assert.equal((await store.read('t', 'two', 'file'))?.original, 'last canceled write\n');
  });
});

test('preserves UTF-8 BOM and CRLF bytes in historical text', async () => {
  await workspaceFixture(async (root, store, capture) => {
    await writeFile(join(root, 'bom.txt'), '\ufeffbefore\r\n');
    await capture.begin('w', 't', 'turn', root, false);
    await writeFile(join(root, 'bom.txt'), '\ufeffafter\r\n');
    await capture.finish('t', 'turn');
    const file = await store.read('t', 'turn', 'bom.txt');
    assert.equal(file?.original, '\ufeffbefore\r\n');
    assert.equal(file?.modified, '\ufeffafter\r\n');
    assert.equal(file?.additions, 1);
    assert.equal(file?.deletions, 1);
  });
});

test('changing ignore rules does not delete baseline files and still captures their edits', async () => {
  await workspaceFixture(async (root, store, capture) => {
    execFileSync('git', ['-C', root, 'init', '-q']);
    await mkdir(join(root, 'generated'));
    await writeFile(join(root, 'unchanged'), 'keep\n');
    await writeFile(join(root, 'generated', 'edited'), 'before\n');
    await writeFile(join(root, 'deleted'), 'remove\n');
    await capture.begin('w', 't', 'turn', root, false);
    await writeFile(join(root, '.gitignore'), 'unchanged\ngenerated/\ndeleted\n');
    await writeFile(join(root, 'generated', 'edited'), 'after\n');
    await unlink(join(root, 'deleted'));
    await capture.finish('t', 'turn');
    assert.deepEqual(
      (await store.list('t', 'turn')).map((file) => file.path),
      ['.gitignore', 'deleted', 'generated/edited'],
    );
    assert.equal((await store.read('t', 'turn', 'generated/edited'))?.modified, 'after\n');
    assert.equal((await store.read('t', 'turn', 'generated/edited'))?.modifiedExists, true);
    assert.equal((await store.read('t', 'turn', 'deleted'))?.modifiedExists, false);
    assert.deepEqual((await store.metadata('t', 'turn'))?.reasons, []);
  });
});

test('fallback patches fill only unavailable captured paths and remain explicitly partial', async () => {
  await workspaceFixture(async (root, store, capture) => {
    await writeFile(join(root, 'large'), 'x'.repeat(1_000_001));
    await writeFile(join(root, 'text'), 'before\n');
    await capture.begin('w', 't', 'turn', root, false);
    await writeFile(join(root, 'large'), 'y'.repeat(1_000_001));
    await writeFile(join(root, 'text'), 'after\n');
    await capture.finish('t', 'turn');
    const patch = (path: string) => ({
      path,
      state: 'patch' as const,
      patch: '--- a/' + path + '\n+++ b/' + path + '\n@@ -1 +1 @@\n-old\n+new\n',
      additions: 1,
      deletions: 1,
    });
    await store.fillMissing('w', 't', 'turn', [patch('large'), patch('text'), patch('reverted')]);
    assert.equal((await store.read('t', 'turn', 'large'))?.state, 'patch');
    assert.equal((await store.read('t', 'turn', 'text'))?.modified, 'after\n');
    assert.equal(await store.read('t', 'turn', 'reverted'), null);
    assert.deepEqual((await store.metadata('t', 'turn'))?.reasons, ['provider-fallback']);
    const revision = (await store.metadata('t', 'turn'))?.revision;
    await store.fillMissing('w', 't', 'turn', [patch('large')]);
    assert.equal((await store.metadata('t', 'turn'))?.revision, revision);
    await store.record('w', 't', 'turn', { path: 'text', state: 'missing' }, Date.now());
    assert.equal((await store.read('t', 'turn', 'text'))?.modified, 'after\n');
  });
});

test('newly unignored files have unknown pre-images rather than invented additions', async () => {
  await workspaceFixture(async (root, store, capture) => {
    execFileSync('git', ['-C', root, 'init', '-q']);
    await mkdir(join(root, 'ignored'));
    await writeFile(join(root, 'existing.txt'), 'keep\n');
    await writeFile(join(root, 'ignored', 'edited.txt'), 'before\n');
    await writeFile(join(root, '.gitignore'), 'existing.txt\nignored/\n');
    await capture.begin('w', 't', 'unchanged', root, false);
    await capture.finish('t', 'unchanged');
    assert.deepEqual(await store.list('t', 'unchanged'), []);
    assert.deepEqual((await store.metadata('t', 'unchanged'))?.reasons, []);
    await capture.begin('w', 't', 'exposed', root, false);
    await writeFile(join(root, '.gitignore'), '');
    await writeFile(join(root, 'ignored', 'edited.txt'), 'after\n');
    await writeFile(join(root, 'new.txt'), 'new\n');
    await capture.finish('t', 'exposed');
    for (const path of ['existing.txt', 'ignored/edited.txt']) {
      const file = await store.read('t', 'exposed', path);
      assert.equal(file?.state, 'missing');
      assert.equal(file?.originalExists, undefined);
      assert.equal(file?.additions, undefined);
      assert.equal(file?.original, undefined);
    }
    assert.equal((await store.read('t', 'exposed', 'new.txt'))?.additions, 1);
    assert.equal((await store.read('t', 'exposed', 'new.txt'))?.originalExists, false);
    assert.deepEqual((await store.metadata('t', 'exposed'))?.reasons, ['scope-changed']);
    await capture.begin('w', 't', 'next', root, false);
    await writeFile(join(root, 'existing.txt'), 'next\n');
    await capture.finish('t', 'next');
    assert.equal((await store.read('t', 'next', 'existing.txt'))?.original, 'keep\n');
    assert.deepEqual((await store.metadata('t', 'next'))?.reasons, []);
  });
});

test('preserves complete tool text only when both snapshot hashes match', async () => {
  await workspaceFixture(async (root, store, capture) => {
    const original = '中'.repeat(400_000) + 'old\n';
    const modified = '中'.repeat(400_000) + 'new\n';
    for (const path of ['valid', 'wrong-before', 'wrong-after', 'reverted'])
      await writeFile(join(root, path), original);
    await writeFile(join(root, 'complete'), 'old\n');
    await capture.begin('w', 't', 'turn', root, false);
    for (const path of ['valid', 'wrong-before', 'wrong-after'])
      await writeFile(join(root, path), modified);
    await writeFile(join(root, 'complete'), 'new\n');
    for (const path of ['valid', 'wrong-before', 'wrong-after', 'reverted', 'complete']) {
      await store.record(
        'w',
        't',
        'turn',
        {
          path,
          state: 'text',
          original: path === 'wrong-before' ? 'wrong\n' : original,
          modified: path === 'wrong-after' ? 'wrong\n' : modified,
        },
        Date.now(),
      );
    }
    await capture.finish('t', 'turn');
    const valid = await store.read('t', 'turn', 'valid');
    assert.equal(valid?.state, 'text');
    assert.equal(valid?.original, original);
    assert.equal(valid?.modified, modified);
    assert.equal(valid?.additions, 1);
    assert.equal(valid?.deletions, 1);
    assert.equal((await store.read('t', 'turn', 'wrong-before'))?.state, 'missing');
    assert.equal((await store.read('t', 'turn', 'wrong-after'))?.state, 'missing');
    assert.equal(await store.read('t', 'turn', 'reverted'), null);
    assert.equal((await store.read('t', 'turn', 'complete'))?.original, 'old\n');
    assert.equal((await store.read('t', 'turn', 'complete'))?.modified, 'new\n');
  });
});

for (const git of [false, true]) {
  test(`captures directory replacement as child deletions with git=${git}`, async () => {
    await workspaceFixture(async (root, store, capture) => {
      if (git) execFileSync('git', ['-C', root, 'init', '-q']);
      await mkdir(join(root, 'dir', 'nested'), { recursive: true });
      await writeFile(join(root, 'dir', 'nested', 'child.txt'), 'old\nsecond\n');
      await writeFile(join(root, 'dir', 'empty.txt'), '');
      if (git) execFileSync('git', ['-C', root, 'add', '.']);
      await capture.begin('w', 't', 'turn', root, false);
      await rm(join(root, 'dir'), { recursive: true });
      await writeFile(join(root, 'dir'), 'replacement\n');
      await capture.finish('t', 'turn');
      assert.deepEqual(await store.list('t', 'turn'), [
        { path: 'dir', state: 'text', additions: 1, deletions: 0 },
        { path: 'dir/empty.txt', state: 'text', additions: 0, deletions: 0 },
        { path: 'dir/nested/child.txt', state: 'text', additions: 0, deletions: 2 },
      ]);
      const deleted = await store.read('t', 'turn', 'dir/nested/child.txt');
      assert.equal(deleted?.modifiedExists, false);
      assert.equal(deleted?.original, 'old\nsecond\n');
      assert.equal(deleted?.modified, '');
      assert.deepEqual((await store.metadata('t', 'turn'))?.reasons, []);
    });
  });
}

test('content limits cannot revive reverted or temporary files from stale tool evidence', async () => {
  await workspaceFixture(async (root, store, capture) => {
    await writeFile(join(root, 'large.bin'), '');
    await truncate(join(root, 'large.bin'), 65 * 1024 * 1024);
    await writeFile(join(root, 'reverted.txt'), 'original\n');
    await capture.begin('w', 't', 'turn', root, false);
    await writeFile(join(root, 'reverted.txt'), 'intermediate\n');
    await writeFile(join(root, 'temporary.txt'), 'temporary\n');
    await store.recordMany(
      'w',
      't',
      'turn',
      [
        { path: 'reverted.txt', state: 'text', original: 'original\n', modified: 'intermediate\n' },
        { path: 'temporary.txt', state: 'text', original: '', modified: 'temporary\n' },
      ],
      Date.now(),
    );
    await writeFile(join(root, 'reverted.txt'), 'original\n');
    await unlink(join(root, 'temporary.txt'));
    await capture.finish('t', 'turn');
    assert.deepEqual((await store.metadata('t', 'turn'))?.reasons, ['hash-limit']);
    assert.deepEqual(await store.list('t', 'turn'), []);
    assert.equal(await store.read('t', 'turn', 'reverted.txt'), null);
    assert.equal(await store.read('t', 'turn', 'temporary.txt'), null);
  });
});

test(
  'incomplete enumeration cannot revive paths whose snapshot hashes confirm a revert',
  { skip: process.platform === 'win32' },
  async () => {
    await workspaceFixture(async (root, store, capture) => {
      execFileSync('git', ['-C', root, 'init', '-q']);
      await writeFile(join(root, 'C:unsupported'), 'unavailable\n');
      await writeFile(join(root, 'reverted.txt'), 'original\n');
      await capture.begin('w', 't', 'turn', root, false);
      await writeFile(join(root, 'reverted.txt'), 'intermediate\n');
      await store.record(
        'w',
        't',
        'turn',
        { path: 'reverted.txt', state: 'text', original: 'original\n', modified: 'intermediate\n' },
        Date.now(),
      );
      await writeFile(join(root, 'reverted.txt'), 'original\n');
      await capture.finish('t', 'turn');
      assert.deepEqual((await store.metadata('t', 'turn'))?.reasons, ['unsupported-path']);
      assert.deepEqual(await store.list('t', 'turn'), []);
    });
  },
);

test('failed boundary scans still retain tool evidence for unobserved paths', async () => {
  await workspaceFixture(async (root, store, capture) => {
    await rm(root, { recursive: true });
    await capture.begin('w', 't', 'turn', root, false);
    await mkdir(root);
    await writeFile(join(root, 'tool.txt'), 'new\n');
    await store.record(
      'w',
      't',
      'turn',
      { path: 'tool.txt', state: 'text', original: 'old\n', modified: 'new\n' },
      Date.now(),
    );
    await rm(root, { recursive: true });
    await capture.finish('t', 'turn');
    assert.deepEqual((await store.metadata('t', 'turn'))?.reasons, ['unreadable']);
    assert.deepEqual(await store.list('t', 'turn'), [
      { path: 'tool.txt', state: 'text', additions: 1, deletions: 1 },
    ]);
    assert.equal((await store.read('t', 'turn', 'tool.txt'))?.modified, 'new\n');
  });
});
