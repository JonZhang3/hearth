import { strict as assert } from 'node:assert';
import { execFileSync } from 'node:child_process';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  statSync,
  symlinkSync,
  unlinkSync,
  utimesSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';

import { ProjectIdSchema, WorkspaceIdSchema, type GitChangedEvent } from '@hearth/contracts';
import { remapGitRemotePreferences } from '../../core/src/git-remote-preferences.ts';

import { GitManager } from './git-manager.ts';
import { RuntimeStorage } from './storage.ts';

// Assertions match Git's English messages; keep a localized system from translating them.
process.env.LC_ALL = 'C';

/** Runs Git with deterministic local identity inside an isolated repository. */
function git(root: string, ...args: string[]): string {
  return execFileSync('git', ['-C', root, ...args], {
    encoding: 'utf8',
  }).trim();
}

for (const action of ['rename', 'remove'] as const) {
  test(`GitManager preserves a disambiguated local comparison when a remote is ${action}d`, async () => {
    const root = mkdtempSync(join(tmpdir(), 'hearth-git-local-alias-'));
    const storage = new RuntimeStorage(':memory:');
    const projectId = ProjectIdSchema.parse('project-local-alias');
    const workspaceId = WorkspaceIdSchema.parse('workspace-local-alias');
    let preferences: Parameters<typeof remapGitRemotePreferences>[0] = {
      viewMode: 'tree',
      historyViewMode: 'tree',
      collapsedSections: [],
      collapsedChangeAreas: [],
      sectionHeights: { commits: null, branches: null, remotes: null },
      targetBranch: null,
      historyFollowComparison: true,
      historyRefFilter: { mode: 'auto' },
      collapsedBranchPaths: [],
    };
    const manager = new GitManager(storage, undefined, (workspaceIds, changes) => {
      assert.ok(workspaceIds.includes(workspaceId));
      preferences = remapGitRemotePreferences(preferences, changes);
    });
    try {
      git(root, 'init', '-b', 'main');
      git(root, 'config', 'user.name', 'Hearth Test');
      git(root, 'config', 'user.email', 'hearth@example.invalid');
      writeFileSync(join(root, 'file'), 'base');
      git(root, 'add', '.');
      git(root, 'commit', '-m', 'base');
      const remoteHead = git(root, 'rev-parse', 'HEAD');
      git(root, 'remote', 'add', 'team', root);
      git(root, 'update-ref', 'refs/remotes/team/main', remoteHead);
      git(root, 'checkout', '-b', 'team/main');
      writeFileSync(join(root, 'file'), 'local');
      git(root, 'commit', '-am', 'local only');
      const localHead = git(root, 'rev-parse', 'HEAD');
      const now = new Date().toISOString();
      storage.saveProject({
        id: projectId,
        name: 'Local alias',
        rootPath: root,
        vcs: 'git',
        createdAt: now,
        updatedAt: now,
      });
      storage.syncWorkspaces(projectId, [
        {
          id: workspaceId,
          projectId,
          path: root,
          branch: 'team/main',
          head: localHead,
          isMainWorktree: true,
          availability: 'available',
        },
      ]);
      const before = await manager.branches(workspaceId);
      const local = before.find((branch) => branch.fullName === 'refs/heads/team/main')!;
      assert.equal(local.name, 'heads/team/main');
      assert.notEqual(localHead, remoteHead);
      preferences.targetBranch = local.name;
      preferences.historyRefFilter = {
        mode: 'custom',
        refs: [local.fullName, 'refs/remotes/team/main'],
      };
      const original = structuredClone(preferences);
      const result = await manager.remote(
        action === 'rename'
          ? { workspaceId, action, remote: 'team', newName: 'backup' }
          : { workspaceId, action, remote: 'team' },
      );
      assert.equal(preferences.targetBranch, local.fullName);
      assert.deepEqual(remapGitRemotePreferences(original, result.remoteChange!.refs), preferences);
      assert.deepEqual(preferences.historyRefFilter, {
        mode: 'custom',
        refs: action === 'rename' ? [local.fullName, 'refs/remotes/backup/main'] : [local.fullName],
      });
      const after = await manager.branches(workspaceId);
      const selected = after.find(
        (branch) =>
          branch.name === preferences.targetBranch || branch.fullName === preferences.targetBranch,
      );
      assert.equal(selected?.fullName, local.fullName);
      assert.equal(selected?.name, 'team/main');
      assert.equal(selected?.target, localHead);
    } finally {
      manager.close();
      storage.close();
      rmSync(root, { recursive: true, force: true });
    }
  });
}

