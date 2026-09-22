import type { FileReadResult, FileWriteResult, WorkspaceId } from '@hearth/contracts';

const MAX_CACHED_FILES = 32;
const MAX_CACHED_BYTES = 16 * 1024 * 1024;
const MAX_RETAINED_FILE_BYTES = 1024 * 1024;

interface CachedTextFile {
  result: Extract<FileReadResult, { kind: 'text' }>;
  bytes: number;
}

const inflightReads = new Map<string, Promise<FileReadResult>>();
const textFiles = new Map<string, CachedTextFile>();
const resourceVersions = new Map<string, number>();
let retainedBytes = 0;

function cacheKey(workspaceId: WorkspaceId, relativePath: string): string {
  return `${workspaceId}\0${relativePath}`;
}

/** Retains one small text result while enforcing both count and byte limits. */
function retainText(key: string, result: Extract<FileReadResult, { kind: 'text' }>): void {
  const prior = textFiles.get(key);
  if (prior) retainedBytes -= prior.bytes;
  textFiles.delete(key);
  if (result.size > MAX_RETAINED_FILE_BYTES) return;
  textFiles.set(key, { result, bytes: result.size });
  retainedBytes += result.size;
  while (textFiles.size > MAX_CACHED_FILES || retainedBytes > MAX_CACHED_BYTES) {
    const oldestKey = textFiles.keys().next().value;
    if (!oldestKey) break;
    const oldest = textFiles.get(oldestKey);
    if (oldest) retainedBytes -= oldest.bytes;
    textFiles.delete(oldestKey);
  }
}

/** Starts or reuses one Workspace file read and only retains bounded text results. */
export function prefetchFileRead(
  workspaceId: WorkspaceId,
  relativePath: string,
): Promise<FileReadResult> {
  const key = cacheKey(workspaceId, relativePath);
  const cached = textFiles.get(key);
  if (cached) {
    textFiles.delete(key);
    textFiles.set(key, cached);
    return Promise.resolve(cached.result);
  }
  const inflight = inflightReads.get(key);
  if (inflight) return inflight;
  const version = resourceVersions.get(key) ?? 0;
  const reading = window.hearth.files
    .read(workspaceId, relativePath)
    .then((result) => {
      if (result.kind === 'text' && (resourceVersions.get(key) ?? 0) === version)
        retainText(key, result);
      return result;
    })
    .finally(() => {
      if (inflightReads.get(key) === reading) inflightReads.delete(key);
    });
  inflightReads.set(key, reading);
  return reading;
}

/** Consumes the same deduplicated resource used by open-file intent prefetching. */
export function consumeFileRead(
  workspaceId: WorkspaceId,
  relativePath: string,
): Promise<FileReadResult> {
  return prefetchFileRead(workspaceId, relativePath);
}

/** Updates the retained disk snapshot after a successful text save. */
export function cacheSavedText(
  workspaceId: WorkspaceId,
  relativePath: string,
  content: string,
  write: FileWriteResult,
): void {
  retainText(cacheKey(workspaceId, relativePath), {
    kind: 'text',
    relativePath,
    content,
    size: write.size,
    mtime: write.mtime,
    modifiedAt: write.modifiedAt,
    etag: write.etag,
  });
}

/** Invalidates one file or every retained resource owned by a Workspace. */
export function invalidateFileResource(workspaceId: WorkspaceId, relativePath?: string): void {
  const prefix = `${workspaceId}\0`;
  const invalidatedKeys = new Set<string>();
  for (const [key, cached] of [...textFiles]) {
    if (
      relativePath === undefined
        ? key.startsWith(prefix)
        : key === cacheKey(workspaceId, relativePath)
    ) {
      retainedBytes -= cached.bytes;
      textFiles.delete(key);
      invalidatedKeys.add(key);
    }
  }
  for (const key of [...inflightReads.keys()]) {
    if (
      relativePath === undefined
        ? key.startsWith(prefix)
        : key === cacheKey(workspaceId, relativePath)
    ) {
      inflightReads.delete(key);
      invalidatedKeys.add(key);
    }
  }
  if (relativePath !== undefined) invalidatedKeys.add(cacheKey(workspaceId, relativePath));
  for (const key of invalidatedKeys)
    resourceVersions.set(key, (resourceVersions.get(key) ?? 0) + 1);
}
