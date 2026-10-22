import { spawn, type ChildProcessWithoutNullStreams } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { constants, type Stats } from 'node:fs';
import {
  copyFile,
  link,
  lstat,
  mkdir,
  open,
  readFile,
  readdir,
  readlink,
  realpath,
  rename,
  rm,
  stat,
  symlink,
  type FileHandle,
} from 'node:fs/promises';
import { basename, dirname, extname, isAbsolute, relative, resolve, sep } from 'node:path';
import { subscribe, type AsyncSubscription, type Event as WatcherEvent } from '@parcel/watcher';
import ignore, { type Ignore } from 'ignore';

import type {
  DirectoryEntry,
  FileChangedEvent,
  FileConditionalWriteResult,
  FileDiskBaseline,
  FileMutationResult,
  FileReadResult,
  FilePreviewResource,
  FileReferenceResolution,
  FileRenameResult,
  FileSearchResult,
  FileWriteResult,
  NativeFileTarget,
  NotebookRunResult,
  WorkspaceId,
} from '@hearth/contracts';
import { rankQuickSearchCandidates } from '@hearth/core';

import type { RuntimeEventBus } from './event-bus';
import { coalesceFileChanges, type FileChange } from './file-watch-batch';
import {
  FILE_WATCHER_IGNORE_PATTERNS,
  shouldExcludeFromDirectoryListing,
  shouldExcludeFromFileSearch,
  shouldExcludeFromFileWatch,
} from './file-system-ignore-policy';
import { HearthRuntimeError } from './errors';
import { assertLocalWorkspace } from './workspace-execution.ts';
import type { RuntimeStorage } from './storage';
import { assertContainedPath, resolveContainedPath } from './workspace-path.ts';

const MAX_FILE_BYTES = 50 * 1024 * 1024;
const BINARY_PROBE_BYTES = 8 * 1024;
const MAX_DIRECTORY_ENTRIES = 100_000;
const MAX_DIRECTORY_RETAINED_BYTES = 12 * 1024 * 1024;
const MAX_REFERENCE_SEARCH_ENTRIES = 100_000;
const MAX_FILE_SEARCH_ENTRIES = 100_000;
const MAX_FILE_SEARCH_RETAINED_BYTES = 8 * 1024 * 1024;
const FILE_SEARCH_CACHE_TTL_MS = 30_000;
const FILE_SEARCH_CHUNK_SIZE = 2_000;
const MAX_IGNORE_FILE_BYTES = 1024 * 1024;
const WATCH_TRAILING_MS = 150;
const WATCH_MAX_WAIT_MS = 500;
const MAX_WATCH_EVENTS = 5_000;
const NOTEBOOK_TIMEOUT_MS = 60_000;
const NOTEBOOK_CAPTURE_BYTES = 2 * 1024 * 1024;
const PREVIEW_MIME_TYPES: Record<string, string> = {
  '.png': 'image/png',
  '.apng': 'image/apng',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.gif': 'image/gif',
  '.webp': 'image/webp',
  '.bmp': 'image/bmp',
  '.ico': 'image/x-icon',
  '.svg': 'image/svg+xml',
  '.pdf': 'application/pdf',
};

interface WatchState {
  watcher: AsyncSubscription;
  references: number;
  rootPath: string;
  changes: FileChange[];
  overflow: boolean;
  firstEventAt: number;
  timer?: ReturnType<typeof setTimeout>;
  flushQueue: Promise<void>;
}

interface IgnoreScope {
  baseRelativePath: string;
  matcher: Ignore;
}

interface FileSearchIndex {
  workspaceId: WorkspaceId;
  rootPath: string;
  paths: string[];
  incomplete: boolean;
  expiresAt: number;
}

interface LoadingFileSearchIndex {
  workspaceId: WorkspaceId;
  rootPath: string;
  revision: number;
  promise: Promise<Omit<FileSearchIndex, 'expiresAt'>>;
}

/** Owns Workspace-scoped file access and prevents Renderer-provided paths from escaping their root. */
export class FileManager {
  private readonly previews = new Map<
    string,
    {
      ownerId: string;
      path: string;
      workspaceId: WorkspaceId;
      relativePath: string;
      externalAccessId?: string;
      handle: FileHandle;
      metadata: Stats;
      version: string;
    }
  >();
  private readonly externalFiles = new Map<
    string,
    { ownerId: string; workspaceId: WorkspaceId; path: string; device: number; inode: number }
  >();
  private readonly previewReads = new Map<string, number>();
  private previewsClosed = false;
  private readonly watchers = new Map<WorkspaceId, WatchState>();
  private readonly watcherStarts = new Map<WorkspaceId, Promise<void>>();
  private readonly ignoreFiles = new Map<
    WorkspaceId,
    Map<string, Promise<IgnoreScope | undefined>>
  >();
  private readonly renameParentClaims = new Map<string, Promise<void>>();
  private readonly fileWriteClaims = new Map<string, Promise<void>>();
  private readonly fileSearchRevisions = new Map<WorkspaceId, number>();
  private readonly fileSearchRequests = new Map<WorkspaceId, number>();
  private fileSearchIndex?: FileSearchIndex;
  private loadingFileSearchIndex?: LoadingFileSearchIndex;
  private fileSearchExpiryTimer?: ReturnType<typeof setTimeout>;

  constructor(
    private readonly storage: RuntimeStorage,
    private readonly events: RuntimeEventBus,
  ) {}

  /** Lists direct children without per-entry stat calls so very wide folders remain responsive. */
  async listDirectory(workspaceId: WorkspaceId, relativePath: string): Promise<DirectoryEntry[]> {
    const directoryPath = await this.resolveExistingPath(workspaceId, relativePath, 'directory');
    const rootPath = await this.workspaceRoot(workspaceId);
    const ignoreContext = await this.loadIgnoreContext(workspaceId, rootPath, relativePath);
    const entries = await readdir(directoryPath, { withFileTypes: true });
    if (entries.length > MAX_DIRECTORY_ENTRIES)
      throw new Error('This folder is too large to list safely.');

    let retainedBytes = 0;
    const result: DirectoryEntry[] = [];
    for (const entry of entries) {
      if (shouldExcludeFromDirectoryListing(entry.name)) continue;
      retainedBytes += entry.name.length * 6 + 96;
      if (retainedBytes > MAX_DIRECTORY_RETAINED_BYTES)
        throw new Error('This folder is too large to list safely.');
      const entryRelativePath = relativePath
        ? `${relativePath.replace(/\\/g, '/')}/${entry.name}`
        : entry.name;
      const kind = entry.isSymbolicLink() ? 'symlink' : entry.isDirectory() ? 'directory' : 'file';
      const ignored =
        ignoreContext.parentIgnored ||
        isIgnoredByScopes(ignoreContext.scopes, entryRelativePath, kind);
      if (kind === 'directory') {
        result.push({ name: entry.name, relativePath: entryRelativePath, kind, ignored });
        continue;
      }
      if (kind === 'symlink') {
        result.push({ name: entry.name, relativePath: entryRelativePath, kind, ignored });
        continue;
      }
      result.push({
        name: entry.name,
        relativePath: entryRelativePath,
        kind,
        ignored,
      });
    }
    return result.sort((left, right) => {
      if (left.kind === 'directory' && right.kind !== 'directory') return -1;
      if (left.kind !== 'directory' && right.kind === 'directory') return 1;
      return left.name.localeCompare(right.name, undefined, { numeric: true, sensitivity: 'base' });
    });
  }

  /** Searches a bounded Runtime-owned path index without transferring the full file tree to Renderer. */
  async search(workspaceId: WorkspaceId, query: string, limit: number): Promise<FileSearchResult> {
    if (!this.fileSearchRequests.has(workspaceId)) this.fileSearchRequests.clear();
    const request = (this.fileSearchRequests.get(workspaceId) ?? 0) + 1;
    this.fileSearchRequests.set(workspaceId, request);
    const index = await this.loadFileSearchIndex(workspaceId);
    if (this.fileSearchRequests.get(workspaceId) !== request)
      return { matches: [], incomplete: index.incomplete };

    let matches: string[] = [];
    for (let offset = 0; offset < index.paths.length; offset += FILE_SEARCH_CHUNK_SIZE) {
      matches = rankQuickSearchCandidates(
        matches.concat(index.paths.slice(offset, offset + FILE_SEARCH_CHUNK_SIZE)),
        query,
        limit,
        fileSearchCandidate,
      );
      if (offset + FILE_SEARCH_CHUNK_SIZE < index.paths.length) await yieldToEventLoop();
      if (this.fileSearchRequests.get(workspaceId) !== request)
        return { matches: [], incomplete: index.incomplete };
    }
    return { matches, incomplete: index.incomplete };
  }

