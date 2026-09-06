import type { ChildProcess } from 'node:child_process';

/** Tracks child processes owned by the Runtime so product discovery can exclude internal services. */
export class InternalProcessRegistry {
  private readonly pids = new Set<number>();

  /** Registers a child until it exits and returns an idempotent release callback. */
  track(child: ChildProcess): () => void {
    const pid = child.pid;
    if (!pid) return () => undefined;
    this.pids.add(pid);
    let released = false;
    const release = (): void => {
      if (released) return;
      released = true;
      this.pids.delete(pid);
    };
    child.once('exit', release);
    child.once('error', release);
    return release;
  }

  /** Returns whether a PID belongs to an internal Runtime child process. */
  has(pid: number): boolean {
    return this.pids.has(pid);
  }
}
