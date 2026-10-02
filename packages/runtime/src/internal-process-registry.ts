import type { ChildProcess } from 'node:child_process';
import type { ThreadId } from '@hearth/contracts';

export interface InternalProcessOwner {
  threadId?: ThreadId;
  label?: string;
}

/** Tracks child processes owned by the Runtime so product discovery can exclude internal services. */
export class InternalProcessRegistry {
  private readonly pids = new Map<number, InternalProcessOwner & { pid: number; id: string }>();
  private sequence = 0;

  /** Registers a child until it exits and returns an idempotent release callback. */
  track(child: ChildProcess, owner: InternalProcessOwner = {}): () => void {
    const pid = child.pid;
    if (!pid) return () => undefined;
    const entry = { ...owner, pid, id: `internal:${++this.sequence}` };
    this.pids.set(pid, entry);
    let released = false;
    const release = (): void => {
      if (released) return;
      released = true;
      if (this.pids.get(pid) === entry) this.pids.delete(pid);
      child.removeListener('exit', release);
      child.removeListener('error', release);
    };
    child.once('exit', release);
    child.once('error', release);
    return release;
  }

  /** Returns whether a PID belongs to an internal Runtime child process. */
  has(pid: number): boolean {
    return this.pids.has(pid);
  }

  /** Returns live registration identities without granting process-control access. */
  list(): (InternalProcessOwner & { pid: number; id: string })[] {
    return [...this.pids.values()];
  }
}
