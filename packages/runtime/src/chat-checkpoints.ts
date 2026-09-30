import { createHash, randomUUID } from 'node:crypto';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import {
  chmod,
  lstat,
  mkdir,
  readFile,
  readdir,
  readlink,
  realpath,
  rename,
  stat,
  symlink,
  unlink,
  writeFile,
} from 'node:fs/promises';
import { dirname, isAbsolute, join, relative, resolve } from 'node:path';
import {
  FileRelativePathSchema,
  GitDiffResultSchema,
  type ChatMessageId,
  type ChatTurnFileChange,
  type GitDiffResult,
  type ThreadId,
  type WorkspaceId,
} from '@hearth/contracts';
import type { RuntimeStorage } from './storage.ts';
import { HearthRuntimeError } from './errors.ts';

const run = promisify(execFile);
const DIFF_LIMIT = 6_000_000;
type LegacyFileState = { hash: string; mode: number; kind: 'file' | 'link' };
type LegacyFileTree = Record<string, LegacyFileState>;
type GitFileState = { oid: string; mode: string; permissions?: number; raw?: boolean };
type GitSnapshot = {
  kind: 'git';
  ref: string;
  commit: string;
  raw?: boolean;
  permissions?: Record<string, number>;
};
type CheckpointSnapshot = LegacyFileTree | GitSnapshot;
type RestoreMap = Record<string, GitFileState | null>;
interface CheckpointOperation {
  phase: 'prepared' | 'native-done';
  paths: string[];
  backup: CheckpointSnapshot;
  restore?: LegacyFileTree | RestoreMap;
}

/** Durable coordination record for a native conversation and its corresponding file baseline. */
export interface ChatCheckpoint {
  version?: 2 | 3;
  messageId: ChatMessageId;
  threadId: ThreadId;
  workspaceId: WorkspaceId;
  ordinal: number;
  before: CheckpointSnapshot;
  after?: CheckpointSnapshot;
  files?: ChatTurnFileChange[];
  summaryFailed?: boolean;
  truncated?: boolean;
  overlapped?: boolean;
  native: Record<string, unknown>;
  operation?: CheckpointOperation;
  /** File-only recovery journal, independent of native conversation rollback. */
  fileUndo?: {
    phase: 'prepared' | 'rolling-back' | 'done';
    operation: CheckpointOperation;
    completedAt?: string;
    lastError?: string;
  };
}

function isGitSnapshot(value: CheckpointSnapshot | undefined): value is GitSnapshot {
  return value?.kind === 'git' && typeof value.ref === 'string' && typeof value.commit === 'string';
}

function isRestoreMap(value: CheckpointOperation['restore']): value is RestoreMap {
  return (
    Boolean(value) &&
    Object.values(value!).every(
      (entry) => entry === null || typeof (entry as GitFileState).oid === 'string',
    )
  );
}

function sameState(
  left: GitFileState | undefined | null,
  right: GitFileState | undefined | null,
): boolean {
  const permissionsMatch =
    left?.permissions === undefined ||
    right?.permissions === undefined ||
    left.permissions === right.permissions;
  return (
    (left?.oid ?? null) === (right?.oid ?? null) &&
    (left?.mode ?? null) === (right?.mode ?? null) &&
    permissionsMatch
  );
}

/** Stores complete Turn boundaries as hidden Git refs while preserving Provider rollback state. */
export class ChatCheckpoints {
  private readonly directory: string;
  private readonly storage: RuntimeStorage;
  private readonly owner: string;

  constructor(directory: string, storage: RuntimeStorage) {
    this.directory = directory;
    this.storage = storage;
    this.owner = createHash('sha256').update(resolve(directory)).digest('hex').slice(0, 16);
  }

  /** Migrates legacy snapshots before summaries or recovery depend on them. */
  async backfill(): Promise<void> {
    for (const checkpoint of this.storage.listChatCheckpoints()) {
      const workspace = this.storage.getWorkspace(checkpoint.workspaceId);
      if (!workspace || workspace.availability !== 'available') continue;
      try {
        const migrated = await this.migrate(checkpoint, workspace.path);
        const files =
          migrated.after && !migrated.files
            ? await this.summarize(
                migrated.before as GitSnapshot,
                migrated.after as GitSnapshot,
                workspace.path,
              )
            : migrated.files;
        this.storage.saveChatCheckpoint({
          ...migrated,
          ...(files
            ? {
                files: files.slice(0, 1_000),
                truncated: files.length > 1_000 || migrated.truncated,
              }
            : {}),
        });
      } catch {
        // A damaged legacy checkpoint must not prevent Runtime startup.
      }
    }
  }

