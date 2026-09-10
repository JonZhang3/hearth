import { createHash, randomUUID } from 'node:crypto';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { chmod, lstat, mkdir, readFile, readdir, readlink, realpath, rename, stat, symlink, unlink, writeFile } from 'node:fs/promises';
import { dirname, isAbsolute, join, relative, resolve } from 'node:path';
import type { ChatMessageId, ThreadId, WorkspaceId } from '@hearth/contracts';
import type { RuntimeStorage } from './storage.ts';
import { HearthRuntimeError } from './errors.ts';

const run = promisify(execFile);
type FileState = { hash: string; mode: number; kind: 'file' | 'link' };
type FileTree = Record<string, FileState>;

/** Durable coordination record for a native conversation and its corresponding file baseline. */
export interface ChatCheckpoint {
  messageId: ChatMessageId;
  threadId: ThreadId;
  workspaceId: WorkspaceId;
  ordinal: number;
  before: FileTree;
  after?: FileTree;
  overlapped?: boolean;
  native: Record<string, unknown>;
  operation?: { phase: 'prepared' | 'native-done'; paths: string[]; backup: FileTree; restore?: FileTree };
}

/** Returns only files whose contents, type, or permissions differ between two snapshots. */
export function changedCheckpointPaths(before: FileTree, after: FileTree): string[] {
  return [...new Set([...Object.keys(before), ...Object.keys(after)])].filter((path) => JSON.stringify(before[path]) !== JSON.stringify(after[path])).sort();
}

/** Stores content-addressed snapshots without touching Git refs, HEAD, or the user's index. */
export class ChatCheckpoints {
  private readonly directory: string;
  private readonly storage: RuntimeStorage;
  constructor(directory: string, storage: RuntimeStorage) { this.directory = directory; this.storage = storage; }

  /** Collects old orphan blobs while retaining every baseline and pending recovery backup. */
  async collect(): Promise<void> {
    const retained = new Set(this.storage.listChatCheckpoints().flatMap((point) => [point.before, point.after, point.operation?.backup, point.operation?.restore].flatMap((tree) => Object.values(tree ?? {}).map((file) => file.hash))));
    const files = await readdir(this.directory, { withFileTypes: true }).catch((error: NodeJS.ErrnoException) => { if (error.code === 'ENOENT') return []; throw error; });
    for (const file of files) {
      if (!file.isFile() || !/^[a-f0-9]{64}$/.test(file.name) || retained.has(file.name)) continue;
      const path = join(this.directory, file.name);
      if ((await stat(path)).mtimeMs < Date.now() - 86_400_000) await unlink(path);
    }
  }

  /** Captures tracked and non-ignored untracked files, including file modes and symlink targets. */
  async capture(cwd: string): Promise<FileTree> {
    const root = await realpath(cwd);
    const top = await run('git', ['-C', root, 'rev-parse', '--show-toplevel'], { timeout: 20_000 });
    if (await realpath(top.stdout.trim()) !== root) throw new HearthRuntimeError('CHAT_CHECKPOINT_ROOT', 'Checkpoints require the Workspace to be the Git worktree root.');
    const { stdout } = await run('git', ['-C', root, 'ls-files', '-c', '-o', '--exclude-standard', '-z'], { timeout: 20_000, maxBuffer: 32 * 1024 * 1024 });
    const tree: FileTree = {};
    await mkdir(this.directory, { recursive: true });
    let bytesRead = 0;
    for (const path of new Set(stdout.split('\0').filter(Boolean))) {
      const target = await this.target(root, path);
      const info = await lstat(target).catch((error: NodeJS.ErrnoException) => { if (error.code === 'ENOENT') return null; throw error; });
      if (!info) continue;
      if (!info.isFile() && !info.isSymbolicLink()) throw new HearthRuntimeError('CHAT_CHECKPOINT_FILE_TYPE', `Cannot snapshot ${path}.`);
      if (info.size > 32 * 1024 * 1024 || bytesRead + info.size > 256 * 1024 * 1024) throw new HearthRuntimeError('CHAT_CHECKPOINT_SIZE', 'The Workspace exceeds the checkpoint size limit.');
      const bytes = info.isSymbolicLink() ? Buffer.from(await readlink(target)) : await readFile(target);
      bytesRead += bytes.length;
      const hash = createHash('sha256').update(bytes).digest('hex');
      await writeFile(join(this.directory, hash), bytes, { flag: 'wx', mode: 0o600 }).catch((error: NodeJS.ErrnoException) => { if (error.code !== 'EEXIST') throw error; });
      tree[path] = { hash, mode: info.mode & 0o777, kind: info.isSymbolicLink() ? 'link' : 'file' };
    }
    return tree;
  }

  /** Saves the pre-turn baseline only after every file and the native boundary are available. */
  async begin(input: Omit<ChatCheckpoint, 'before'>, cwd: string): Promise<void> {
    this.storage.saveChatCheckpoint({ ...input, before: await this.capture(cwd) });
  }

  /** Finalizes the file state used to detect later edits before a rollback. */
  async finish(messageId: ChatMessageId, cwd: string): Promise<void> {
    const checkpoint = this.storage.getChatCheckpoint(messageId);
    if (checkpoint && !checkpoint.after) this.storage.saveChatCheckpoint({ ...checkpoint, after: await this.capture(cwd) });
  }

