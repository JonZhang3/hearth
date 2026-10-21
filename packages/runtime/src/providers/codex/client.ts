import { execFile, spawn, type ChildProcessWithoutNullStreams } from 'node:child_process';
import { resolveCodexBinary } from './executable';
import { OwnedProcessTree } from '../../owned-process-tree';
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
  private terminated = false;
  private exitReported = false;
  private readonly processTree?: OwnedProcessTree;
  private readonly identityReady: Promise<void>;
  private identityError?: unknown;

  constructor(
    binaryPath: string,
    cwd: string,
    environment: NodeJS.ProcessEnv,
    processRegistry?: InternalProcessRegistry,
    owner?: InternalProcessOwner,
    configOverrides: string[] = [],
  ) {
    this.child = spawn(
      resolveCodexBinary(binaryPath, cwd, environment),
      ['app-server', ...configOverrides.flatMap((value) => ['--config', value])],
      {
        cwd,
        env: environment,
        stdio: ['pipe', 'pipe', 'pipe'],
        windowsHide: true,
        // Isolate owned tool descendants so shutdown can signal them after the leader exits.
        detached: process.platform !== 'win32',
      },
    );
    if (this.child.pid) this.processTree = new OwnedProcessTree(this.child.pid);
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
    // A remote CLI can exit between readiness and a write; stream errors must settle RPCs.
    this.child.stdin.on('error', (error) => {
      this.markTerminated();
      this.handleExit(error);
    });
    this.child.once('error', (error) => {
      this.markTerminated();
      this.handleExit(error);
    });
    this.child.once('exit', (code) => {
      this.markTerminated();
      if (!this.closing) this.handleExit(new Error(`Codex app-server exited with code ${code}.`));
    });
    // Capture before callers can issue protocol requests; failure is retried while the handle is live.
    this.identityReady = this.captureIdentity().catch((error: unknown) => {
      this.identityError = error;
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

  async request(method: string, params: unknown, timeoutMs = 30_000): Promise<unknown> {
    await this.ensureIdentity();
    if (!this.isReady)
      throw new HearthRuntimeError(
        'CODEX_PROCESS_CLOSED',
        'Codex app-server is closed.',
        true,
        'codex',
      );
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

  private captureIdentity(): Promise<void> {
    return (
      this.processTree?.initialize(
        () => !this.terminated && this.child.exitCode === null && this.child.signalCode === null,
      ) ?? Promise.resolve()
    );
  }

  private async ensureIdentity(): Promise<void> {
    await this.identityReady;
    if (this.identityError !== undefined) {
      await this.captureIdentity();
      this.identityError = undefined;
    }
  }

  /** A closing client retains cleanup ownership but cannot accept another turn. */
  get isReady(): boolean {
    return !this.closing && !this.terminated;
  }

  async close(): Promise<void> {
    if (this.closeTask) return this.closeTask;
    this.closing = true;
    this.failAll(
      new HearthRuntimeError('CODEX_PROCESS_CLOSED', 'Codex app-server was closed.', true, 'codex'),
    );
    if (this.child.exitCode !== null || this.child.signalCode !== null) this.markTerminated();
    this.closeTask = this.closeProcess().catch((error: unknown) => {
      this.closeTask = undefined;
      throw error;
    });
    return this.closeTask;
  }

  /** Closes the owned process group, including tools whose leader has already exited. */
  private async closeProcess(): Promise<void> {
    const pid = this.child.pid;
    if (!pid) return;
    await this.ensureIdentity();
    await this.processTree?.live();
    if (this.child.stdin.writable) this.child.stdin.end();
    await this.signalTree(pid, 'SIGTERM');
    if (await this.waitForTreeExit(pid, 2_000)) return;
    console.info('[codex-process] escalating shutdown', { pid });
    await this.signalTree(pid, 'SIGKILL');
    if (await this.waitForTreeExit(pid, 2_000)) return;
    throw new HearthRuntimeError(
      'CODEX_PROCESS_CLOSE_FAILED',
      `Codex process tree ${pid} did not exit within the shutdown deadline.`,
      true,
      'codex',
    );
  }

  private async signalTree(pid: number, signal: NodeJS.Signals): Promise<void> {
    const live = (await this.processTree?.live()) ?? [];
    if (process.platform === 'win32') {
      // Capture before stdin EOF; descendants remain addressable if the root exits first.
      for (const row of live.reverse()) {
        await new Promise<void>((resolve, reject) => {
          execFile(
            'taskkill',
            ['/PID', String(row.pid), '/T', '/F'],
            { timeout: 2_000 },
            (error) => {
              if (!error) resolve();
              else
                this.processTree!.live().then((remaining) => {
                  if (remaining.some((item) => item.pid === row.pid)) reject(error);
                  else resolve();
                }, reject);
            },
          );
        });
      }
      return;
    }
    // Once the root identity is known, never signal a group through a recycled leader PID.
    if (this.processTree?.hasCapturedRoot && live.some((row) => row.pid === pid))
      this.signalGroup(pid, signal);
    for (const row of live.reverse()) {
      try {
        process.kill(row.pid, signal);
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== 'ESRCH') throw error;
      }
    }
  }

  private signalGroup(pid: number, signal: NodeJS.Signals): void {
    try {
      process.kill(-pid, signal);
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== 'ESRCH') throw error;
    }
  }

  private async waitForTreeExit(pid: number, timeoutMs: number): Promise<boolean> {
    const deadline = Date.now() + timeoutMs;
    do {
      const descendants = (await this.processTree?.live()) ?? [];
      let groupAlive = false;
      if (
        process.platform !== 'win32' &&
        this.processTree?.hasCapturedRoot &&
        descendants.some((row) => row.pid === pid)
      ) {
        try {
          process.kill(-pid, 0);
          groupAlive = true;
        } catch (error) {
          if ((error as NodeJS.ErrnoException).code !== 'ESRCH') throw error;
        }
      }
      if (!descendants.length && !groupAlive) return true;
      if (Date.now() >= deadline) return false;
      await new Promise<void>((resolve) => setTimeout(resolve, 20));
    } while (true);
  }

  /** Records exit and spawn failure before callers decide whether the client can be reused. */
  private markTerminated(): void {
    if (this.terminated) return;
    this.terminated = true;
  }

  private handleExit(error: Error): void {
    if (this.exitReported) return;
    this.exitReported = true;
    this.failAll(error);
    this.exitHandler?.(error);
  }
}
