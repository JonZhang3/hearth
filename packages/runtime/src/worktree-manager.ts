import { randomUUID } from 'node:crypto';
import { mkdir, readdir, realpath, stat } from 'node:fs/promises';
import { homedir } from 'node:os';
import { basename, isAbsolute, join } from 'node:path';
import { execFile, spawn } from 'node:child_process';
import { promisify } from 'node:util';
import { parseProjectCloneRemoteUrl, ProjectAddInputSchema, ProjectCloneInputSchema, ProjectCreateInputSchema, ProjectIdSchema, ProjectSchema, WorkspaceIdSchema, WorkspaceSchema, type ProjectAddInput, type ProjectAddResult, type ProjectCloneInput, type ProjectCloneProgressEvent, type ProjectCloneProgressPhase, type ProjectCreateInput, type ProjectId, type ProjectWithWorkspaces, type Workspace } from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';
import type { RuntimeEventBus } from './event-bus.ts';
import type { RuntimeStorage } from './storage.ts';

const execFileAsync = promisify(execFile);
const PROJECT_CLONE_TIMEOUT_MS = 120_000;
const PROJECT_GIT_INIT_TIMEOUT_MS = 30_000;
const PROJECT_GIT_COMMIT_TIMEOUT_MS = 30_000;

interface WorktreeRecord {
  path: string;
  head: string;
  branch: string | null;
}

type GitInspection =
  | { status: 'git'; worktrees: WorktreeRecord[] }
  | { status: 'not-git' }
  | { status: 'git-unavailable' };

export interface GitCloneProgressParseResult {
  tail: string;
  updates: Array<{ phase: ProjectCloneProgressPhase; percent: number }>;
}

const GIT_CLONE_PROGRESS_PHASES: Readonly<Record<string, ProjectCloneProgressPhase>> = {
  'Enumerating objects': 'enumerating-objects',
  'Counting objects': 'counting-objects',
  'Compressing objects': 'compressing-objects',
  'Receiving objects': 'receiving-objects',
  'Resolving deltas': 'resolving-deltas',
  'Updating files': 'updating-files',
  'Checking out files': 'checking-out-files',
};

/** Builds a deterministic non-interactive environment for Git network and local operations. */
export function createNonInteractiveGitEnvironment(baseEnvironment: NodeJS.ProcessEnv = process.env): NodeJS.ProcessEnv {
  return {
    ...baseEnvironment,
    GIT_TERMINAL_PROMPT: '0',
    GIT_SSH_COMMAND: 'ssh -o BatchMode=yes',
    LC_ALL: 'C',
  };
}

/** Parses complete carriage-return or newline-delimited Git progress records while retaining a partial tail. */
export function consumeGitCloneProgress(previousTail: string, chunk: string, flush = false): GitCloneProgressParseResult {
  const parts = `${previousTail}${chunk}`.split(/[\r\n]+/);
  const trailingPart = parts.pop() ?? '';
  const tail = flush ? '' : trailingPart;
  if (flush && trailingPart) parts.push(trailingPart);
  const updates = parts.flatMap((line) => {
    const match = /([A-Za-z][A-Za-z ]{0,98}):\s+(\d{1,3})%/.exec(line);
    if (!match) return [];
    const rawPhase = match[1];
    const percent = match[2];
    if (!rawPhase || !percent) return [];
    const phase = GIT_CLONE_PROGRESS_PHASES[rawPhase.trim()] ?? 'cloning';
    return [{ phase, percent: Math.min(100, Number.parseInt(percent, 10)) }];
  });
  return { tail, updates };
}

/** Encapsulates Git repository validation and authoritative worktree discovery. */
export class WorktreeManager {
  private readonly storage: RuntimeStorage;
  private readonly events?: Pick<RuntimeEventBus, 'publish'>;

  constructor(storage: RuntimeStorage, events?: Pick<RuntimeEventBus, 'publish'>) {
    this.storage = storage;
    this.events = events;
  }

