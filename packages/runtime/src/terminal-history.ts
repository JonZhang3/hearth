import { createHash } from 'node:crypto';
import {
  closeSync,
  fstatSync,
  mkdirSync,
  openSync,
  readFileSync,
  readdirSync,
  renameSync,
  statSync,
  unlinkSync,
  writeFileSync,
  writeSync,
} from 'node:fs';
import { join } from 'node:path';

const PANE_LIMIT_BYTES = 5 * 1024 * 1024;
const GLOBAL_LIMIT_BYTES = 200 * 1024 * 1024;
const MEMORY_LIMIT_BYTES = 64 * 1024 * 1024;
const MAX_CACHED_ENTRIES = 128;
const COMPACTION_SLACK_BYTES = 64 * 1024;
const FLUSH_DELAY_MS = 250;
const EMPTY_CHUNK = Buffer.alloc(0);

interface HistoryEntry {
  chunks: Buffer[];
  head: number;
  bytes: number;
  /** Pending output supersedes the entire durable tail after one pane worth of new bytes. */
  replace: boolean;
  /** Retry partial writes at the same offset and exclude their uncommitted bytes from reads. */
  appendOffset?: number;
  writeErrorReported?: boolean;
  timer?: ReturnType<typeof setTimeout>;
}

export interface TerminalHistoryStoreOptions {
  paneLimitBytes?: number;
  globalLimitBytes?: number;
  /** Bounds pending ANSI payload independently of the durable history quota. */
  memoryLimitBytes?: number;
  flushDelayMs?: number;
}

/** Owns bounded ANSI history files and an independently bounded cache of unpersisted output. */
export class TerminalHistoryStore {
  private readonly entries = new Map<string, HistoryEntry>();
  private readonly activeKeys = new Set<string>();
  private cachedBytes = 0;

  private readonly paneLimitBytes: number;
  private readonly globalLimitBytes: number;
  private readonly flushDelayMs: number;
  private readonly memoryLimitBytes: number;

  constructor(
    private readonly rootPath: string,
    options: TerminalHistoryStoreOptions = {},
  ) {
    this.paneLimitBytes = options.paneLimitBytes ?? PANE_LIMIT_BYTES;
    this.globalLimitBytes = options.globalLimitBytes ?? GLOBAL_LIMIT_BYTES;
    this.flushDelayMs = options.flushDelayMs ?? FLUSH_DELAY_MS;
    this.memoryLimitBytes = options.memoryLimitBytes ?? MEMORY_LIMIT_BYTES;
    mkdirSync(rootPath, { recursive: true });
  }

  read(workspaceId: string, paneId: string): string {
    const key = this.key(workspaceId, paneId);
    const entry = this.getEntry(key);
    const pending = this.materialize(entry);
    let prior: Buffer;
    try {
      prior = entry.replace ? EMPTY_CHUNK : this.readEntryData(key, entry.appendOffset);
    } catch (error) {
      if (entry.bytes === 0) this.releaseEntry(key);
      throw error;
    }
    const result = this.clampTail(Buffer.concat([prior, pending])).toString('utf8');
    this.enforceMemoryQuota();
    return result;
  }

  append(workspaceId: string, paneId: string, data: string): void {
    if (!data) return;
    const key = this.key(workspaceId, paneId);
    const entry = this.getEntry(key);
    const previousBytes = entry.bytes;
    const chunk = Buffer.from(data, 'utf8');
    if (entry.bytes + chunk.length >= this.paneLimitBytes) entry.replace = true;
    this.appendChunk(entry, chunk);
    this.cachedBytes += entry.bytes - previousBytes;
    // Do not postpone persistence indefinitely during sustained PTY output.
    if (!entry.timer) {
      entry.timer = setTimeout(() => {
        try {
          this.flushKey(key);
        } catch {
          // flushKey reports the failure and retains dirty data for a later retry.
        }
      }, this.flushDelayMs);
      entry.timer.unref?.();
    }
    this.enforceMemoryQuota();
  }