  /** Resolves file and directory references exactly first, then by one unambiguous Workspace-relative suffix. */
  async resolveReferences(
    workspaceId: WorkspaceId,
    relativePaths: readonly string[],
  ): Promise<FileReferenceResolution[]> {
    const rootPath = await this.workspaceRoot(workspaceId);
    const requestedPaths = relativePaths.map(normalizeReferencePath);
    const uniquePaths = [...new Set(requestedPaths)];
    const resolvedByRequest = new Map<
      string,
      { resolvedPath: string; pathKind: 'file' | 'directory' }
    >();
    const unresolved: string[] = [];

    for (const requestedPath of uniquePaths) {
      const exact = await resolveExactWorkspaceReference(rootPath, requestedPath);
      if (exact) resolvedByRequest.set(requestedPath, exact);
      else unresolved.push(requestedPath);
    }

    if (unresolved.length > 0) {
      const suffixMatches = await findWorkspaceSuffixMatches(rootPath, unresolved);
      for (const requestedPath of unresolved) {
        const matchedPath = suffixMatches.get(requestedPath);
        const matched =
          matchedPath && (await resolveExactWorkspaceReference(rootPath, matchedPath));
        if (matched) resolvedByRequest.set(requestedPath, matched);
      }
    }

    return requestedPaths.map((requestedPath) => ({
      requestedPath,
      ...(resolvedByRequest.get(requestedPath) ?? { resolvedPath: null }),
    }));
  }

  /** Reads one bounded Workspace file and classifies it for text or binary preview. */
  async read(
    workspaceId: WorkspaceId,
    relativePath: string,
    retry = true,
  ): Promise<FileReadResult> {
    const filePath = await this.resolveExistingPath(workspaceId, relativePath, 'file');
    return this.readPath(filePath, relativePath, retry, () =>
      this.resolveExistingPath(workspaceId, relativePath, 'file'),
    );
  }

  /** Reads through a no-follow handle and checks the path again before releasing any content. */
  private async readPath(
    filePath: string,
    relativePath: string,
    retry = true,
    resolvePath: () => Promise<string> = () => realpath(filePath),
  ): Promise<FileReadResult> {
    if ((await resolvePath()) !== filePath) throw new Error('File path changed.');
    const handle = await open(filePath, constants.O_RDONLY | constants.O_NOFOLLOW);
    try {
      const before = await handle.stat();
      if (!before.isFile()) throw new Error('File is unavailable.');
      assertFileSize(before.size);
      const mimeType = PREVIEW_MIME_TYPES[extname(filePath).toLowerCase()];
      let content: Buffer | undefined;
      let binary = false;
      if (!mimeType) {
        const probe = Buffer.alloc(Math.min(BINARY_PROBE_BYTES, before.size));
        const { bytesRead } = await handle.read(probe, 0, probe.byteLength, 0);
        binary = isBinary(probe.subarray(0, bytesRead));
        if (!binary) {
          content = Buffer.alloc(before.size);
          let offset = 0;
          while (offset < content.length) {
            const read = await handle.read(
              content,
              offset,
              Math.min(1024 * 1024, content.length - offset),
              offset,
            );
            if (!read.bytesRead) throw new Error('File changed while reading.');
            offset += read.bytesRead;
          }
        }
      }
      const [after, current, path] = await Promise.all([
        handle.stat(),
        lstat(filePath),
        resolvePath(),
      ]);
      if (
        path !== filePath ||
        current.isSymbolicLink() ||
        !sameFileVersion(before, after) ||
        !sameFileVersion(after, current) ||
        before.ctimeMs !== after.ctimeMs
      ) {
        if (retry) return this.readPath(await resolvePath(), relativePath, false, resolvePath);
        throw new Error('File changed while reading.');
      }
      const base = {
        relativePath,
        size: after.size,
        mtime: after.mtimeMs,
        modifiedAt: after.mtime.toISOString(),
        etag: fileEtag(after.mtimeMs, after.size),
      };
      if (mimeType) return { ...base, kind: 'binary-preview', mimeType };
      if (binary) return { ...base, kind: 'unsupported-binary' };
      return { ...base, kind: 'text', content: content!.toString('utf8') };
    } finally {
      await handle.close();
    }
  }

  /** Main authorizes local paths; SSH reads use the remote user's filesystem permissions. */
  async openExternal(
    workspaceId: WorkspaceId,
    path: string,
    ownerId: string,
    canonicalize = false,
  ) {
    await this.workspaceRoot(workspaceId);
    if (this.previewsClosed || this.externalFiles.size >= 128)
      throw new Error('External file limit reached.');
    if (!isAbsolute(path)) throw new Error('External path must be absolute.');
    const canonical = await realpath(path);
    if (!canonicalize && path !== canonical) throw new Error('External path is not canonical.');
    path = canonical;
    const before = await lstat(path);
    if (!before.isFile() || before.isSymbolicLink())
      throw new Error('External file is unavailable.');
    const result = await this.readPath(path, basename(path));
    const after = await lstat(path);
    if (!sameFileVersion(before, after) || this.previewsClosed || this.externalFiles.size >= 128)
      throw new Error('External file changed while opening.');
    const accessId = randomUUID();
    this.externalFiles.set(accessId, {
      ownerId,
      workspaceId,
      path,
      device: after.dev,
      inode: after.ino,
    });
    return { accessId, absolutePath: path, result };
  }

  /** Revalidates ownership and file identity before every external action. */
  async externalTarget(ownerId: string, accessId: string): Promise<NativeFileTarget> {
    const grant = this.externalFiles.get(accessId);
    if (!grant || grant.ownerId !== ownerId) throw new Error('External file access expired.');
    await this.workspaceRoot(grant.workspaceId);
    const metadata = await lstat(grant.path);
    if (
      !metadata.isFile() ||
      metadata.isSymbolicLink() ||
      metadata.dev !== grant.device ||
      metadata.ino !== grant.inode ||
      (await realpath(grant.path)) !== grant.path
    )
      throw new Error('External file changed.');
    return { absolutePath: grant.path, kind: 'file' };
  }

  async closeExternal(ownerId: string, accessId: string): Promise<void> {
    if (this.externalFiles.get(accessId)?.ownerId !== ownerId) return;
    this.externalFiles.delete(accessId);
    await Promise.all(
      [...this.previews]
        .filter(([, value]) => value.externalAccessId === accessId)
        .map(([id]) => this.closePreview(ownerId, id)),
    );
  }

  async openExternalPreview(ownerId: string, accessId: string): Promise<FilePreviewResource> {
    const target = await this.externalTarget(ownerId, accessId);
    const grant = this.externalFiles.get(accessId)!;
    return this.openPreviewPath(
      grant.workspaceId,
      basename(target.absolutePath),
      ownerId,
      target.absolutePath,
      accessId,
    );
  }

  /** Grants a window-owned, versioned resource after resolving the Workspace boundary. */
  async openPreview(
    workspaceId: WorkspaceId,
    relativePath: string,
    ownerId: string,
    download = false,
  ): Promise<FilePreviewResource> {
    const path = await this.resolveExistingPath(workspaceId, relativePath, 'file');
    return this.openPreviewPath(workspaceId, relativePath, ownerId, path, undefined, download);
  }

