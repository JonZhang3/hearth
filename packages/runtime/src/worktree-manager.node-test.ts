import { ProjectIdSchema } from '@hearth/contracts';
import { strict as assert } from 'node:assert';
import { existsSync, mkdtempSync, mkdirSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { execFileSync } from 'node:child_process';
import test from 'node:test';
import { RuntimeStorage } from './storage.ts';
import { ProjectOperationIdSchema, type ProjectCloneProgressEvent } from '@hearth/contracts';
import {
  consumeGitCloneProgress,
  createNonInteractiveGitEnvironment,
  WorktreeManager,
} from './worktree-manager.ts';
import { ProjectIconCache } from './project-icon-cache.ts';

const FIRST_OPERATION_ID = ProjectOperationIdSchema.parse('00000000-0000-4000-8000-000000000001');
const SECOND_OPERATION_ID = ProjectOperationIdSchema.parse('00000000-0000-4000-8000-000000000002');

function git(directory: string, ...args: string[]): void {
  execFileSync('git', ['-C', directory, ...args], { stdio: 'ignore' });
}

function projectIconPng(marker: number): Buffer {
  const bytes = Buffer.alloc(25);
  Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]).copy(bytes);
  bytes.writeUInt32BE(16, 16);
  bytes.writeUInt32BE(16, 20);
  bytes[24] = marker;
  return bytes;
}

