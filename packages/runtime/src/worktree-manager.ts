import { randomUUID } from 'node:crypto';
import { mkdir, readdir, realpath, stat } from 'node:fs/promises';
import { homedir } from 'node:os';
import { basename, isAbsolute, join, relative, resolve, sep } from 'node:path';
import { execFile, spawn } from 'node:child_process';
import { promisify } from 'node:util';
import {
  parseProjectCloneRemoteUrl,
  ProjectAddInputSchema,
  ProjectCloneInputSchema,
  ProjectCreateInputSchema,
  ProjectDisplayNameSchema,
  ProjectIdSchema,
  ProjectSchema,
  ProjectUpdateInputSchema,
  WorkspaceCreateInputSchema,
  WorkspaceIdSchema,
  WorkspaceReferenceSearchInputSchema,
  WorkspaceSchema,
  WorkspaceUpdateInputSchema,
  type Project,
  type ProjectAddInput,
  type ProjectAddResult,
  type ProjectCloneInput,
  type ProjectCloneProgressEvent,
  type ProjectCloneProgressPhase,
  type ProjectCreateInput,
  type ProjectId,
  type ProjectWithWorkspaces,
  type Workspace,
  type WorkspaceCreateInput,
  type WorkspaceCreateOptions,
  type WorkspaceCreateReference,
  type WorkspaceCreateResult,
  type WorkspaceId,
  type WorkspaceReferenceSearchInput,
  type WorkspaceReferenceSearchResult,
  type WorkspaceRemoveInspection,
} from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';
import type { RuntimeEventBus } from './event-bus.ts';
import type { ProjectIconCache } from './project-icon-cache.ts';
import type { RuntimeStorage } from './storage.ts';

const execFileAsync = promisify(execFile);
const PROJECT_CLONE_TIMEOUT_MS = 120_000;
const PROJECT_GIT_INIT_TIMEOUT_MS = 30_000;
const PROJECT_GIT_COMMIT_TIMEOUT_MS = 30_000;
const WORKTREE_GIT_TIMEOUT_MS = 60_000;
const GENERATED_WORKSPACE_NAMES = [
  'Badger',
  'Cedar',
  'Dolphin',
  'Falcon',
  'Juniper',
  'Kestrel',
  'Lynx',
  'Maple',
  'Otter',
  'Puffin',
  'Raven',
  'Willow',
] as const;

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
export function createNonInteractiveGitEnvironment(
  baseEnvironment: NodeJS.ProcessEnv = process.env,
): NodeJS.ProcessEnv {
  return {
    ...baseEnvironment,
    GIT_TERMINAL_PROMPT: '0',
    GIT_SSH_COMMAND: 'ssh -o BatchMode=yes',
    LC_ALL: 'C',
  };
}