  private async openPreviewPath(
    workspaceId: WorkspaceId,
    relativePath: string,
    ownerId: string,
    path: string,
    externalAccessId?: string,
    download = false,
  ): Promise<FilePreviewResource> {
    if (this.previewsClosed || this.previews.size >= 128)
      throw new Error('Preview resource limit reached.');
    const mimeType =
      PREVIEW_MIME_TYPES[extname(path).toLowerCase()] ??
      (download ? 'application/octet-stream' : undefined);
    if (!mimeType) throw new Error('This file does not support a binary preview.');
    const handle = await open(path, constants.O_RDONLY | constants.O_NOFOLLOW);
    try {
      const metadata = await handle.stat();
      assertFileSize(metadata.size);
      if (
        this.previewsClosed ||
        this.previews.size >= 128 ||
        !metadata.isFile() ||
        !sameFileVersion(metadata, await lstat(path)) ||
        path !==
          (externalAccessId
            ? (await this.externalTarget(ownerId, externalAccessId)).absolutePath
            : await this.resolveExistingPath(workspaceId, relativePath, 'file'))
      )
        throw new Error('Preview file changed while opening.');
      // Other opens or shutdown can complete while the path checks above await filesystem IO.
      if (this.previewsClosed || this.previews.size >= 128)
        throw new Error('Preview resource limit reached.');
      const resourceId = randomUUID();
      const version = randomUUID();
      this.previews.set(resourceId, {
        ownerId,
        path,
        workspaceId,
        relativePath,
        externalAccessId,
        handle,
        metadata,
        version,
      });
      return { resourceId, version, mimeType, size: metadata.size };
    } catch (error) {
      await handle.close();
      throw error;
    }
  }

  /** Reads a bounded chunk without Base64 copies and rejects replacements between ranges. */
  async readPreview(
    ownerId: string,
    resourceId: string,
    version: string,
    offset: number,
    length: number,
  ): Promise<Uint8Array> {
    const resource = this.previews.get(resourceId);
    if (!resource || resource.ownerId !== ownerId || resource.version !== version)
      throw new Error('Preview resource is unavailable.');
    if (
      !Number.isSafeInteger(offset) ||
      !Number.isSafeInteger(length) ||
      offset < 0 ||
      length <= 0 ||
      length > 1024 * 1024 ||
      offset + length > resource.metadata.size
    )
      throw new Error('Invalid preview range.');
    const concurrent = this.previewReads.get(ownerId) ?? 0;
    if (concurrent >= 4) throw new Error('Too many concurrent preview reads.');
    this.previewReads.set(ownerId, concurrent + 1);
    const valid = async () => {
      const [opened, current, path] = await Promise.all([
        resource.handle.stat(),
        lstat(resource.path),
        resource.externalAccessId
          ? this.externalTarget(ownerId, resource.externalAccessId).then(
              (target) => target.absolutePath,
            )
          : this.resolveExistingPath(resource.workspaceId, resource.relativePath, 'file'),
      ]);
      if (
        !this.previews.has(resourceId) ||
        path !== resource.path ||
        !sameFileVersion(resource.metadata, opened) ||
        !sameFileVersion(opened, current) ||
        opened.ctimeMs !== resource.metadata.ctimeMs
      )
        throw new Error('Preview file changed.');
    };
    try {
      await valid();
      const bytes = new Uint8Array(length);
      const { bytesRead } = await resource.handle.read(bytes, 0, length, offset);
      await valid();
      if (bytesRead !== length) throw new Error('Incomplete preview range.');
      return bytes;
    } catch (error) {
      await this.closePreview(ownerId, resourceId);
      throw error;
    } finally {
      const remaining = (this.previewReads.get(ownerId) ?? 1) - 1;
      if (remaining) this.previewReads.set(ownerId, remaining);
      else this.previewReads.delete(ownerId);
    }
  }

  async closePreview(ownerId: string, resourceId: string): Promise<void> {
    const resource = this.previews.get(resourceId);
    if (!resource || resource.ownerId !== ownerId) return;
    this.previews.delete(resourceId);
    await resource.handle.close();
  }

  async closePreviewOwner(ownerId: string): Promise<void> {
    for (const [id, grant] of this.externalFiles)
      if (grant.ownerId === ownerId) this.externalFiles.delete(id);
    await Promise.all(
      [...this.previews]
        .filter(([, resource]) => resource.ownerId === ownerId)
        .map(([id]) => this.closePreview(ownerId, id)),
    );
  }

  /** Revokes file access and open descriptors when their workspace is removed. */
  async closeWorkspaceResources(workspaceIds: readonly WorkspaceId[]): Promise<void> {
    const removed = new Set(workspaceIds);
    for (const [id, grant] of this.externalFiles)
      if (removed.has(grant.workspaceId)) this.externalFiles.delete(id);
    await Promise.all(
      [...this.previews]
        .filter(([, resource]) => removed.has(resource.workspaceId))
        .map(([id, resource]) => this.closePreview(resource.ownerId, id)),
    );
  }

  /** Writes bounded UTF-8 content only after resolving the existing file inside the Workspace. */
  async writeText(
    workspaceId: WorkspaceId,
    relativePath: string,
    content: string,
  ): Promise<FileWriteResult> {
    const filePath = await this.resolveExistingPath(workspaceId, relativePath, 'file');
    const bytes = Buffer.from(content, 'utf8');
    assertFileSize(bytes.byteLength);
    return this.withFileWriteClaim(filePath, async () => {
      const metadata = await lstat(filePath);
      if (metadata.isSymbolicLink() || !metadata.isFile()) throw new Error('Path is not a file.');
      await this.replaceFileAtomically(filePath, bytes, metadata.mode);
      return fileWriteResult(relativePath, await stat(filePath));
    });
  }

  /** Writes text only while the caller's exact disk baseline remains valid. */
  async writeTextConditional(
    workspaceId: WorkspaceId,
    relativePath: string,
    content: string,
    baseline: FileDiskBaseline,
  ): Promise<FileConditionalWriteResult> {
    const bytes = Buffer.from(content, 'utf8');
    assertFileSize(bytes.byteLength);
    const rootPath = await this.workspaceRoot(workspaceId);
    const lexicalTarget = resolveContainedPath(rootPath, relativePath);
    const canonicalParent = await realpath(dirname(lexicalTarget));
    assertContainedPath(rootPath, canonicalParent);
    const targetPath = resolve(canonicalParent, basename(lexicalTarget));
    assertContainedPath(rootPath, targetPath);

    const result = await this.withFileWriteClaim<FileConditionalWriteResult>(
      targetPath,
      async () => {
        if (baseline.kind === 'missing') {
          try {
            await this.createFileAtomically(targetPath, bytes);
            return {
              status: 'saved',
              result: fileWriteResult(relativePath, await stat(targetPath)),
            };
          } catch (error) {
            if (isExistingPathError(error) || (error as NodeJS.ErrnoException)?.code === 'ELOOP') {
              return { status: 'conflict', baseline: await this.readDiskBaseline(targetPath) };
            }
            throw error;
          }
        }

        try {
          const current = await lstat(targetPath);
          if (current.isSymbolicLink() || !current.isFile()) {
            return { status: 'conflict', baseline: await this.readDiskBaseline(targetPath) };
          }
          assertFileSize(current.size);
          if (baseline.etag !== fileEtag(baseline.mtime, baseline.size)) {
            return { status: 'conflict', baseline: diskBaseline(current) };
          }
          const changedCandidate =
            current.mtimeMs > baseline.mtime &&
            baseline.etag !== fileEtag(baseline.mtime, current.size);
          if (changedCandidate) {
            const existing = await readFile(targetPath);
            assertFileSize(existing.byteLength);
            if (!existing.equals(bytes)) {
              return { status: 'conflict', baseline: diskBaseline(current) };
            }
            return { status: 'saved', result: fileWriteResult(relativePath, current) };
          }
          await this.replaceFileAtomically(targetPath, bytes, current.mode);
          return { status: 'saved', result: fileWriteResult(relativePath, await stat(targetPath)) };
        } catch (error) {
          if (
            ['ENOENT', 'ELOOP', 'EISDIR'].includes((error as NodeJS.ErrnoException)?.code ?? '')
          ) {
            return { status: 'conflict', baseline: await this.readDiskBaseline(targetPath) };
          }
          throw error;
        }
      },
    );
    if (baseline.kind === 'missing' && result.status === 'saved')
      this.invalidateFileSearch(workspaceId);
    return result;
  }