  /** Removes unreferenced legacy blobs and application-owned Git refs. */
  async collect(): Promise<void> {
    const checkpoints = this.storage.listChatCheckpoints();
    const retainedBlobs = new Set(
      checkpoints.flatMap((point) =>
        [point.before, point.after, point.operation?.backup, point.operation?.restore].flatMap(
          (value) => {
            if (
              !value ||
              isGitSnapshot(value as CheckpointSnapshot) ||
              isRestoreMap(value as CheckpointOperation['restore'])
            )
              return [];
            return Object.values(value as LegacyFileTree).map((file) => file.hash);
          },
        ),
      ),
    );
    const files = await readdir(this.directory, { withFileTypes: true }).catch(
      (error: NodeJS.ErrnoException) => {
        if (error.code === 'ENOENT') return [];
        throw error;
      },
    );
    for (const file of files) {
      if (!file.isFile() || !/^[a-f0-9]{64}$/.test(file.name) || retainedBlobs.has(file.name))
        continue;
      const path = join(this.directory, file.name);
      if ((await stat(path)).mtimeMs < Date.now() - 86_400_000) await unlink(path);
    }
    const retainedRefs = new Set(
      checkpoints.flatMap((checkpoint) =>
        [
          checkpoint.before,
          checkpoint.after,
          checkpoint.operation?.backup,
          checkpoint.fileUndo?.operation.backup,
        ].flatMap((value) =>
          isGitSnapshot(value as CheckpointSnapshot) ? [(value as GitSnapshot).ref] : [],
        ),
      ),
    );
    const visited = new Set<string>();
    const workspaces = this.storage
      .listProjects()
      .flatMap(({ workspaces: projectWorkspaces }) => projectWorkspaces);
    for (const workspace of workspaces) {
      if (workspace.availability !== 'available' || visited.has(workspace.path)) continue;
      visited.add(workspace.path);
      try {
        const root = await this.root(workspace.path);
        const refs = await this.git(root, [
          'for-each-ref',
          '--format=%(refname)',
          `refs/hearth/checkpoints/${this.owner}/`,
        ]);
        for (const ref of refs.stdout.split('\n').filter(Boolean))
          if (!retainedRefs.has(ref)) await this.git(root, ['update-ref', '-d', ref]);
      } catch {
        // Cleanup is best effort and must not block conversation recovery.
      }
    }
  }

  /** Deletes refs after their conversation rows have been removed successfully. */
  async release(checkpoints: readonly ChatCheckpoint[], cwd: string): Promise<void> {
    const root = await this.root(cwd);
    const refs = new Set(
      checkpoints.flatMap((checkpoint) =>
        [
          checkpoint.before,
          checkpoint.after,
          checkpoint.operation?.backup,
          checkpoint.fileUndo?.operation.backup,
        ].flatMap((value) =>
          isGitSnapshot(value as CheckpointSnapshot) ? [(value as GitSnapshot).ref] : [],
        ),
      ),
    );
    for (const ref of refs) await this.git(root, ['update-ref', '-d', ref]);
  }

  /** Saves the pre-turn Git boundary after the native boundary is available. */
  async begin(input: Omit<ChatCheckpoint, 'before'>, cwd: string): Promise<void> {
    this.storage.saveChatCheckpoint({
      ...input,
      version: 3,
      before: await this.capture(cwd, this.ref(input, 'before')),
    });
  }

  /** Finalizes the Git boundary and derives the Turn's net file changes. */
  async finish(messageId: ChatMessageId, cwd: string): Promise<void> {
    const stored = this.storage.getChatCheckpoint(messageId);
    if (!stored || (stored.after && stored.files !== undefined)) return;
    const checkpoint = await this.migrate(stored, cwd);
    const exact = (checkpoint.before as GitSnapshot).raw === true;
    const after =
      (checkpoint.after as GitSnapshot | undefined) ??
      (await this.capture(cwd, this.ref(checkpoint, 'after'), exact));
    // Persist the immutable boundary before summarizing so retries cannot capture later edits.
    this.storage.saveChatCheckpoint({ ...checkpoint, after });
    const files = await this.summarize(checkpoint.before as GitSnapshot, after, cwd);
    this.storage.saveChatCheckpoint({
      ...checkpoint,
      version: exact ? 3 : 2,
      after,
      files: files.slice(0, 1_000),
      truncated: files.length > 1_000,
      summaryFailed: false,
    });
  }