test('worktree manager captures a Project icon only during first add', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-project-icon-add-'));
  const storage = new RuntimeStorage(':memory:');
  const cache = new ProjectIconCache(join(directory, 'cache'));
  const projectRoot = join(directory, 'project');
  mkdirSync(join(projectRoot, 'public'), { recursive: true });
  writeFileSync(join(projectRoot, 'public', 'favicon.png'), projectIconPng(1));
  try {
    const manager = new WorktreeManager(storage, undefined, join(directory, 'work'), cache);
    const added = await manager.addProject({ path: projectRoot, mode: 'folder' });
    assert.equal(added.status, 'added');
    if (added.status !== 'added') throw new Error('Expected the folder Project to be added.');
    const initialMetadata = added.project.project.automaticIcon;
    assert.equal(initialMetadata?.source, 'local');

    writeFileSync(join(projectRoot, 'public', 'favicon.png'), projectIconPng(2));
    const synced = await manager.syncProject(added.project.project.id);
    assert.deepEqual(synced.project.automaticIcon, initialMetadata);
    const image = await cache.read(synced.project);
    assert.equal(Buffer.from(image!.data, 'base64')[24], 1);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

async function addDetectedProject(manager: WorktreeManager, path: string) {
  const result = await manager.addProject({ path, mode: 'detect' });
  assert.equal(result.status, 'added');
  if (result.status !== 'added') throw new Error('Expected the Project to be added.');
  return result.project;
}

test('worktree manager confirms and persists a non-Git folder', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-not-git-'));
  const storage = new RuntimeStorage(':memory:');
  const manager = new WorktreeManager(storage);
  try {
    const detected = await manager.addProject({ path: directory, mode: 'detect' });
    assert.deepEqual(detected, { status: 'confirmation-required', path: realpathSync(directory) });

    const added = await manager.addProject({ path: directory, mode: 'folder' });
    assert.equal(added.status, 'added');
    if (added.status !== 'added') throw new Error('Expected the folder Project to be added.');
    assert.equal(added.project.project.rootPath, realpathSync(directory));
    assert.equal(added.project.project.vcs, 'none');
    assert.equal(added.project.workspaces.length, 1);
    assert.equal(added.project.workspaces[0]?.path, realpathSync(directory));
    assert.equal(added.project.workspaces[0]?.branch, null);
    assert.equal(added.project.workspaces[0]?.head, null);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager deduplicates repositories and retains removed worktrees as unavailable', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-worktrees-'));
  const repository = join(directory, 'repo');
  const linked = join(directory, 'feature');
  mkdirSync(repository);
  git(repository, 'init');
  git(repository, 'config', 'user.email', 'test@example.com');
  git(repository, 'config', 'user.name', 'Hearth Test');
  git(repository, 'commit', '--allow-empty', '-m', 'initial');
  git(repository, 'worktree', 'add', '-b', 'feature', linked);

  const storage = new RuntimeStorage(':memory:');
  const manager = new WorktreeManager(storage);
  try {
    const first = await addDetectedProject(manager, linked);
    const duplicate = await addDetectedProject(manager, repository);
    assert.equal(storage.listProjects().length, 1);
    assert.equal(first.project.id, duplicate.project.id);
    assert.equal(duplicate.workspaces.length, 2);

    git(repository, 'worktree', 'remove', linked);
    const synced = await manager.syncProject(first.project.id);
    assert.equal(synced.workspaces.length, 2);
    assert.equal(
      synced.workspaces.find((workspace) => workspace.branch === 'feature')?.availability,
      'unavailable',
    );
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager creates, labels, inspects, and removes a managed Workspace', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-managed-workspace-'));
  const repository = join(directory, 'repo');
  const workRoot = join(directory, 'managed', 'work');
  mkdirSync(repository);
  git(repository, 'init');
  git(repository, 'config', 'user.email', 'test@example.com');
  git(repository, 'config', 'user.name', 'Hearth Test');
  git(repository, 'commit', '--allow-empty', '-m', 'initial');
  const storage = new RuntimeStorage(':memory:');
  const manager = new WorktreeManager(storage, undefined, workRoot);
  try {
    const project = await addDetectedProject(manager, repository);
    const options = await manager.getWorkspaceCreateOptions(project.project.id);
    assert.equal(options.fetchWarning, null);
    assert.ok(options.defaultBaseRef);

    const created = await manager.createWorkspace({
      projectId: project.project.id,
      name: 'Feature One',
      baseRef: options.defaultBaseRef!,
      reuseExistingBranch: false,
    });
    assert.equal(created.workspace.displayName, 'Feature One');
    assert.equal(created.workspace.branch, 'Feature-One');
    assert.equal(created.workspace.path.startsWith(realpathSync(join(directory, 'managed'))), true);
    assert.equal(existsSync(created.workspace.path), true);

    const renamed = manager.updateWorkspace({
      workspaceId: created.workspace.id,
      displayName: 'Readable name',
    });
    assert.equal(renamed.displayName, 'Readable name');
    assert.equal(renamed.branch, 'Feature-One');
    assert.equal(
      (await manager.syncProject(project.project.id)).workspaces.find(({ id }) => id === renamed.id)
        ?.displayName,
      'Readable name',
    );
    const inspection = await manager.inspectWorkspaceRemoval(created.workspace.id);
    assert.equal(inspection.mergeStatus, 'merged');
    assert.deepEqual(inspection.blockers, []);

    assert.deepEqual(await manager.removeWorkspace(created.workspace.id, true), {
      deletedBranch: 'Feature-One',
      preservedBranch: null,
    });
    assert.equal(existsSync(created.workspace.path), false);
    assert.equal(storage.getWorkspace(created.workspace.id), undefined);
    assert.equal(
      execFileSync('git', ['-C', repository, 'branch', '--list', 'Feature-One'], {
        encoding: 'utf8',
      }).trim(),
      '',
    );

    await manager.removeProject(project.project.id);
    assert.equal(storage.listProjects().length, 0);
    assert.equal(existsSync(repository), true);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager creates a tracking branch from a remote reference', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-remote-workspace-'));
  const origin = join(directory, 'origin.git');
  const seed = join(directory, 'seed');
  const repository = join(directory, 'repo');
  const workRoot = join(directory, 'managed', 'work');
  mkdirSync(seed);
  git(seed, 'init', '-b', 'main');
  git(seed, 'config', 'user.email', 'test@example.com');
  git(seed, 'config', 'user.name', 'Hearth Test');
  git(seed, 'commit', '--allow-empty', '-m', 'initial');
  execFileSync('git', ['init', '--bare', origin], { stdio: 'ignore' });
  git(seed, 'remote', 'add', 'origin', origin);
  git(seed, 'push', '-u', 'origin', 'main');
  execFileSync('git', ['--git-dir', origin, 'symbolic-ref', 'HEAD', 'refs/heads/main'], {
    stdio: 'ignore',
  });
  execFileSync('git', ['clone', origin, repository], { stdio: 'ignore' });
  const storage = new RuntimeStorage(':memory:');
  const manager = new WorktreeManager(storage, undefined, workRoot);
  try {
    const project = await addDetectedProject(manager, repository);
    const options = await manager.getWorkspaceCreateOptions(project.project.id);
    const referencePage = await manager.searchWorkspaceReferences({
      projectId: project.project.id,
      query: 'origin/main',
      cursor: null,
      limit: 50,
    });
    const remoteMain = referencePage.references.find(
      ({ fullName }) => fullName === 'refs/remotes/origin/main',
    );
    assert.ok(remoteMain);
    const created = await manager.createWorkspace({
      projectId: project.project.id,
      name: 'Remote Work',
      baseRef: remoteMain.fullName,
      reuseExistingBranch: false,
    });
    assert.equal(
      execFileSync(
        'git',
        ['-C', created.workspace.path, 'rev-parse', '--abbrev-ref', '@{upstream}'],
        { encoding: 'utf8' },
      ).trim(),
      'origin/main',
    );
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager rejects Project paths that overlap the managed work root', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-project-overlap-'));
  const workRoot = join(directory, 'managed', 'work');
  const nested = join(workRoot, 'nested');
  mkdirSync(nested, { recursive: true });
  const storage = new RuntimeStorage(':memory:');
  const manager = new WorktreeManager(storage, undefined, workRoot);
  try {
    for (const path of [join(directory, 'managed'), workRoot, nested]) {
      await assert.rejects(
        manager.addProject({ path, mode: 'folder' }),
        (error: unknown) =>
          error instanceof Error &&
          'code' in error &&
          error.code === 'PROJECT_PATH_OVERLAPS_WORK_ROOT' &&
          error.message.includes(workRoot),
      );
    }
    assert.equal(storage.listProjects().length, 0);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager searches Git references in bounded cursor pages', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-reference-search-'));
  const repository = join(directory, 'repo');
  mkdirSync(repository);
  git(repository, 'init', '-b', 'main');
  git(repository, 'config', 'user.email', 'test@example.com');
  git(repository, 'config', 'user.name', 'Hearth Test');
  git(repository, 'commit', '--allow-empty', '-m', 'initial');
  for (const branch of ['feature-alpha', 'feature-beta', 'feature-gamma'])
    git(repository, 'branch', branch);
  const storage = new RuntimeStorage(':memory:');
  const manager = new WorktreeManager(storage, undefined, join(directory, 'managed', 'work'));
  try {
    const project = await addDetectedProject(manager, repository);
    const first = await manager.searchWorkspaceReferences({
      projectId: project.project.id,
      query: 'feature-',
      cursor: null,
      limit: 2,
    });
    assert.equal(first.references.length, 2);
    assert.ok(first.nextCursor);
    const second = await manager.searchWorkspaceReferences({
      projectId: project.project.id,
      query: 'feature-',
      cursor: first.nextCursor,
      limit: 2,
    });
    assert.equal(second.references.length, 1);
    assert.equal(second.nextCursor, null);
    assert.equal(
      new Set([...first.references, ...second.references].map(({ fullName }) => fullName)).size,
      3,
    );
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager completes Workspace removal when branch cleanup fails', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-preserved-branch-'));
  const repository = join(directory, 'repo');
  mkdirSync(repository);
  git(repository, 'init', '-b', 'main');
  git(repository, 'config', 'user.email', 'test@example.com');
  git(repository, 'config', 'user.name', 'Hearth Test');
  git(repository, 'commit', '--allow-empty', '-m', 'initial');
  const storage = new RuntimeStorage(':memory:');
  const manager = new WorktreeManager(storage, undefined, join(directory, 'managed', 'work'));
  try {
    const project = await addDetectedProject(manager, repository);
    const options = await manager.getWorkspaceCreateOptions(project.project.id);
    const created = await manager.createWorkspace({
      projectId: project.project.id,
      name: 'Locked Branch',
      baseRef: options.defaultBaseRef!,
      reuseExistingBranch: false,
    });
    writeFileSync(join(repository, '.git', 'refs', 'heads', 'Locked-Branch.lock'), 'locked');

    assert.deepEqual(await manager.removeWorkspace(created.workspace.id, true), {
      deletedBranch: null,
      preservedBranch: { branchName: 'Locked-Branch', head: created.workspace.head },
    });
    assert.equal(storage.getWorkspace(created.workspace.id), undefined);
    assert.equal(existsSync(created.workspace.path), false);
    assert.equal(
      execFileSync('git', ['-C', repository, 'branch', '--list', 'Locked-Branch'], {
        encoding: 'utf8',
      }).trim(),
      'Locked-Branch',
    );
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager reconciles a Workspace removed outside the application', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-external-worktree-removal-'));
  const repository = join(directory, 'repo');
  mkdirSync(repository);
  git(repository, 'init', '-b', 'main');
  git(repository, 'config', 'user.email', 'test@example.com');
  git(repository, 'config', 'user.name', 'Hearth Test');
  git(repository, 'commit', '--allow-empty', '-m', 'initial');
  const storage = new RuntimeStorage(':memory:');
  const manager = new WorktreeManager(storage, undefined, join(directory, 'managed', 'work'));
  try {
    const project = await addDetectedProject(manager, repository);
    const options = await manager.getWorkspaceCreateOptions(project.project.id);
    const created = await manager.createWorkspace({
      projectId: project.project.id,
      name: 'Removed Elsewhere',
      baseRef: options.defaultBaseRef!,
      reuseExistingBranch: false,
    });
    git(repository, 'worktree', 'remove', created.workspace.path);

    assert.deepEqual((await manager.inspectWorkspaceRemoval(created.workspace.id)).blockers, []);
    assert.deepEqual(await manager.removeWorkspace(created.workspace.id, false), {
      deletedBranch: null,
      preservedBranch: null,
    });
    assert.equal(storage.getWorkspace(created.workspace.id), undefined);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager initializes an empty Git repository without creating a commit', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-git-init-'));
  const storage = new RuntimeStorage(':memory:');
  try {
    const result = await new WorktreeManager(storage).addProject({
      path: directory,
      mode: 'initialize-git',
    });
    assert.equal(result.status, 'added');
    if (result.status !== 'added') throw new Error('Expected the initialized Project to be added.');
    assert.equal(result.project.project.vcs, 'git');
    assert.match(result.project.workspaces[0]?.head ?? '', /^0{40}$/);
    assert.ok(result.project.workspaces[0]?.branch);
    assert.equal(existsSync(join(directory, '.git')), true);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager falls back to a folder when Git is unavailable', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-no-git-'));
  const emptyPath = mkdtempSync(join(tmpdir(), 'hearth-empty-path-'));
  const storage = new RuntimeStorage(':memory:');
  const previousPath = process.env.PATH;
  try {
    process.env.PATH = emptyPath;
    const result = await new WorktreeManager(storage).addProject({
      path: directory,
      mode: 'initialize-git',
    });
    assert.equal(result.status, 'added');
    if (result.status !== 'added') throw new Error('Expected the folder fallback to be added.');
    assert.equal(result.project.project.vcs, 'none');
    assert.equal(existsSync(join(directory, '.git')), false);
  } finally {
    process.env.PATH = previousPath;
    storage.close();
    rmSync(directory, { recursive: true, force: true });
    rmSync(emptyPath, { recursive: true, force: true });
  }
});