  /** Reads only the baseline identity needed to explain a conditional-write conflict. */
  private async readDiskBaseline(targetPath: string): Promise<FileDiskBaseline> {
    try {
      const metadata = await lstat(targetPath);
      if (metadata.isSymbolicLink() || !metadata.isFile()) return { kind: 'missing' };
      assertFileSize(metadata.size);
      return diskBaseline(metadata);
    } catch (error) {
      if ((error as NodeJS.ErrnoException)?.code === 'ENOENT') return { kind: 'missing' };
      throw error;
    }
  }

  /** Serializes internal writes to one canonical file while leaving unrelated resources independent. */
  private async withFileWriteClaim<T>(targetPath: string, operation: () => Promise<T>): Promise<T> {
    const previous = this.fileWriteClaims.get(targetPath) ?? Promise.resolve();
    let release!: () => void;
    const claim = new Promise<void>((resolveClaim) => {
      release = resolveClaim;
    });
    this.fileWriteClaims.set(targetPath, claim);
    await previous;
    try {
      return await operation();
    } finally {
      release();
      if (this.fileWriteClaims.get(targetPath) === claim) this.fileWriteClaims.delete(targetPath);
    }
  }

  /** Publishes complete bytes over an existing regular file without exposing a partial target. */
  private async replaceFileAtomically(
    targetPath: string,
    bytes: Buffer,
    mode: number,
  ): Promise<void> {
    const tempPath = temporaryWritePath(targetPath);
    let published = false;
    try {
      const handle = await open(tempPath, 'wx', mode & 0o777);
      try {
        await handle.writeFile(bytes);
        await handle.chmod(mode & 0o777);
      } finally {
        await handle.close();
      }
      await rename(tempPath, targetPath);
      published = true;
    } finally {
      if (!published) await rm(tempPath, { force: true }).catch(() => undefined);
    }
  }

  /** Publishes complete bytes only if a previously missing target is still absent. */
  private async createFileAtomically(targetPath: string, bytes: Buffer): Promise<void> {
    const tempPath = temporaryWritePath(targetPath);
    try {
      const handle = await open(tempPath, 'wx');
      try {
        await handle.writeFile(bytes);
      } finally {
        await handle.close();
      }
      await link(tempPath, targetPath);
    } finally {
      await rm(tempPath, { force: true }).catch(() => undefined);
    }
  }

  /** Creates one file or folder directly inside an existing Workspace directory without overwriting. */
  async createEntry(
    workspaceId: WorkspaceId,
    parentRelativePath: string,
    name: string,
    kind: 'file' | 'directory',
  ): Promise<FileMutationResult> {
    assertEntryName(name);
    const parentPath = await this.resolveExistingPath(workspaceId, parentRelativePath, 'directory');
    const targetPath = resolve(parentPath, name);
    try {
      if (kind === 'directory') await mkdir(targetPath);
      else await (await open(targetPath, 'wx')).close();
    } catch (error) {
      if (isExistingPathError(error)) throw existingEntryError();
      throw error;
    }
    this.invalidateFileSearch(workspaceId);
    return { relativePath: joinRelativePath(parentRelativePath, name), kind };
  }

  /** Renames one direct Workspace entry in place while refusing root and overwrite operations. */
  async renameEntry(
    workspaceId: WorkspaceId,
    relativePath: string,
    name: string,
  ): Promise<FileRenameResult> {
    if (!relativePath) throw new Error('The Workspace root cannot be renamed.');
    assertEntryName(name);
    const source = await this.resolveNativeTarget(workspaceId, relativePath, 'trash');
    const parentRelativePath = portableDirname(relativePath);
    const parentPath = await this.resolveExistingPath(workspaceId, parentRelativePath, 'directory');
    const targetPath = resolve(parentPath, name);
    const nextRelativePath = joinRelativePath(parentRelativePath, name);
    if (nextRelativePath === relativePath)
      return { previousRelativePath: relativePath, relativePath, kind: source.kind };
    await this.withRenameParentClaim(parentPath, async () => {
      if (await isCaseOnlyRename(source.absolutePath, targetPath, name))
        await rename(source.absolutePath, targetPath);
      else await renameExclusive(source.absolutePath, targetPath);
    });
    this.invalidateFileSearch(workspaceId);
    return {
      previousRelativePath: relativePath,
      relativePath: nextRelativePath,
      kind: source.kind,
    };
  }

  /** Serializes one canonical parent directory without guessing the filesystem's name collation rules. */
  private async withRenameParentClaim<T>(
    parentPath: string,
    operation: () => Promise<T>,
  ): Promise<T> {
    const previous = this.renameParentClaims.get(parentPath) ?? Promise.resolve();
    let release!: () => void;
    const claim = new Promise<void>((resolveClaim) => {
      release = resolveClaim;
    });
    this.renameParentClaims.set(parentPath, claim);
    await previous;
    try {
      return await operation();
    } finally {
      release();
      if (this.renameParentClaims.get(parentPath) === claim)
        this.renameParentClaims.delete(parentPath);
    }
  }

  /** Copies a file or directory recursively into another Workspace directory using a conflict-free name. */
  async copyEntry(
    workspaceId: WorkspaceId,
    sourceRelativePath: string,
    destinationDirectoryRelativePath: string,
  ): Promise<FileMutationResult> {
    if (!sourceRelativePath) throw new Error('The Workspace root cannot be copied.');
    const source = await this.resolveNativeTarget(workspaceId, sourceRelativePath, 'clipboard');
    if (source.kind === 'symlink') throw new Error('Symbolic links cannot be copied.');
    const destinationDirectory = await this.resolveExistingPath(
      workspaceId,
      destinationDirectoryRelativePath,
      'directory',
    );
    if (source.kind === 'directory' && isPathInside(source.absolutePath, destinationDirectory)) {
      throw new Error('A folder cannot be copied into itself.');
    }

    const sourceName = basename(source.absolutePath);
    for (let copyNumber = 0; copyNumber < 10_000; copyNumber += 1) {
      const targetName = copyName(sourceName, copyNumber);
      const targetPath = resolve(destinationDirectory, targetName);
      try {
        await copyEntryExclusive(source.absolutePath, targetPath, source.kind);
        this.invalidateFileSearch(workspaceId);
        return {
          relativePath: joinRelativePath(destinationDirectoryRelativePath, targetName),
          kind: source.kind,
        };
      } catch (error) {
        if (isExistingPathError(error)) continue;
        throw error;
      }
    }
    throw new Error('No available copy name could be created.');
  }

  /** Resolves an existing Workspace entry for a narrowly declared native desktop operation. */
  async resolveNativeTarget(
    workspaceId: WorkspaceId,
    relativePath: string,
    purpose: 'clipboard' | 'reveal' | 'trash' | 'open',
  ): Promise<NativeFileTarget> {
    const rootPath = await this.workspaceRoot(workspaceId);
    const lexicalCandidate = resolveContainedPath(rootPath, relativePath);
    const candidate = relativePath
      ? resolve(await realpath(dirname(lexicalCandidate)), basename(lexicalCandidate))
      : lexicalCandidate;
    assertContainedPath(rootPath, candidate);
    const metadata = await lstat(candidate);
    const kind = metadata.isSymbolicLink()
      ? 'symlink'
      : metadata.isDirectory()
        ? 'directory'
        : metadata.isFile()
          ? 'file'
          : undefined;
    if (!kind) throw new Error('Only files and folders are supported.');
    if (purpose === 'clipboard' && kind === 'symlink')
      throw new Error('Symbolic links cannot be copied.');
    if (purpose === 'open' && kind === 'symlink') {
      const canonical = await realpath(candidate);
      assertContainedPath(rootPath, canonical);
      const targetMetadata = await lstat(canonical);
      const targetKind = targetMetadata.isDirectory()
        ? 'directory'
        : targetMetadata.isFile()
          ? 'file'
          : undefined;
      if (!targetKind) throw new Error('Only files and folders are supported.');
      return { absolutePath: canonical, kind: targetKind };
    }
    if (kind !== 'symlink') {
      const canonical = await realpath(candidate);
      assertContainedPath(rootPath, canonical);
      return { absolutePath: canonical, kind };
    }
    return { absolutePath: candidate, kind };
  }