  /** Adds a directory after either detecting its VCS or applying the user's explicit choice. */
  async addProject(input: ProjectAddInput): Promise<ProjectAddResult> {
    const parsed = ProjectAddInputSchema.safeParse(input);
    if (!parsed.success) {
      throw new HearthRuntimeError('INVALID_PROJECT_ADD_INPUT', 'The Project directory or add mode is invalid.');
    }

    const selectedPath = await this.resolveDirectory(parsed.data.path);
    if (parsed.data.mode === 'folder') {
      return { status: 'added', project: await this.saveFolderProject(selectedPath) };
    }

    if (parsed.data.mode === 'initialize-git') {
      if (!(await this.isGitAvailable())) {
        return { status: 'added', project: await this.saveFolderProject(selectedPath) };
      }
      try {
        await execFileAsync('git', ['-C', selectedPath, 'init'], {
          env: { ...process.env, GIT_TERMINAL_PROMPT: '0' },
          timeout: PROJECT_GIT_INIT_TIMEOUT_MS,
          maxBuffer: 1024 * 1024,
        });
      } catch {
        throw new HearthRuntimeError('PROJECT_GIT_INIT_FAILED', 'Git could not initialize this folder.');
      }
      return { status: 'added', project: await this.saveGitProject(selectedPath) };
    }

    const inspection = await this.inspectGit(selectedPath);
    if (inspection.status !== 'git') {
      return { status: 'confirmation-required', path: selectedPath };
    }
    return { status: 'added', project: await this.saveGitProjectFromWorktrees(inspection.worktrees) };
  }

  /** Clones an explicitly supported Git remote without exposing credentials or Git diagnostics. */
  async cloneProject(input: ProjectCloneInput): Promise<ProjectWithWorkspaces> {
    const parsed = ProjectCloneInputSchema.safeParse(input);
    if (!parsed.success) {
      throw new HearthRuntimeError('INVALID_PROJECT_CLONE_INPUT', 'The Git remote or destination is not supported.');
    }

    const remote = parseProjectCloneRemoteUrl(parsed.data.remoteUrl);
    if (!remote) {
      throw new HearthRuntimeError('INVALID_PROJECT_CLONE_INPUT', 'The repository directory name could not be inferred.');
    }
    const parentPath = await this.resolveProjectParent(parsed.data.parentPath, 'PROJECT_CLONE_DESTINATION_UNAVAILABLE');
    const destinationPath = join(parentPath, remote.directoryName);
    await this.requireEmptyTarget(destinationPath, 'PROJECT_CLONE_DESTINATION_NOT_EMPTY', 'The clone destination must be an empty directory.');
    this.publishCloneProgress(parsed.data.operationId, 'preparing', 0);
    await this.runGitClone(parsed.data, destinationPath);
    const project = await this.saveGitProject(destinationPath);
    this.publishCloneProgress(parsed.data.operationId, 'finalizing', 100);
    return project;
  }

  /** Creates a Git Project with an empty initial commit inside the selected parent directory. */
  async createProject(input: ProjectCreateInput): Promise<ProjectWithWorkspaces> {
    const parsed = ProjectCreateInputSchema.safeParse(input);
    if (!parsed.success) {
      throw new HearthRuntimeError('INVALID_PROJECT_CREATE_INPUT', 'The Project name or parent directory is invalid.');
    }
    if (!(await this.isGitExecutableAvailable())) {
      throw new HearthRuntimeError('GIT_UNAVAILABLE', 'Git is required to create a new Project.');
    }
    const environment = createNonInteractiveGitEnvironment();
    await this.requireGitIdentity(environment);
    const parentPath = await this.resolveProjectParent(parsed.data.parentPath, 'PROJECT_CREATE_PARENT_UNAVAILABLE');
    const targetPath = join(parentPath, parsed.data.name);
    await this.requireEmptyTarget(targetPath, 'PROJECT_CREATE_TARGET_NOT_EMPTY', 'The Project target must be an empty directory.');
    try {
      await mkdir(targetPath, { recursive: false });
    } catch (error) {
      if (!this.isAlreadyExistingPath(error)) {
        throw new HearthRuntimeError('PROJECT_CREATE_TARGET_UNAVAILABLE', 'The Project target cannot be created.');
      }
    }
    try {
      await execFileAsync('git', ['-C', targetPath, 'init'], {
        env: environment,
        timeout: PROJECT_GIT_INIT_TIMEOUT_MS,
        maxBuffer: 1024 * 1024,
      });
      await execFileAsync('git', ['-C', targetPath, 'commit', '--allow-empty', '-m', 'Initial commit'], {
        env: environment,
        timeout: PROJECT_GIT_COMMIT_TIMEOUT_MS,
        maxBuffer: 1024 * 1024,
      });
    } catch (error) {
      if (this.isGitIdentityError(error)) {
        throw new HearthRuntimeError('PROJECT_CREATE_GIT_IDENTITY_REQUIRED', 'Git author identity is not configured. Configure user.name and user.email, then try again.');
      }
      throw new HearthRuntimeError('PROJECT_CREATE_FAILED', 'Git could not initialize the new Project.');
    }
    return this.saveGitProject(targetPath);
  }