test('worktree manager preserves the folder when Git initialization fails', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-git-init-failure-'));
  writeFileSync(join(directory, '.git'), 'invalid git metadata');
  const storage = new RuntimeStorage(':memory:');
  try {
    await assert.rejects(
      new WorktreeManager(storage).addProject({ path: directory, mode: 'initialize-git' }),
      (error: unknown) =>
        error instanceof Error &&
        'code' in error &&
        error.code === 'PROJECT_GIT_INIT_FAILED' &&
        !error.message.includes(directory),
    );
    assert.equal(storage.listProjects().length, 0);
    assert.equal(existsSync(join(directory, '.git')), true);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager upgrades a folder Project after external Git initialization', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-folder-upgrade-'));
  const storage = new RuntimeStorage(':memory:');
  const manager = new WorktreeManager(storage);
  try {
    const added = await manager.addProject({ path: directory, mode: 'folder' });
    assert.equal(added.status, 'added');
    if (added.status !== 'added') throw new Error('Expected the folder Project to be added.');
    git(directory, 'init');

    const synced = await manager.syncProject(added.project.project.id);
    assert.equal(synced.project.vcs, 'git');
    assert.match(synced.workspaces[0]?.head ?? '', /^0{40}$/);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager creates missing and existing empty Git Project targets with an initial commit', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-create-'));
  const missingParent = join(directory, 'missing-parent');
  const emptyTarget = join(directory, 'empty-project');
  mkdirSync(emptyTarget);
  const storage = new RuntimeStorage(':memory:');
  const previousEnvironment = {
    authorName: process.env.GIT_AUTHOR_NAME,
    authorEmail: process.env.GIT_AUTHOR_EMAIL,
    committerName: process.env.GIT_COMMITTER_NAME,
    committerEmail: process.env.GIT_COMMITTER_EMAIL,
  };
  try {
    process.env.GIT_AUTHOR_NAME = 'Hearth Test';
    process.env.GIT_AUTHOR_EMAIL = 'test@example.com';
    process.env.GIT_COMMITTER_NAME = 'Hearth Test';
    process.env.GIT_COMMITTER_EMAIL = 'test@example.com';
    const manager = new WorktreeManager(storage);
    const first = await manager.createProject({ name: 'new-project', parentPath: missingParent });
    const second = await manager.createProject({ name: 'empty-project', parentPath: directory });

    assert.equal(first.project.rootPath, realpathSync(join(missingParent, 'new-project')));
    assert.equal(first.project.vcs, 'git');
    assert.equal(first.workspaces[0]?.isMainWorktree, true);
    assert.equal(second.project.rootPath, realpathSync(emptyTarget));
    assert.equal(
      execFileSync('git', ['-C', first.project.rootPath, 'log', '-1', '--format=%s'], {
        encoding: 'utf8',
      }).trim(),
      'Initial commit',
    );
    assert.equal(
      execFileSync('git', ['-C', emptyTarget, 'log', '-1', '--format=%s'], {
        encoding: 'utf8',
      }).trim(),
      'Initial commit',
    );
    assert.equal(storage.listProjects().length, 2);
  } finally {
    restoreEnvironment('GIT_AUTHOR_NAME', previousEnvironment.authorName);
    restoreEnvironment('GIT_AUTHOR_EMAIL', previousEnvironment.authorEmail);
    restoreEnvironment('GIT_COMMITTER_NAME', previousEnvironment.committerName);
    restoreEnvironment('GIT_COMMITTER_EMAIL', previousEnvironment.committerEmail);
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager rejects unavailable Git and missing author identity without persistence', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-create-errors-'));
  const emptyPath = mkdtempSync(join(tmpdir(), 'hearth-create-path-'));
  const storage = new RuntimeStorage(':memory:');
  const previousPath = process.env.PATH;
  try {
    process.env.PATH = emptyPath;
    await assert.rejects(
      new WorktreeManager(storage).createProject({ name: 'no-git', parentPath: directory }),
      (error: unknown) =>
        error instanceof Error && 'code' in error && error.code === 'GIT_UNAVAILABLE',
    );
    assert.equal(storage.listProjects().length, 0);
  } finally {
    process.env.PATH = previousPath;
  }

  const identityEnvironment = {
    authorName: process.env.GIT_AUTHOR_NAME,
    authorEmail: process.env.GIT_AUTHOR_EMAIL,
    committerName: process.env.GIT_COMMITTER_NAME,
    committerEmail: process.env.GIT_COMMITTER_EMAIL,
  };
  try {
    process.env.GIT_AUTHOR_NAME = '';
    process.env.GIT_AUTHOR_EMAIL = '';
    process.env.GIT_COMMITTER_NAME = '';
    process.env.GIT_COMMITTER_EMAIL = '';
    await assert.rejects(
      new WorktreeManager(storage).createProject({ name: 'no-identity', parentPath: directory }),
      (error: unknown) =>
        error instanceof Error &&
        'code' in error &&
        error.code === 'PROJECT_CREATE_GIT_IDENTITY_REQUIRED',
    );
    assert.equal(storage.listProjects().length, 0);
    assert.equal(existsSync(join(directory, 'no-identity')), false);
  } finally {
    restoreEnvironment('GIT_AUTHOR_NAME', identityEnvironment.authorName);
    restoreEnvironment('GIT_AUTHOR_EMAIL', identityEnvironment.authorEmail);
    restoreEnvironment('GIT_COMMITTER_NAME', identityEnvironment.committerName);
    restoreEnvironment('GIT_COMMITTER_EMAIL', identityEnvironment.committerEmail);
    storage.close();
    rmSync(directory, { recursive: true, force: true });
    rmSync(emptyPath, { recursive: true, force: true });
  }
});

