import { spawn, type ChildProcess, type SpawnOptions } from 'node:child_process';

/** Owns long-lived Provider processes and guarantees bounded shutdown. */
export class ProcessSupervisor {
  private readonly children = new Set<ChildProcess>();

  /** Starts and tracks a child process until it exits. */
  spawn(command: string, args: ReadonlyArray<string>, options: SpawnOptions): ChildProcess {
    const child = spawn(command, args, options);
    this.children.add(child);
    child.once('exit', () => this.children.delete(child));
    child.once('error', () => this.children.delete(child));
    return child;
  }

  /** Requests graceful termination and escalates after the grace period. */
  async stop(child: ChildProcess, graceMs = 2_000): Promise<void> {
    if (!this.children.has(child) || child.exitCode !== null) return;
    await new Promise<void>((resolve) => {
      const force = setTimeout(() => {
        child.kill('SIGKILL');
        this.children.delete(child);
        resolve();
      }, graceMs);
      child.once('exit', () => {
        clearTimeout(force);
        resolve();
      });
      child.kill('SIGTERM');
    });
  }

  /** Stops every process still owned by the runtime. */
  async dispose(): Promise<void> {
    await Promise.all([...this.children].map((child) => this.stop(child)));
  }
}