test('GitManager fences status reads across a concurrent mutation', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-status-mutation-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-status-mutation');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-status-mutation');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    writeFileSync(join(root, 'tracked.txt'), 'base\n');
    git(root, 'add', 'tracked.txt');
    git(root, 'commit', '-m', 'Initial commit');
    writeFileSync(join(root, 'tracked.txt'), 'changed\n');

    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Git status mutation',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head: git(root, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
    ]);

    const manager = new GitManager(storage);
    type GitRunner = (
      commandRoot: string,
      args: string[],
      timeout?: number,
      allowedExitCodes?: readonly number[],
      options?: unknown,
    ) => Promise<{ stdout: string; stderr: string; didHitOutputLimit?: boolean }>;
    const mutableManager = manager as unknown as { git: GitRunner };
    const originalGit = mutableManager.git.bind(manager);
    let statusCalls = 0;
    let markOldStatusCaptured!: () => void;
    let releaseOldStatus!: () => void;
    const oldStatusCaptured = new Promise<void>((resolve) => {
      markOldStatusCaptured = resolve;
    });
    const oldStatusGate = new Promise<void>((resolve) => {
      releaseOldStatus = resolve;
    });
    mutableManager.git = async (...args) => {
      if (!args[1].includes('status')) return originalGit(...args);
      statusCalls += 1;
      const result = await originalGit(...args);
      if (statusCalls === 1) {
        markOldStatusCaptured();
        await oldStatusGate;
      }
      return result;
    };

    const oldDecorations = manager.decorations(workspaceId);
    await oldStatusCaptured;
    const mutation = manager.change({ workspaceId, action: 'stage', paths: ['tracked.txt'] });
    let timeout: NodeJS.Timeout | undefined;
    try {
      const mutationResult = await Promise.race([
        mutation,
        new Promise<never>((_resolve, reject) => {
          timeout = setTimeout(
            () => reject(new Error('Mutation reused a pre-mutation status scan.')),
            2_000,
          );
        }),
      ]);
      assert.equal(statusCalls, 2);
      assert.equal(mutationResult.status.entries[0]?.area, 'staged');
    } finally {
      if (timeout) clearTimeout(timeout);
      releaseOldStatus();
    }
    assert.equal((await oldDecorations).entries[0]?.area, 'unstaged');
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('GitManager returns complete Source Control data while bounding decorations', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-large-status-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-large-status');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-large-status');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    writeFileSync(join(root, 'base.txt'), 'base\n');
    git(root, 'add', 'base.txt');
    git(root, 'commit', '-m', 'Initial commit');
    git(root, 'switch', '-c', 'feature/large-status');
    mkdirSync(join(root, 'many'));
    for (let index = 0; index < 1_001; index += 1) {
      writeFileSync(join(root, 'many', `file-${index}.txt`), 'base\n');
    }
    git(root, 'add', 'many');
    git(root, 'commit', '-m', 'Add many files');

    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Large status',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'feature/large-status',
        head: git(root, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const manager = new GitManager(storage);

    const comparison = await manager.compare(workspaceId, 'main');
    assert.equal(comparison?.entries.length, 1_001);
    assert.equal((await manager.commitFiles(workspaceId, 'HEAD')).length, 1_001);

    for (let index = 0; index < 1_001; index += 1) {
      writeFileSync(join(root, 'many', `file-${index}.txt`), 'changed\n');
    }
    const status = await manager.status(workspaceId);
    assert.equal(status.entries.length, 1_001);
    const decorations = await manager.decorations(workspaceId);
    assert.equal(decorations.entries.length, 1_000);
    assert.equal(decorations.didHitLimit, true);
    const staged = await manager.change({ workspaceId, action: 'stage-all' });
    assert.equal(staged.status.entries.length, 1_001);
    assert.equal(
      staged.status.entries.every((entry) => entry.area === 'staged'),
      true,
    );
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('GitManager groups changes and supports commit, comparison, history, and branches', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-manager-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-manager');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-manager');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    writeFileSync(join(root, 'tracked.txt'), 'base\n');
    git(root, 'add', 'tracked.txt');
    git(root, 'commit', '-m', 'Initial commit');

    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Git manager',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head: git(root, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const manager = new GitManager(storage);
    git(
      root,
      'remote',
      'add',
      'origin',
      'https://user:secret@example.invalid/repository.git?token=hidden',
    );
    const remotes = await manager.remotes(workspaceId);
    assert.equal(remotes[0]?.fetchUrl, 'https://example.invalid/repository.git');

    writeFileSync(join(root, 'tracked.txt'), 'changed\n');
    writeFileSync(join(root, 'new.txt'), 'new\n');
    const decorations = await manager.decorations(workspaceId);
    assert.deepEqual(decorations.entries.map(({ area, path }) => `${area}:${path}`).sort(), [
      'unstaged:tracked.txt',
      'untracked:new.txt',
    ]);
    assert.ok(
      decorations.entries.every((entry) => !('additions' in entry) && !('deletions' in entry)),
    );
    const dirty = await manager.status(workspaceId);
    assert.deepEqual(dirty.entries.map(({ area, path }) => `${area}:${path}`).sort(), [
      'unstaged:tracked.txt',
      'untracked:new.txt',
    ]);
    assert.deepEqual(
      dirty.entries.find((entry) => entry.path === 'tracked.txt'),
      {
        path: 'tracked.txt',
        area: 'unstaged',
        status: 'modified',
        additions: 1,
        deletions: 1,
      },
    );
    assert.deepEqual(
      dirty.entries.find((entry) => entry.path === 'new.txt'),
      {
        path: 'new.txt',
        area: 'untracked',
        status: 'added',
        additions: 1,
        deletions: 0,
      },
    );
    const workingCommitContext = await manager.commitMessageContext(workspaceId);
    assert.equal(workingCommitContext.source, 'working-tree');
    assert.equal(workingCommitContext.branch, 'main');
    assert.match(workingCommitContext.patch, /tracked\.txt/);
    assert.match(workingCommitContext.patch, /new\.txt/);

    await manager.change({ workspaceId, action: 'stage', paths: ['tracked.txt'] });
    writeFileSync(join(root, 'tracked.txt'), 'changed again\n');
    const explicitStagedContext = await manager.commitMessageContext(workspaceId, 'staged');
    const explicitWorkingContext = await manager.commitMessageContext(workspaceId, 'working-tree');
    assert.doesNotMatch(explicitStagedContext.patch, /changed again/);
    assert.match(explicitWorkingContext.patch, /changed again/);

    await manager.change({
      workspaceId,
      action: 'stage',
      paths: ['tracked.txt', 'new.txt'],
    });
    const staged = await manager.status(workspaceId);
    assert.equal(staged.entries.filter((entry) => entry.area === 'staged').length, 2);
    const stagedCommitContext = await manager.commitMessageContext(workspaceId);
    assert.equal(stagedCommitContext.source, 'staged');
    assert.equal(stagedCommitContext.branch, 'main');
    await manager.commit({
      workspaceId,
      message: 'Add changes',
      all: false,
      amend: false,
      signoff: false,
    });
    assert.equal((await manager.status(workspaceId)).entries.length, 0);

    await manager.branch({
      workspaceId,
      action: 'create',
      branch: 'feature/source-control',
      startPoint: 'main',
    });
    writeFileSync(join(root, 'tracked.txt'), 'feature\n');
    git(root, 'config', 'user.name', 'Another Author');
    git(root, 'config', 'user.email', 'another@example.invalid');
    await manager.commit({
      workspaceId,
      message: 'Feature commit\n\nDetailed body',
      all: true,
      amend: false,
      signoff: false,
    });
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');

    const comparison = await manager.compare(workspaceId, 'main');
    assert.ok(comparison);
    assert.equal(comparison.ahead, 1);
    assert.equal(comparison.targetHead, git(root, 'rev-parse', 'main'));
    assert.deepEqual(comparison.entries[0], {
      path: 'tracked.txt',
      area: 'committed',
      status: 'modified',
      additions: 1,
      deletions: 1,
    });
    writeFileSync(join(root, 'tracked.txt'), 'feature\nworking\n');
    writeFileSync(join(root, 'draft.txt'), 'draft\nsecond');
    writeFileSync(join(root, 'binary.dat'), Buffer.from([0, 1, 2]));
    writeFileSync(join(root, 'oversized.txt'), Buffer.alloc(2 * 1024 * 1024 + 1, 97));
    const workingTreeComparison = await manager.compare(workspaceId, 'main');
    assert.ok(workingTreeComparison);
    assert.deepEqual(workingTreeComparison.lineStats, {
      additions: 4,
      deletions: 1,
    });
    const selfComparison = await manager.compare(workspaceId, 'feature/source-control');
    assert.ok(selfComparison);
    assert.equal(selfComparison.ahead, 0);
    assert.equal(selfComparison.behind, 0);
    assert.deepEqual(selfComparison.lineStats, { additions: 3, deletions: 0 });
    assert.equal(await manager.compare(workspaceId, 'missing-comparison-target'), null);
    git(root, 'update-ref', 'refs/remotes/origin/feature/source-control', 'HEAD');
    git(
      root,
      'symbolic-ref',
      'refs/remotes/origin/HEAD',
      'refs/remotes/origin/feature/source-control',
    );
    const snapshotHead = git(root, 'rev-parse', 'HEAD');
    const automaticContext = await manager.historyContext(workspaceId, {
      mode: 'auto',
    });
    assert.equal(automaticContext.scope.current?.revision, snapshotHead);
    assert.ok(automaticContext.refs.every((ref) => !ref.fullName.endsWith('/HEAD')));
    const customContext = await manager.historyContext(workspaceId, {
      mode: 'custom',
      refs: ['refs/heads/main'],
    });
    assert.deepEqual(
      customContext.scope.heads.map((ref) => ref.fullName),
      ['refs/heads/main'],
    );
    const allContext = await manager.historyContext(workspaceId, {
      mode: 'all',
    });
    assert.ok(allContext.scope.refsDigest);
    const currentScope = automaticContext.scope;
    const history = await manager.history(workspaceId, currentScope, {
      query: '',
      authorEmails: [],
    });
    assert.equal(history.items[0]?.subject, 'Feature commit');
    assert.equal(history.items[0]?.message, 'Feature commit\n\nDetailed body');
    assert.ok(history.items.length >= 3);
    assert.equal(history.items[0]?.authorEmail, 'another@example.invalid');
    assert.ok(history.items[0]?.refs.some((ref) => ref.kind === 'local' && ref.isHead));
    assert.ok(
      history.items[0]?.refs.some(
        (ref) => ref.fullName === 'refs/remotes/origin/feature/source-control',
      ),
    );
    assert.ok(
      history.items.every((item) => item.refs.every((ref) => !ref.fullName.includes('/HEAD'))),
    );
    const messageHistory = await manager.history(workspaceId, currentScope, {
      query: 'feature',
      authorEmails: [],
    });
    assert.deepEqual(
      messageHistory.items.map((item) => item.subject),
      ['Feature commit'],
    );
    const authorHistory = await manager.history(workspaceId, currentScope, {
      query: '',
      authorEmails: ['another@example.invalid'],
    });
    assert.deepEqual(
      authorHistory.items.map((item) => item.subject),
      ['Feature commit'],
    );
    const hashHistory = await manager.history(workspaceId, currentScope, {
      query: snapshotHead.slice(0, 8),
      authorEmails: [],
    });
    assert.equal(hashHistory.items[0]?.id, snapshotHead);
    const datedHistory = await manager.history(workspaceId, currentScope, {
      query: '',
      authorEmails: [],
      after: new Date(0).toISOString(),
      before: new Date('2030-01-01').toISOString(),
    });
    assert.equal(datedHistory.items.length, history.items.length);
    const historyAuthors = await manager.historyAuthors(workspaceId, currentScope);
    assert.deepEqual(historyAuthors.authors.map((author) => author.email).sort(), [
      'another@example.invalid',
      'hearth@example.invalid',
    ]);
    const historyCount = await manager.historyCount(workspaceId, currentScope);
    assert.deepEqual(historyCount, { snapshotScope: currentScope, count: 3 });
    await manager.createTag({
      workspaceId,
      name: 'lightweight-test',
      commit: snapshotHead,
    });
    assert.equal(git(root, 'rev-parse', 'lightweight-test'), snapshotHead);
    await manager.createTag({
      workspaceId,
      name: 'annotated-test',
      commit: snapshotHead,
      message: 'Annotated test tag',
    });
    assert.equal(git(root, 'rev-parse', 'annotated-test^{}'), snapshotHead);
    assert.equal(
      git(root, 'for-each-ref', '--format=%(contents)', 'refs/tags/annotated-test'),
      'Annotated test tag',
    );
    await assert.rejects(
      manager.createTag({
        workspaceId,
        name: 'lightweight-test',
        commit: snapshotHead,
      }),
      /already exists/i,
    );
    await assert.rejects(
      manager.createTag({
        workspaceId,
        name: 'invalid tag',
        commit: snapshotHead,
      }),
      /tag name is invalid/i,
    );

    git(root, 'stash', 'push', '--include-untracked', '-m', 'history-scope-test');
    git(root, 'switch', '-c', 'comparison-target', 'main');
    writeFileSync(join(root, 'target.txt'), 'target\n');
    git(root, 'add', 'target.txt');
    git(root, 'commit', '-m', 'Target-only commit');
    const targetHead = git(root, 'rev-parse', 'HEAD');
    git(root, 'switch', 'feature/source-control');
    git(root, 'stash', 'pop');
    const comparisonContext = await manager.historyContext(workspaceId, {
      mode: 'comparison',
      target: 'comparison-target',
    });
    assert.equal(comparisonContext.scope.comparison?.revision, targetHead);
    assert.equal(comparisonContext.divergence?.ref.fullName, 'refs/heads/comparison-target');
    const combinedScope = comparisonContext.scope;
    const combinedHistory = await manager.history(workspaceId, combinedScope, {
      query: '',
      authorEmails: [],
    });
    assert.deepEqual(combinedHistory.snapshotScope, combinedScope);
    assert.ok(combinedHistory.items.some((item) => item.subject === 'Target-only commit'));
    assert.equal(
      new Set(combinedHistory.items.map((item) => item.id)).size,
      combinedHistory.items.length,
    );
    assert.equal((await manager.historyCount(workspaceId, combinedScope)).count, 4);
    const combinedAuthors = await manager.historyAuthors(workspaceId, combinedScope);
    assert.equal(
      combinedAuthors.authors.find((author) => author.email === 'hearth@example.invalid')
        ?.commitCount,
      3,
    );
    const targetHashHistory = await manager.history(workspaceId, combinedScope, {
      query: targetHead.slice(0, 8),
      authorEmails: [],
    });
    assert.equal(targetHashHistory.items[0]?.id, targetHead);

    for (let index = 0; index < 51; index += 1) {
      git(root, 'commit', '--allow-empty', '-m', `Pagination commit ${index}`);
    }
    const pagedScope = (
      await manager.historyContext(workspaceId, {
        mode: 'comparison',
        target: 'comparison-target',
      })
    ).scope;
    const firstPage = await manager.history(workspaceId, pagedScope, {
      query: '',
      authorEmails: [],
    });
    assert.ok(firstPage.nextCursor);
    const secondPage = await manager.history(
      workspaceId,
      pagedScope,
      { query: '', authorEmails: [] },
      firstPage.nextCursor ?? undefined,
    );
    assert.equal(
      firstPage.items.some((item) => secondPage.items.some((next) => next.id === item.id)),
      false,
    );
    await assert.rejects(
      manager.history(
        workspaceId,
        (await manager.historyContext(workspaceId, { mode: 'auto' })).scope,
        { query: '', authorEmails: [] },
        firstPage.nextCursor ?? undefined,
      ),
      /history cursor does not match/i,
    );
    const branches = await manager.branches(workspaceId);
    assert.equal(branches.find((branch) => branch.current)?.name, 'feature/source-control');
    const diff = await manager.diff(workspaceId, {
      kind: 'committed',
      target: 'main',
      path: 'tracked.txt',
    });
    assert.equal(diff.state, 'text');
    assert.match(diff.modified ?? '', /feature/);
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('GitManager reads staged commit context and observes cancellation before collection', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-commit-context-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-commit-context');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-commit-context');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    writeFileSync(join(root, 'large.txt'), `${'before\n'.repeat(8_000)}`);
    git(root, 'add', 'large.txt');
    git(root, 'commit', '-m', 'Initial commit');

    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Commit context',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head: git(root, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const manager = new GitManager(storage);
    const controller = new AbortController();
    controller.abort();

    await assert.rejects(
      manager.commitMessageContext(workspaceId, 'auto', controller.signal),
      (error) => error === controller.signal.reason,
    );

    writeFileSync(join(root, 'large.txt'), `${'after\n'.repeat(8_000)}`);
    git(root, 'add', 'large.txt');
    const context = await manager.commitMessageContext(workspaceId);

    assert.equal(context.branch, 'main');
    assert.match(context.patch, /large\.txt/);
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('GitManager revalidates untracked removals at the Runtime boundary', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-delete-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-delete');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-delete');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    writeFileSync(join(root, 'tracked.txt'), 'tracked\n');
    git(root, 'add', 'tracked.txt');
    git(root, 'commit', '-m', 'Initial commit');
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Delete safety',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head: git(root, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const manager = new GitManager(storage);

    writeFileSync(join(root, 'remove.txt'), 'remove\n');
    await manager.change({
      workspaceId,
      action: 'discard',
      area: 'untracked',
      paths: ['remove.txt'],
    });
    assert.equal(existsSync(join(root, 'remove.txt')), false);

    writeFileSync(join(root, 'staged.txt'), 'keep\n');
    git(root, 'add', 'staged.txt');
    await assert.rejects(
      manager.change({
        workspaceId,
        action: 'discard',
        area: 'untracked',
        paths: ['staged.txt'],
      }),
      /no longer untracked/i,
    );
    assert.equal(existsSync(join(root, 'staged.txt')), true);

    writeFileSync(join(root, 'also-remove.txt'), 'remove\n');
    await assert.rejects(
      manager.change({
        workspaceId,
        action: 'discard',
        area: 'untracked',
        paths: ['also-remove.txt', 'tracked.txt'],
      }),
      /no longer untracked/i,
    );
    assert.equal(existsSync(join(root, 'also-remove.txt')), true);

    if (process.platform !== 'win32') {
      const outside = mkdtempSync(join(tmpdir(), 'hearth-git-delete-outside-'));
      try {
        writeFileSync(join(outside, 'victim.txt'), 'outside\n');
        symlinkSync(outside, join(root, 'escape'), 'dir');
        await assert.rejects(
          manager.change({
            workspaceId,
            action: 'discard',
            area: 'untracked',
            paths: ['escape/victim.txt'],
          }),
          /no longer untracked|escapes the Workspace/i,
        );
        assert.equal(existsSync(join(outside, 'victim.txt')), true);
      } finally {
        rmSync(outside, { recursive: true, force: true });
      }
    }
    await manager.close();
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('GitManager preserves rename identity across status, comparison, and commit diffs', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-rename-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-rename');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-rename');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    const originalContent =
      Array.from({ length: 20 }, (_, index) => `line ${index + 1}`).join('\n') + '\n';
    const renamedContent = originalContent.replace('line 10\n', 'line 10 changed\n');
    writeFileSync(join(root, 'old.txt'), originalContent);
    git(root, 'add', 'old.txt');
    git(root, 'commit', '-m', 'Initial commit');
    git(root, 'branch', 'before-rename');
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Rename diff',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head: git(root, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const manager = new GitManager(storage);
    git(root, 'mv', 'old.txt', 'new.txt');
    writeFileSync(join(root, 'new.txt'), renamedContent);
    git(root, 'add', 'new.txt');
    const renamed = (await manager.status(workspaceId)).entries.find(
      (entry) => entry.status === 'renamed',
    );
    assert.equal(renamed?.previousPath, 'old.txt');
    const stagedDiff = await manager.diff(workspaceId, {
      kind: 'status',
      area: 'staged',
      path: 'new.txt',
      previousPath: 'old.txt',
    });
    assert.equal(stagedDiff.original, originalContent);
    assert.equal(stagedDiff.modified, renamedContent);

    git(root, 'commit', '-m', 'Rename file');
    const commit = git(root, 'rev-parse', 'HEAD');
    const files = await manager.commitFiles(workspaceId, commit);
    assert.deepEqual(files[0], {
      additions: 1,
      deletions: 1,
      path: 'new.txt',
      previousPath: 'old.txt',
      status: 'renamed',
    });
    const commitDiff = await manager.diff(workspaceId, {
      kind: 'commit',
      commit,
      path: 'new.txt',
      previousPath: 'old.txt',
    });
    assert.equal(commitDiff.original, originalContent);
    const comparisonDiff = await manager.diff(workspaceId, {
      kind: 'committed',
      target: 'before-rename',
      path: 'new.txt',
      previousPath: 'old.txt',
    });
    assert.equal(comparisonDiff.original, originalContent);
    assert.equal(comparisonDiff.modified, renamedContent);
    await manager.close();
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('GitManager contains and bounds working tree and Git blob diff reads', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-diff-bounds-'));
  const outside = mkdtempSync(join(tmpdir(), 'hearth-git-diff-outside-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-diff-bounds');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-diff-bounds');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    writeFileSync(join(root, 'base.txt'), 'base\n');
    writeFileSync(join(root, 'delete.txt'), 'deleted content\n');
    git(root, 'add', 'base.txt', 'delete.txt');
    git(root, 'commit', '-m', 'Initial commit');
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Diff bounds',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head: git(root, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const manager = new GitManager(storage);

    rmSync(join(root, 'delete.txt'));
    const deletedDiff = await manager.diff(workspaceId, {
      kind: 'status',
      area: 'unstaged',
      path: 'delete.txt',
    });
    assert.equal(deletedDiff.state, 'text');
    assert.equal(deletedDiff.original, 'deleted content\n');
    assert.equal(deletedDiff.modified, '');
    assert.equal(
      (
        await manager.diff(workspaceId, {
          kind: 'status',
          area: 'unstaged',
          path: 'missing.txt',
        })
      ).state,
      'missing',
    );
    writeFileSync(join(root, 'binary.dat'), Buffer.from([0, 1, 2]));
    assert.equal(
      (
        await manager.diff(workspaceId, {
          kind: 'status',
          area: 'untracked',
          path: 'binary.dat',
        })
      ).state,
      'binary',
    );

    if (process.platform !== 'win32') {
      const secretPath = join(outside, 'secret.txt');
      writeFileSync(secretPath, 'outside secret\n');
      symlinkSync(secretPath, join(root, 'secret-link'));
      const linkDiff = await manager.diff(workspaceId, {
        kind: 'status',
        area: 'untracked',
        path: 'secret-link',
      });
      assert.equal(linkDiff.state, 'text');
      assert.equal(linkDiff.modified, secretPath);
      assert.doesNotMatch(linkDiff.modified ?? '', /outside secret/);

      symlinkSync(outside, join(root, 'escape'), 'dir');
      await assert.rejects(
        manager.diff(workspaceId, {
          kind: 'status',
          area: 'untracked',
          path: 'escape/secret.txt',
        }),
        /escapes the Workspace/i,
      );
    }

    writeFileSync(join(root, 'large.txt'), Buffer.alloc(6_000_001, 97));
    assert.equal(
      (
        await manager.diff(workspaceId, {
          kind: 'status',
          area: 'untracked',
          path: 'large.txt',
        })
      ).state,
      'too-large',
    );
    git(root, 'add', 'large.txt');
    assert.equal(
      (
        await manager.diff(workspaceId, {
          kind: 'status',
          area: 'staged',
          path: 'large.txt',
        })
      ).state,
      'too-large',
    );
    git(root, 'commit', '-m', 'Add large file');
    const largeCommit = git(root, 'rev-parse', 'HEAD');
    assert.equal(
      (
        await manager.diff(workspaceId, {
          kind: 'commit',
          commit: largeCommit,
          path: 'large.txt',
        })
      ).state,
      'too-large',
    );
    await manager.close();
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
    rmSync(outside, { recursive: true, force: true });
  }
});