test('worktree manager rejects non-empty create targets without persistence', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-create-non-empty-'));
  const target = join(directory, 'existing-project');
  mkdirSync(target);
  writeFileSync(join(target, 'keep.txt'), 'keep');
  const storage = new RuntimeStorage(':memory:');
  try {
    await assert.rejects(
      new WorktreeManager(storage).createProject({
        name: 'existing-project',
        parentPath: directory,
      }),
      (error: unknown) =>
        error instanceof Error &&
        'code' in error &&
        error.code === 'PROJECT_CREATE_TARGET_NOT_EMPTY',
    );
    assert.equal(storage.listProjects().length, 0);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('clone progress parser retains chunk fragments and parses carriage-return records', () => {
  const first = consumeGitCloneProgress('', 'Receiving objects: 4');
  assert.equal(first.tail, 'Receiving objects: 4');
  assert.deepEqual(first.updates, []);
  const second = consumeGitCloneProgress(first.tail, '2% (42/100)\rResolving deltas: 7');
  assert.deepEqual(second.updates, [{ phase: 'receiving-objects', percent: 42 }]);
  assert.equal(second.tail, 'Resolving deltas: 7');
  assert.deepEqual(consumeGitCloneProgress(second.tail, '5% (3/4)', true).updates, [
    { phase: 'resolving-deltas', percent: 75 },
  ]);
});

test('clone progress parser uses a stable fallback for unknown Git phases', () => {
  assert.deepEqual(consumeGitCloneProgress('', 'Reusing local objects: 25% (1/4)', true).updates, [
    { phase: 'cloning', percent: 25 },
  ]);
});

test('clone environment disables Git and SSH credential prompts with stable progress locale', () => {
  const environment = createNonInteractiveGitEnvironment({ PATH: '/usr/bin' });
  assert.equal(environment.GIT_TERMINAL_PROMPT, '0');
  assert.equal(environment.GIT_SSH_COMMAND, 'ssh -o BatchMode=yes');
  assert.equal(environment.LC_ALL, 'C');
  assert.equal(environment.PATH, '/usr/bin');
});

test('worktree manager clones a local Git remote into parents and correlates progress events', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-clone-'));
  const source = join(directory, 'source');
  const missingParent = join(directory, 'missing-parent');
  const emptyParent = join(directory, 'empty-parent');
  const emptyDestination = join(emptyParent, 'source');
  mkdirSync(source);
  mkdirSync(emptyParent);
  mkdirSync(emptyDestination);
  git(source, 'init');
  git(source, 'config', 'user.email', 'test@example.com');
  git(source, 'config', 'user.name', 'Hearth Test');
  writeFileSync(join(source, 'README.md'), 'Hearth clone test.');
  git(source, 'add', 'README.md');
  git(source, 'commit', '-m', 'initial');

  const storage = new RuntimeStorage(':memory:');
  const progressEvents: ProjectCloneProgressEvent[] = [];
  const manager = new WorktreeManager(storage, {
    publish(event) {
      if (event.type === 'project.clone.progress') progressEvents.push(event);
      return {} as never;
    },
  });
  try {
    const first = await manager.cloneProject({
      operationId: FIRST_OPERATION_ID,
      remoteUrl: pathToFileURL(source).href,
      parentPath: missingParent,
    });
    const second = await manager.cloneProject({
      operationId: SECOND_OPERATION_ID,
      remoteUrl: pathToFileURL(source).href,
      parentPath: emptyParent,
    });

    assert.equal(first.project.rootPath, realpathSync(join(missingParent, 'source')));
    assert.equal(first.project.vcs, 'git');
    assert.equal(first.workspaces[0]?.isMainWorktree, true);
    assert.equal(second.project.rootPath, realpathSync(emptyDestination));
    assert.equal(storage.listProjects().length, 2);
    const firstProgress = progressEvents.filter(
      (event) => event.operationId === FIRST_OPERATION_ID,
    );
    assert.deepEqual(firstProgress.at(0), {
      type: 'project.clone.progress',
      operationId: FIRST_OPERATION_ID,
      phase: 'preparing',
      percent: 0,
    });
    assert.deepEqual(firstProgress.at(-1), {
      type: 'project.clone.progress',
      operationId: FIRST_OPERATION_ID,
      phase: 'finalizing',
      percent: 100,
    });
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager rejects a non-empty clone destination before invoking Git', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-clone-non-empty-'));
  const destination = join(directory, 'repository');
  mkdirSync(destination);
  writeFileSync(join(destination, 'keep.txt'), 'keep');
  const storage = new RuntimeStorage(':memory:');
  try {
    await assert.rejects(
      new WorktreeManager(storage).cloneProject({
        operationId: FIRST_OPERATION_ID,
        remoteUrl: 'https://example.com/repository.git',
        parentPath: directory,
      }),
      (error: unknown) =>
        error instanceof Error &&
        'code' in error &&
        error.code === 'PROJECT_CLONE_DESTINATION_NOT_EMPTY',
    );
    assert.equal(storage.listProjects().length, 0);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('worktree manager preserves a failed clone destination and does not leak the remote URL', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-clone-failure-'));
  const destination = join(directory, 'private-secret-repository');
  mkdirSync(destination);
  const remoteUrl = pathToFileURL(
    join(directory, 'missing-remote', 'private-secret-repository'),
  ).href;
  const storage = new RuntimeStorage(':memory:');
  try {
    await assert.rejects(
      new WorktreeManager(storage).cloneProject({
        operationId: FIRST_OPERATION_ID,
        remoteUrl,
        parentPath: directory,
      }),
      (error: unknown) =>
        error instanceof Error &&
        'code' in error &&
        error.code === 'PROJECT_CLONE_FAILED' &&
        !error.message.includes(remoteUrl),
    );
    assert.equal(existsSync(destination), true);
    assert.equal(storage.listProjects().length, 0);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

function restoreEnvironment(name: string, value: string | undefined): void {
  if (value === undefined) delete process.env[name];
  else process.env[name] = value;
}

test('local repository refresh and worktree choices reject remote-only Projects before filesystem access', async () => {
  const storage = new RuntimeStorage(':memory:');
  const id = ProjectIdSchema.parse('remote-only-guard');
  storage.saveProject(
    {
      id,
      name: 'Remote',
      rootPath: '/nonexistent-ssh-only-repository',
      vcs: 'git',
      createdAt: '2026-01-01T00:00:00.000Z',
      updatedAt: '2026-01-01T00:00:00.000Z',
    },
    false,
  );
  const manager = new WorktreeManager(storage);
  try {
    await assert.rejects(manager.syncProject(id), { code: 'PROJECT_HOST_NOT_FOUND' });
    await assert.rejects(manager.getWorkspaceCreateOptions(id), { code: 'PROJECT_HOST_NOT_FOUND' });
    assert.equal(storage.getLocalProjectBinding(id), undefined);
  } finally {
    storage.close();
  }
});