  /** Verifies both author and committer identities before creating or modifying the target directory. */
  private async requireGitIdentity(environment: NodeJS.ProcessEnv): Promise<void> {
    try {
      await execFileAsync('git', ['var', 'GIT_AUTHOR_IDENT'], {
        env: environment,
        timeout: 5_000,
        maxBuffer: 64 * 1024,
      });
      await execFileAsync('git', ['var', 'GIT_COMMITTER_IDENT'], {
        env: environment,
        timeout: 5_000,
        maxBuffer: 64 * 1024,
      });
    } catch (error) {
      if (this.isGitIdentityError(error)) {
        throw new HearthRuntimeError('PROJECT_CREATE_GIT_IDENTITY_REQUIRED', 'Git author identity is not configured. Configure user.name and user.email, then try again.');
      }
      throw new HearthRuntimeError('PROJECT_CREATE_FAILED', 'Git could not validate the author identity for the new Project.');
    }
  }

  async syncProject(projectId: ProjectId): Promise<ProjectWithWorkspaces> {
    const project = this.storage.getProject(projectId);
    if (!project) throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
    const rootPath = await this.resolveDirectory(project.rootPath);
    const inspection = await this.inspectGit(rootPath);
    if (inspection.status === 'git') {
      const gitRootPath = await this.resolveDirectory(inspection.worktrees[0]?.path ?? rootPath);
      this.storage.saveProject({ ...project, rootPath: gitRootPath, vcs: 'git', updatedAt: new Date().toISOString() });
      await this.sync(project.id, inspection.worktrees);
      return this.requireProject(project.id);
    }
    if (project.vcs === 'git') {
      const code = inspection.status === 'git-unavailable' ? 'GIT_UNAVAILABLE' : 'NOT_GIT_REPOSITORY';
      const message = inspection.status === 'git-unavailable'
        ? 'Git is not available on this machine.'
        : 'The Project directory is not a Git repository.';
      throw new HearthRuntimeError(code, message);
    }
    this.storage.saveProject({ ...project, rootPath, updatedAt: new Date().toISOString() });
    await this.syncFolderWorkspace(project.id, rootPath);
    return this.requireProject(project.id);
  }

  /** Creates and resolves a parent directory after expanding the supported home shorthand. */
  private async resolveProjectParent(parentPath: string, errorCode: string): Promise<string> {
    const expandedPath = parentPath.startsWith('~/') ? join(homedir(), parentPath.slice(2)) : parentPath;
    if (!isAbsolute(expandedPath)) throw new HearthRuntimeError(errorCode, 'The Project parent directory is invalid.');
    try {
      await mkdir(expandedPath, { recursive: true });
      return await this.resolveDirectory(expandedPath);
    } catch {
      throw new HearthRuntimeError(errorCode, 'The Project parent directory cannot be accessed.');
    }
  }

  /** Allows a missing target or an existing empty directory without overwriting user files. */
  private async requireEmptyTarget(targetPath: string, errorCode: string, message: string): Promise<void> {
    try {
      const destination = await stat(targetPath);
      if (!destination.isDirectory() || (await readdir(targetPath)).length > 0) {
        throw new HearthRuntimeError(errorCode, message);
      }
    } catch (error) {
      if (error instanceof HearthRuntimeError) throw error;
      if (error && typeof error === 'object' && 'code' in error && error.code === 'ENOENT') return;
      throw new HearthRuntimeError(errorCode, message);
    }
  }