test('GitManager lists and opens merge commits against their first parent', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-merge-diff-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-merge-diff');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-merge-diff');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    writeFileSync(join(root, 'base.txt'), 'base\n');
    git(root, 'add', 'base.txt');
    git(root, 'commit', '-m', 'Initial commit');
    const rootCommit = git(root, 'rev-parse', 'HEAD');
    git(root, 'switch', '-c', 'feature');
    writeFileSync(join(root, 'feature.txt'), 'feature\n');
    git(root, 'add', 'feature.txt');
    git(root, 'commit', '-m', 'Feature commit');
    git(root, 'switch', 'main');
    writeFileSync(join(root, 'main.txt'), 'main\n');
    git(root, 'add', 'main.txt');
    git(root, 'commit', '-m', 'Main commit');
    git(root, 'merge', '--no-ff', 'feature', '-m', 'Merge feature');
    const mergeCommit = git(root, 'rev-parse', 'HEAD');
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Merge diff',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head: mergeCommit,
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const manager = new GitManager(storage);

    assert.deepEqual(await manager.commitFiles(workspaceId, mergeCommit), [
      { path: 'feature.txt', status: 'added', additions: 1, deletions: 0 },
    ]);
    const mergeDiff = await manager.diff(workspaceId, {
      kind: 'commit',
      commit: mergeCommit,
      path: 'feature.txt',
    });
    assert.equal(mergeDiff.state, 'text');
    assert.equal(mergeDiff.original, '');
    assert.equal(mergeDiff.modified, 'feature\n');

    assert.deepEqual(await manager.commitFiles(workspaceId, rootCommit), [
      { path: 'base.txt', status: 'added', additions: 1, deletions: 0 },
    ]);
    const rootDiff = await manager.diff(workspaceId, {
      kind: 'commit',
      commit: rootCommit,
      path: 'base.txt',
    });
    assert.equal(rootDiff.state, 'text');
    assert.equal(rootDiff.original, '');
    assert.equal(rootDiff.modified, 'base\n');
    await manager.close();
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('GitManager represents unrelated histories and publishes external metadata changes', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-unrelated-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-unrelated');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-unrelated');
  const changeWaiters: Array<(event: GitChangedEvent) => void> = [];
  const waitForChange = () =>
    new Promise<GitChangedEvent>((resolve) => changeWaiters.push(resolve));
  const events = {
    /** Resolves the oldest pending observer with the validated Git change event. */
    publish(event: GitChangedEvent) {
      changeWaiters.shift()?.(event);
      return undefined as never;
    },
  };
  let manager: GitManager | undefined;
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    writeFileSync(join(root, 'main.txt'), 'main\n');
    git(root, 'add', 'main.txt');
    git(root, 'commit', '-m', 'Main commit');
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Unrelated history',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head: git(root, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    manager = new GitManager(storage, events);
    await manager.watch(workspaceId);

    const externalChange = waitForChange();
    git(root, 'switch', '--orphan', 'orphan');
    writeFileSync(join(root, 'orphan.txt'), 'orphan\n');
    git(root, 'add', 'orphan.txt');
    git(root, 'commit', '-m', 'Orphan commit');
    const comparison = await manager.compare(workspaceId, 'main');
    assert.ok(comparison);
    assert.equal(comparison.mergeBase, null);
    assert.equal(comparison.ahead, 1);
    assert.equal(comparison.behind, 1);
    assert.deepEqual(comparison.entries.map((entry) => `${entry.status}:${entry.path}`).sort(), [
      'added:orphan.txt',
      'deleted:main.txt',
    ]);

    const changed = await Promise.race([
      externalChange,
      new Promise<never>((_resolve, reject) =>
        setTimeout(() => reject(new Error('Timed out waiting for git.changed.')), 5_000),
      ),
    ]);
    assert.equal(changed.type, 'git.changed');
    assert.equal(changed.origin, 'watch');

    const mutationChange = waitForChange();
    writeFileSync(join(root, 'mutation.txt'), 'mutation\n');
    await manager.change({
      workspaceId,
      action: 'stage',
      paths: ['mutation.txt'],
    });
    const mutationChanged = await Promise.race([
      mutationChange,
      new Promise<never>((_resolve, reject) =>
        setTimeout(() => reject(new Error('Timed out waiting for mutation git.changed.')), 5_000),
      ),
    ]);
    assert.equal(mutationChanged.origin, 'mutation');
  } finally {
    await manager?.close();
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('GitManager defers branch divergence and pins visible details to revisions', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-branch-details-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-branch-details');
  const workspaceId = WorkspaceIdSchema.parse('workspace-branch-details');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    git(root, 'commit', '--allow-empty', '-m', 'Base');
    const base = git(root, 'rev-parse', 'HEAD');
    git(root, 'remote', 'add', 'origin', 'https://example.invalid/repository.git');
    git(root, 'update-ref', 'refs/remotes/origin/main', base);
    git(root, 'symbolic-ref', 'refs/remotes/origin/HEAD', 'refs/remotes/origin/main');
    git(root, 'branch', '--set-upstream-to=origin/main', 'main');
    git(root, 'commit', '--allow-empty', '-m', 'Ahead');
    const head = git(root, 'rev-parse', 'HEAD');
    for (let index = 0; index < 12; index++) {
      git(root, 'branch', `feature-${index}`);
      git(root, 'branch', '--set-upstream-to=origin/main', `feature-${index}`);
    }
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Branch details',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head,
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const manager = new GitManager(storage);
    const lightweight = await manager.branches(workspaceId, false);
    const full = await manager.branches(workspaceId);
    assert.equal(lightweight.length, 14);
    assert.ok(lightweight.every((branch) => !branch.fullName.endsWith('/HEAD')));
    assert.deepEqual(
      lightweight.map(({ ahead, behind, ...rest }) => rest),
      full.map(({ ahead, behind, ...rest }) => rest),
    );
    assert.equal(lightweight.find((branch) => branch.current)?.ahead, null);
    assert.equal(full.find((branch) => branch.current)?.ahead, 1);
    assert.equal((await manager.status(workspaceId)).ahead, 1);
    const refs = lightweight.filter((branch) => branch.upstream).map((branch) => branch.fullName);
    const results = await Promise.all([
      manager.branchDivergence({ workspaceId, refs: refs.slice(0, 6) }),
      manager.branchDivergence({ workspaceId, refs: refs.slice(6) }),
    ]);
    assert.ok(
      results
        .flat()
        .every(
          (detail) =>
            detail.target === head &&
            detail.upstreamTarget === base &&
            detail.ahead === 1 &&
            detail.behind === 0 &&
            !detail.unavailable,
        ),
    );
    git(root, 'update-ref', '-d', 'refs/remotes/origin/main');
    const gone = await manager.branchDivergence({
      workspaceId,
      refs: ['refs/heads/main', 'refs/heads/deleted'],
    });
    assert.ok(
      gone.every((detail) => detail.unavailable && detail.ahead === null && detail.behind === null),
    );
    assert.equal(gone[0]?.target, head);
    assert.equal(gone[1]?.target, null);
    await assert.rejects(
      manager.branchDivergence({
        workspaceId,
        refs: Array.from({ length: 65 }, () => 'refs/heads/main'),
      }),
    );
    await assert.rejects(manager.branchDivergence({ workspaceId, refs: ['--all'] }));
    await manager.close();
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('GitManager background reads preserve the index and staging respects external locks', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-index-lock-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-index-lock');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-index-lock');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    const tracked = join(root, 'tracked.txt');
    writeFileSync(tracked, 'base\n');
    git(root, 'add', 'tracked.txt');
    git(root, 'commit', '-m', 'Initial commit');
    writeFileSync(join(root, 'staged.txt'), 'staged\n');
    git(root, 'add', 'staged.txt');
    writeFileSync(join(root, 'discard.txt'), 'untracked\n');
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Index lock',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head: git(root, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const manager = new GitManager(storage);
    const indexPath = join(root, '.git', 'index');
    const indexBefore = readFileSync(indexPath);
    // Unchanged contents with a new timestamp force status to refresh its stat cache.
    const changedTime = new Date(statSync(tracked).mtimeMs + 10_000);
    utimesSync(tracked, changedTime, changedTime);
    const decorations = await manager.decorations(workspaceId);
    assert.ok(
      decorations.entries.some((entry) => entry.path === 'staged.txt' && entry.area === 'staged'),
    );
    assert.deepEqual(
      readFileSync(indexPath),
      indexBefore,
      'Decorations must not refresh the index.',
    );
    await manager.status(workspaceId);
    assert.deepEqual(readFileSync(indexPath), indexBefore, 'Status must not refresh the index.');
    const context = await manager.commitMessageContext(workspaceId, 'staged');
    assert.equal(context.source, 'staged');
    assert.deepEqual(
      readFileSync(indexPath),
      indexBefore,
      'Commit context must not refresh the index.',
    );
    await manager.change({
      workspaceId,
      action: 'discard',
      area: 'untracked',
      paths: ['discard.txt'],
    });
    assert.equal(existsSync(join(root, 'discard.txt')), false);
    assert.deepEqual(
      readFileSync(indexPath),
      indexBefore,
      'Untracked validation must not refresh the index.',
    );

    const lockPath = join(root, '.git', 'index.lock');
    writeFileSync(lockPath, 'external owner');
    writeFileSync(tracked, 'changed\n');
    const whileLocked = await manager.status(workspaceId);
    assert.ok(
      whileLocked.entries.some(
        (entry) => entry.path === 'tracked.txt' && entry.area === 'unstaged',
      ),
    );
    await assert.rejects(
      manager.change({ workspaceId, action: 'stage', paths: ['tracked.txt'] }),
      (error: unknown) => {
        assert.ok(error instanceof Error);
        assert.equal((error as Error & { code: string }).code, 'GIT_OPERATION_FAILED');
        assert.match(error.message, /index\.lock/);
        assert.ok(error.message.includes('[workspace]'));
        assert.ok(!error.message.includes(root));
        return true;
      },
    );
    assert.equal(
      readFileSync(lockPath, 'utf8'),
      'external owner',
      'An external lock must remain intact.',
    );
    unlinkSync(lockPath);
    const staged = await manager.change({ workspaceId, action: 'stage', paths: ['tracked.txt'] });
    assert.ok(
      staged.status.entries.some(
        (entry) => entry.path === 'tracked.txt' && entry.area === 'staged',
      ),
    );
    assert.equal(existsSync(lockPath), false);
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('GitManager pulls without a prior Fetch and preserves fast-forward safety', async () => {
  const fixture = mkdtempSync(join(tmpdir(), 'hearth-git-direct-pull-'));
  const root = join(fixture, 'local');
  const remote = join(fixture, 'remote.git');
  const peer = join(fixture, 'peer');
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-direct-pull');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-direct-pull');
  const manager = new GitManager(storage);
  try {
    git(fixture, 'init', '--bare', '-b', 'main', remote);
    git(fixture, 'clone', remote, root);
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    writeFileSync(join(root, 'tracked.txt'), 'base\n');
    git(root, 'add', 'tracked.txt');
    git(root, 'commit', '-m', 'Initial commit');
    git(root, 'branch', '-M', 'main');
    git(root, 'push', '-u', 'origin', 'main');
    const initialHead = git(root, 'rev-parse', 'HEAD');

    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Direct Pull',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head: initialHead,
        isMainWorktree: true,
        availability: 'available',
      },
    ]);

    // Publishing uses the only configured remote, and requires a choice when ambiguous.
    git(root, 'remote', 'rename', 'origin', 'team');
    git(root, 'switch', '-c', 'publish-topic');
    await manager.remote({ workspaceId, action: 'publish' });
    assert.equal(git(root, 'rev-parse', '--abbrev-ref', '@{upstream}'), 'team/publish-topic');
    git(root, 'remote', 'add', 'secondary', remote);
    await assert.rejects(
      manager.remote({ workspaceId, action: 'publish' }),
      /Select an available remote/,
    );
    await manager.remote({ workspaceId, action: 'publish', remote: 'secondary' });
    assert.equal(git(root, 'rev-parse', '--abbrev-ref', '@{upstream}'), 'secondary/publish-topic');
    git(root, 'switch', 'main');
    git(root, 'remote', 'remove', 'secondary');
    git(root, 'remote', 'rename', 'team', 'origin');

    git(fixture, 'clone', '--branch', 'main', remote, peer);
    git(peer, 'config', 'user.name', 'Hearth Test');
    git(peer, 'config', 'user.email', 'hearth@example.invalid');
    writeFileSync(join(peer, 'tracked.txt'), 'remote update\n');
    git(peer, 'commit', '-am', 'Remote update');
    git(peer, 'push');
    const remoteHead = git(peer, 'rev-parse', 'HEAD');

    const before = await manager.status(workspaceId);
    assert.equal(before.upstream, 'origin/main');
    assert.equal(before.behind, 0);
    assert.equal(git(root, 'rev-parse', 'origin/main'), initialHead);

    const result = await manager.remote({ workspaceId, action: 'pull' });
    assert.equal(result.remoteSummary?.pulled, 1);
    assert.equal(result.status.head, remoteHead);
    assert.equal(result.status.behind, 0);
    assert.equal(git(root, 'rev-parse', 'origin/main'), remoteHead);
    assert.equal(readFileSync(join(root, 'tracked.txt'), 'utf8'), 'remote update\n');

    writeFileSync(join(peer, 'tracked.txt'), 'fast-forward update\n');
    git(peer, 'commit', '-am', 'Fast-forward update');
    git(peer, 'push');
    const fastForwardHead = git(peer, 'rev-parse', 'HEAD');
    assert.equal((await manager.status(workspaceId)).behind, 0);
    const fastForward = await manager.remote({ workspaceId, action: 'fast-forward' });
    assert.equal(fastForward.status.head, fastForwardHead);
    assert.equal(readFileSync(join(root, 'tracked.txt'), 'utf8'), 'fast-forward update\n');
    const unchanged = await manager.remote({ workspaceId, action: 'fast-forward' });
    assert.equal(unchanged.status.head, fastForwardHead);
    assert.equal(unchanged.remoteSummary?.pulled, 0);
    assert.equal(unchanged.remoteSummary?.changed, false);

    // Diverge with non-conflicting edits so an accidental merge fallback would succeed.
    writeFileSync(join(root, 'local.txt'), 'local commit\n');
    git(root, 'add', 'local.txt');
    git(root, 'commit', '-m', 'Local commit');
    const localHead = git(root, 'rev-parse', 'HEAD');
    writeFileSync(join(peer, 'tracked.txt'), 'diverged remote update\n');
    git(peer, 'commit', '-am', 'Diverged remote update');
    git(peer, 'push');
    assert.equal((await manager.status(workspaceId)).behind, 0);
    await assert.rejects(manager.remote({ workspaceId, action: 'fast-forward' }));
    assert.equal(git(root, 'rev-parse', 'origin/main'), git(peer, 'rev-parse', 'HEAD'));
    assert.equal(git(root, 'rev-parse', 'HEAD'), localHead);
    assert.equal(readFileSync(join(root, 'tracked.txt'), 'utf8'), 'fast-forward update\n');
    assert.equal(readFileSync(join(root, 'local.txt'), 'utf8'), 'local commit\n');
    assert.equal(git(root, 'status', '--porcelain'), '');
    const merged = await manager.remote({ workspaceId, action: 'pull' });
    assert.equal(merged.remoteSummary?.pulled, 1, 'Do not count the local commit or merge commit');
    const synced = await manager.remote({ workspaceId, action: 'sync' });
    assert.equal(synced.remoteSummary?.pulled, 0);
    assert.equal(synced.remoteSummary?.pushed, 2);
    const syncedAgain = await manager.remote({ workspaceId, action: 'sync' });
    assert.equal(syncedAgain.remoteSummary?.pulled, 0);
    assert.equal(syncedAgain.remoteSummary?.pushed, 0);

    git(peer, 'fetch');
    git(peer, 'reset', '--hard', 'origin/main');
    writeFileSync(join(root, 'local.txt'), 'local rebase commit\n');
    git(root, 'commit', '-am', 'Local before rebase');
    writeFileSync(join(peer, 'tracked.txt'), 'remote before rebase\n');
    git(peer, 'commit', '-am', 'Remote before rebase');
    git(peer, 'push');
    git(root, 'config', 'pull.rebase', 'true');
    const rebased = await manager.remote({ workspaceId, action: 'pull' });
    assert.equal(
      rebased.remoteSummary?.pulled,
      1,
      'Rewritten local commits are not incoming commits',
    );
    writeFileSync(join(remote, 'hooks', 'pre-receive'), '#!/bin/sh\nexit 1\n', { mode: 0o755 });
    await assert.rejects(manager.remote({ workspaceId, action: 'sync' }), (error: any) => {
      assert.equal(error.code, 'GIT_SYNC_PUSH_FAILED');
      assert.equal(error.details.remoteSummary.pulled, 0);
      assert.equal(error.details.remoteSummary.failedPhase, 'push');
      return true;
    });
    unlinkSync(join(remote, 'hooks', 'pre-receive'));
    await manager.remote({ workspaceId, action: 'sync' });
    git(peer, 'fetch');
    git(peer, 'reset', '--hard', 'origin/main');
    writeFileSync(join(peer, 'tracked.txt'), 'new fetch commit\n');
    git(peer, 'commit', '-am', 'Fetch stats');
    git(peer, 'push');
    git(peer, 'push', 'origin', 'HEAD:refs/heads/shared');
    git(peer, 'tag', 'stats-tag');
    git(peer, 'push', '--tags');
    const fetched = await manager.remote({ workspaceId, action: 'fetch' });
    assert.equal(fetched.remoteSummary?.newCommits, 1, 'Shared commit is counted once across refs');
    assert.equal(fetched.remoteSummary?.updatedBranches, 1);
    assert.equal(fetched.remoteSummary?.addedBranches, 1);
    assert.equal(fetched.remoteSummary?.changedTags, 1);
    const fetchedAgain = await manager.remote({ workspaceId, action: 'fetch' });
    assert.equal(fetchedAgain.remoteSummary?.newCommits, 0);
    assert.equal(fetchedAgain.remoteSummary?.updatedBranches, 0);
    git(peer, 'push', 'origin', ':refs/heads/shared');
    const pruned = await manager.remote({ workspaceId, action: 'fetch' });
    assert.equal(pruned.remoteSummary?.removedBranches, 1);
    git(root, 'remote', 'add', 'missing', join(fixture, 'missing.git'));
    const partial = await manager.remote({ workspaceId, action: 'fetch-all' });
    assert.equal(partial.remoteSummary?.remotes?.filter((remote) => remote.error).length, 1);
    git(root, 'remote', 'remove', 'missing');
    await manager.remote({ workspaceId, action: 'pull' });
    writeFileSync(join(root, 'tracked.txt'), 'local conflicting edit\n');
    git(root, 'commit', '-am', 'Local conflict');
    writeFileSync(join(peer, 'tracked.txt'), 'remote conflicting edit\n');
    git(peer, 'commit', '-am', 'Remote conflict');
    git(peer, 'push');
    await assert.rejects(manager.remote({ workspaceId, action: 'sync' }), (error: any) => {
      assert.equal(error.details.remoteSummary.failedPhase, 'pull');
      assert.equal(error.details.remoteSummary.conflicts, 1);
      return true;
    });
    git(root, 'rebase', '--abort');
    git(peer, 'push', '--force', 'origin', 'HEAD^:refs/heads/main');
    const forced = await manager.remote({ workspaceId, action: 'fetch' });
    assert.equal(forced.remoteSummary?.forcedBranches, 1);
    assert.equal(forced.remoteSummary?.newCommits, 0);
    const shallow = join(fixture, 'shallow');
    git(fixture, 'clone', '--depth=1', `file://${remote}`, shallow);
    const { GitRemoteStatistics } = await import('./git-remote-summary.ts');
    const statistics = new GitRemoteStatistics(async (args) => git(shallow, ...args));
    const shallowBefore = await statistics.snapshot();
    assert.equal((await statistics.fetch(shallowBefore, ['origin'])).newCommits, undefined);
    const unavailable = new GitRemoteStatistics(async () => {
      throw new Error('statistics timeout');
    });
    assert.equal(await unavailable.snapshot(), undefined);
    assert.deepEqual(await unavailable.fetch(undefined, ['origin']), {});
    const realStatus = manager.status.bind(manager);
    manager.status = async () => {
      throw new Error('Status refresh failed');
    };
    await assert.rejects(manager.remote({ workspaceId, action: 'fetch' }), (error: any) => {
      assert.equal(error.code, 'GIT_REMOTE_REFRESH_FAILED');
      assert.equal(error.details.remoteSummary.completed, true);
      return true;
    });
    manager.status = realStatus;
    git(root, 'remote', 'remove', 'origin');
    assert.deepEqual(
      (await manager.remote({ workspaceId, action: 'fetch-all' })).remoteSummary?.remotes,
      [],
    );
    // Git selects the sole remote even without branch tracking or an origin remote.
    git(root, 'remote', 'add', 'upstream', remote);
    const soleRemote = await manager.remote({ workspaceId, action: 'fetch' });
    assert.deepEqual(soleRemote.remoteSummary?.remotes, [{ remote: 'upstream' }]);
    assert.equal(soleRemote.remoteSummary?.addedBranches, 2);
    assert.equal(git(root, 'rev-parse', 'upstream/main'), git(remote, 'rev-parse', 'main'));
  } finally {
    await manager.close();
    storage.close();
    rmSync(fixture, { recursive: true, force: true });
  }
});

