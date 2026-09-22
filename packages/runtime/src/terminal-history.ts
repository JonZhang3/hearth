import { createHash } from 'node:crypto';
import {
  mkdirSync,
  readFileSync,
  readdirSync,
  renameSync,
  statSync,
  unlinkSync,
  writeFileSync,
} from 'node:fs';
import { join } from 'node:path';

const PANE_LIMIT_BYTES = 5 * 1024 * 1024;
const GLOBAL_LIMIT_BYTES = 200 * 1024 * 1024;
const FLUSH_DELAY_MS = 250;

interface HistoryEntry {
  chunks: Buffer[];
  head: number;
  bytes: number;
  timer?: ReturnType<typeof setTimeout>;
}

export interface TerminalHistoryStoreOptions {
  paneLimitBytes?: number;
  globalLimitBytes?: number;
  flushDelayMs?: number;
}

/** Owns bounded ANSI history files without exposing filesystem details to TerminalManager. */
export class TerminalHistoryStore {
  private readonly entries = new Map<string, HistoryEntry>();
  private readonly activeKeys = new Set<string>();

  private readonly paneLimitBytes: number;
  private readonly globalLimitBytes: number;
  private readonly flushDelayMs: number;

  constructor(
    private readonly rootPath: string,
    options: TerminalHistoryStoreOptions = {},
  ) {
    this.paneLimitBytes = options.paneLimitBytes ?? PANE_LIMIT_BYTES;
    this.globalLimitBytes = options.globalLimitBytes ?? GLOBAL_LIMIT_BYTES;
    this.flushDelayMs = options.flushDelayMs ?? FLUSH_DELAY_MS;
    mkdirSync(rootPath, { recursive: true });
  }

  read(workspaceId: string, paneId: string): string {
    const key = this.key(workspaceId, paneId);
    return this.materialize(this.getEntry(key)).toString('utf8');
  }

  append(workspaceId: string, paneId: string, data: string): void {
    if (!data) return;
    const key = this.key(workspaceId, paneId);
    const entry = this.getEntry(key);
    this.appendChunk(entry, Buffer.from(data, 'utf8'));
    if (entry.timer) clearTimeout(entry.timer);
    entry.timer = setTimeout(() => this.flushKey(key), this.flushDelayMs);
    entry.timer.unref?.();
  }

  delete(workspaceId: string, paneId: string): void {
    const key = this.key(workspaceId, paneId);
    const entry = this.entries.get(key);
    if (entry?.timer) clearTimeout(entry.timer);
    this.entries.delete(key);
    try {
      unlinkSync(this.path(key));
    } catch {
      /* Deletion is idempotent. */
    }
  }

  setActive(workspaceId: string, paneId: string, active: boolean): void {
    const key = this.key(workspaceId, paneId);
    if (active) this.activeKeys.add(key);
    else this.activeKeys.delete(key);
  }

  flush(): void {
    for (const key of this.entries.keys()) this.flushKey(key);
    this.enforceGlobalQuota();
  }

  close(): void {
    this.flush();
    for (const entry of this.entries.values()) if (entry.timer) clearTimeout(entry.timer);
  }

  private flushKey(key: string): void {
    const entry = this.entries.get(key);
    if (!entry) return;
    if (entry.timer) clearTimeout(entry.timer);
    entry.timer = undefined;
    const destination = this.path(key);
    const temporary = `${destination}.${process.pid}.tmp`;
    writeFileSync(temporary, this.materialize(entry), { mode: 0o600 });
    renameSync(temporary, destination);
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
      } catch {
        /* A concurrently opened history remains for the next quota pass. */
      }
    }
  }

  private getEntry(key: string): HistoryEntry {
    const cached = this.entries.get(key);
    if (cached) return cached;
    const data = this.readEntryData(key);
    const entry = { chunks: data.length > 0 ? [data] : [], head: 0, bytes: data.length };
    this.entries.set(key, entry);
    return entry;
  }

  private readEntryData(key: string): Buffer {
    try {
      return this.clampTail(readFileSync(this.path(key)));
    } catch {
      return Buffer.alloc(0);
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
    if (entry.bytes === 0) return Buffer.alloc(0);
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