  /** Resolves symlinks and rejects missing paths, files, and inaccessible directories. */
  private async resolveDirectory(inputPath: string): Promise<string> {
    try {
      const resolvedPath = await realpath(inputPath);
      if (!(await stat(resolvedPath)).isDirectory()) throw new Error('Not a directory.');
      return resolvedPath;
    } catch {
      throw new HearthRuntimeError('PROJECT_PATH_UNAVAILABLE', 'The selected Project directory cannot be accessed.');
    }
  }

  /** Distinguishes a normal non-repository result from a missing Git executable. */
  private async inspectGit(selectedPath: string): Promise<GitInspection> {
    try {
      const { stdout } = await execFileAsync('git', ['-C', selectedPath, 'worktree', 'list', '--porcelain'], { maxBuffer: 1024 * 1024 });
      const worktrees = this.parse(stdout);
      return worktrees.length > 0 ? { status: 'git', worktrees } : { status: 'not-git' };
    } catch (error) {
      return this.isMissingExecutable(error) ? { status: 'git-unavailable' } : { status: 'not-git' };
    }
  }

  /** Checks Git availability without exposing executable lookup diagnostics. */
  private async isGitAvailable(): Promise<boolean> {
    try {
      await execFileAsync('git', ['--version'], { timeout: 5_000, maxBuffer: 64 * 1024 });
      return true;
    } catch (error) {
      return !this.isMissingExecutable(error);
    }
  }

  private isMissingExecutable(error: unknown): boolean {
    return Boolean(error && typeof error === 'object' && 'code' in error && error.code === 'ENOENT');
  }

  /** Runs clone with forced progress output and emits only sanitized structured progress. */
  private async runGitClone(input: ProjectCloneInput, destinationPath: string): Promise<void> {
    await new Promise<void>((resolve, reject) => {
      const child = spawn('git', ['clone', '--progress', '--', input.remoteUrl, destinationPath], {
        env: createNonInteractiveGitEnvironment(),
        stdio: ['ignore', 'ignore', 'pipe'],
      });
      let progressTail = '';
      let lastProgress = '';
      let settled = false;

      const publishUpdates = (chunk: string, flush = false) => {
        const parsed = consumeGitCloneProgress(progressTail, chunk, flush);
        progressTail = parsed.tail;
        for (const update of parsed.updates) {
          const key = `${update.phase}:${update.percent}`;
          if (key === lastProgress) continue;
          lastProgress = key;
          this.publishCloneProgress(input.operationId, update.phase, update.percent);
        }
      };
      const finish = (error?: Error) => {
        if (settled) return;
        settled = true;
        clearTimeout(timeout);
        publishUpdates('', true);
        if (error) reject(error);
        else resolve();
      };
      const timeout = setTimeout(() => {
        child.kill('SIGTERM');
        setTimeout(() => child.kill('SIGKILL'), 2_000).unref();
        finish(new HearthRuntimeError('PROJECT_CLONE_TIMEOUT', 'Git clone timed out.'));
      }, PROJECT_CLONE_TIMEOUT_MS);

      child.stderr.on('data', (chunk: Buffer) => publishUpdates(chunk.toString('utf8')));
      child.once('error', () => finish(new HearthRuntimeError('PROJECT_CLONE_FAILED', 'Git could not clone the repository.')));
      child.once('close', (code, signal) => {
        if (code === 0 && signal === null) {
          finish();
        } else {
          finish(new HearthRuntimeError('PROJECT_CLONE_FAILED', 'Git could not clone the repository.'));
        }
      });
    });
  }

  private publishCloneProgress(operationId: ProjectCloneProgressEvent['operationId'], phase: ProjectCloneProgressPhase, percent: number): void {
    this.events?.publish({ type: 'project.clone.progress', operationId, phase, percent });
  }

  private async isGitExecutableAvailable(): Promise<boolean> {
    try {
      await execFileAsync('git', ['--version'], { timeout: 5_000, maxBuffer: 64 * 1024 });
      return true;
    } catch {
      return false;
    }
  }

  private isAlreadyExistingPath(error: unknown): boolean {
    return Boolean(error && typeof error === 'object' && 'code' in error && error.code === 'EEXIST');
  }

  private isGitIdentityError(error: unknown): boolean {
    const stderr = error && typeof error === 'object' && 'stderr' in error ? String(error.stderr) : '';
    const message = error instanceof Error ? error.message : '';
    return /Please tell me who you are|user\.name|user\.email|Author identity unknown|empty ident name|unable to auto-detect email address/i.test(`${message}\n${stderr}`);
  }

