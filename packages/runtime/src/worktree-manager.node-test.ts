import { ProjectIdSchema } from '@hearth/contracts';
import { strict as assert } from 'node:assert';
import { existsSync, mkdtempSync, mkdirSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { execFileSync } from 'node:child_process';
import test from 'node:test';
import { RuntimeStorage } from './storage.ts';
import { ProjectOperationIdSchema } from '@hearth/contracts';
import { WorktreeManager } from './worktree-manager.ts';

const FIRST_OPERATION_ID = ProjectOperationIdSchema.parse('00000000-0000-4000-8000-000000000001');

function git(directory: string, ...args: string[]): void {
  execFileSync('git', ['-C', directory, ...args], { stdio: 'ignore' });
}

async function addDetectedProject(manager: WorktreeManager, path: string) {
  const result = await manager.addProject({ path, mode: 'detect' });
  assert.equal(result.status, 'added');
  if (result.status !== 'added') throw new Error('Expected the Project to be added.');
  return result.project;
}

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