  /** Reads complete old and new file contents from immutable checkpoint commits. */
  async diff(
    workspaceId: WorkspaceId,
    threadId: ThreadId,
    messageId: ChatMessageId,
    path: string,
    previousPath?: string,
  ): Promise<GitDiffResult> {
    const stored = this.storage.getChatCheckpoint(messageId);
    const workspace = this.storage.getWorkspace(workspaceId);
    if (
      !stored?.after ||
      stored.threadId !== threadId ||
      stored.workspaceId !== workspaceId ||
      !workspace
    )
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_UNAVAILABLE',
        'The selected file checkpoint is unavailable.',
      );
    const checkpoint = await this.migrate(stored, workspace.path);
    const nextPath = FileRelativePathSchema.parse(path);
    const oldPath = FileRelativePathSchema.parse(previousPath ?? path);
    const before = await this.readFileState(
      workspace.path,
      checkpoint.before as GitSnapshot,
      oldPath,
    );
    const after = await this.readFileState(
      workspace.path,
      checkpoint.after as GitSnapshot,
      nextPath,
    );
    if (!before && !after) return GitDiffResultSchema.parse({ path: nextPath, state: 'missing' });
    const [original, modified] = await Promise.all([
      before ? this.readGitBlob(workspace.path, before.oid) : undefined,
      after ? this.readGitBlob(workspace.path, after.oid) : undefined,
    ]);
    if (original?.includes(0) || modified?.includes(0))
      return GitDiffResultSchema.parse({ path: nextPath, state: 'binary' });
    if ((original?.length ?? 0) + (modified?.length ?? 0) > DIFF_LIMIT)
      return GitDiffResultSchema.parse({ path: nextPath, state: 'too-large' });
    return GitDiffResultSchema.parse({
      path: nextPath,
      state: 'text',
      original: original?.toString('utf8') ?? '',
      modified: modified?.toString('utf8') ?? '',
    });
  }

  /** Previews only this Turn's paths; later edits to those paths are conflicts. */
  async previewFileUndo(messageId: ChatMessageId, cwd: string) {
    const stored = this.storage.getChatCheckpoint(messageId);
    if (
      !stored?.after ||
      stored.overlapped ||
      stored.operation ||
      stored.fileUndo?.phase === 'done'
    )
      throw new HearthRuntimeError('CHAT_CHECKPOINT_UNAVAILABLE', 'This Turn cannot be undone.');
    const checkpoint = await this.migrate(stored, cwd);
    const paths =
      checkpoint.fileUndo?.operation.paths ??
      (await this.changedPaths(
        cwd,
        checkpoint.before as GitSnapshot,
        checkpoint.after as GitSnapshot,
      ));
    const root = await this.root(cwd);
    const conflicts: string[] = [];
    for (const path of paths) {
      const current = await this.readWorkingState(root, path);
      const expected = await this.readFileState(root, checkpoint.after as GitSnapshot, path);
      const desired = await this.readFileState(root, checkpoint.before as GitSnapshot, path);
      const recovery = checkpoint.fileUndo;
      // An interrupted operation may already have restored some paths. A fresh request may not.
      if (
        !(await this.workingStateMatches(root, path, current, expected ?? null)) &&
        !(recovery && (await this.workingStateMatches(root, path, current, desired ?? null)))
      )
        conflicts.push(path);
    }
    return { checkpoint, paths, conflicts };
  }

  /** Journals before writing and rolls back partial writes without changing chat history or index. */
  async undoFiles(messageId: ChatMessageId, cwd: string): Promise<void> {
    const preview = await this.previewFileUndo(messageId, cwd);
    if (preview.conflicts.length)
      throw new HearthRuntimeError(
        'CHAT_REVERT_CONFLICT',
        `Files changed: ${preview.conflicts.join(', ')}`,
      );
    let checkpoint = preview.checkpoint;
    if (!checkpoint.fileUndo) {
      const restore: RestoreMap = {};
      for (const path of preview.paths)
        restore[path] =
          (await this.readFileState(cwd, checkpoint.before as GitSnapshot, path)) ?? null;
      const backup = await this.capture(cwd, this.ref(checkpoint, 'recovery'));
      for (const path of preview.paths) {
        const captured = await this.readFileState(cwd, backup, path);
        const expected = await this.readFileState(cwd, checkpoint.after as GitSnapshot, path);
        if (!sameState(captured, expected))
          throw new HearthRuntimeError(
            'CHAT_REVERT_CONFLICT',
            `File changed during preparation: ${path}`,
          );
      }
      checkpoint = {
        ...checkpoint,
        fileUndo: {
          phase: 'prepared',
          operation: { phase: 'prepared', paths: preview.paths, backup, restore },
        },
      };
      this.storage.saveChatCheckpoint(checkpoint);
    }
    const operation = checkpoint.fileUndo!.operation;
    const rollback = async () => {
      const restore: RestoreMap = {};
      for (const path of operation.paths)
        restore[path] =
          (await this.readFileState(cwd, operation.backup as GitSnapshot, path)) ?? null;
      await this.restoreFiles(cwd, {
        ...checkpoint,
        operation: { ...operation, backup: checkpoint.before, restore },
      });
      const clean = { ...checkpoint, fileUndo: undefined };
      this.storage.saveChatCheckpoint(clean);
    };
    if (checkpoint.fileUndo!.phase === 'rolling-back') {
      await rollback();
      return this.undoFiles(messageId, cwd);
    }
    try {
      await this.restoreFiles(cwd, { ...checkpoint, operation });
      this.storage.saveChatCheckpoint({
        ...checkpoint,
        fileUndo: { ...checkpoint.fileUndo!, phase: 'done', completedAt: new Date().toISOString() },
      });
    } catch (error) {
      checkpoint.fileUndo!.phase = 'rolling-back';
      this.storage.saveChatCheckpoint(checkpoint);
      try {
        await rollback();
      } catch (rollbackError) {
        checkpoint.fileUndo!.lastError = String(rollbackError);
        this.storage.saveChatCheckpoint(checkpoint);
        throw new HearthRuntimeError(
          'CHAT_UNDO_RECOVERY_PENDING',
          `File restore needs recovery: ${String(rollbackError)}`,
        );
      }
      throw error;
    }
  }

  /** Builds a safe rollback preview across the selected Turn and every later Turn. */
  async preview(
    messageId: ChatMessageId,
    cwd: string,
  ): Promise<{ checkpoint: ChatCheckpoint; paths: string[]; conflicts: string[] }> {
    const stored = this.storage.getChatCheckpoint(messageId);
    if (!stored?.after || stored.overlapped)
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_UNAVAILABLE',
        'This message has no exclusive completed file checkpoint.',
      );
    const all = this.storage
      .listChatCheckpoints(stored.threadId)
      .filter((item) => item.ordinal >= stored.ordinal);
    if (all.some((item) => !item.after || item.overlapped))
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_PENDING',
        'The selected history includes incomplete or overlapping Workspace changes.',
      );
    const points: ChatCheckpoint[] = [];
    for (const item of all) points.push(await this.migrate(item, cwd));
    const expected = new Map<string, GitFileState | null>();
    const restore: RestoreMap = {};
    const conflicts = new Set<string>();
    const root = await this.root(cwd);
    for (const point of points) {
      for (const path of await this.changedPaths(
        cwd,
        point.before as GitSnapshot,
        point.after as GitSnapshot,
      )) {
        const previous = await this.readFileState(cwd, point.before as GitSnapshot, path);
        if (expected.has(path) && !sameState(previous, expected.get(path))) conflicts.add(path);
        if (!(path in restore)) restore[path] = previous ?? null;
        expected.set(
          path,
          (await this.readFileState(cwd, point.after as GitSnapshot, path)) ?? null,
        );
      }
    }
    const preparedOperation = points[0]!.operation;
    const preparedRestore = isRestoreMap(preparedOperation?.restore)
      ? preparedOperation.restore
      : undefined;
    const paths = preparedOperation?.paths ?? [...expected.keys()].sort();
    const backup = isGitSnapshot(preparedOperation?.backup)
      ? preparedOperation.backup
      : await this.capture(cwd, this.ref(stored, 'recovery'));
    for (const path of paths) {
      const current = await this.readWorkingState(root, path);
      const desired = preparedRestore ? (preparedRestore[path] ?? null) : (restore[path] ?? null);
      if (
        !(await this.workingStateMatches(root, path, current, expected.get(path) ?? null)) &&
        !(await this.workingStateMatches(root, path, current, desired))
      )
        conflicts.add(path);
    }
    const checkpoint: ChatCheckpoint = {
      ...points[0]!,
      ...(preparedOperation ? {} : { operation: { phase: 'prepared', paths, backup, restore } }),
    };
    return { checkpoint, paths, conflicts: [...conflicts].sort() };
  }

  /** Restores selected paths from Git objects while preserving the index and unrelated files. */
  async restoreFiles(cwd: string, checkpoint: ChatCheckpoint): Promise<void> {
    const operation = checkpoint.operation;
    if (!operation || !isGitSnapshot(operation.backup) || !isRestoreMap(operation.restore))
      throw new HearthRuntimeError(
        'CHAT_REVERT_NOT_PREPARED',
        'The rollback preview is unavailable.',
      );
    const root = await this.root(cwd);
    for (const path of operation.paths) {
      const target = await this.target(root, path);
      const actual = await this.readWorkingState(root, path);
      const backup = await this.readFileState(root, operation.backup, path);
      const desired = operation.restore[path] ?? null;
      if (await this.workingStateMatches(root, path, actual, desired)) continue;
      if (!(await this.workingStateMatches(root, path, actual, backup ?? null)))
        throw new HearthRuntimeError(
          'CHAT_REVERT_CONFLICT',
          `File changed after confirmation: ${path}`,
        );
      if (!desired) {
        await unlink(target).catch((error: NodeJS.ErrnoException) => {
          if (error.code !== 'ENOENT') throw error;
        });
        continue;
      }
      const bytes = desired.raw
        ? await this.readGitBlob(root, desired.oid)
        : await this.readGitWorktreeBlob(root, desired.oid, path);
      await mkdir(dirname(target), { recursive: true });
      await this.target(root, path);
      const temporary = join(dirname(target), `.hearth-restore-${randomUUID()}`);
      try {
        if (desired.mode === '120000') await symlink(bytes.toString(), temporary);
        else {
          const mode =
            desired.permissions ??
            actual?.permissions ??
            (desired.mode === '100755' ? 0o755 : 0o644);
          await writeFile(temporary, bytes, { flag: 'wx', mode });
          await chmod(temporary, mode);
        }
        await rename(temporary, target);
      } finally {
        await unlink(temporary).catch((error: NodeJS.ErrnoException) => {
          if (error.code !== 'ENOENT') throw error;
        });
      }
    }
  }

  /** Captures exact worktree bytes and permissions behind an isolated Git ref. */
  private async capture(cwd: string, ref: string, exact = true): Promise<GitSnapshot> {
    const root = await this.root(cwd);
    await mkdir(this.directory, { recursive: true });
    const index = join(this.directory, `git-index-${randomUUID()}`);
    const env = { ...process.env, GIT_INDEX_FILE: index };
    try {
      const head = await this.git(root, ['rev-parse', '--verify', 'HEAD'], true);
      await this.git(
        root,
        head.exitCode === 0 ? ['read-tree', 'HEAD'] : ['read-tree', '--empty'],
        false,
        env,
      );
      await this.git(root, ['add', '-A', '--', '.'], false, env);
      const permissions: Record<string, number> = {};
      if (exact) {
        const entries = (await this.git(root, ['ls-files', '--stage', '-z'], false, env)).stdout
          .split('\0')
          .filter(Boolean);
        const files: Array<{ path: string; mode: string }> = [];
        const replacements: Array<{ path: string; mode: string; oid: string }> = [];
        for (const entry of entries) {
          const match = /^(\d+)\s+[a-f0-9]+\s+0\t([\s\S]+)$/.exec(entry);
          if (!match || match[1] === '160000') continue;
          const path = FileRelativePathSchema.parse(match[2]);
          const target = await this.target(root, path);
          const info = await lstat(target).catch((error: NodeJS.ErrnoException) => {
            if (error.code === 'ENOENT') return null;
            throw error;
          });
          if (!info) continue;
          if (!info.isFile() && !info.isSymbolicLink())
            throw new HearthRuntimeError('CHAT_CHECKPOINT_FILE_TYPE', `Cannot snapshot ${path}.`);
          const mode = info.isSymbolicLink() ? '120000' : info.mode & 0o111 ? '100755' : '100644';
          if (info.isSymbolicLink())
            replacements.push({
              path,
              mode,
              oid: await this.storeRawBlob(root, Buffer.from(await readlink(target))),
            });
          else {
            permissions[path] = info.mode & 0o777;
            files.push({ path, mode });
          }
        }
        for (let offset = 0; offset < files.length; offset += 256) {
          const batch = files.slice(offset, offset + 256);
          const hashed = (
            await this.git(root, [
              'hash-object',
              '-w',
              '--no-filters',
              ...batch.map(({ path }) => `./${path}`),
            ])
          ).stdout
            .trim()
            .split('\n');
          if (hashed.length !== batch.length)
            throw new HearthRuntimeError(
              'CHAT_CHECKPOINT_GIT',
              'Git returned an incomplete checkpoint object list.',
            );
          replacements.push(...batch.map((file, index) => ({ ...file, oid: hashed[index]! })));
        }
        for (let offset = 0; offset < replacements.length; offset += 256) {
          const batch = replacements.slice(offset, offset + 256);
          await this.git(
            root,
            [
              'update-index',
              '--add',
              ...batch.flatMap(({ mode, oid, path }) => ['--cacheinfo', `${mode},${oid},${path}`]),
            ],
            false,
            env,
          );
        }
      }
      const tree = (await this.git(root, ['write-tree'], false, env)).stdout.trim();
      const commit = await this.commitTree(root, tree, ref, env);
      await this.git(root, ['update-ref', ref, commit]);
      return exact
        ? { kind: 'git', ref, commit, raw: true, permissions }
        : { kind: 'git', ref, commit };
    } finally {
      await unlink(index).catch(() => undefined);
      await unlink(`${index}.lock`).catch(() => undefined);
    }
  }

  /** Converts retained application blobs into Git commits without reading the current worktree. */
  private async migrate(checkpoint: ChatCheckpoint, cwd: string): Promise<ChatCheckpoint> {
    const operationMigrated =
      !checkpoint.operation ||
      (isGitSnapshot(checkpoint.operation.backup) && isRestoreMap(checkpoint.operation.restore));
    if (
      isGitSnapshot(checkpoint.before) &&
      (!checkpoint.after || isGitSnapshot(checkpoint.after)) &&
      operationMigrated
    )
      return checkpoint;
    const legacyBefore = checkpoint.before;
    const before = isGitSnapshot(legacyBefore)
      ? legacyBefore
      : await this.importLegacyTree(cwd, legacyBefore, this.ref(checkpoint, 'before'));
    const after =
      !checkpoint.after || isGitSnapshot(checkpoint.after)
        ? checkpoint.after
        : await this.importLegacyTree(cwd, checkpoint.after, this.ref(checkpoint, 'after'));
    let operation: CheckpointOperation | undefined;
    if (checkpoint.operation) {
      const backup = isGitSnapshot(checkpoint.operation.backup)
        ? checkpoint.operation.backup
        : await this.importLegacyTree(
            cwd,
            checkpoint.operation.backup,
            this.ref(checkpoint, 'recovery'),
          );
      const restore: RestoreMap = {};
      for (const path of checkpoint.operation.paths) {
        if (isRestoreMap(checkpoint.operation.restore))
          restore[path] = checkpoint.operation.restore[path] ?? null;
        else if (checkpoint.operation.restore?.[path])
          restore[path] = await this.importLegacyState(cwd, checkpoint.operation.restore[path]!);
        else if (isGitSnapshot(legacyBefore))
          restore[path] = (await this.readFileState(cwd, legacyBefore, path)) ?? null;
        else
          restore[path] = legacyBefore[path]
            ? await this.importLegacyState(cwd, legacyBefore[path]!)
            : null;
      }
      operation = { ...checkpoint.operation, backup, restore };
    }
    const raw =
      before.raw === true &&
      (!after || after.raw === true) &&
      (!operation || (operation.backup as GitSnapshot).raw === true);
    return {
      ...checkpoint,
      version: raw ? 3 : 2,
      before,
      ...(after ? { after } : {}),
      ...(operation ? { operation } : {}),
    };
  }

  /** Imports a legacy file tree through an isolated index. */
  private async importLegacyTree(
    cwd: string,
    tree: LegacyFileTree,
    ref: string,
  ): Promise<GitSnapshot> {
    const root = await this.root(cwd);
    await mkdir(this.directory, { recursive: true });
    const index = join(this.directory, `git-index-${randomUUID()}`);
    const env = { ...process.env, GIT_INDEX_FILE: index };
    const permissions: Record<string, number> = {};
    try {
      await this.git(root, ['read-tree', '--empty'], false, env);
      for (const [path, state] of Object.entries(tree)) {
        const imported = await this.importLegacyState(root, state);
        await this.git(
          root,
          ['update-index', '--add', '--cacheinfo', imported.mode, imported.oid, path],
          false,
          env,
        );
        if (imported.permissions !== undefined) permissions[path] = imported.permissions;
      }
      const treeOid = (await this.git(root, ['write-tree'], false, env)).stdout.trim();
      const commit = await this.commitTree(root, treeOid, ref, env);
      await this.git(root, ['update-ref', ref, commit]);
      return { kind: 'git', ref, commit, raw: true, permissions };
    } finally {
      await unlink(index).catch(() => undefined);
      await unlink(`${index}.lock`).catch(() => undefined);
    }
  }

  private async importLegacyState(cwd: string, state: LegacyFileState): Promise<GitFileState> {
    if (!/^[a-f0-9]{64}$/.test(state.hash))
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_CORRUPT',
        'Invalid checkpoint content identifier.',
      );
    const file = join(this.directory, state.hash);
    const bytes = await readFile(file);
    if (createHash('sha256').update(bytes).digest('hex') !== state.hash)
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_CORRUPT',
        'A checkpoint file failed verification.',
      );
    return {
      oid: (await this.git(cwd, ['hash-object', '-w', '--no-filters', file])).stdout.trim(),
      mode: state.kind === 'link' ? '120000' : state.mode & 0o111 ? '100755' : '100644',
      ...(state.kind === 'file' ? { permissions: state.mode & 0o777 } : {}),
      raw: true,
    };
  }

  /** Derives file status and line counts from one native Git comparison. */
  private async summarize(
    before: GitSnapshot,
    after: GitSnapshot,
    cwd: string,
  ): Promise<ChatTurnFileChange[]> {
    const root = await this.root(cwd);
    const [statusResult, statsResult] = await Promise.all([
      this.git(root, [
        'diff',
        '--name-status',
        '-z',
        '--find-renames',
        before.commit,
        after.commit,
      ]),
      this.git(root, ['diff', '--numstat', '-z', '--find-renames', before.commit, after.commit]),
    ]);
    const status = statusResult.stdout.split('\0');
    const stats = new Map<string, [string, string]>();
    const tokens = statsResult.stdout.split('\0');
    for (let i = 0; i < tokens.length;) {
      const record = tokens[i++];
      if (!record) continue;
      const first = record.indexOf('\t');
      const second = record.indexOf('\t', first + 1);
      if (first < 0 || second < 0) continue;
      let path = record.slice(second + 1);
      // Rename records carry two separate NUL-delimited paths after an empty path field.
      if (!path) {
        i++;
        path = tokens[i++]!;
      }
      stats.set(path, [record.slice(0, first), record.slice(first + 1, second)]);
    }
    const files: ChatTurnFileChange[] = [];
    for (let index = 0; index < status.length;) {
      const code = status[index++];
      if (!code) break;
      const previousPath = status[index++]!;
      const renamed = code.startsWith('R') || code.startsWith('C');
      const path = renamed ? status[index++]! : previousPath;
      const [additions, deletions] = stats.get(path) ?? [];
      files.push({
        path: FileRelativePathSchema.parse(path),
        kind: code.startsWith('A') ? 'added' : code.startsWith('D') ? 'deleted' : 'modified',
        additions: /^\d+$/.test(additions ?? '') ? Number(additions) : null,
        deletions: /^\d+$/.test(deletions ?? '') ? Number(deletions) : null,
        ...(renamed ? { previousPath: FileRelativePathSchema.parse(previousPath) } : {}),
      });
    }
    const included = new Set(
      files.flatMap((file) =>
        [file.path, file.previousPath].filter((path): path is string => Boolean(path)),
      ),
    );
    for (const path of this.permissionChanges(before, after)) {
      if (included.has(path)) continue;
      files.push({
        path: FileRelativePathSchema.parse(path),
        kind: 'modified',
        additions: 0,
        deletions: 0,
      });
    }
    return files;
  }

  private async changedPaths(
    cwd: string,
    before: GitSnapshot,
    after: GitSnapshot,
  ): Promise<string[]> {
    const paths = (
      await this.git(await this.root(cwd), [
        'diff',
        '--name-only',
        '-z',
        '--no-renames',
        before.commit,
        after.commit,
      ])
    ).stdout
      .split('\0')
      .filter(Boolean);
    return [...new Set([...paths, ...this.permissionChanges(before, after)])]
      .sort()
      .map((path) => FileRelativePathSchema.parse(path));
  }

  private async readFileState(
    cwd: string,
    snapshot: GitSnapshot,
    path: string,
  ): Promise<GitFileState | undefined> {
    const match = /^(\d+)\s+blob\s+([a-f0-9]+)\t/.exec(
      (await this.git(cwd, ['ls-tree', '-z', snapshot.commit, '--', path])).stdout,
    );
    return match
      ? {
          mode: match[1]!,
          oid: match[2]!,
          ...(snapshot.permissions?.[path] !== undefined
            ? { permissions: snapshot.permissions[path] }
            : {}),
          ...(snapshot.raw === true ? { raw: true } : {}),
        }
      : undefined;
  }

  private async readWorkingState(cwd: string, path: string): Promise<GitFileState | undefined> {
    const target = await this.target(cwd, path);
    const info = await lstat(target).catch((error: NodeJS.ErrnoException) => {
      if (error.code === 'ENOENT') return null;
      throw error;
    });
    if (!info) return undefined;
    if (!info.isFile() && !info.isSymbolicLink())
      throw new HearthRuntimeError('CHAT_CHECKPOINT_FILE_TYPE', `Cannot snapshot ${path}.`);
    const bytes = info.isSymbolicLink()
      ? Buffer.from(await readlink(target))
      : await readFile(target);
    const temporary = join(this.directory, `working-${randomUUID()}`);
    await mkdir(this.directory, { recursive: true });
    try {
      await writeFile(temporary, bytes, { mode: 0o600 });
      return {
        oid: (await this.git(cwd, ['hash-object', '--no-filters', temporary])).stdout.trim(),
        mode: info.isSymbolicLink() ? '120000' : info.mode & 0o111 ? '100755' : '100644',
        ...(info.isFile() ? { permissions: info.mode & 0o777 } : {}),
        raw: true,
      };
    } finally {
      await unlink(temporary).catch(() => undefined);
    }
  }

  /** Compares worktree content using the representation stored by the target snapshot. */
  private async workingStateMatches(
    cwd: string,
    path: string,
    raw: GitFileState | undefined,
    target: GitFileState | null,
  ): Promise<boolean> {
    if (!target || target.raw === true) return sameState(raw, target);
    if (!raw || raw.mode === '120000') return sameState(raw, target);
    const file = await this.target(cwd, path);
    const filtered = {
      ...raw,
      oid: (await this.git(cwd, ['hash-object', `--path=${path}`, file])).stdout.trim(),
      raw: false,
    };
    return sameState(filtered, target);
  }

  private async readGitBlob(cwd: string, oid: string): Promise<Buffer> {
    if (!/^[a-f0-9]{40,64}$/.test(oid))
      throw new HearthRuntimeError('CHAT_CHECKPOINT_CORRUPT', 'Invalid Git object identifier.');
    const result = await run('git', ['-C', cwd, 'cat-file', 'blob', oid], {
      timeout: 20_000,
      maxBuffer: DIFF_LIMIT + 1,
      encoding: 'buffer',
    });
    return result.stdout as Buffer;
  }

  /** Applies legacy checkout filters when an older snapshot stored repository-form content. */
  private async readGitWorktreeBlob(cwd: string, oid: string, path: string): Promise<Buffer> {
    if (!/^[a-f0-9]{40,64}$/.test(oid))
      throw new HearthRuntimeError('CHAT_CHECKPOINT_CORRUPT', 'Invalid Git object identifier.');
    const result = await run('git', ['-C', cwd, 'cat-file', '--filters', `--path=${path}`, oid], {
      timeout: 20_000,
      maxBuffer: DIFF_LIMIT + 1,
      encoding: 'buffer',
    });
    return result.stdout as Buffer;
  }

  /** Writes one byte-exact blob without invoking path attributes or clean filters. */
  private async storeRawBlob(cwd: string, bytes: Buffer): Promise<string> {
    await mkdir(this.directory, { recursive: true });
    const temporary = join(this.directory, `raw-${randomUUID()}`);
    try {
      await writeFile(temporary, bytes, { flag: 'wx', mode: 0o600 });
      return (await this.git(cwd, ['hash-object', '-w', '--no-filters', temporary])).stdout.trim();
    } finally {
      await unlink(temporary).catch(() => undefined);
    }
  }

  /** Finds permission-only changes that Git trees cannot represent. */
  private permissionChanges(before: GitSnapshot, after: GitSnapshot): string[] {
    const paths = new Set([
      ...Object.keys(before.permissions ?? {}),
      ...Object.keys(after.permissions ?? {}),
    ]);
    return [...paths]
      .filter((path) => before.permissions?.[path] !== after.permissions?.[path])
      .sort();
  }

  private async commitTree(
    cwd: string,
    tree: string,
    ref: string,
    env: NodeJS.ProcessEnv,
  ): Promise<string> {
    return (
      await this.git(cwd, ['commit-tree', tree, '-m', `Hearth Chat checkpoint ${ref}`], false, {
        ...env,
        GIT_AUTHOR_NAME: 'Hearth',
        GIT_AUTHOR_EMAIL: 'hearth@localhost',
        GIT_COMMITTER_NAME: 'Hearth',
        GIT_COMMITTER_EMAIL: 'hearth@localhost',
      })
    ).stdout.trim();
  }

  private ref(
    checkpoint: Pick<ChatCheckpoint, 'workspaceId' | 'threadId' | 'messageId'>,
    stage: 'before' | 'after' | 'recovery',
  ): string {
    const workspace = createHash('sha256')
      .update(checkpoint.workspaceId)
      .digest('hex')
      .slice(0, 16);
    const turn = createHash('sha256')
      .update(`${checkpoint.threadId}:${checkpoint.messageId}`)
      .digest('hex');
    return `refs/hearth/checkpoints/${this.owner}/${workspace}/${turn}/${stage}`;
  }

  private async root(cwd: string): Promise<string> {
    const root = await realpath(cwd);
    const top = await this.git(root, ['rev-parse', '--show-toplevel']);
    if ((await realpath(top.stdout.trim())) !== root)
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_ROOT',
        'Checkpoints require the Workspace to be the Git worktree root.',
      );
    return root;
  }

  private async git(
    cwd: string,
    args: string[],
    allowNonZero = false,
    env?: NodeJS.ProcessEnv,
  ): Promise<{ stdout: string; stderr: string; exitCode: number }> {
    try {
      const result = await run('git', ['-C', cwd, ...args], {
        timeout: 30_000,
        maxBuffer: 32 * 1024 * 1024,
        env,
      });
      return { stdout: result.stdout, stderr: result.stderr, exitCode: 0 };
    } catch (error) {
      const failure = error as Error & { code?: number; stdout?: string; stderr?: string };
      if (allowNonZero && typeof failure.code === 'number')
        return {
          stdout: failure.stdout ?? '',
          stderr: failure.stderr ?? '',
          exitCode: failure.code,
        };
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_GIT',
        failure.stderr?.trim() || failure.message,
      );
    }
  }

  /** Rejects traversal and symlink ancestors before replacing a file. */
  private async target(root: string, path: string): Promise<string> {
    if (
      !path ||
      path === '.' ||
      isAbsolute(path) ||
      path.split(/[\\/]/).some((part) => part === '..' || part === '.git')
    )
      throw new HearthRuntimeError('CHAT_CHECKPOINT_PATH', 'Invalid checkpoint path.');
    const target = resolve(root, path);
    if (relative(root, target).startsWith('..'))
      throw new HearthRuntimeError(
        'CHAT_CHECKPOINT_PATH',
        'Checkpoint path is outside the Workspace.',
      );
    let parent = dirname(target);
    while (parent !== root) {
      const info = await lstat(parent).catch((error: NodeJS.ErrnoException) => {
        if (error.code === 'ENOENT') return null;
        throw error;
      });
      if (info?.isSymbolicLink())
        throw new HearthRuntimeError(
          'CHAT_CHECKPOINT_SYMLINK',
          'Checkpoint paths cannot traverse symlink directories.',
        );
      parent = dirname(parent);
    }
    return target;
  }
}