test('GitManager preserves the start and rejection summary of long remote errors', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-long-error-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-git-long-error');
  const workspaceId = WorkspaceIdSchema.parse('workspace-git-long-error');
  try {
    git(root, 'init', '-b', 'main');
    git(root, 'config', 'user.name', 'Hearth Test');
    git(root, 'config', 'user.email', 'hearth@example.invalid');
    writeFileSync(join(root, 'tracked.txt'), 'base\n');
    git(root, 'add', 'tracked.txt');
    git(root, 'commit', '-m', 'Initial commit');
    const remote = join(root, 'remote.git');
    git(root, 'init', '--bare', remote);
    git(root, 'remote', 'add', 'origin', remote);
    writeFileSync(
      join(remote, 'hooks', 'pre-receive'),
      [
        '#!/bin/sh',
        'echo "POLICY_SCAN_STARTED"',
        ...Array.from(
          { length: 35 },
          (_, index) =>
            `echo "Checking repository policy ${index}: informational details before rejection"`,
        ),
        'echo "POLICY_DENIED: this branch requires review"',
        'exit 1',
        '',
      ].join('\n'),
      { mode: 0o755 },
    );
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Long Git error',
      rootPath: root,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: root,
        branch: 'main',
        head: git(root, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const manager = new GitManager(storage);
    await assert.rejects(
      manager.remote({ workspaceId, action: 'publish', remote: 'origin', branch: 'main' }),
      (error: unknown) => {
        assert.ok(error instanceof Error);
        assert.equal((error as Error & { code: string }).code, 'GIT_OPERATION_FAILED');
        assert.ok(error.message.length <= 1_000);
        assert.match(error.message, /POLICY_SCAN_STARTED/);
        assert.match(error.message, /POLICY_DENIED: this branch requires review/);
        assert.match(error.message, /remote rejected/);
        assert.match(error.message, /failed to push some refs/);
        assert.ok(error.message.includes('[workspace]'));
        assert.ok(!error.message.includes(root));
        return true;
      },
    );
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('GitManager manages remotes, tracking, and explicit push targets without retargeting implicitly', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-git-remotes-'));
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-remotes');
  const workspaceId = WorkspaceIdSchema.parse('workspace-remotes');
  const otherId = WorkspaceIdSchema.parse('workspace-linked');
  const events: GitChangedEvent[] = [];
  const manager = new GitManager(storage, {
    publish: (event) => {
      if (event.type === 'git.changed') events.push(event);
      return undefined as never;
    },
  });
  try {
    const repo = join(root, 'repo');
    const origin = join(root, 'origin.git');
    const backup = join(root, 'backup.git');
    const linked = join(root, 'linked');
    mkdirSync(repo);
    git(root, 'init', '--bare', origin);
    git(root, 'init', '--bare', backup);
    git(repo, 'init', '-b', 'main');
    git(repo, 'config', 'user.name', 'Test');
    git(repo, 'config', 'user.email', 'test@example.invalid');
    writeFileSync(join(repo, 'file'), 'base');
    git(repo, 'add', '.');
    git(repo, 'commit', '-m', 'base');
    const now = new Date().toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Remotes',
      rootPath: repo,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: repo,
        branch: 'main',
        head: git(repo, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    await manager.remote({ workspaceId, action: 'add', remote: 'team', url: origin, fetch: true });
    await manager.remote({
      workspaceId,
      action: 'push-to',
      remote: 'team',
      branch: 'main',
      setUpstream: true,
    });
    assert.equal((await manager.status(workspaceId)).upstream, 'team/main');
    const reviewedHead = git(repo, 'rev-parse', 'HEAD');
    const changedHead = git(
      repo,
      'commit-tree',
      'HEAD^{tree}',
      '-p',
      'HEAD',
      '-m',
      'new local commit',
    );
    git(repo, 'update-ref', 'refs/heads/main', changedHead);
    await assert.rejects(
      manager.remote({
        workspaceId,
        action: 'push-to',
        remote: 'team',
        branch: 'reviewed',
        setUpstream: true,
        expectedSource: { branch: 'main', head: reviewedHead },
      }),
      /source branch or commit changed/,
    );
    assert.equal(git(origin, 'rev-parse', 'refs/heads/main'), reviewedHead);
    await assert.rejects(
      manager.remote({
        workspaceId,
        action: 'push-to',
        remote: 'team',
        branch: 'reviewed',
        setUpstream: true,
        expectedSource: { branch: 'other', head: changedHead },
      }),
      /source branch or commit changed/,
    );
    await manager.remote({
      workspaceId,
      action: 'push-to',
      remote: 'team',
      branch: 'reviewed',
      setUpstream: true,
      expectedSource: { branch: 'main', head: changedHead },
    });
    assert.equal(git(origin, 'rev-parse', 'refs/heads/reviewed'), changedHead);
    assert.equal((await manager.status(workspaceId)).upstream, 'team/reviewed');
    git(repo, 'branch', '--set-upstream-to=team/main', 'main');
    await manager.remote({
      workspaceId,
      action: 'add',
      remote: 'backup',
      url: backup,
      fetch: false,
    });
    await manager.remote({
      workspaceId,
      action: 'push-to',
      remote: 'backup',
      branch: 'review/different-name',
      setUpstream: false,
    });
    assert.equal(
      git(backup, 'rev-parse', 'refs/heads/review/different-name'),
      git(repo, 'rev-parse', 'HEAD'),
    );
    assert.equal((await manager.status(workspaceId)).upstream, 'team/main');
    await manager.remote({
      workspaceId,
      action: 'push-to',
      remote: 'backup',
      branch: 'review/different-name',
      setUpstream: true,
    });
    assert.equal((await manager.status(workspaceId)).upstream, 'backup/review/different-name');
    const newer = git(repo, 'commit-tree', 'HEAD^{tree}', '-p', 'HEAD', '-m', 'remote ahead');
    git(repo, 'push', 'backup', `${newer}:refs/heads/non-fast-forward`);
    await assert.rejects(
      manager.remote({
        workspaceId,
        action: 'push-to',
        remote: 'backup',
        branch: 'non-fast-forward',
        setUpstream: false,
      }),
      /rejected|fetch first|non-fast-forward/,
    );
    assert.equal(git(backup, 'rev-parse', 'refs/heads/non-fast-forward'), newer);
    assert.equal((await manager.status(workspaceId)).upstream, 'backup/review/different-name');
    git(repo, 'tag', 'main');
    const ambiguousMain = (await manager.branches(workspaceId)).find(
      (branch) => branch.fullName === 'refs/heads/main',
    )!;
    assert.equal(ambiguousMain.name, 'heads/main');
    const localMainName = ambiguousMain.fullName.slice('refs/heads/'.length);
    await manager.branch({
      workspaceId,
      action: 'set-upstream',
      branch: localMainName,
      upstream: 'refs/remotes/team/main',
    });
    assert.equal((await manager.status(workspaceId)).upstream, 'team/main');
    await manager.branch({ workspaceId, action: 'unset-upstream', branch: localMainName });
    assert.equal((await manager.status(workspaceId)).upstream, null);
    git(repo, 'tag', '-d', 'main');
    await manager.branch({
      workspaceId,
      action: 'checkout-tracking',
      branch: 'tracking',
      upstream: 'refs/remotes/team/main',
    });
    assert.equal((await manager.status(workspaceId)).upstream, 'team/main');
    await manager.branch({ workspaceId, action: 'switch', branch: 'main' });
    await manager.branch({
      workspaceId,
      action: 'checkout-tracking',
      branch: 'tracking',
      upstream: 'refs/remotes/team/main',
    });
    assert.equal((await manager.status(workspaceId)).branch, 'tracking');
    await assert.rejects(
      manager.branch({
        workspaceId,
        action: 'checkout-tracking',
        branch: 'main',
        upstream: 'refs/remotes/team/main',
      }),
      /already exists/,
    );
    git(repo, 'symbolic-ref', 'refs/remotes/team/HEAD', 'refs/remotes/team/main');
    await assert.rejects(
      manager.branch({
        workspaceId,
        action: 'checkout-tracking',
        branch: 'symbolic',
        upstream: 'refs/remotes/team/HEAD',
      }),
      /symbolic/,
    );
    await manager.remote({ workspaceId, action: 'edit', remote: 'backup', pushUrl: origin });
    assert.equal(git(repo, 'remote', 'get-url', '--push', 'backup'), origin);
    assert.equal(git(repo, 'remote', 'get-url', 'backup'), backup);
    await manager.remote({ workspaceId, action: 'edit', remote: 'backup', pushUrl: null });
    assert.equal(git(repo, 'remote', 'get-url', '--push', 'backup'), backup);
    // Omitted URLs must never overwrite a credential-bearing URL with a display placeholder.
    git(repo, 'remote', 'add', 'secret', 'https://user:password@example.invalid/repo.git');
    const displayed = (await manager.remotes(workspaceId)).find(
      (remote) => remote.name === 'secret',
    )!;
    assert.ok(!displayed.fetchUrl.includes('password'));
    await manager.remote({ workspaceId, action: 'edit', remote: 'secret' });
    assert.equal(
      git(repo, 'remote', 'get-url', 'secret'),
      'https://user:password@example.invalid/repo.git',
    );
    await manager.remote({ workspaceId, action: 'remove', remote: 'secret' });
    const partial = await manager.remote({
      workspaceId,
      action: 'add',
      remote: 'broken',
      url: join(root, 'missing.git'),
      fetch: true,
    });
    assert.ok(partial.remoteResults?.[0]?.error);
    assert.ok(git(repo, 'remote').includes('broken'));
    const fetched = await manager.remote({ workspaceId, action: 'fetch-all' });
    assert.equal(fetched.remoteResults?.filter((result) => !result.error).length, 2);
    assert.equal(fetched.remoteResults?.filter((result) => result.error).length, 1);
    await manager.remote({ workspaceId, action: 'fetch', remote: 'backup' });
    await manager.remote({
      workspaceId,
      action: 'delete-branch',
      remote: 'backup',
      branch: 'review/different-name',
    });
    assert.equal(
      git(backup, 'for-each-ref', '--format=%(refname)', 'refs/heads/review/different-name'),
      '',
    );
    assert.equal(
      git(repo, 'for-each-ref', '--format=%(refname)', 'refs/remotes/backup/review/different-name'),
      '',
    );
    await assert.rejects(
      manager.remote({ workspaceId, action: 'delete-branch', remote: 'team', branch: 'HEAD' }),
      /HEAD/,
    );
    git(origin, 'config', 'receive.denyDeletes', 'true');
    await assert.rejects(
      manager.remote({ workspaceId, action: 'delete-branch', remote: 'team', branch: 'main' }),
    );
    assert.ok(git(repo, 'show-ref', '--verify', 'refs/remotes/team/main'));
    git(repo, 'worktree', 'add', '-b', 'linked', linked);
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: repo,
        branch: 'tracking',
        head: git(repo, 'rev-parse', 'HEAD'),
        isMainWorktree: true,
        availability: 'available',
      },
      {
        id: otherId,
        projectId,
        path: linked,
        branch: 'linked',
        head: git(repo, 'rev-parse', 'HEAD'),
        isMainWorktree: false,
        availability: 'available',
      },
    ]);
    await assert.rejects(
      manager.branch({
        workspaceId: otherId,
        action: 'checkout-tracking',
        branch: 'tracking',
        upstream: 'refs/remotes/team/main',
      }),
      /already used|already checked out/,
    );
    // A blocked Fetch in one worktree must reject writes in another immediately, never queue them.
    const internals = manager as unknown as {
      git: (
        root: string,
        args: string[],
        ...rest: unknown[]
      ) => Promise<{ stdout: string; stderr: string }>;
    };
    const originalGit = internals.git.bind(manager);
    let releaseFetch!: () => void;
    let signalFetch!: () => void;
    const fetchStarted = new Promise<void>((resolve) => {
      signalFetch = resolve;
    });
    const fetchGate = new Promise<void>((resolve) => {
      releaseFetch = resolve;
    });
    let staged = false;
    internals.git = async (root, args, ...rest) => {
      if (args[0] === 'fetch') {
        signalFetch();
        await fetchGate;
      }
      if (args[0] === 'add') staged = true;
      return originalGit(root, args, ...rest);
    };
    const pendingFetch = manager.remote({ workspaceId, action: 'fetch', remote: 'backup' });
    await fetchStarted;
    try {
      await assert.rejects(
        manager.change({ workspaceId: otherId, action: 'stage-all' }),
        /Another Git operation/,
      );
      assert.equal(staged, false);
    } finally {
      releaseFetch();
      await pendingFetch;
      internals.git = originalGit;
    }
    assert.equal(staged, false);
    // Actual ref aliases, not the shared prefix, determine which selectors are migrated.
    git(repo, 'branch', 'team/topic');
    await new Promise((resolve) => setTimeout(resolve, 250));
    events.length = 0;
    const renamed = await manager.remote({
      workspaceId,
      action: 'rename',
      remote: 'team',
      newName: 'origin',
    });
    assert.ok(
      renamed.remoteChange?.refs.some(
        (ref) => ref.from === 'team/main' && ref.to === 'origin/main',
      ),
    );
    assert.ok(!renamed.remoteChange?.refs.some((ref) => ref.from === 'team/topic'));
    assert.equal(git(repo, 'rev-parse', 'refs/heads/team/topic'), git(repo, 'rev-parse', 'HEAD'));
    await new Promise((resolve) => setTimeout(resolve, 250));
    assert.equal(
      events.filter((event) => event.workspaceId === workspaceId).at(-1)?.origin,
      'mutation',
    );
    assert.equal(
      events.filter((event) => event.workspaceId === otherId).at(-1)?.origin,
      'repository',
    );
    events.length = 0;
    // Queue each burst synchronously so slow Git commands cannot move events outside the debounce window.
    const notifications = manager as unknown as {
      scheduleChanged(id: typeof workspaceId, origin: GitChangedEvent['origin']): void;
    };
    notifications.scheduleChanged(workspaceId, 'mutation');
    notifications.scheduleChanged(workspaceId, 'repository');
    notifications.scheduleChanged(workspaceId, 'watch');
    notifications.scheduleChanged(otherId, 'repository');
    notifications.scheduleChanged(otherId, 'mutation');
    notifications.scheduleChanged(otherId, 'watch');
    await new Promise((resolve) => setTimeout(resolve, 250));
    assert.equal(events.find((event) => event.workspaceId === workspaceId)?.origin, 'repository');
    assert.equal(events.find((event) => event.workspaceId === otherId)?.origin, 'repository');
    await manager.remote({ workspaceId: otherId, action: 'edit', remote: 'backup', url: backup });
    assert.equal((await manager.status(workspaceId)).upstream, 'origin/main');
    assert.ok((await manager.remotes(otherId)).some((remote) => remote.name === 'origin'));
    await manager.remote({ workspaceId, action: 'remove', remote: 'origin' });
    assert.equal(git(origin, 'rev-parse', 'refs/heads/main'), git(repo, 'rev-parse', 'HEAD'));
    git(repo, 'switch', '--detach');
    writeFileSync(join(repo, 'detached'), 'commit');
    git(repo, 'add', '.');
    git(repo, 'commit', '-m', 'detached');
    const detached = git(repo, 'rev-parse', 'HEAD');
    await assert.rejects(
      manager.remote({
        workspaceId,
        action: 'push-to',
        remote: 'backup',
        branch: 'detached',
        setUpstream: false,
      }),
      /local branch/,
    );
    await manager.branch({
      workspaceId,
      action: 'create',
      branch: 'from-detached',
      startPoint: 'HEAD',
    });
    assert.equal(git(repo, 'rev-parse', 'from-detached'), detached);
  } finally {
    await manager.close();
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
});
