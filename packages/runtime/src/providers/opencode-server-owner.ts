import type { ChildProcess } from 'node:child_process';
import { createServer } from 'node:net';
import type { ProviderInstanceConfig } from '@hearth/contracts';
import type { InternalProcessRegistry } from '../internal-process-registry.ts';
import { ProcessSupervisor } from '../process-supervisor.ts';
import { providerEnvironment } from './shared.ts';
import { resolveProviderLaunch } from '../provider-command.ts';

export interface OpenCodeServer {
  url: string;
  child?: ChildProcess;
}

export interface OpenCodeServerLease {
  server: OpenCodeServer;
  release(immediate?: boolean): Promise<void>;
}

/** Owns one shared OpenCode service across inventory probes and active sessions. */
export class OpenCodeServerOwner {
  private readonly supervisor: ProcessSupervisor;
  private server?: OpenCodeServer;
  private serverStartup?: Promise<OpenCodeServer>;
  private borrowers = 0;
  private pendingAcquirers = 0;
  private idleTimer?: NodeJS.Timeout;
  private disposed = false;

  constructor(
    private readonly config: ProviderInstanceConfig,
    processRegistry?: InternalProcessRegistry,
    private readonly idleTimeoutMs = 30_000,
    private readonly onUnexpectedExit?: (code: number | null) => void,
    private readonly environmentOverrides: NodeJS.ProcessEnv = {},
  ) {
    this.supervisor = new ProcessSupervisor(processRegistry, { label: config.displayName });
  }

  /** Acquires a cancellable lease without allowing an interrupted waiter to leak ownership. */
  async acquire(signal?: AbortSignal): Promise<OpenCodeServerLease> {
    this.throwIfUnavailable(signal);
    this.clearIdleTimer();
    this.pendingAcquirers += 1;
    const startup = this.ensureServer();
    let acquired = false;
    try {
      const server = await this.waitForServer(startup, signal);
      this.throwIfUnavailable(signal);
      this.borrowers += 1;
      acquired = true;
      let released = false;
      return {
        server,
        release: async (immediate = false) => {
          if (released) return;
          released = true;
          if (this.server === server) this.borrowers = Math.max(0, this.borrowers - 1);
          if (immediate) await this.stopIfUnused();
          else this.scheduleIdleStop();
        },
      };
    } catch (error) {
      // Startup remains shared with other waiters, but an abandoned final waiter must close it when it settles.
      void startup.then(
        () => this.stopIfUnused(),
        () => undefined,
      );
      throw error;
    } finally {
      this.pendingAcquirers = Math.max(0, this.pendingAcquirers - 1);
      if (!acquired && this.pendingAcquirers === 0) void this.stopIfUnused();
    }
  }

  /** Runs a cancellable operation under a lease and closes an unused owned service after failures. */
  async withServer<T>(
    signal: AbortSignal,
    operation: (server: OpenCodeServer) => Promise<T>,
  ): Promise<T> {
    const lease = await this.acquire(signal);
    let rejectAbort!: (reason: unknown) => void;
    const aborted = new Promise<never>((_resolve, reject) => {
      rejectAbort = reject;
    });
    const handleAbort = (): void => rejectAbort(this.abortReason(signal));
    signal.addEventListener('abort', handleAbort, { once: true });
    try {
      if (signal.aborted) throw this.abortReason(signal);
      const result = await Promise.race([operation(lease.server), aborted]);
      await lease.release();
      return result;
    } catch (error) {
      await lease.release(true);
      throw error;
    } finally {
      signal.removeEventListener('abort', handleAbort);
    }
  }

  /** Stops startup and owned processes immediately; external services are never terminated. */
  async dispose(): Promise<void> {
    if (this.disposed) return;
    this.disposed = true;
    this.clearIdleTimer();
    await this.supervisor.dispose();
    await this.serverStartup?.catch(() => undefined);
    await this.stopOwnedServer();
  }

  private async waitForServer(
    startup: Promise<OpenCodeServer>,
    signal?: AbortSignal,
  ): Promise<OpenCodeServer> {
    if (!signal) return startup;
    let rejectAbort!: (reason: unknown) => void;
    const aborted = new Promise<never>((_resolve, reject) => {
      rejectAbort = reject;
    });
    const handleAbort = (): void => rejectAbort(this.abortReason(signal));
    signal.addEventListener('abort', handleAbort, { once: true });
    try {
      if (signal.aborted) throw this.abortReason(signal);
      return await Promise.race([startup, aborted]);
    } finally {
      signal.removeEventListener('abort', handleAbort);
    }
  }

