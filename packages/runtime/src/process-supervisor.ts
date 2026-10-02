import { spawn, type ChildProcess, type SpawnOptions } from 'node:child_process';
import type { InternalProcessRegistry, InternalProcessOwner } from './internal-process-registry.ts';

/** Owns long-lived Provider processes and guarantees bounded shutdown. */
export class ProcessSupervisor {
  private readonly children = new Set<ChildProcess>();

  constructor(
    private readonly processRegistry?: InternalProcessRegistry,
    private readonly owner?: InternalProcessOwner,
  ) {}

  /** Starts and tracks a child process until it exits. */
  spawn(command: string, args: ReadonlyArray<string>, options: SpawnOptions): ChildProcess {
    const child = spawn(command, args, options);
    this.children.add(child);
    const releasePid = this.processRegistry?.track(child, this.owner);
    const release = (): void => {
      this.children.delete(child);
      releasePid?.();
    };
    child.once('exit', release);
    child.once('error', release);
    return child;
  }

  /** Requests graceful termination and escalates after the grace period. */
  async stop(child: ChildProcess, graceMs = 2_000): Promise<void> {
    if (!this.children.has(child) || child.exitCode !== null) return;
    await new Promise<void>((resolve) => {
      let settled = false;
      const finish = (): void => {
        if (settled) return;
        settled = true;
        clearTimeout(force);
        this.children.delete(child);
        resolve();
      };
      const force = setTimeout(() => {
        child.kill('SIGKILL');
        const exitFallback = setTimeout(finish, graceMs);
        exitFallback.unref();
      }, graceMs);
      force.unref();
      child.once('exit', finish);
      child.once('error', finish);
      child.kill('SIGTERM');
    });
  }

  /** Stops every process still owned by the runtime. */
  async dispose(): Promise<void> {
    await Promise.all([...this.children].map((child) => this.stop(child)));
  }
}