  /** Parses Git porcelain records without treating detached HEAD as a branch. */
  private parse(output: string): WorktreeRecord[] {
    const records: WorktreeRecord[] = [];
    let current: Partial<WorktreeRecord> = {};
    const commit = () => {
      if (current.path && current.head)
        records.push({
          path: current.path,
          head: current.head,
          branch: current.branch ?? null,
        });
      current = {};
    };
    for (const line of `${output}\n`.split('\n')) {
      if (!line) commit();
      else if (line.startsWith('worktree ')) current.path = line.slice('worktree '.length);
      else if (line.startsWith('HEAD ')) current.head = line.slice('HEAD '.length);
      else if (line.startsWith('branch ')) current.branch = line.slice('branch refs/heads/'.length);
    }
    return records;
  }

  /** Creates or upgrades a Project using authoritative Git worktree records. */
  private async saveGitProject(selectedPath: string): Promise<ProjectWithWorkspaces> {
    const resolvedPath = await this.resolveDirectory(selectedPath);
    const inspection = await this.inspectGit(resolvedPath);
    if (inspection.status !== 'git') {
      throw new HearthRuntimeError('NOT_GIT_REPOSITORY', 'The Project directory is not a Git repository.');
    }
    return this.saveGitProjectFromWorktrees(inspection.worktrees);
  }

  private async saveGitProjectFromWorktrees(worktrees: readonly WorktreeRecord[]): Promise<ProjectWithWorkspaces> {
    const rootPath = await this.resolveDirectory(worktrees[0]?.path ?? '');
    const now = new Date().toISOString();
    const existing = this.storage.findProjectByRootPath(rootPath);
    const project = ProjectSchema.parse({
      id: existing?.id ?? ProjectIdSchema.parse(randomUUID()),
      name: existing?.name ?? basename(rootPath),
      rootPath,
      vcs: 'git',
      createdAt: existing?.createdAt ?? now,
      updatedAt: now,
    });
    this.storage.saveProject(project);
    await this.sync(project.id, worktrees);
    return this.requireProject(project.id);
  }

  /** Persists a non-Git Project with one root Workspace. */
  private async saveFolderProject(rootPath: string): Promise<ProjectWithWorkspaces> {
    const now = new Date().toISOString();
    const existing = this.storage.findProjectByRootPath(rootPath);
    const project = ProjectSchema.parse({
      id: existing?.id ?? ProjectIdSchema.parse(randomUUID()),
      name: existing?.name ?? basename(rootPath),
      rootPath,
      vcs: 'none',
      createdAt: existing?.createdAt ?? now,
      updatedAt: now,
    });
    this.storage.saveProject(project);
    await this.syncFolderWorkspace(project.id, rootPath);
    return this.requireProject(project.id);
  }

  private async syncFolderWorkspace(projectId: ProjectId, rootPath: string): Promise<void> {
    const existing = this.storage.findWorkspaceByPath(rootPath);
    this.storage.syncWorkspaces(projectId, [WorkspaceSchema.parse({
      id: existing?.id ?? WorkspaceIdSchema.parse(randomUUID()),
      projectId,
      path: rootPath,
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    })]);
  }

  private async sync(projectId: ProjectId, records: readonly WorktreeRecord[]): Promise<void> {
    const workspaces: Workspace[] = [];
    for (const [index, record] of records.entries()) {
      let normalizedPath = record.path;
      let availability: Workspace['availability'] = 'available';
      try {
        normalizedPath = await realpath(record.path);
      } catch {
        availability = 'unavailable';
      }
      const existing = this.storage.findWorkspaceByPath(normalizedPath);
      workspaces.push(
        WorkspaceSchema.parse({
          id: existing?.id ?? WorkspaceIdSchema.parse(randomUUID()),
          projectId,
          path: normalizedPath,
          branch: record.branch,
          head: record.head,
          isMainWorktree: index === 0,
          availability,
        }),
      );
    }
    this.storage.syncWorkspaces(projectId, workspaces);
  }

  private requireProject(projectId: ProjectId): ProjectWithWorkspaces {
    const result = this.storage.listProjects().find(({ project }) => project.id === projectId);
    if (!result) throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
    return result;
  }
}
