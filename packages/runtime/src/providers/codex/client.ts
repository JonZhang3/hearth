import { spawn, type ChildProcessWithoutNullStreams } from 'node:child_process';
import { HearthRuntimeError } from '../../errors';
import { CodexJsonRpcMessageSchema } from './protocol';
import type {
  InternalProcessRegistry,
  InternalProcessOwner,
} from '../../internal-process-registry.ts';

interface PendingRequest {
  timeout: ReturnType<typeof setTimeout>;
  resolve(value: unknown): void;
  reject(error: Error): void;
}
type NotificationHandler = (method: string, params: unknown) => void;
type ServerRequestHandler = (id: string | number, method: string, params: unknown) => void;
type ExitHandler = (error: Error) => void;

/** Minimal bidirectional client for Codex app-server's JSONL protocol. */
export class CodexAppServerClient {
  private readonly child: ChildProcessWithoutNullStreams;
  private readonly pending = new Map<number, PendingRequest>();
  private nextId = 1;
  private notificationHandler?: NotificationHandler;
  private serverRequestHandler?: ServerRequestHandler;
  private exitHandler?: ExitHandler;
  private closing = false;
  private closeTask?: Promise<void>;
  private readonly termination: Promise<void>;
  private resolveTermination!: () => void;
  private terminated = false;

  constructor(
    binaryPath: string,
    cwd: string,
    environment: NodeJS.ProcessEnv,
    processRegistry?: InternalProcessRegistry,
    owner?: InternalProcessOwner,
  ) {
    this.child = spawn(binaryPath, ['app-server'], {
      cwd,
      env: environment,
      stdio: ['pipe', 'pipe', 'pipe'],
    });
    // Observe termination for the entire process lifetime so close never waits for an event that already occurred.
    this.termination = new Promise<void>((resolve) => {
      this.resolveTermination = resolve;
    });
    processRegistry?.track(this.child, owner);
    let buffered = '';
    this.child.stdout.setEncoding('utf8');
    this.child.stdout.on('data', (chunk: string) => {
      buffered += chunk;
      const lines = buffered.split('\n');
      buffered = lines.pop() ?? '';
      for (const line of lines) if (line.trim()) this.handleLine(line);
    });
    this.child.stderr.setEncoding('utf8');
    // Always drain stderr. Provider diagnostics must never block the protocol pipe.
    this.child.stderr.on('data', () => undefined);
    this.child.once('error', (error) => {
      this.markTerminated();
      this.handleExit(error);
    });
    this.child.once('exit', (code) => {
      this.markTerminated();
      if (!this.closing) this.handleExit(new Error(`Codex app-server exited with code ${code}.`));
    });
  }

  onNotification(handler: NotificationHandler): void {
    this.notificationHandler = handler;
  }
  onServerRequest(handler: ServerRequestHandler): void {
    this.serverRequestHandler = handler;
  }
  onExit(handler: ExitHandler): void {
    this.exitHandler = handler;
  }

  request(method: string, params: unknown, timeoutMs = 30_000): Promise<unknown> {
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      const timeout = setTimeout(() => {
        this.pending.delete(id);
        reject(
          new HearthRuntimeError(
            'CODEX_RPC_TIMEOUT',
            `Codex request ${method} timed out.`,
            true,
            'codex',
          ),
        );
      }, timeoutMs);
      this.pending.set(id, { timeout, resolve, reject });
      this.write({ id, method, params });
    });
  }

  notify(method: string, params: unknown): void {
    this.write({ method, params });
  }
  respond(id: string | number, result: unknown): void {
    this.write({ id, result });
  }
  respondError(id: string | number, code: number, message: string): void {
    this.write({ id, error: { code, message } });
  }

  private write(value: unknown): void {
    if (!this.child.stdin.writable)
      throw new HearthRuntimeError(
        'CODEX_PROCESS_CLOSED',
        'Codex app-server input is closed.',
        true,
        'codex',
      );
    this.child.stdin.write(`${JSON.stringify(value)}\n`);
  }

  private handleLine(line: string): void {
    let message: ReturnType<typeof CodexJsonRpcMessageSchema.parse>;
    try {
      message = CodexJsonRpcMessageSchema.parse(JSON.parse(line));
    } catch {
      return;
    }
    if (typeof message.id === 'number' && ('result' in message || 'error' in message)) {
      const pending = this.pending.get(message.id);
      if (!pending) return;
      clearTimeout(pending.timeout);
      this.pending.delete(message.id);
      if (message.error) {
        const error = message.error as { code?: unknown; message?: unknown; data?: unknown };
        const rpcCode = typeof error.code === 'number' ? error.code : undefined;
        pending.reject(
          new HearthRuntimeError(
            rpcCode === -32601 ? 'CODEX_RPC_METHOD_NOT_FOUND' : 'CODEX_RPC_ERROR',
            typeof error.message === 'string' ? error.message : JSON.stringify(message.error),
            rpcCode !== -32601,
            'codex',
            {
              ...(rpcCode !== undefined ? { rpcCode } : {}),
              ...(error.data !== undefined ? { data: error.data } : {}),
            },
          ),
        );
      } else pending.resolve(message.result);
      return;
    }
    if (
      (typeof message.id === 'number' || typeof message.id === 'string') &&
      typeof message.method === 'string'
    ) {
      this.serverRequestHandler?.(message.id, message.method, message.params);
      return;
    }
    if (typeof message.method === 'string')
      this.notificationHandler?.(message.method, message.params);
  }

  private failAll(error: Error): void {
    for (const pending of this.pending.values()) {
      clearTimeout(pending.timeout);
      pending.reject(error);
    }
    this.pending.clear();
  }

  async close(): Promise<void> {
    if (this.closeTask) return this.closeTask;
    this.closing = true;
    this.failAll(
      new HearthRuntimeError('CODEX_PROCESS_CLOSED', 'Codex app-server was closed.', true, 'codex'),
    );
    if (this.child.stdin.writable) this.child.stdin.end();
    if (this.child.exitCode !== null || this.child.signalCode !== null) this.markTerminated();
    this.closeTask = this.closeProcess();
    return this.closeTask;
  }

  /** Terminates the process with a bounded graceful period and a bounded forced period. */
  private async closeProcess(): Promise<void> {
    if (this.terminated) return;
    this.child.kill('SIGTERM');
    if (await this.waitForTermination(2_000)) return;
    this.child.kill('SIGKILL');
    await this.waitForTermination(2_000);
  }

  /** Waits for the construction-time termination signal without leaving a timer behind. */
  private async waitForTermination(timeoutMs: number): Promise<boolean> {
    if (this.terminated) return true;
    let timeout: ReturnType<typeof setTimeout> | undefined;
    const expired = new Promise<false>((resolve) => {
      timeout = setTimeout(() => resolve(false), timeoutMs);
      timeout.unref();
    });
    const terminated = await Promise.race([this.termination.then(() => true as const), expired]);
    if (timeout) clearTimeout(timeout);
    return terminated;
  }

  /** Settles the shared termination signal exactly once for exit, signal, and spawn-error paths. */
  private markTerminated(): void {
    if (this.terminated) return;
    this.terminated = true;
    this.resolveTermination();
  }

  private handleExit(error: Error): void {
    this.failAll(error);
    this.exitHandler?.(error);
  }
}