  private ensureServer(): Promise<OpenCodeServer> {
    if (this.server) return Promise.resolve(this.server);
    if (this.config.serverUrl) {
      this.server = { url: this.config.serverUrl };
      return Promise.resolve(this.server);
    }
    if (this.serverStartup) return this.serverStartup;
    const startup = this.startOwnedServer();
    this.serverStartup = startup;
    void startup
      .finally(() => {
        if (this.serverStartup === startup) this.serverStartup = undefined;
      })
      .catch(() => undefined);
    return startup;
  }

  /** Starts an owned service and commits its identity only after readiness is confirmed. */
  private async startOwnedServer(): Promise<OpenCodeServer> {
    const port = await this.reservePort();
    if (this.disposed) throw new Error('OpenCode server owner was disposed during startup.');
    const env = providerEnvironment(this.config, this.environmentOverrides);
    const launch = await resolveProviderLaunch(this.config.binaryPath, 'opencode-ai', env);
    if (this.disposed) throw new Error('OpenCode server owner was disposed during startup.');
    const child = this.supervisor.spawn(
      launch.command,
      [...launch.args, 'serve', '--hostname=127.0.0.1', `--port=${port}`],
      {
        env,
        stdio: ['ignore', 'pipe', 'pipe'],
      },
    );
    try {
      const url = await new Promise<string>((resolve, reject) => {
        const timeout = setTimeout(
          () => reject(new Error('Timed out waiting for OpenCode server.')),
          10_000,
        );
        let output = '';
        child.stdout?.setEncoding('utf8').on('data', (chunk: string) => {
          output += chunk;
          const match = output.match(/opencode server listening.*?(https?:\/\/[^\s]+)/i);
          if (match?.[1]) {
            clearTimeout(timeout);
            resolve(match[1]);
          }
        });
        child.stderr?.setEncoding('utf8').on('data', () => undefined);
        child.once('error', (error) => {
          clearTimeout(timeout);
          reject(error);
        });
        child.once('exit', (code) => {
          clearTimeout(timeout);
          if (!output.match(/opencode server listening.*?(https?:\/\/[^\s]+)/i))
            reject(new Error(`OpenCode server exited with ${code}.`));
          this.handleExit(child, code);
        });
      });
      if (this.disposed || child.exitCode !== null || child.signalCode !== null)
        throw new Error('OpenCode server stopped during startup.');
      const server = { url, child };
      this.server = server;
      return server;
    } catch (error) {
      await this.supervisor.stop(child);
      throw error;
    }
  }

  /** Stops an unused owned service after the configured idle grace period. */
  private scheduleIdleStop(): void {
    if (this.config.serverUrl || this.borrowers > 0 || this.pendingAcquirers > 0 || this.disposed)
      return;
    this.clearIdleTimer();
    this.idleTimer = setTimeout(() => void this.stopIfUnused(), this.idleTimeoutMs);
    this.idleTimer.unref();
  }

  private async stopIfUnused(): Promise<void> {
    if (!this.server || this.borrowers > 0 || this.pendingAcquirers > 0) return;
    await this.stopOwnedServer();
  }

  /** Clears owned identity before termination so planned exits cannot trigger recovery. */
  private async stopOwnedServer(): Promise<void> {
    this.clearIdleTimer();
    const child = this.server?.child;
    this.server = undefined;
    if (child) await this.supervisor.stop(child);
  }

  private handleExit(child: ChildProcess, code: number | null): void {
    if (this.server?.child !== child) return;
    this.server = undefined;
    this.borrowers = 0;
    this.onUnexpectedExit?.(code);
  }

  private clearIdleTimer(): void {
    if (this.idleTimer) clearTimeout(this.idleTimer);
    this.idleTimer = undefined;
  }

  private throwIfUnavailable(signal?: AbortSignal): void {
    if (this.disposed) throw new Error('OpenCode server owner is disposed.');
    if (signal?.aborted) throw this.abortReason(signal);
  }

  private abortReason(signal: AbortSignal): unknown {
    return signal.reason ?? new Error('OpenCode operation was cancelled.');
  }

  private reservePort(): Promise<number> {
    return new Promise((resolve, reject) => {
      const server = createServer();
      server.once('error', reject);
      server.listen(0, '127.0.0.1', () => {
        const address = server.address();
        const port = typeof address === 'object' && address ? address.port : 0;
        server.close(() => resolve(port));
      });
    });
  }
}
