import { test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, writeFileSync, readFileSync, rmSync, renameSync, unlinkSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { ProjectIdSchema, WorkspaceIdSchema } from '@hearth/contracts';
import { RuntimeStorage } from './storage.ts';
import { GitManager } from './git-manager.ts';

const git = (cwd: string, ...args: string[]) =>
  execFileSync('git', args, { cwd, encoding: 'utf8', stdio: ['pipe', 'pipe', 'pipe'] }).trim();

async function fixture(
  run: (
    root: string,
    manager: GitManager,
    id: ReturnType<typeof WorkspaceIdSchema.parse>,
  ) => Promise<void>,
) {
  const root = mkdtempSync(join(tmpdir(), 'hearth-patch-export-'));
  const storage = new RuntimeStorage(':memory:');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Test');
    git(root, 'config', 'user.email', 'test@example.invalid');
    const projectId = ProjectIdSchema.parse('patch-project');
    const id = WorkspaceIdSchema.parse('patch-workspace');
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Patch',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id,
        projectId,
        path: root,
        branch: 'main',
        head: null,
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    await run(root, new GitManager(storage), id);
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
}

test('exports one net patch including staged, unstaged, untracked, rename, deletion and binary changes', async () =>
  fixture(async (root, manager, workspaceId) => {
    for (const name of ['both.txt', 'rename.txt', 'delete.txt'])
      writeFileSync(join(root, name), `base ${name}\n`);
    git(root, 'add', '.');
    git(root, 'commit', '-m', 'base');
    writeFileSync(join(root, 'both.txt'), 'staged\n');
    git(root, 'add', 'both.txt');
    writeFileSync(join(root, 'both.txt'), 'final\n');
    renameSync(join(root, 'rename.txt'), join(root, 'renamed.txt'));
    git(root, 'add', '-A');
    writeFileSync(join(root, 'both.txt'), 'final working tree\n');
    unlinkSync(join(root, 'delete.txt'));
    const special = 'new $literal name.txt';
    writeFileSync(join(root, special), 'HEARTH_PATCH\n$(printf literal)\n');
    writeFileSync(join(root, 'binary.dat'), Buffer.from([0, 1, 2, 255]));
    const exported = await manager.exportPatch({
      workspaceId,
      collection: 'uncommitted',
      source: { kind: 'status', area: 'unstaged', path: 'both.txt' },
    });
    assert.equal(exported.state, 'ready');
    if (exported.state !== 'ready') return;
    const target = mkdtempSync(join(tmpdir(), 'hearth-patch-target-'));
    try {
      git(target, 'clone', '--quiet', root, '.');
      execFileSync('git', ['apply', '--check'], { cwd: target, input: exported.patch });
      execFileSync('git', ['apply'], { cwd: target, input: exported.patch });
      for (const path of ['both.txt', 'renamed.txt', special, 'binary.dat'])
        assert.deepEqual(readFileSync(join(target, path)), readFileSync(join(root, path)));
      assert.throws(() => readFileSync(join(target, 'delete.txt')));
      assert.throws(() => readFileSync(join(target, 'rename.txt')));
    } finally {
      rmSync(target, { recursive: true, force: true });
    }
  }));

test('exports an unborn worktree and a complete root commit', async () =>
  fixture(async (root, manager, workspaceId) => {
    writeFileSync(join(root, 'a.txt'), 'a\n');
    git(root, 'add', 'a.txt');
    writeFileSync(join(root, 'b.txt'), 'b\n');
    const initial = await manager.exportPatch({
      workspaceId,
      collection: 'uncommitted',
      source: { kind: 'status', area: 'staged', path: 'a.txt' },
    });
    assert.equal(initial.state, 'ready');
    git(root, 'add', '.');
    git(root, 'commit', '-m', 'root');
    const exported = await manager.exportPatch({
      workspaceId,
      collection: 'commit',
      source: { kind: 'commit', commit: git(root, 'rev-parse', 'HEAD'), path: 'a.txt' },
    });
    assert.equal(exported.state, 'ready');
    if (exported.state !== 'ready') return;
    const target = mkdtempSync(join(tmpdir(), 'hearth-root-patch-'));
    try {
      git(target, 'init');
      execFileSync('git', ['apply'], { cwd: target, input: exported.patch });
      assert.equal(readFileSync(join(target, 'a.txt'), 'utf8'), 'a\n');
      assert.equal(readFileSync(join(target, 'b.txt'), 'utf8'), 'b\n');
    } finally {
      rmSync(target, { recursive: true, force: true });
    }
  }));

test('rejects conflicts and oversized exports without returning a partial patch', async () =>
  fixture(async (root, manager, workspaceId) => {
    writeFileSync(join(root, 'a.txt'), 'base\n');
    git(root, 'add', '.');
    git(root, 'commit', '-m', 'base');
    git(root, 'checkout', '-b', 'other');
    writeFileSync(join(root, 'a.txt'), 'other\n');
    git(root, 'commit', '-am', 'other');
    git(root, 'checkout', 'main');
    writeFileSync(join(root, 'a.txt'), 'main\n');
    git(root, 'commit', '-am', 'main');
    try {
      git(root, 'merge', 'other');
    } catch {
      /* Expected conflict in the disposable repository. */
    }
    const input = {
      workspaceId,
      collection: 'uncommitted' as const,
      source: { kind: 'status' as const, area: 'conflict' as const, path: 'a.txt' },
    };
    assert.deepEqual(await manager.exportPatch(input), {
      state: 'unavailable',
      reason: 'conflict',
    });
    git(root, 'merge', '--abort');
    writeFileSync(join(root, 'large.txt'), 'x'.repeat(6_000_001));
    assert.deepEqual(
      await manager.exportPatch({
        ...input,
        source: { kind: 'status', area: 'untracked', path: 'large.txt' },
      }),
      { state: 'unavailable', reason: 'tooLarge' },
    );
  }));

test('exports applicable patches despite user color, prefix and mnemonic settings', async () =>
  fixture(async (root, manager, workspaceId) => {
    writeFileSync(join(root, 'a.txt'), 'base\n');
    git(root, 'add', '.');
    git(root, 'commit', '-m', 'base');
    const commit = git(root, 'rev-parse', 'HEAD');
    git(root, 'config', 'color.ui', 'always');
    git(root, 'config', 'diff.noprefix', 'true');
    git(root, 'config', 'diff.mnemonicPrefix', 'true');
    writeFileSync(join(root, 'a.txt'), 'modified\n');
    writeFileSync(join(root, 'untracked.txt'), 'new\n');
    const target = mkdtempSync(join(tmpdir(), 'hearth-patch-config-'));
    try {
      git(target, 'clone', '--quiet', root, '.');
      const input = {
        workspaceId,
        source: { kind: 'status' as const, area: 'unstaged' as const, path: 'a.txt' },
      };
      for (const request of [
        input,
        { ...input, collection: 'uncommitted' as const },
        {
          ...input,
          source: { kind: 'status' as const, area: 'untracked' as const, path: 'untracked.txt' },
        },
      ]) {
        const result = await manager.exportPatch(request);
        assert.equal(result.state, 'ready');
        if (result.state !== 'ready') continue;
        assert.equal(result.patch.includes('\x1b['), false);
        execFileSync('git', ['apply', '--check'], { cwd: target, input: result.patch });
      }
      git(root, 'add', '.');
      git(root, 'commit', '-m', 'change');
      const exported = await manager.exportPatch({
        workspaceId,
        collection: 'commit',
        source: {
          kind: 'commit',
          commit: git(root, '-c', 'color.ui=false', 'rev-parse', 'HEAD'),
          path: 'a.txt',
        },
      });
      assert.equal(exported.state, 'ready');
      if (exported.state === 'ready')
        execFileSync('git', ['apply', '--check'], { cwd: target, input: exported.patch });
      assert.notEqual(commit, git(root, 'rev-parse', 'HEAD'));
    } finally {
      rmSync(target, { recursive: true, force: true });
    }
  }));