  /** Retains one recursive watcher per Workspace across multiple Renderer consumers. */
  async watch(workspaceId: WorkspaceId): Promise<null> {
    const current = this.watchers.get(workspaceId);
    if (current) {
      current.references += 1;
      return null;
    }
    const starting = this.watcherStarts.get(workspaceId);
    if (starting) {
      await starting;
      const started = this.watchers.get(workspaceId);
      if (started) started.references += 1;
      return null;
    }
    const start = this.startWatcher(workspaceId);
    this.watcherStarts.set(workspaceId, start);
    try {
      await start;
    } finally {
      this.watcherStarts.delete(workspaceId);
    }
    return null;
  }

  /** Creates the physical watcher after the reference-counted startup gate is installed. */
  private async startWatcher(workspaceId: WorkspaceId): Promise<void> {
    const rootPath = await this.workspaceRoot(workspaceId);
    const state: WatchState = {
      watcher: undefined as unknown as AsyncSubscription,
      references: 1,
      rootPath,
      changes: [],
      overflow: false,
      firstEventAt: 0,
      flushQueue: Promise.resolve(),
    };
    state.watcher = await subscribe(
      rootPath,
      (error, watcherEvents) => {
        if (error) {
          this.markWatchOverflow(workspaceId, state);
          return;
        }
        this.enqueueWatcherEvents(workspaceId, state, watcherEvents);
      },
      {
        ignore: FILE_WATCHER_IGNORE_PATTERNS,
        // Default discovery probes Watchman through native _popen("cmd /c ...") on
        // Windows, which can briefly open Windows Terminal outside Node's windowsHide.
        ...(process.platform === 'win32' ? { backend: 'windows' as const } : {}),
      },
    );
    this.watchers.set(workspaceId, state);
  }

  /** Releases one watcher consumer and closes the watcher after its final reference. */
  async unwatch(workspaceId: WorkspaceId): Promise<null> {
    const state = this.watchers.get(workspaceId);
    if (!state) return null;
    state.references -= 1;
    if (state.references > 0) return null;
    if (state.timer) clearTimeout(state.timer);
    this.watchers.delete(workspaceId);
    await state.watcher.unsubscribe();
    await state.flushQueue;
    return null;
  }

  /** Executes one Python cell in a bounded child process rooted at the Notebook folder. */
  async runPythonCell(
    workspaceId: WorkspaceId,
    relativePath: string,
    code: string,
    preamble = '',
  ): Promise<NotebookRunResult> {
    const filePath = await this.resolveExistingPath(workspaceId, relativePath, 'file');
    if (!code.trim() && !preamble.trim()) return { stdout: '', stderr: '', exitCode: 0 };
    const configured = process.env.HEARTH_NOTEBOOK_PYTHON?.trim();
    const candidates = [
      ...(configured ? [{ command: configured, args: [] as string[] }] : []),
      ...(process.platform === 'win32' ? [{ command: 'py', args: ['-3'] }] : []),
      { command: 'python3', args: [] as string[] },
      { command: 'python', args: [] as string[] },
    ];
    let last: NotebookRunResult = {
      stdout: '',
      stderr: '',
      exitCode: null,
      error: 'Python was not found.',
    };
    for (const candidate of candidates) {
      last = await runPython(candidate, code, preamble, dirname(filePath));
      if (!last.error?.includes('ENOENT')) return last;
    }
    return last;
  }

  /** Closes all retained file watchers during Runtime shutdown. */
  async close(): Promise<void> {
    this.previewsClosed = true;
    this.externalFiles.clear();
    await Promise.all(
      [...this.previews].map(([id, resource]) => this.closePreview(resource.ownerId, id)),
    );
    const closing = [...this.watchers.values()].map(async (state) => {
      if (state.timer) clearTimeout(state.timer);
      await state.watcher.unsubscribe();
      await state.flushQueue;
    });
    this.watchers.clear();
    this.ignoreFiles.clear();
    this.fileSearchIndex = undefined;
    this.loadingFileSearchIndex = undefined;
    this.fileSearchRequests.clear();
    if (this.fileSearchExpiryTimer) clearTimeout(this.fileSearchExpiryTimer);
    this.fileSearchExpiryTimer = undefined;
    await Promise.allSettled(closing);
  }

  private async loadFileSearchIndex(workspaceId: WorkspaceId): Promise<FileSearchIndex> {
    const rootPath = await this.workspaceRoot(workspaceId);
    while (true) {
      const cached = this.fileSearchIndex;
      if (
        cached?.workspaceId === workspaceId &&
        cached.rootPath === rootPath &&
        cached.expiresAt > Date.now()
      ) {
        cached.expiresAt = Date.now() + FILE_SEARCH_CACHE_TTL_MS;
        this.scheduleFileSearchExpiry();
        return cached;
      }

      const revision = this.fileSearchRevisions.get(workspaceId) ?? 0;
      let loading = this.loadingFileSearchIndex;
      if (
        !loading ||
        loading.workspaceId !== workspaceId ||
        loading.rootPath !== rootPath ||
        loading.revision !== revision
      ) {
        loading = {
          workspaceId,
          rootPath,
          revision,
          promise: buildFileSearchIndex(workspaceId, rootPath),
        };
        this.loadingFileSearchIndex = loading;
      }
      const built = await loading.promise;
      if (this.loadingFileSearchIndex === loading) this.loadingFileSearchIndex = undefined;
      if ((this.fileSearchRevisions.get(workspaceId) ?? 0) !== revision) continue;
      const index = { ...built, expiresAt: Date.now() + FILE_SEARCH_CACHE_TTL_MS };
      this.fileSearchIndex = index;
      this.scheduleFileSearchExpiry();
      return index;
    }
  }

  /** Invalidates the path index while allowing an obsolete in-flight scan to finish harmlessly. */
  private invalidateFileSearch(workspaceId: WorkspaceId): void {
    this.fileSearchRevisions.set(workspaceId, (this.fileSearchRevisions.get(workspaceId) ?? 0) + 1);
    if (this.fileSearchIndex?.workspaceId === workspaceId) this.fileSearchIndex = undefined;
  }

  private scheduleFileSearchExpiry(): void {
    if (this.fileSearchExpiryTimer) clearTimeout(this.fileSearchExpiryTimer);
    this.fileSearchExpiryTimer = setTimeout(() => {
      this.fileSearchExpiryTimer = undefined;
      if (this.fileSearchIndex && this.fileSearchIndex.expiresAt <= Date.now())
        this.fileSearchIndex = undefined;
      else if (this.fileSearchIndex) this.scheduleFileSearchExpiry();
    }, FILE_SEARCH_CACHE_TTL_MS);
    this.fileSearchExpiryTimer.unref?.();
  }

  /** Loads applicable nested .gitignore files once and stops below an ignored parent directory. */
  private async loadIgnoreContext(
    workspaceId: WorkspaceId,
    rootPath: string,
    relativePath: string,
  ): Promise<{ scopes: IgnoreScope[]; parentIgnored: boolean }> {
    const normalized = relativePath.replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
    const parts = normalized ? normalized.split('/') : [];
    const bases = [''];
    for (let index = 1; index <= parts.length; index += 1)
      bases.push(parts.slice(0, index).join('/'));
    const scopes: IgnoreScope[] = [];
    for (const baseRelativePath of bases) {
      if (baseRelativePath && isIgnoredByScopes(scopes, baseRelativePath, 'directory')) {
        return { scopes, parentIgnored: true };
      }
      const scope = await this.loadIgnoreScope(workspaceId, rootPath, baseRelativePath);
      if (scope) scopes.push(scope);
    }
    return { scopes, parentIgnored: false };
  }

