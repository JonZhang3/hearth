import { spawn, type ChildProcessWithoutNullStreams } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { StringDecoder } from 'node:string_decoder';

// Eight 10 MiB attachments expand to roughly 107 MiB in base64.
export const PI_RPC_MAX_FRAME_BYTES = 128 * 1024 * 1024;

export type PiRpcRecord = Record<string, any>;
/** Bounded UTF-8 JSONL decoder; a fragment never splits a Unicode code point. */
export class PiJsonlDecoder {
  private decoder = new StringDecoder('utf8');
  private fragments: string[] = [];
  private bytes = 0;
  push(chunk: Buffer): PiRpcRecord[] {
    const text = this.decoder.write(chunk);
    const records: PiRpcRecord[] = [];
    let start = 0;
    for (;;) {
      const newline = text.indexOf('\n', start);
      const fragment = text.slice(start, newline < 0 ? undefined : newline);
      this.bytes += Buffer.byteLength(fragment);
      if (this.bytes > PI_RPC_MAX_FRAME_BYTES) throw new Error('Pi RPC frame exceeds 128 MiB.');
      this.fragments.push(fragment);
      if (newline < 0) break;
      const line = this.fragments.join('');
      this.fragments = [];
      this.bytes = 0;
      if (line.trim()) {
        const value = JSON.parse(line);
        if (!value || typeof value !== 'object' || Array.isArray(value))
          throw new Error('Invalid Pi RPC frame.');
        records.push(value);
      }
      start = newline + 1;
    }
    return records;
  }
}

/** One CLI process per session, with correlated responses and bounded pending work. */
export class PiRpcClient {
  readonly child: ChildProcessWithoutNullStreams;
  /** Resolves when startup needs a host UI; the event remains buffered for its owner. */
  readonly startupInteraction: Promise<void>;
  private resolveStartupInteraction!: () => void;
  private pending = new Map<string, { resolve(value: any): void; reject(error: Error): void }>();
  private listeners = new Set<(event: PiRpcRecord) => void>();
  private startupEvents: PiRpcRecord[] | undefined = [];
  private writes: Promise<void> = Promise.resolve();
  private queuedBytes = 0;
  private closed?: Error;
  private stopping?: Promise<void>;
  constructor(binary: string, args: string[], options: { cwd?: string; env: NodeJS.ProcessEnv }) {
    this.startupInteraction = new Promise((resolve) => {
      this.resolveStartupInteraction = resolve;
    });
    this.child = spawn(binary, args, { ...options, stdio: 'pipe' });
    const decoder = new PiJsonlDecoder();
    this.child.stdout.on('data', (chunk: Buffer) => {
      try {
        for (const event of decoder.push(chunk)) {
          if (event.type === 'response' && typeof event.id === 'string') {
            const request = this.pending.get(event.id);
            if (event.success === false)
              request?.reject(new Error(event.error || 'Pi RPC request failed.'));
            else request?.resolve(event.data);
          } else {
            if (this.startupEvents) {
              this.startupEvents.push(event);
              if (
                event.type === 'extension_ui_request' &&
                ['select', 'confirm', 'input', 'editor'].includes(event.method)
              )
                this.resolveStartupInteraction();
            }
            for (const listener of this.listeners) listener(event);
          }
        }
      } catch (error) {
        this.fail(error instanceof Error ? error : new Error(String(error)));
        void this.dispose();
      }
    });
    // Drain stderr without copying user configuration or credentials into diagnostics.
    this.child.stderr.resume();
    this.child.stdin.on('error', (error) => this.fail(error));
    this.child.once('error', (error) => this.fail(error));
    this.child.once('exit', (code, signal) =>
      this.fail(new Error(`Pi CLI exited (${signal ?? code}).`)),
    );
  }
  subscribe(listener: (event: PiRpcRecord) => void): () => void {
    this.listeners.add(listener);
    const buffered = this.startupEvents;
    this.startupEvents = undefined;
    for (const event of buffered ?? []) listener(event);
    return () => this.listeners.delete(listener);
  }
  private fail(error: Error): void {
    if (this.closed) return;
    this.closed = error;
    for (const request of this.pending.values()) request.reject(error);
    for (const listener of this.listeners)
      listener({ type: 'hearth_process_exit', error: error.message });
  }
  send(value: PiRpcRecord, shouldWrite?: () => boolean): Promise<void> {
    const line = JSON.stringify(value) + '\n';
    if (Buffer.byteLength(line) > PI_RPC_MAX_FRAME_BYTES)
      return Promise.reject(new Error('Pi RPC request too large.'));
    const bytes = Buffer.byteLength(line);
    if (this.queuedBytes + bytes > 2 * PI_RPC_MAX_FRAME_BYTES)
      return Promise.reject(new Error('Pi RPC write backlog exceeds 256 MiB.'));
    this.queuedBytes += bytes;
    const write = this.writes.then(
      () =>
        new Promise<void>((resolve, reject) => {
          if (this.closed) return reject(this.closed);
          if (shouldWrite && !shouldWrite()) return resolve();
          // The write callback waits for the stream to flush before the next frame is written.
          this.child.stdin.write(line, (error) => (error ? reject(error) : resolve()));
        }),
    );
    const flushed = write.finally(() => {
      this.queuedBytes -= bytes;
    });
    this.writes = flushed.catch(() => undefined);
    return flushed;
  }
  request(
    type: string,
    data: PiRpcRecord = {},
    options: { signal?: AbortSignal; timeout?: number | null } = {},
  ): Promise<any> {
    if (this.closed) return Promise.reject(this.closed);
    if (options.signal?.aborted) return Promise.reject(options.signal.reason);
    if (this.pending.size >= 256)
      return Promise.reject(new Error('Too many pending Pi RPC requests.'));
    const id = randomUUID();
    return new Promise((resolve, reject) => {
      const finish = (error?: Error, value?: unknown) => {
        if (!this.pending.delete(id)) return;
        clearTimeout(timer);
        options.signal?.removeEventListener('abort', abort);
        error ? reject(error) : resolve(value);
      };
      const abort = () => finish(new Error('Pi RPC request cancelled.'));
      const timer =
        options.timeout === null
          ? undefined
          : setTimeout(
              () => finish(new Error(`Pi RPC ${type} timed out.`)),
              options.timeout ?? 30_000,
            );
      this.pending.set(id, {
        resolve: (value) => finish(undefined, value),
        reject: (error) => finish(error),
      });
      options.signal?.addEventListener('abort', abort, { once: true });
      void this.send({ ...data, type, id }, () => this.pending.has(id)).catch((error) =>
        finish(error),
      );
    });
  }
  dispose(): Promise<void> {
    return (this.stopping ??= (async () => {
      this.fail(new Error('Pi RPC session closed.'));
      if (this.child.exitCode !== null || this.child.signalCode !== null || !this.child.pid) return;
      await new Promise<void>((resolve) => {
        const force = setTimeout(() => this.child.kill('SIGKILL'), 2000);
        this.child.once('exit', () => {
          clearTimeout(force);
          resolve();
        });
        this.child.kill('SIGTERM');
      });
      this.listeners.clear();
    })());
  }
}
