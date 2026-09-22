interface RuntimeSignalProcess {
  on(signal: 'SIGINT', listener: () => void): unknown;
  once(signal: 'SIGTERM', listener: () => void): unknown;
  exit(code: number): void;
}

/** Registers Runtime signals while preserving Electron Main as the application shutdown owner. */
export function registerRuntimeSignalHandlers(
  target: RuntimeSignalProcess,
  shutdown: () => Promise<void>,
): void {
  target.once('SIGTERM', () => {
    void shutdown().finally(() => target.exit(0));
  });
  target.on('SIGINT', () => undefined);
}