  /** Reads and compiles one bounded .gitignore file behind a Workspace-local promise cache. */
  private loadIgnoreScope(
    workspaceId: WorkspaceId,
    rootPath: string,
    baseRelativePath: string,
  ): Promise<IgnoreScope | undefined> {
    let workspaceCache = this.ignoreFiles.get(workspaceId);
    if (!workspaceCache) {
      workspaceCache = new Map();
      this.ignoreFiles.set(workspaceId, workspaceCache);
    }
    const cached = workspaceCache.get(baseRelativePath);
    if (cached) return cached;
    const loading = (async () => {
      try {
        const ignorePath = resolve(rootPath, baseRelativePath, '.gitignore');
        const metadata = await stat(ignorePath);
        if (!metadata.isFile() || metadata.size > MAX_IGNORE_FILE_BYTES) return undefined;
        const rules = await readFile(ignorePath, 'utf8');
        return { baseRelativePath, matcher: ignore().add(rules) };
      } catch {
        return undefined;
      }
    })();
    workspaceCache.set(baseRelativePath, loading);
    return loading;
  }

  /** Coalesces bursty native watcher callbacks behind trailing and maximum delays. */
  private scheduleWatchFlush(workspaceId: WorkspaceId, state: WatchState): void {
    const now = Date.now();
    if (state.firstEventAt === 0) state.firstEventAt = now;
    if (state.timer) clearTimeout(state.timer);
    const elapsed = now - state.firstEventAt;
    state.timer = setTimeout(
      () => this.flushWatch(workspaceId, state),
      Math.min(WATCH_TRAILING_MS, Math.max(0, WATCH_MAX_WAIT_MS - elapsed)),
    );
  }

  /** Converts native watcher events into bounded Workspace-relative changes. */
  private enqueueWatcherEvents(
    workspaceId: WorkspaceId,
    state: WatchState,
    watcherEvents: readonly WatcherEvent[],
  ): void {
    let searchPathsChanged = false;
    for (const watcherEvent of watcherEvents) {
      const relativePath = normalizeWatcherPath(state.rootPath, watcherEvent.path);
      if (relativePath === undefined || relativePath.split('/').some(shouldExcludeFromFileWatch))
        continue;
      if (relativePath === '.gitignore' || relativePath.endsWith('/.gitignore'))
        this.ignoreFiles.delete(workspaceId);
      if (watcherEvent.type === 'create' || watcherEvent.type === 'delete')
        searchPathsChanged = true;
      if (state.changes.length >= MAX_WATCH_EVENTS) {
        this.markWatchOverflow(workspaceId, state);
        return;
      }
      state.changes.push({
        relativePath,
        change:
          watcherEvent.type === 'create'
            ? 'created'
            : watcherEvent.type === 'delete'
              ? 'deleted'
              : 'changed',
      });
    }
    if (searchPathsChanged) this.invalidateFileSearch(workspaceId);
    if (watcherEvents.length > 0) this.scheduleWatchFlush(workspaceId, state);
  }

  /** Replaces an incomplete watcher batch with one explicit resynchronization signal. */
  private markWatchOverflow(workspaceId: WorkspaceId, state: WatchState): void {
    state.changes = [];
    state.overflow = true;
    this.ignoreFiles.delete(workspaceId);
    this.invalidateFileSearch(workspaceId);
    this.flushWatch(workspaceId, state);
  }

  /** Publishes one bounded, normalized file-change batch to Renderer subscribers. */
  private flushWatch(workspaceId: WorkspaceId, state: WatchState): void {
    if (state.timer) clearTimeout(state.timer);
    state.timer = undefined;
    const overflow = state.overflow;
    const pendingChanges = state.changes;
    state.changes = [];
    state.overflow = false;
    state.firstEventAt = 0;
    if (!overflow && pendingChanges.length === 0) return;
    state.flushQueue = state.flushQueue.then(async () => {
      const changes = overflow
        ? []
        : await this.describeFileChanges(state.rootPath, coalesceFileChanges(pendingChanges));
      if (!overflow && changes.length === 0) return;
      this.events.publish({
        eventId: randomUUID(),
        type: 'files.changed',
        createdAt: new Date().toISOString(),
        workspaceId,
        overflow,
        changes,
      });
    });
  }

  /** Adds directory metadata when the changed path still exists at flush time. */
  private async describeFileChanges(
    rootPath: string,
    changes: readonly FileChange[],
  ): Promise<FileChangedEvent['changes']> {
    return Promise.all(
      changes.map(async (change) => {
        if (change.change === 'deleted') return change;
        try {
          const metadata = await stat(resolve(rootPath, change.relativePath));
          return { ...change, isDirectory: metadata.isDirectory() };
        } catch {
          return change;
        }
      }),
    );
  }

  /** Resolves the durable Workspace root and rejects unavailable Workspaces. */
  private async workspaceRoot(workspaceId: WorkspaceId): Promise<string> {
    assertLocalWorkspace(this.storage, workspaceId);
    const workspace = this.storage.getWorkspace(workspaceId);
    if (!workspace || workspace.availability !== 'available')
      throw new Error('Workspace is unavailable.');
    return realpath(workspace.path);
  }

  /** Resolves an existing path while rejecting traversal, symlinks, and type mismatches. */
  private async resolveExistingPath(
    workspaceId: WorkspaceId,
    relativePath: string,
    expected: 'file' | 'directory',
  ): Promise<string> {
    const rootPath = await this.workspaceRoot(workspaceId);
    const candidate = resolveContainedPath(rootPath, relativePath);
    const metadata = await lstat(candidate);
    if (metadata.isSymbolicLink()) throw new Error('Symbolic links cannot be opened.');
    const canonical = await realpath(candidate);
    assertContainedPath(rootPath, canonical);
    if (expected === 'directory' ? !metadata.isDirectory() : !metadata.isFile())
      throw new Error(`Path is not a ${expected}.`);
    return canonical;
  }
}

/** Normalizes a transport-validated relative path to portable path segments. */
function normalizeReferencePath(relativePath: string): string {
  const segments = relativePath
    .replaceAll('\\', '/')
    .split('/')
    .filter((segment) => segment && segment !== '.');
  if (segments.includes('..')) throw new Error('File reference escapes its Workspace.');
  return segments.join('/');
}

/** Builds a compact path-only index and stops before large trees can dominate Runtime memory. */
async function buildFileSearchIndex(
  workspaceId: WorkspaceId,
  rootPath: string,
): Promise<Omit<FileSearchIndex, 'expiresAt'>> {
  const directories = [''];
  const paths: string[] = [];
  let visitedEntries = 0;
  let retainedBytes = 0;
  let incomplete = false;

  while (directories.length > 0 && !incomplete) {
    const directory = directories.pop() ?? '';
    const entries = await readdir(resolve(rootPath, directory), { withFileTypes: true });
    for (const entry of entries) {
      visitedEntries += 1;
      if (visitedEntries > MAX_FILE_SEARCH_ENTRIES) {
        incomplete = true;
        break;
      }
      if (shouldExcludeFromFileSearch(entry.name)) continue;
      const relativePath = directory ? `${directory}/${entry.name}` : entry.name;
      if (entry.isDirectory()) {
        directories.push(relativePath);
        continue;
      }
      if (!entry.isFile()) continue;
      retainedBytes += relativePath.length * 2 + 40;
      if (retainedBytes > MAX_FILE_SEARCH_RETAINED_BYTES) {
        incomplete = true;
        break;
      }
      paths.push(relativePath);
    }
  }
  return { workspaceId, rootPath, paths, incomplete };
}

function fileSearchCandidate(relativePath: string): { primary: string; secondary: string } {
  const separator = relativePath.lastIndexOf('/');
  return {
    primary: separator < 0 ? relativePath : relativePath.slice(separator + 1),
    secondary: relativePath,
  };
}

function yieldToEventLoop(): Promise<void> {
  return new Promise((resolveYield) => setImmediate(resolveYield));
}