  /** Previews the aggregate rollback and rejects unrelated modifications made after the last turn. */
  async preview(messageId: ChatMessageId, cwd: string): Promise<{ checkpoint: ChatCheckpoint; paths: string[]; conflicts: string[]; current: FileTree; restore: FileTree }> {
    const checkpoint = this.storage.getChatCheckpoint(messageId);
    if (!checkpoint?.after || checkpoint.overlapped) throw new HearthRuntimeError('CHAT_CHECKPOINT_UNAVAILABLE', 'This message has no exclusive completed file checkpoint.');
    const points = this.storage.listChatCheckpoints(checkpoint.threadId).filter((item) => item.ordinal >= checkpoint.ordinal);
    if (points.some((item) => !item.after || item.overlapped)) throw new HearthRuntimeError('CHAT_CHECKPOINT_PENDING', 'The selected history includes incomplete or overlapping Workspace changes.');
    const current = await this.capture(cwd);
    const restore: FileTree = checkpoint.operation?.restore ?? {};
    const expected: FileTree = {};
    const touched = new Set<string>();
    const conflicts = new Set<string>();
    // Only reverse changes captured inside turns, never edits made between two turns.
    for (const point of points) for (const path of changedCheckpointPaths(point.before, point.after!)) {
      if (touched.has(path) && JSON.stringify(point.before[path]) !== JSON.stringify(expected[path])) conflicts.add(path);
      if (!touched.has(path) && point.before[path] && !checkpoint.operation) restore[path] = point.before[path]!;
      touched.add(path);
      if (point.after![path]) expected[path] = point.after![path]!;
      else delete expected[path];
    }
    const paths = checkpoint.operation?.paths ?? [...touched].sort();
    const baseline = checkpoint.operation?.backup ?? expected;
    const desired = checkpoint.operation ? checkpoint.operation.restore ?? checkpoint.before : restore;
    for (const path of paths) if (JSON.stringify(current[path]) !== JSON.stringify(baseline[path]) && !(checkpoint.operation && JSON.stringify(current[path]) === JSON.stringify(desired[path]))) conflicts.add(path);
    return { checkpoint, paths, conflicts: [...conflicts].sort(), current, restore: desired };
  }

  /** Restores explicit paths after native rollback, preserving all unrelated paths and the index. */
  async restoreFiles(cwd: string, checkpoint: ChatCheckpoint): Promise<void> {
    if (!checkpoint.operation) throw new HearthRuntimeError('CHAT_REVERT_NOT_PREPARED', 'Preview and confirm the rollback first.');
    const root = await realpath(cwd);
    for (const path of checkpoint.operation.paths) {
      const target = await this.target(root, path);
      const desired = (checkpoint.operation.restore ?? checkpoint.before)[path];
      const info = await lstat(target).catch((error: NodeJS.ErrnoException) => { if (error.code === 'ENOENT') return null; throw error; });
      let actual: FileState | undefined;
      if (info) {
        if (!info.isFile() && !info.isSymbolicLink()) throw new HearthRuntimeError('CHAT_REVERT_CONFLICT', `File type changed: ${path}`);
        const bytes = info.isSymbolicLink() ? Buffer.from(await readlink(target)) : await readFile(target);
        actual = { hash: createHash('sha256').update(bytes).digest('hex'), mode: info.mode & 0o777, kind: info.isSymbolicLink() ? 'link' : 'file' };
      }
      if (JSON.stringify(actual) === JSON.stringify(desired)) continue;
      if (JSON.stringify(actual) !== JSON.stringify(checkpoint.operation.backup[path])) throw new HearthRuntimeError('CHAT_REVERT_CONFLICT', `File changed after confirmation: ${path}`);
      if (!desired) {
        await unlink(target).catch((error: NodeJS.ErrnoException) => { if (error.code !== 'ENOENT') throw error; });
        continue;
      }
      await mkdir(dirname(target), { recursive: true });
      await this.target(root, path);
      if (!/^[a-f0-9]{64}$/.test(desired.hash)) throw new HearthRuntimeError('CHAT_CHECKPOINT_CORRUPT', 'Invalid checkpoint content identifier.');
      const bytes = await readFile(join(this.directory, desired.hash));
      if (createHash('sha256').update(bytes).digest('hex') !== desired.hash) throw new HearthRuntimeError('CHAT_CHECKPOINT_CORRUPT', 'A checkpoint file failed verification.');
      const temporary = join(dirname(target), `.hearth-restore-${randomUUID()}`);
      try {
        if (desired.kind === 'link') await symlink(bytes.toString(), temporary);
        else { await writeFile(temporary, bytes, { flag: 'wx', mode: desired.mode }); await chmod(temporary, desired.mode); }
        await rename(temporary, target);
      } finally {
        await unlink(temporary).catch((error: NodeJS.ErrnoException) => { if (error.code !== 'ENOENT') throw error; });
      }
    }
  }

  /** Rejects path traversal and symlink ancestors before either reading or replacing a file. */
  private async target(root: string, path: string): Promise<string> {
    if (!path || path === '.' || isAbsolute(path) || path.split(/[\\/]/).some((part) => part === '..' || part === '.git')) throw new HearthRuntimeError('CHAT_CHECKPOINT_PATH', 'Invalid checkpoint path.');
    const target = resolve(root, path);
    if (relative(root, target).startsWith('..')) throw new HearthRuntimeError('CHAT_CHECKPOINT_PATH', 'Checkpoint path is outside the Workspace.');
    let parent = dirname(target);
    while (parent !== root) {
      const info = await lstat(parent).catch((error: NodeJS.ErrnoException) => { if (error.code === 'ENOENT') return null; throw error; });
      if (info?.isSymbolicLink()) throw new HearthRuntimeError('CHAT_CHECKPOINT_SYMLINK', 'Checkpoint paths cannot traverse symlink directories.');
      parent = dirname(parent);
    }
    return target;
  }
}