  delete(workspaceId: string, paneId: string): void {
    const key = this.key(workspaceId, paneId);
    this.releaseEntry(key);
    try {
      unlinkSync(this.path(key));
    } catch {
      /* Deletion is idempotent. */
    }
  }

  setActive(workspaceId: string, paneId: string, active: boolean): void {
    const key = this.key(workspaceId, paneId);
    if (active) this.activeKeys.add(key);
    else {
      this.activeKeys.delete(key);
      this.flushKey(key, true);
      this.releaseEntry(key);
    }
  }

  flush(): void {
    for (const key of this.entries.keys()) this.flushKey(key, true);
    this.enforceGlobalQuota();
  }

  close(): void {
    this.flush();
    for (const key of this.entries.keys()) this.releaseEntry(key);
    this.activeKeys.clear();
  }

  private flushKey(key: string, compact = false): void {
    const entry = this.entries.get(key);
    if (!entry) return;
    if (entry.timer) clearTimeout(entry.timer);
    entry.timer = undefined;
    try {
      if (entry.bytes > 0) {
        const pending = this.materialize(entry);
        if (entry.replace) this.writeAtomic(key, pending);
        else this.appendPending(key, entry, pending);
        this.cachedBytes -= entry.bytes;
        entry.chunks = [];
        entry.head = 0;
        entry.bytes = 0;
        entry.replace = false;
        entry.appendOffset = undefined;
      }
      // Amortize full-file compaction across output batches instead of every small append.
      this.compactHistory(key, compact);
      entry.writeErrorReported = false;
    } catch (error) {
      // PTY operation queues isolate failures; report once until persistence succeeds again.
      if (!entry.writeErrorReported) {
        console.error('Terminal history could not be persisted.', error);
        entry.writeErrorReported = true;
      }
      throw error;
    }
  }