/** Returns one existing file or directory without following a symbolic-link endpoint. */
async function resolveExactWorkspaceReference(
  rootPath: string,
  relativePath: string,
): Promise<{ resolvedPath: string; pathKind: 'file' | 'directory' } | null> {
  if (!relativePath) return null;
  const candidate = resolveContainedPath(rootPath, relativePath);
  try {
    const metadata = await lstat(candidate);
    if (metadata.isSymbolicLink() || (!metadata.isFile() && !metadata.isDirectory())) return null;
    const canonical = await realpath(candidate);
    const canonicalRelativePath = relative(rootPath, canonical);
    if (
      canonicalRelativePath === '..' ||
      canonicalRelativePath.startsWith(`..${sep}`) ||
      isAbsolute(canonicalRelativePath)
    )
      return null;
    return {
      resolvedPath: canonicalRelativePath.split(sep).join('/'),
      pathKind: metadata.isDirectory() ? 'directory' : 'file',
    };
  } catch (error) {
    // A file used as a parent segment is one unmatched reference, not a failed batch.
    if (
      isMissingPathError(error) ||
      (error instanceof Error && 'code' in error && error.code === 'ENOTDIR')
    )
      return null;
    throw error;
  }
}

/** Scans the Workspace once and accepts only suffixes that identify one file or directory. */
async function findWorkspaceSuffixMatches(
  rootPath: string,
  requestedPaths: readonly string[],
): Promise<Map<string, string | null>> {
  const exactMatches = new Map(requestedPaths.map((path) => [path, new Set<string>()]));
  const foldedMatches = new Map(requestedPaths.map((path) => [path, new Set<string>()]));
  const directories = [''];
  let visitedEntries = 0;

  while (directories.length > 0) {
    const directory = directories.pop() ?? '';
    const entries = await readdir(resolve(rootPath, directory), { withFileTypes: true });
    for (const entry of entries) {
      visitedEntries += 1;
      if (visitedEntries > MAX_REFERENCE_SEARCH_ENTRIES) {
        return new Map(requestedPaths.map((path) => [path, null]));
      }
      if (shouldExcludeFromFileSearch(entry.name)) continue;
      const candidate = directory ? `${directory}/${entry.name}` : entry.name;
      if (entry.isDirectory()) directories.push(candidate);
      if (!entry.isFile() && !entry.isDirectory()) continue;
      for (const requestedPath of requestedPaths) {
        const exact = exactMatches.get(requestedPath);
        if (exact && exact.size < 2 && pathHasSuffix(candidate, requestedPath))
          exact.add(candidate);
        const folded = foldedMatches.get(requestedPath);
        if (
          folded &&
          folded.size < 2 &&
          pathHasSuffix(candidate.toLowerCase(), requestedPath.toLowerCase())
        )
          folded.add(candidate);
      }
    }
  }

  return new Map(
    requestedPaths.map((requestedPath) => {
      const exact = [...(exactMatches.get(requestedPath) ?? [])];
      if (exact.length > 0) return [requestedPath, exact.length === 1 ? exact[0]! : null];
      const folded = [...(foldedMatches.get(requestedPath) ?? [])];
      return [requestedPath, folded.length === 1 ? folded[0]! : null];
    }),
  );
}

/** Matches only complete portable path segments rather than arbitrary substrings. */
function pathHasSuffix(candidate: string, requestedPath: string): boolean {
  return candidate === requestedPath || candidate.endsWith(`/${requestedPath}`);
}

/** Copies one top-level entry exclusively and removes only a partially created destination on failure. */
async function copyEntryExclusive(
  sourcePath: string,
  targetPath: string,
  kind: 'file' | 'directory',
): Promise<void> {
  if (kind === 'file') {
    await copyFile(sourcePath, targetPath, constants.COPYFILE_EXCL);
    return;
  }
  await mkdir(targetPath);
  try {
    await copyDirectoryContents(sourcePath, targetPath);
  } catch (error) {
    await rm(targetPath, { recursive: true, force: true });
    throw error;
  }
}

/** Recursively copies actual disk contents while preserving nested symbolic links without following them. */
async function copyDirectoryContents(sourcePath: string, targetPath: string): Promise<void> {
  const entries = await readdir(sourcePath, { withFileTypes: true });
  for (const entry of entries) {
    const sourceChild = resolve(sourcePath, entry.name);
    const targetChild = resolve(targetPath, entry.name);
    if (entry.isDirectory()) {
      await mkdir(targetChild);
      await copyDirectoryContents(sourceChild, targetChild);
    } else if (entry.isFile()) {
      await copyFile(sourceChild, targetChild, constants.COPYFILE_EXCL);
    } else if (entry.isSymbolicLink()) {
      await symlink(await readlink(sourceChild), targetChild);
    } else {
      throw new Error(`Unsupported entry type: ${entry.name}`);
    }
  }
}

/** Produces the first and subsequent non-overwriting copy names for files, dotfiles, and folders. */
function copyName(name: string, copyNumber: number): string {
  if (copyNumber === 0) return name;
  const suffix = copyNumber === 1 ? ' copy' : ` copy ${copyNumber}`;
  const extension = extname(name);
  return extension
    ? `${name.slice(0, -extension.length)}${suffix}${extension}`
    : `${name}${suffix}`;
}

/** Validates a direct entry name independently of transport parsing. */
function assertEntryName(name: string): void {
  if (!name || name.length > 255 || name === '.' || name === '..' || /[\\/\0]/.test(name)) {
    throw new Error('File name must be one direct path segment.');
  }
}

/** Returns whether a destination directory is the source directory or one of its descendants. */
function isPathInside(sourcePath: string, destinationPath: string): boolean {
  const candidate = relative(sourcePath, destinationPath);
  return (
    candidate === '' ||
    (!candidate.startsWith(`..${sep}`) && candidate !== '..' && !isAbsolute(candidate))
  );
}

/** Joins one validated direct name onto a portable Workspace-relative parent path. */
function joinRelativePath(parentRelativePath: string, name: string): string {
  return parentRelativePath ? `${parentRelativePath.replace(/\\/g, '/')}/${name}` : name;
}

/** Returns a portable parent path without introducing platform-specific separators. */
function portableDirname(relativePath: string): string {
  const normalized = relativePath.replace(/\\/g, '/');
  const separatorIndex = normalized.lastIndexOf('/');
  return separatorIndex < 0 ? '' : normalized.slice(0, separatorIndex);
}

/** Identifies an unavailable path without swallowing unrelated filesystem errors. */
function isMissingPathError(error: unknown): boolean {
  return error instanceof Error && 'code' in error && error.code === 'ENOENT';
}

/** Identifies exclusive-creation conflicts that should advance copy-name generation. */
function isExistingPathError(error: unknown): boolean {
  return (
    error instanceof Error &&
    'code' in error &&
    (error.code === 'EEXIST' || error.code === 'ERR_FS_CP_EEXIST')
  );
}

/** Identifies a spelling-only rename of the same directory entry on a case-insensitive filesystem. */
async function isCaseOnlyRename(
  sourcePath: string,
  targetPath: string,
  targetName: string,
): Promise<boolean> {
  if (basename(sourcePath) === targetName) return false;
  try {
    const [sourceMetadata, targetMetadata, names] = await Promise.all([
      lstat(sourcePath),
      lstat(targetPath),
      readdir(dirname(sourcePath)),
    ]);
    return (
      sourceMetadata.dev === targetMetadata.dev &&
      sourceMetadata.ino === targetMetadata.ino &&
      !names.includes(targetName)
    );
  } catch (error) {
    if (isMissingPathError(error)) return false;
    throw error;
  }
}

/** Renames one entry with the platform's native no-replace behavior. */
async function renameExclusive(sourcePath: string, targetPath: string): Promise<void> {
  try {
    await lstat(targetPath);
    throw existingEntryError();
  } catch (error) {
    if (!isMissingPathError(error)) throw error;
  }
  const command =
    process.platform === 'win32'
      ? windowsExclusiveRenameCommand(sourcePath, targetPath)
      : {
          executable: '/bin/mv',
          args:
            process.platform === 'linux'
              ? ['-nT', '--', sourcePath, targetPath]
              : ['-n', '-h', '--', sourcePath, targetPath],
        };
  const result = await runFileCommand(command.executable, command.args);
  if (result.exitCode !== 0) throw new Error(result.stderr || 'The entry could not be renamed.');

  try {
    await lstat(sourcePath);
  } catch (error) {
    if (isMissingPathError(error)) return;
    throw error;
  }
  throw existingEntryError();
}

