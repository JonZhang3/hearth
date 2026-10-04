interface RestartProcess {
  readonly pid?: number;
  kill(): void;
  once(event: 'exit', listener: () => void): unknown;
}

/** Clears deadline timers after early completion so management does not retain stale callbacks. */
async function bounded<T>(work: Promise<T>, milliseconds: number, message: string): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    return await Promise.race([
      work,
      new Promise<never>((_, reject) => {
        timer = setTimeout(() => reject(new Error(message)), milliseconds);
      }),
    ]);
  } finally {
    clearTimeout(timer);
  }
}

/** Stops the previous process before launching a replacement and reporting its ready identity. */
export async function restartManagedRuntime(options: {
  child?: RestartProcess;
  flush(): Promise<unknown>;
  owns(child: RestartProcess): boolean;
  prepareForceKill?(): Promise<void>;
  forceKill(pid: number): void | Promise<void>;
  quitting(): boolean;
  start(): void;
  ready(): Promise<string>;
  gracefulTimeout?: number;
  forceTimeout?: number;
}): Promise<{ runtimeInstanceId: string }> {
  const child = options.child;
  if (child) {
    const exited = new Promise<void>((resolve) => child.once('exit', resolve));
    await options.prepareForceKill?.();
    await bounded(options.flush(), 3_000, 'Runtime flush timed out.').catch(() => undefined);
    if (options.owns(child)) child.kill();
    try {
      await bounded(
        exited,
        options.gracefulTimeout ?? 8_000,
        'Runtime graceful shutdown timed out.',
      );
    } catch {
      if (options.owns(child) && child.pid) await options.forceKill(child.pid);
      await bounded(exited, options.forceTimeout ?? 3_000, 'Runtime did not stop.');
    }
  }
  if (options.quitting()) throw new Error('Application is shutting down.');
  options.start();
  const runtimeInstanceId = await options.ready();
  if (options.quitting()) throw new Error('Runtime restart was interrupted.');
  return { runtimeInstanceId };
}

/** Coalesces identical management requests while rejecting conflicting destructive actions. */
export class ResourceManagementQueue {
  private pending?: { kind: 'restart' | 'terminate'; promise: Promise<unknown> };

  run<T>(kind: 'restart' | 'terminate', action: () => Promise<T>): Promise<T> {
    if (this.pending)
      return this.pending.kind === kind
        ? (this.pending.promise as Promise<T>)
        : Promise.reject(new Error('Resource management is already in progress.'));
    const promise = Promise.resolve().then(action);
    this.pending = { kind, promise };
    void promise
      .finally(() => {
        if (this.pending?.promise === promise) this.pending = undefined;
      })
      .catch(() => undefined);
    return promise;
  }
}