/** Parses complete carriage-return or newline-delimited Git progress records while retaining a partial tail. */
export function consumeGitCloneProgress(
  previousTail: string,
  chunk: string,
  flush = false,
): GitCloneProgressParseResult {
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
  private readonly workRoot: string;
  private readonly projectIcons?: ProjectIconCache;

  constructor(
    storage: RuntimeStorage,
    events?: Pick<RuntimeEventBus, 'publish'>,
    workRoot = join(homedir(), 'hearth-dev', 'work'),
    projectIcons?: ProjectIconCache,
  ) {
    this.storage = storage;
    this.events = events;
    this.workRoot = workRoot;
    this.projectIcons = projectIcons;
  }

  /** Verifies that a Project exists without exposing mutable storage internals. */
  requireExistingProject(projectId: ProjectId): ProjectWithWorkspaces {
    return this.requireProject(projectId);
  }

  /** Updates a Project label without changing its repository or managed worktree paths. */
  updateProject(input: {
    projectId: ProjectId;
    name: string;
    iconPreference?: Project['iconPreference'];
  }): ProjectWithWorkspaces {
    const parsed = ProjectUpdateInputSchema.parse(input);
    const project = this.storage.getProject(parsed.projectId);
    if (!project)
      throw new HearthRuntimeError(
        'PROJECT_NOT_FOUND',
        `Project ${parsed.projectId} does not exist.`,
      );
    this.storage.updateProjectPresentation(
      parsed.projectId,
      ProjectDisplayNameSchema.parse(parsed.name),
      parsed.iconPreference ?? project.iconPreference,
    );
    return this.requireProject(parsed.projectId);
  }

  /** Returns current Git creation choices after a best-effort remote refresh. */
  async getWorkspaceCreateOptions(projectId: ProjectId): Promise<WorkspaceCreateOptions> {
    this.requireLocalBinding(projectId);
    const project = this.requireGitProject(projectId);
    await this.requireProjectOutsideWorkRoot(project.rootPath);
    let fetchWarning: string | null = null;
    const remotes = await this.optionalGit(project.rootPath, ['remote']);
    if (remotes) {
      try {
        await execFileAsync('git', ['-C', project.rootPath, 'fetch', '--all', '--prune'], {
          env: createNonInteractiveGitEnvironment(),
          timeout: WORKTREE_GIT_TIMEOUT_MS,
          maxBuffer: 1024 * 1024,
        });
      } catch {
        fetchWarning =
          'Remote references could not be refreshed. Local references are still available.';
      }
    }
    const defaultBaseRef = await this.resolveDefaultBaseRef(project.rootPath);
    return {
      suggestedName: await this.suggestWorkspaceName(projectId, project.rootPath),
      defaultBaseRef,
      fetchWarning,
    };
  }

  /** Searches Git references incrementally without materializing an unbounded repository-wide result. */
  async searchWorkspaceReferences(
    input: WorkspaceReferenceSearchInput,
  ): Promise<WorkspaceReferenceSearchResult> {
    const parsed = WorkspaceReferenceSearchInputSchema.parse(input);
    this.requireLocalBinding(parsed.projectId, parsed.bindingId);
    const project = this.requireGitProject(parsed.projectId);
    await this.requireProjectOutsideWorkRoot(project.rootPath);
    const inspection = await this.inspectGit(project.rootPath);
    if (inspection.status !== 'git')
      throw new HearthRuntimeError(
        'NOT_GIT_REPOSITORY',
        'The Project directory is not a Git repository.',
      );
    const checkedOut = new Set(
      inspection.worktrees.flatMap(({ branch }) => (branch ? [branch] : [])),
    );
    return this.readReferencePage(
      project.rootPath,
      parsed.query,
      parsed.cursor,
      parsed.limit,
      checkedOut,
    );
  }

  /** Creates a managed Git worktree and persists its stable user-facing label. */
  async createWorkspace(input: WorkspaceCreateInput): Promise<WorkspaceCreateResult> {
    const parsed = WorkspaceCreateInputSchema.parse(input);
    this.requireLocalBinding(parsed.projectId, parsed.bindingId);
    const project = this.requireGitProject(parsed.projectId);
    await this.requireProjectOutsideWorkRoot(project.rootPath);
    const options = await this.getWorkspaceCreateOptions(parsed.projectId);
    const requestedName = parsed.name ?? options.suggestedName;
    const baseRef = parsed.baseRef ?? options.defaultBaseRef;
    if (!baseRef || baseRef.startsWith('-'))
      throw new HearthRuntimeError(
        'WORKSPACE_BASE_REQUIRED',
        'Choose a valid base branch or reference.',
      );

    const projectRootName = await this.resolveProjectWorkRootName(project.id, project.name);
    const projectWorkRoot = this.ensureInsideWorkRoot(join(this.workRoot, projectRootName));
    await mkdir(projectWorkRoot, { recursive: true });
    const explicitBranch = parsed.branchName;
    if (explicitBranch) await this.validateBranchName(project.rootPath, explicitBranch);

    let effectiveName = this.sanitizeWorkspaceName(requestedName);
    let branchName = explicitBranch ?? effectiveName;
    let targetPath = join(projectWorkRoot, effectiveName);
    if (parsed.reuseExistingBranch) {
      branchName = this.localBranchName(baseRef);
      await this.requireReusableBranch(project.rootPath, branchName);
      targetPath = await this.availableWorkspacePath(projectWorkRoot, effectiveName);
      effectiveName = basename(targetPath);
    } else if (!explicitBranch) {
      ({ effectiveName, branchName, targetPath } = await this.availableWorkspaceIdentity(
        project.rootPath,
        projectWorkRoot,
        effectiveName,
      ));
    } else {
      targetPath = await this.availableWorkspacePath(projectWorkRoot, effectiveName);
      effectiveName = basename(targetPath);
      if (await this.branchExists(project.rootPath, branchName))
        throw new HearthRuntimeError(
          'WORKSPACE_BRANCH_EXISTS',
          `Branch ${branchName} already exists.`,
        );
    }

    this.ensureInsideWorkRoot(targetPath);
    const args = parsed.reuseExistingBranch
      ? ['-C', project.rootPath, 'worktree', 'add', targetPath, branchName]
      : [
          '-C',
          project.rootPath,
          'worktree',
          'add',
          ...(baseRef.startsWith('refs/remotes/') ? ['--track'] : []),
          '-b',
          branchName,
          targetPath,
          baseRef,
        ];
    try {
      await execFileAsync('git', args, {
        env: createNonInteractiveGitEnvironment(),
        timeout: WORKTREE_GIT_TIMEOUT_MS,
        maxBuffer: 4 * 1024 * 1024,
      });
    } catch (error) {
      throw new HearthRuntimeError(
        'WORKSPACE_CREATE_FAILED',
        this.gitErrorMessage(error, 'Git could not create the Workspace.'),
      );
    }
    const createdPath = await realpath(targetPath);
    this.storage.restoreLocalWorkspace(createdPath);
    const synced = await this.syncProject(project.id);
    const created = synced.workspaces.find(({ path }) => resolve(path) === resolve(createdPath));
    if (!created)
      throw new HearthRuntimeError(
        'WORKSPACE_CREATE_FAILED',
        'The created Workspace could not be synchronized.',
      );
    const workspace = this.storage.updateWorkspaceDisplayName(created.id, requestedName.trim());
    return { project: this.requireProject(project.id), workspace, warning: options.fetchWarning };
  }

  /** Updates only the user-facing Workspace label without renaming its branch or directory. */
  updateWorkspace(input: { workspaceId: WorkspaceId; displayName: string }): Workspace {
    const parsed = WorkspaceUpdateInputSchema.parse(input);
    return this.storage.updateWorkspaceDisplayName(parsed.workspaceId, parsed.displayName);
  }

  /** Inspects filesystem safety and branch ancestry without mutating the repository. */
  async inspectWorkspaceRemoval(workspaceId: WorkspaceId): Promise<WorkspaceRemoveInspection> {
    const workspace = this.storage.getWorkspace(workspaceId);
    if (!workspace)
      throw new HearthRuntimeError(
        'WORKSPACE_NOT_FOUND',
        `Workspace ${workspaceId} does not exist.`,
      );
    const project = this.requireGitProject(workspace.projectId);
    const blockers: WorkspaceRemoveInspection['blockers'] = workspace.isMainWorktree
      ? ['main-worktree']
      : [];
    const current = await this.inspectGit(project.rootPath);
    const isRegisteredWorktree =
      current.status === 'git' &&
      current.worktrees.some(({ path }) => resolve(path) === resolve(workspace.path));
    if (
      !workspace.isMainWorktree &&
      workspace.availability === 'available' &&
      isRegisteredWorktree
    ) {
      const status = await execFileAsync(
        'git',
        ['-C', workspace.path, 'status', '--porcelain=v1', '--untracked-files=all'],
        { timeout: WORKTREE_GIT_TIMEOUT_MS, maxBuffer: 4 * 1024 * 1024 },
      ).catch(() => undefined);
      if (!status || status.stdout.trim()) blockers.push('dirty-files');
    }
    const defaultBaseRef = await this.resolveDefaultBaseRef(project.rootPath);
    let mergeStatus: WorkspaceRemoveInspection['mergeStatus'] = 'unknown';
    if (workspace.branch && defaultBaseRef) {
      const merged = await this.isAncestor(
        project.rootPath,
        `refs/heads/${workspace.branch}`,
        defaultBaseRef,
      );
      mergeStatus = merged === undefined ? 'unknown' : merged ? 'merged' : 'unmerged';
    }
    return {
      workspaceId,
      path: workspace.path,
      branch: workspace.branch,
      defaultBaseRef,
      mergeStatus,
      blockers,
    };
  }

  /** Removes application state; filesystem and branch deletion require explicit choices. */
  async removeWorkspace(
    workspaceId: WorkspaceId,
    deleteBranch: boolean,
    deleteWorktree = false,
  ): Promise<{
    deletedBranch: string | null;
    preservedBranch: { branchName: string; head: string | null } | null;
  }> {
    if (deleteBranch && !deleteWorktree)
      throw new HearthRuntimeError(
        'WORKSPACE_REMOVE_BLOCKED',
        'Remove the worktree before deleting its branch.',
      );
    const inspection = await this.inspectWorkspaceRemoval(workspaceId);
    const blockers = inspection.blockers.filter(
      (blocker) => deleteWorktree || blocker !== 'dirty-files',
    );
    if (blockers.length > 0)
      throw new HearthRuntimeError(
        'WORKSPACE_REMOVE_BLOCKED',
        'The Workspace cannot be removed until its blocking state is resolved.',
        false,
        undefined,
        { blockers: inspection.blockers },
      );
    const workspace = this.storage.getWorkspace(workspaceId)!;
    const project = this.requireGitProject(workspace.projectId);
    try {
      const current = await this.inspectGit(project.rootPath);
      if (
        deleteWorktree &&
        current.status === 'git' &&
        current.worktrees.some(({ path }) => resolve(path) === resolve(workspace.path))
      ) {
        await execFileAsync('git', ['-C', project.rootPath, 'worktree', 'remove', workspace.path], {
          timeout: WORKTREE_GIT_TIMEOUT_MS,
          maxBuffer: 4 * 1024 * 1024,
        });
      }
    } catch (error) {
      throw new HearthRuntimeError(
        'WORKSPACE_REMOVE_FAILED',
        this.gitErrorMessage(error, 'Git could not remove the Workspace.'),
      );
    }
    this.storage.removeLocalWorkspace(workspaceId, !deleteWorktree);
    if (!deleteBranch || !workspace.branch) return { deletedBranch: null, preservedBranch: null };
    try {
      await execFileAsync('git', ['-C', project.rootPath, 'branch', '-D', workspace.branch], {
        timeout: WORKTREE_GIT_TIMEOUT_MS,
        maxBuffer: 4 * 1024 * 1024,
      });
      return { deletedBranch: workspace.branch, preservedBranch: null };
    } catch {
      return {
        deletedBranch: null,
        preservedBranch: { branchName: workspace.branch, head: workspace.head },
      };
    }
  }

  /** Removes Hearth-owned Project state while leaving repositories and worktrees on disk. */
  async removeProject(projectId: ProjectId): Promise<ProjectWithWorkspaces[]> {
    if (!this.storage.deleteProject(projectId))
      throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
    await this.projectIcons?.remove(projectId).catch(() => undefined);
    return this.storage.listProjects();
  }

  /** Adds a directory after either detecting its VCS or applying the user's explicit choice. */
  async addProject(input: ProjectAddInput): Promise<ProjectAddResult> {
    const parsed = ProjectAddInputSchema.safeParse(input);
    if (!parsed.success) {
      throw new HearthRuntimeError(
        'INVALID_PROJECT_ADD_INPUT',
        'The Project directory or add mode is invalid.',
      );
    }

    const selectedPath = await this.resolveDirectory(parsed.data.path);
    const detected =
      parsed.data.mode === 'detect' ? await this.inspectGit(selectedPath) : undefined;
    if (
      detected?.status === 'git' &&
      detected.worktrees.slice(1).some(({ path }) => resolve(path) === selectedPath)
    ) {
      const rootPath = await this.resolveDirectory(detected.worktrees[0]!.path);
      const project = this.storage.findProjectByRootPath(rootPath);
      if (project && this.storage.isLocalWorkspaceRemoved(project.id, selectedPath)) {
        // Reopening a retained worktree restores its owner, rather than creating a Project
        // inside the managed directory. Only an exact Git-registered worktree is eligible.
        await this.requireProjectOutsideWorkRoot(rootPath);
        this.storage.restoreLocalWorkspace(selectedPath);
        return {
          status: 'added',
          project: await this.saveGitProjectFromWorktrees(detected.worktrees),
        };
      }
    }
    await this.requireProjectOutsideWorkRoot(selectedPath);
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
        throw new HearthRuntimeError(
          'PROJECT_GIT_INIT_FAILED',
          'Git could not initialize this folder.',
        );
      }
      return { status: 'added', project: await this.saveGitProject(selectedPath) };
    }

    const inspection = detected ?? (await this.inspectGit(selectedPath));
    if (inspection.status !== 'git') {
      return { status: 'confirmation-required', path: selectedPath };
    }
    this.storage.restoreLocalWorkspace(selectedPath);
    return {
      status: 'added',
      project: await this.saveGitProjectFromWorktrees(inspection.worktrees),
    };
  }

  /** Clones an explicitly supported Git remote without exposing credentials or Git diagnostics. */
  async cloneProject(input: ProjectCloneInput): Promise<ProjectWithWorkspaces> {
    const parsed = ProjectCloneInputSchema.safeParse(input);
    if (!parsed.success) {
      throw new HearthRuntimeError(
        'INVALID_PROJECT_CLONE_INPUT',
        'The Git remote or destination is not supported.',
      );
    }

    const remote = parseProjectCloneRemoteUrl(parsed.data.remoteUrl);
    if (!remote) {
      throw new HearthRuntimeError(
        'INVALID_PROJECT_CLONE_INPUT',
        'The repository directory name could not be inferred.',
      );
    }
    const parentPath = await this.resolveProjectParent(
      parsed.data.parentPath,
      'PROJECT_CLONE_DESTINATION_UNAVAILABLE',
    );
    const destinationPath = join(parentPath, remote.directoryName);
    await this.requireProjectOutsideWorkRoot(destinationPath);
    await this.requireEmptyTarget(
      destinationPath,
      'PROJECT_CLONE_DESTINATION_NOT_EMPTY',
      'The clone destination must be an empty directory.',
    );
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
      throw new HearthRuntimeError(
        'INVALID_PROJECT_CREATE_INPUT',
        'The Project name or parent directory is invalid.',
      );
    }
    if (!(await this.isGitExecutableAvailable())) {
      throw new HearthRuntimeError('GIT_UNAVAILABLE', 'Git is required to create a new Project.');
    }
    const environment = createNonInteractiveGitEnvironment();
    await this.requireGitIdentity(environment);
    const parentPath = await this.resolveProjectParent(
      parsed.data.parentPath,
      'PROJECT_CREATE_PARENT_UNAVAILABLE',
    );
    const targetPath = join(parentPath, parsed.data.name);
    await this.requireProjectOutsideWorkRoot(targetPath);
    await this.requireEmptyTarget(
      targetPath,
      'PROJECT_CREATE_TARGET_NOT_EMPTY',
      'The Project target must be an empty directory.',
    );
    try {
      await mkdir(targetPath, { recursive: false });
    } catch (error) {
      if (!this.isAlreadyExistingPath(error)) {
        throw new HearthRuntimeError(
          'PROJECT_CREATE_TARGET_UNAVAILABLE',
          'The Project target cannot be created.',
        );
      }
    }
    try {
      await execFileAsync('git', ['-C', targetPath, 'init'], {
        env: environment,
        timeout: PROJECT_GIT_INIT_TIMEOUT_MS,
        maxBuffer: 1024 * 1024,
      });
      await execFileAsync(
        'git',
        ['-C', targetPath, 'commit', '--allow-empty', '-m', 'Initial commit'],
        {
          env: environment,
          timeout: PROJECT_GIT_COMMIT_TIMEOUT_MS,
          maxBuffer: 1024 * 1024,
        },
      );
    } catch (error) {
      if (this.isGitIdentityError(error)) {
        throw new HearthRuntimeError(
          'PROJECT_CREATE_GIT_IDENTITY_REQUIRED',
          'Git author identity is not configured. Configure user.name and user.email, then try again.',
        );
      }
      throw new HearthRuntimeError(
        'PROJECT_CREATE_FAILED',
        'Git could not initialize the new Project.',
      );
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
        throw new HearthRuntimeError(
          'PROJECT_CREATE_GIT_IDENTITY_REQUIRED',
          'Git author identity is not configured. Configure user.name and user.email, then try again.',
        );
      }
      throw new HearthRuntimeError(
        'PROJECT_CREATE_FAILED',
        'Git could not validate the author identity for the new Project.',
      );
    }
  }

  async syncProject(projectId: ProjectId): Promise<ProjectWithWorkspaces> {
    const project = this.storage.getProject(projectId);
    if (!project)
      throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
    this.requireLocalBinding(projectId);
    const rootPath = await this.resolveDirectory(project.rootPath);
    const inspection = await this.inspectGit(rootPath);
    if (inspection.status === 'git') {
      const gitRootPath = await this.resolveDirectory(inspection.worktrees[0]?.path ?? rootPath);
      this.storage.updateProjectRepositoryMetadata({
        id: project.id,
        rootPath: gitRootPath,
        vcs: 'git',
        updatedAt: new Date().toISOString(),
      });
      await this.sync(project.id, inspection.worktrees);
      return this.requireProject(project.id);
    }
    if (project.vcs === 'git') {
      const code =
        inspection.status === 'git-unavailable' ? 'GIT_UNAVAILABLE' : 'NOT_GIT_REPOSITORY';
      const message =
        inspection.status === 'git-unavailable'
          ? 'Git is not available on this machine.'
          : 'The Project directory is not a Git repository.';
      throw new HearthRuntimeError(code, message);
    }
    this.storage.updateProjectRepositoryMetadata({
      id: project.id,
      rootPath,
      vcs: project.vcs,
      updatedAt: new Date().toISOString(),
    });
    await this.syncFolderWorkspace(project.id, rootPath);
    return this.requireProject(project.id);
  }

  /** Creates and resolves a parent directory after expanding the supported home shorthand. */
  private async resolveProjectParent(parentPath: string, errorCode: string): Promise<string> {
    const expandedPath = parentPath.startsWith('~/')
      ? join(homedir(), parentPath.slice(2))
      : parentPath;
    if (!isAbsolute(expandedPath))
      throw new HearthRuntimeError(errorCode, 'The Project parent directory is invalid.');
    try {
      await mkdir(expandedPath, { recursive: true });
      return await this.resolveDirectory(expandedPath);
    } catch {
      throw new HearthRuntimeError(errorCode, 'The Project parent directory cannot be accessed.');
    }
  }

  /** Allows a missing target or an existing empty directory without overwriting user files. */
  private async requireEmptyTarget(
    targetPath: string,
    errorCode: string,
    message: string,
  ): Promise<void> {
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
      const expanded =
        inputPath === '~'
          ? homedir()
          : inputPath.startsWith('~/')
            ? join(homedir(), inputPath.slice(2))
            : inputPath;
      const resolvedPath = await realpath(expanded);
      if (!(await stat(resolvedPath)).isDirectory()) throw new Error('Not a directory.');
      return resolvedPath;
    } catch {
      throw new HearthRuntimeError(
        'PROJECT_PATH_UNAVAILABLE',
        'The selected Project directory cannot be accessed.',
      );
    }
  }

  /** Distinguishes a normal non-repository result from a missing Git executable. */
  private async inspectGit(selectedPath: string): Promise<GitInspection> {
    try {
      const { stdout } = await execFileAsync(
        'git',
        ['-C', selectedPath, 'worktree', 'list', '--porcelain'],
        { maxBuffer: 1024 * 1024 },
      );
      const worktrees = this.parse(stdout);
      return worktrees.length > 0 ? { status: 'git', worktrees } : { status: 'not-git' };
    } catch (error) {
      return this.isMissingExecutable(error)
        ? { status: 'git-unavailable' }
        : { status: 'not-git' };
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
    return Boolean(
      error && typeof error === 'object' && 'code' in error && error.code === 'ENOENT',
    );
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
      child.once('error', () =>
        finish(
          new HearthRuntimeError('PROJECT_CLONE_FAILED', 'Git could not clone the repository.'),
        ),
      );
      child.once('close', (code, signal) => {
        if (code === 0 && signal === null) {
          finish();
        } else {
          finish(
            new HearthRuntimeError('PROJECT_CLONE_FAILED', 'Git could not clone the repository.'),
          );
        }
      });
    });
  }

  private publishCloneProgress(
    operationId: ProjectCloneProgressEvent['operationId'],
    phase: ProjectCloneProgressPhase,
    percent: number,
  ): void {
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
    return Boolean(
      error && typeof error === 'object' && 'code' in error && error.code === 'EEXIST',
    );
  }

  private isGitIdentityError(error: unknown): boolean {
    const stderr =
      error && typeof error === 'object' && 'stderr' in error ? String(error.stderr) : '';
    const message = error instanceof Error ? error.message : '';
    return /Please tell me who you are|user\.name|user\.email|Author identity unknown|empty ident name|unable to auto-detect email address/i.test(
      `${message}\n${stderr}`,
    );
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
      throw new HearthRuntimeError(
        'NOT_GIT_REPOSITORY',
        'The Project directory is not a Git repository.',
      );
    }
    return this.saveGitProjectFromWorktrees(inspection.worktrees);
  }

  private async saveGitProjectFromWorktrees(
    worktrees: readonly WorktreeRecord[],
  ): Promise<ProjectWithWorkspaces> {
    const rootPath = await this.resolveDirectory(worktrees[0]?.path ?? '');
    await this.requireProjectOutsideWorkRoot(rootPath);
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
    if (existing) this.storage.updateProjectRepositoryMetadata(project);
    else {
      this.storage.saveProject(project);
      await this.captureInitialIcon(project);
    }
    await this.sync(project.id, worktrees);
    return this.requireProject(project.id);
  }

  /** Persists a non-Git Project with one root Workspace. */
  private async saveFolderProject(rootPath: string): Promise<ProjectWithWorkspaces> {
    await this.requireProjectOutsideWorkRoot(rootPath);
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
    if (existing) this.storage.updateProjectRepositoryMetadata(project);
    else {
      this.storage.saveProject(project);
      await this.captureInitialIcon(project);
    }
    await this.syncFolderWorkspace(project.id, rootPath);
    return this.requireProject(project.id);
  }

  private async syncFolderWorkspace(projectId: ProjectId, rootPath: string): Promise<void> {
    const existing = this.storage.findWorkspaceByPath(rootPath);
    this.storage.syncWorkspaces(projectId, [
      WorkspaceSchema.parse({
        id: existing?.id ?? WorkspaceIdSchema.parse(randomUUID()),
        projectId,
        path: rootPath,
        branch: null,
        head: null,
        isMainWorktree: true,
        availability: 'available',
      }),
    ]);
  }

  /** Captures one best-effort automatic icon snapshot without making Project creation fail. */
  private async captureInitialIcon(project: Project): Promise<void> {
    if (!this.projectIcons) return;
    try {
      this.storage.updateProjectAutomaticIcon(
        project.id,
        await this.projectIcons.discoverAndWrite(project),
      );
    } catch {
      await this.projectIcons.remove(project.id).catch(() => undefined);
      this.storage.updateProjectAutomaticIcon(project.id, null);
    }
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
      if (index !== 0 && this.storage.isLocalWorkspaceRemoved(projectId, normalizedPath)) continue;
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

  /** Resolves and reserves a stable Project directory segment under the managed work root. */
  private async resolveProjectWorkRootName(
    projectId: ProjectId,
    projectName: string,
  ): Promise<string> {
    const stored = this.storage.getProjectWorkRootName(projectId);
    if (stored) return stored;
    const base = this.sanitizeWorkspaceName(projectName);
    const workspaces = this.storage.listWorkspaces(projectId);
    for (let suffix = 1; suffix < 10_000; suffix += 1) {
      const candidate = suffix === 1 ? base : `${base}-${suffix}`;
      const candidatePath = join(this.workRoot, candidate);
      const ownsExistingPath = workspaces.some(({ path }) =>
        resolve(path).startsWith(`${resolve(candidatePath)}${sep}`),
      );
      if (
        !this.storage.projectWorkRootNameExists(candidate, projectId) &&
        (ownsExistingPath || !(await this.pathExists(candidatePath)))
      ) {
        this.storage.setProjectWorkRootName(projectId, candidate);
        return candidate;
      }
    }
    throw new HearthRuntimeError(
      'WORKSPACE_PATH_UNAVAILABLE',
      'A Project work directory could not be allocated.',
    );
  }

  /** Converts a label into one portable Git branch and directory segment. */
  private sanitizeWorkspaceName(input: string): string {
    const value = input
      .trim()
      .replace(/[^\p{L}\p{N}._-]+/gu, '-')
      .replace(/-+/g, '-')
      .replace(/\.{2,}/g, '.')
      .replace(/^[.-]+|[.-]+$/g, '')
      .slice(0, 120);
    if (!value || value === '.' || value === '..')
      throw new HearthRuntimeError('INVALID_WORKSPACE_NAME', 'Enter a valid Workspace name.');
    return value;
  }

  private async suggestWorkspaceName(projectId: ProjectId, projectRoot: string): Promise<string> {
    const occupied = new Set(
      this.storage
        .listWorkspaces(projectId)
        .flatMap(({ branch, displayName }) =>
          [branch, displayName].filter((value): value is string => Boolean(value)),
        )
        .map((value) => value.toLocaleLowerCase()),
    );
    for (const name of GENERATED_WORKSPACE_NAMES) {
      if (!occupied.has(name.toLocaleLowerCase()) && !(await this.branchExists(projectRoot, name)))
        return name;
    }
    for (let suffix = 2; suffix < 10_000; suffix += 1) {
      const name = `${GENERATED_WORKSPACE_NAMES[(suffix - 2) % GENERATED_WORKSPACE_NAMES.length]}-${Math.floor((suffix - 2) / GENERATED_WORKSPACE_NAMES.length) + 2}`;
      if (!occupied.has(name.toLocaleLowerCase()) && !(await this.branchExists(projectRoot, name)))
        return name;
    }
    return `Workspace-${Date.now()}`;
  }

  /** Rejects Projects that would contain or be contained by the managed Workspace directory. */
  private async requireProjectOutsideWorkRoot(projectPath: string): Promise<void> {
    const project = await this.canonicalizePath(projectPath);
    const workRoot = await this.canonicalizePath(this.workRoot);
    const projectToWorkRoot = relative(project, workRoot);
    const workRootToProject = relative(workRoot, project);
    const overlaps =
      projectToWorkRoot === '' ||
      (!isAbsolute(projectToWorkRoot) &&
        projectToWorkRoot !== '..' &&
        !projectToWorkRoot.startsWith(`..${sep}`)) ||
      (!isAbsolute(workRootToProject) &&
        workRootToProject !== '..' &&
        !workRootToProject.startsWith(`..${sep}`));
    if (overlaps) {
      throw new HearthRuntimeError(
        'PROJECT_PATH_OVERLAPS_WORK_ROOT',
        `The selected Project overlaps the managed Workspace directory at ${workRoot}. Choose a Project directory outside that path.`,
      );
    }
  }

  /** Resolves existing path prefixes so symlink aliases cannot bypass containment checks. */
  private async canonicalizePath(inputPath: string): Promise<string> {
    let current = resolve(inputPath);
    const missingSegments: string[] = [];
    while (true) {
      try {
        return join(await realpath(current), ...missingSegments.reverse());
      } catch {
        const parent = resolve(current, '..');
        if (parent === current) return resolve(inputPath);
        missingSegments.push(basename(current));
        current = parent;
      }
    }
  }

  /** Reads one cursor-based page while terminating Git output after the page boundary is known. */
  private readReferencePage(
    root: string,
    query: string,
    cursor: string | null,
    limit: number,
    checkedOut: ReadonlySet<string>,
  ): Promise<WorkspaceReferenceSearchResult> {
    return new Promise((resolvePage, rejectPage) => {
      const child = spawn(
        'git',
        [
          '-C',
          root,
          'for-each-ref',
          '--sort=refname',
          '--format=%(refname)%00%(refname:short)',
          'refs/heads',
          'refs/remotes',
        ],
        {
          env: createNonInteractiveGitEnvironment(),
          stdio: ['ignore', 'pipe', 'ignore'],
        },
      );
      const normalizedQuery = query.toLocaleLowerCase();
      const references: WorkspaceCreateReference[] = [];
      let tail = '';
      let nextCursor: string | null = null;
      let stoppedAtPageBoundary = false;
      let settled = false;

      const finish = (error?: Error) => {
        if (settled) return;
        settled = true;
        clearTimeout(timeout);
        if (error) rejectPage(error);
        else resolvePage({ references, nextCursor });
      };
      const acceptLine = (line: string) => {
        const [fullName, name] = line.split('\0');
        if (!fullName || !name || fullName.endsWith('/HEAD')) return;
        if (cursor && Buffer.compare(Buffer.from(fullName), Buffer.from(cursor)) <= 0) return;
        if (normalizedQuery && !name.toLocaleLowerCase().includes(normalizedQuery)) return;
        if (references.length === limit) {
          nextCursor = references.at(-1)?.fullName ?? null;
          stoppedAtPageBoundary = true;
          child.kill('SIGTERM');
          return;
        }
        const kind = fullName.startsWith('refs/remotes/')
          ? ('remote' as const)
          : ('local' as const);
        references.push({
          name,
          fullName,
          kind,
          checkedOut: kind === 'local' && checkedOut.has(name),
        });
      };
      const timeout = setTimeout(() => {
        child.kill('SIGKILL');
        finish(
          new HearthRuntimeError(
            'WORKSPACE_REFERENCE_SEARCH_FAILED',
            'Git reference search timed out.',
          ),
        );
      }, WORKTREE_GIT_TIMEOUT_MS);

      child.stdout.setEncoding('utf8');
      child.stdout.on('data', (chunk: string) => {
        if (stoppedAtPageBoundary) return;
        const lines = `${tail}${chunk}`.split(/\r?\n/);
        tail = lines.pop() ?? '';
        for (const line of lines) {
          acceptLine(line);
          if (stoppedAtPageBoundary) break;
        }
      });
      child.once('error', () =>
        finish(
          new HearthRuntimeError(
            'WORKSPACE_REFERENCE_SEARCH_FAILED',
            'Git references could not be searched.',
          ),
        ),
      );
      child.once('close', (code) => {
        if (!stoppedAtPageBoundary && tail) acceptLine(tail);
        if (code === 0 || stoppedAtPageBoundary) finish();
        else
          finish(
            new HearthRuntimeError(
              'WORKSPACE_REFERENCE_SEARCH_FAILED',
              'Git references could not be searched.',
            ),
          );
      });
    });
  }

  private ensureInsideWorkRoot(targetPath: string): string {
    const root = resolve(this.workRoot);
    const target = resolve(targetPath);
    const rel = relative(root, target);
    if (isAbsolute(rel) || rel === '..' || rel.startsWith(`..${sep}`))
      throw new HearthRuntimeError(
        'INVALID_WORKSPACE_PATH',
        'The Workspace path must stay inside the managed work directory.',
      );
    return target;
  }

  private async availableWorkspacePath(projectRoot: string, base: string): Promise<string> {
    for (let suffix = 1; suffix < 10_000; suffix += 1) {
      const name = suffix === 1 ? base : `${base}-${suffix}`;
      const target = this.ensureInsideWorkRoot(join(projectRoot, name));
      if (!(await this.pathExists(target))) return target;
    }
    throw new HearthRuntimeError(
      'WORKSPACE_PATH_UNAVAILABLE',
      'A Workspace directory could not be allocated.',
    );
  }

  private async availableWorkspaceIdentity(
    root: string,
    projectRoot: string,
    base: string,
  ): Promise<{ effectiveName: string; branchName: string; targetPath: string }> {
    for (let suffix = 1; suffix < 10_000; suffix += 1) {
      const effectiveName = suffix === 1 ? base : `${base}-${suffix}`;
      const targetPath = this.ensureInsideWorkRoot(join(projectRoot, effectiveName));
      if (!(await this.pathExists(targetPath)) && !(await this.branchExists(root, effectiveName)))
        return { effectiveName, branchName: effectiveName, targetPath };
    }
    throw new HearthRuntimeError(
      'WORKSPACE_IDENTITY_UNAVAILABLE',
      'A unique Workspace name could not be allocated.',
    );
  }

  private async pathExists(path: string): Promise<boolean> {
    try {
      await stat(path);
      return true;
    } catch (error) {
      if (error && typeof error === 'object' && 'code' in error && error.code === 'ENOENT')
        return false;
      return true;
    }
  }

  private async validateBranchName(root: string, branch: string): Promise<void> {
    try {
      await execFileAsync('git', ['-C', root, 'check-ref-format', '--branch', branch], {
        timeout: 5_000,
        maxBuffer: 64 * 1024,
      });
    } catch {
      throw new HearthRuntimeError('INVALID_WORKSPACE_BRANCH', 'Enter a valid Git branch name.');
    }
  }

  private async branchExists(root: string, branch: string): Promise<boolean> {
    try {
      await execFileAsync(
        'git',
        ['-C', root, 'show-ref', '--verify', '--quiet', `refs/heads/${branch}`],
        { timeout: 5_000, maxBuffer: 64 * 1024 },
      );
      return true;
    } catch {
      return false;
    }
  }

  private localBranchName(ref: string): string {
    if (ref.startsWith('refs/heads/')) return ref.slice('refs/heads/'.length);
    if (!ref.startsWith('refs/') && !ref.includes('..') && !ref.startsWith('-')) return ref;
    throw new HearthRuntimeError(
      'WORKSPACE_BRANCH_REUSE_INVALID',
      'Only a local branch can be reused.',
    );
  }

  private async requireReusableBranch(root: string, branch: string): Promise<void> {
    await this.validateBranchName(root, branch);
    if (!(await this.branchExists(root, branch)))
      throw new HearthRuntimeError(
        'WORKSPACE_BRANCH_REUSE_INVALID',
        'Only an existing local branch can be reused.',
      );
    const inspection = await this.inspectGit(root);
    if (
      inspection.status === 'git' &&
      inspection.worktrees.some(({ branch: checkedOutBranch }) => checkedOutBranch === branch)
    ) {
      throw new HearthRuntimeError(
        'WORKSPACE_BRANCH_CHECKED_OUT',
        'The selected branch is already checked out in another Workspace.',
      );
    }
  }

  private async resolveDefaultBaseRef(root: string): Promise<string | null> {
    const origin = await this.optionalGit(root, [
      'symbolic-ref',
      '--quiet',
      'refs/remotes/origin/HEAD',
    ]);
    if (origin) return origin;
    const remote = await this.optionalGit(root, [
      'for-each-ref',
      '--format=%(symref)',
      'refs/remotes/*/HEAD',
    ]);
    const firstRemote = remote?.split(/\r?\n/).find(Boolean);
    if (firstRemote) return firstRemote;
    const local = await this.optionalGit(root, ['symbolic-ref', '--quiet', 'HEAD']);
    return local ?? (await this.optionalGit(root, ['rev-parse', '--verify', 'HEAD']));
  }

  private async optionalGit(root: string, args: string[]): Promise<string | null> {
    try {
      const { stdout } = await execFileAsync('git', ['-C', root, ...args], {
        timeout: WORKTREE_GIT_TIMEOUT_MS,
        maxBuffer: 1024 * 1024,
      });
      return stdout.trim() || null;
    } catch {
      return null;
    }
  }

  private async isAncestor(
    root: string,
    ancestor: string,
    target: string,
  ): Promise<boolean | undefined> {
    try {
      await execFileAsync('git', ['-C', root, 'merge-base', '--is-ancestor', ancestor, target], {
        timeout: WORKTREE_GIT_TIMEOUT_MS,
        maxBuffer: 64 * 1024,
      });
      return true;
    } catch (error) {
      if (error && typeof error === 'object' && 'code' in error && error.code === 1) return false;
      return undefined;
    }
  }

  private requireGitProject(projectId: ProjectId): Project {
    const project = this.storage.getProject(projectId);
    if (!project)
      throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
    if (project.vcs !== 'git')
      throw new HearthRuntimeError(
        'NOT_GIT_REPOSITORY',
        'Workspace creation requires a Git Project.',
      );
    return project;
  }

  /** Local worktree commands must never accept a remote or cross-Project binding. */
  private requireLocalBinding(
    projectId: ProjectId,
    bindingId?: import('@hearth/contracts').ProjectHostBindingId,
  ): void {
    const binding = bindingId
      ? this.storage.getProjectHostBinding(bindingId)
      : this.storage.getLocalProjectBinding(projectId);
    if (!binding || binding.projectId !== projectId)
      throw new HearthRuntimeError(
        'PROJECT_HOST_NOT_FOUND',
        'The Project host binding does not exist.',
      );
    if (binding.host.kind !== 'local')
      throw new HearthRuntimeError(
        'REMOTE_EXECUTION_REQUIRED',
        'Workspace creation must run on its SSH host.',
        true,
      );
  }

  private gitErrorMessage(error: unknown, fallback: string): string {
    if (error && typeof error === 'object' && 'stderr' in error) {
      const stderr = String(error.stderr).trim();
      if (stderr) return stderr.slice(0, 2_000);
    }
    return fallback;
  }

  private requireProject(projectId: ProjectId): ProjectWithWorkspaces {
    const result = this.storage.listProjects().find(({ project }) => project.id === projectId);
    if (!result)
      throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
    return result;
  }
}