  private appendPending(key: string, entry: HistoryEntry, data: Buffer): void {
    let descriptor: number;
    try {
      descriptor = openSync(this.path(key), 'r+');
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== 'ENOENT') throw error;
      descriptor = openSync(this.path(key), 'wx+', 0o600);
    }
    try {
      entry.appendOffset ??= fstatSync(descriptor).size;
      let written = 0;
      while (written < data.length) {
        // Explicit positions make retrying a partial write idempotent.
        const bytes = writeSync(
          descriptor,
          data,
          written,
          data.length - written,
          entry.appendOffset + written,
        );
        if (bytes === 0) throw new Error('Terminal history write made no progress.');
        written += bytes;
      }
    } finally {
      closeSync(descriptor);
    }
  }

  private compactHistory(key: string, force: boolean): void {
    let size: number;
    try {
      size = statSync(this.path(key)).size;
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code === 'ENOENT') return;
      throw error;
    }
    const threshold = this.paneLimitBytes + (force ? 0 : COMPACTION_SLACK_BYTES);
    if (size > threshold) this.writeAtomic(key, this.readEntryData(key));
  }

  private writeAtomic(key: string, data: Buffer): void {
    const destination = this.path(key);
    const temporary = `${destination}.${process.pid}.tmp`;
    try {
      writeFileSync(temporary, data, { mode: 0o600 });
      renameSync(temporary, destination);
    } catch (error) {
      try {
        unlinkSync(temporary);
      } catch {
        /* Failed writes may not have created the temporary file. */
      }
      throw error;
    }
  }

  private enforceGlobalQuota(): void {
    const files = readdirSync(this.rootPath)
      .filter((name) => name.endsWith('.ansi'))
      .map((name) => ({ name, stats: statSync(join(this.rootPath, name)) }))
      .sort((left, right) => left.stats.mtimeMs - right.stats.mtimeMs);
    let total = files.reduce((sum, file) => sum + file.stats.size, 0);
    for (const file of files) {
      if (total <= this.globalLimitBytes) break;
      if (this.activeKeys.has(file.name.slice(0, -'.ansi'.length))) continue;
      try {
        unlinkSync(join(this.rootPath, file.name));
        total -= file.stats.size;
        this.releaseEntry(file.name.slice(0, -'.ansi'.length));
      } catch {
        /* A concurrently opened history remains for the next quota pass. */
      }
    }
  }

  /** Flushes least-recently-used pending output without reloading its durable history. */
  private enforceMemoryQuota(): void {
    for (const key of this.entries.keys()) {
      if (this.cachedBytes <= this.memoryLimitBytes && this.entries.size <= MAX_CACHED_ENTRIES)
        break;
      // A failed write throws before release, preserving the only copy of dirty history.
      this.flushKey(key);
      this.releaseEntry(key);
    }
  }

  private releaseEntry(key: string): void {
    const entry = this.entries.get(key);
    if (!entry) return;
    if (entry.timer) clearTimeout(entry.timer);
    this.cachedBytes -= entry.bytes;
    this.entries.delete(key);
  }

  private getEntry(key: string): HistoryEntry {
    const cached = this.entries.get(key);
    if (cached) {
      this.entries.delete(key);
      this.entries.set(key, cached);
      return cached;
    }
    // Appending needs only pending output; durable history is loaded solely for reads/compaction.
    const entry: HistoryEntry = { chunks: [], head: 0, bytes: 0, replace: false };
    this.entries.set(key, entry);
    return entry;
  }

  private readEntryData(key: string, end?: number): Buffer {
    try {
      const data = readFileSync(this.path(key));
      return this.clampTail(end === undefined ? data : data.subarray(0, end));
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code === 'ENOENT') return EMPTY_CHUNK;
      // An unreadable file is not an empty history and must never be replaced as one.
      throw error;
    }
  }

  /** Appends one chunk and evicts only the oldest bytes required by the pane quota. */
  private appendChunk(entry: HistoryEntry, chunk: Buffer): void {
    const bounded = this.clampTail(chunk);
    if (chunk.length >= this.paneLimitBytes) {
      entry.chunks = bounded.length > 0 ? [bounded] : [];
      entry.head = 0;
      entry.bytes = bounded.length;
      return;
    }
    entry.chunks.push(chunk);
    entry.bytes += chunk.length;
    while (entry.bytes > this.paneLimitBytes && entry.head < entry.chunks.length) {
      const first = entry.chunks[entry.head]!;
      const overflow = entry.bytes - this.paneLimitBytes;
      if (first.length <= overflow) {
        entry.chunks[entry.head] = EMPTY_CHUNK;
        entry.head += 1;
        entry.bytes -= first.length;
        continue;
      }
      const retained = this.clampUtf8Start(first, overflow);
      entry.chunks[entry.head] = retained;
      entry.bytes -= first.length - retained.length;
    }
    if (entry.head > 256 && entry.head * 2 > entry.chunks.length) {
      entry.chunks = entry.chunks.slice(entry.head);
      entry.head = 0;
    }
  }

  private materialize(entry: HistoryEntry): Buffer {
    if (entry.bytes === 0) return EMPTY_CHUNK;
    // Disk-loaded and single-chunk histories already own a contiguous payload.
    if (entry.chunks.length === entry.head + 1) return entry.chunks[entry.head]!;
    return Buffer.concat(entry.chunks.slice(entry.head), entry.bytes);
  }

  private clampTail(data: Buffer): Buffer {
    if (data.length <= this.paneLimitBytes) return data;
    return this.clampUtf8Start(data, data.length - this.paneLimitBytes);
  }

  /** Moves a byte offset past UTF-8 continuation bytes so persisted history starts cleanly. */
  private clampUtf8Start(data: Buffer, requestedStart: number): Buffer {
    let start = Math.max(0, requestedStart);
    while (start < data.length && (data[start]! & 0xc0) === 0x80) start += 1;
    return Buffer.from(data.subarray(start));
  }

  private key(workspaceId: string, paneId: string): string {
    return createHash('sha256').update(`${workspaceId}\0${paneId}`).digest('hex');
  }

  private path(key: string): string {
    return join(this.rootPath, `${key}.ansi`);
  }
}