/** Builds a PowerShell command that calls MoveFileW, whose default contract rejects existing destinations. */
function windowsExclusiveRenameCommand(
  sourcePath: string,
  targetPath: string,
): { executable: string; args: string[] } {
  const source = Buffer.from(sourcePath, 'utf16le').toString('base64');
  const target = Buffer.from(targetPath, 'utf16le').toString('base64');
  const script = [
    'Add-Type -TypeDefinition \'using System.Runtime.InteropServices; public static class ExclusiveMove { [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)] public static extern bool MoveFile(string source, string target); }\'',
    `$source = [System.Text.Encoding]::Unicode.GetString([Convert]::FromBase64String('${source}'))`,
    `$target = [System.Text.Encoding]::Unicode.GetString([Convert]::FromBase64String('${target}'))`,
    'if (![ExclusiveMove]::MoveFile($source, $target)) { exit [Runtime.InteropServices.Marshal]::GetLastWin32Error() }',
  ].join('; ');
  return {
    executable: 'powershell.exe',
    args: [
      '-NoProfile',
      '-NonInteractive',
      '-EncodedCommand',
      Buffer.from(script, 'utf16le').toString('base64'),
    ],
  };
}

/** Runs a bounded filesystem helper and retains stderr for actionable failures. */
function runFileCommand(
  executable: string,
  args: string[],
): Promise<{ exitCode: number | null; stderr: string }> {
  return new Promise((resolveResult, reject) => {
    const child = spawn(executable, args, {
      windowsHide: true,
      stdio: ['ignore', 'ignore', 'pipe'],
    });
    let stderr = '';
    child.stderr.on('data', (chunk: Buffer) => {
      stderr = boundedAppend(stderr, chunk);
    });
    child.on('error', reject);
    child.on('close', (exitCode) => resolveResult({ exitCode, stderr: stderr.trim() }));
  });
}

/** Creates the stable conflict error returned by exclusive create and rename operations. */
function existingEntryError(): HearthRuntimeError {
  return new HearthRuntimeError('FILE_ENTRY_EXISTS', 'An entry with this name already exists.');
}

/** Rejects content that cannot be transferred to the editable Renderer safely. */
function assertFileSize(bytes: number): void {
  if (bytes <= MAX_FILE_BYTES) return;
  throw new HearthRuntimeError('FILE_TOO_LARGE', 'File exceeds the 50 MB editor limit.');
}

/** Converts an absolute watcher path into one portable path inside its Workspace root. */
function normalizeWatcherPath(rootPath: string, absolutePath: string): string | undefined {
  const candidate = relative(rootPath, absolutePath);
  if (candidate === '') return '';
  if (candidate === '..' || candidate.startsWith(`..${sep}`) || isAbsolute(candidate))
    return undefined;
  return candidate.split(sep).join('/').replace(/\\/g, '/');
}

/** Applies ancestor ignore scopes in precedence order using paths relative to each rule file. */
function isIgnoredByScopes(
  scopes: readonly IgnoreScope[],
  relativePath: string,
  kind: DirectoryEntry['kind'],
): boolean {
  let ignored = false;
  for (const scope of scopes) {
    const scopedPath = scope.baseRelativePath
      ? relativePath.slice(scope.baseRelativePath.length + 1)
      : relativePath;
    if (!scopedPath) continue;
    const result = scope.matcher.test(kind === 'directory' ? `${scopedPath}/` : scopedPath);
    if (result.ignored) ignored = true;
    else if (result.unignored) ignored = false;
  }
  return ignored;
}

/** Builds the lightweight file identity used for cache invalidation and dirty-write checks. */
function fileEtag(mtime: number, size: number): string {
  return `${mtime.toString(29)}-${size.toString(31)}`;
}

/** Converts a regular-file stat into the persisted conditional-write baseline. */
function diskBaseline(metadata: { mtimeMs: number; size: number }): FileDiskBaseline {
  return {
    kind: 'existing',
    mtime: metadata.mtimeMs,
    size: metadata.size,
    etag: fileEtag(metadata.mtimeMs, metadata.size),
  };
}

/** Converts a completed write stat into the public file result. */
function fileWriteResult(
  relativePath: string,
  metadata: { mtimeMs: number; mtime: Date; size: number },
): FileWriteResult {
  return {
    relativePath,
    size: metadata.size,
    mtime: metadata.mtimeMs,
    modifiedAt: metadata.mtime.toISOString(),
    etag: fileEtag(metadata.mtimeMs, metadata.size),
  };
}

/** Confirms that two stats still describe the same unchanged file snapshot. */
function sameFileVersion(
  left: { dev: number | bigint; ino: number | bigint; mtimeMs: number; size: number },
  right: { dev: number | bigint; ino: number | bigint; mtimeMs: number; size: number },
): boolean {
  return (
    left.dev === right.dev &&
    left.ino === right.ino &&
    left.mtimeMs === right.mtimeMs &&
    left.size === right.size
  );
}

/** Creates a bounded same-directory path so atomic publication also works for maximum-length filenames. */
function temporaryWritePath(targetPath: string): string {
  return resolve(
    dirname(targetPath),
    `.hearth-write-${process.pid}-${Date.now()}-${randomUUID()}.tmp`,
  );
}

function isBinary(content: Uint8Array): boolean {
  for (const byte of content) if (byte === 0) return true;
  return false;
}

function boundedAppend(current: string, chunk: Buffer): string {
  const used = Buffer.byteLength(current, 'utf8');
  if (used >= NOTEBOOK_CAPTURE_BYTES) return current;
  const remaining = NOTEBOOK_CAPTURE_BYTES - used;
  return (
    current +
    chunk.subarray(0, remaining).toString('utf8') +
    (chunk.byteLength > remaining ? '\n[output truncated]\n' : '')
  );
}

function terminateProcessTree(child: ChildProcessWithoutNullStreams): void {
  if (!child.pid) {
    child.kill();
    return;
  }
  if (process.platform === 'win32') {
    spawn('taskkill', ['/pid', String(child.pid), '/t', '/f'], {
      stdio: 'ignore',
      windowsHide: true,
    }).on('error', () => child.kill());
    return;
  }
  try {
    process.kill(-child.pid, 'SIGTERM');
  } catch {
    child.kill();
  }
  const timer = setTimeout(() => {
    try {
      process.kill(-child.pid!, 'SIGKILL');
    } catch {
      /* Process already exited. */
    }
  }, 2_000);
  timer.unref?.();
}

function runPython(
  candidate: { command: string; args: string[] },
  code: string,
  preamble: string,
  cwd: string,
): Promise<NotebookRunResult> {
  const payload = Buffer.from(JSON.stringify({ code, preamble }), 'utf8').toString('base64');
  const script = [
    'import base64, json, sys, traceback',
    `payload = json.loads(base64.b64decode(${JSON.stringify(payload)}).decode("utf-8"))`,
    'namespace = {"__name__": "__main__"}',
    'try:',
    '    exec(payload["preamble"], namespace)',
    '    exec(payload["code"], namespace)',
    'except Exception:',
    '    traceback.print_exc()',
    '    sys.exit(1)',
  ].join('\n');
  return new Promise((resolveResult) => {
    const child = spawn(candidate.command, [...candidate.args, '-c', script], {
      cwd,
      detached: process.platform !== 'win32',
      windowsHide: true,
      env: process.env,
    });
    let stdout = '';
    let stderr = '';
    let settled = false;
    const finish = (result: NotebookRunResult): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timeout);
      resolveResult(result);
    };
    const timeout = setTimeout(() => {
      terminateProcessTree(child);
      finish({ stdout, stderr, exitCode: null, error: 'Python cell timed out.' });
    }, NOTEBOOK_TIMEOUT_MS);
    child.stdout.on('data', (chunk: Buffer) => {
      stdout = boundedAppend(stdout, chunk);
    });
    child.stderr.on('data', (chunk: Buffer) => {
      stderr = boundedAppend(stderr, chunk);
    });
    child.on('error', (error) => finish({ stdout, stderr, exitCode: null, error: error.message }));
    child.on('close', (exitCode) => finish({ stdout, stderr, exitCode }));
  });
}
