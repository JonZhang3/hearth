const SYNC_TERMINAL_FIT_EVENT = "hearth:sync-terminal-fit";

/** Requests a synchronous fit for discrete layout changes that complete before paint. */
export function notifySyncTerminalFit(): void {
  window.dispatchEvent(new Event(SYNC_TERMINAL_FIT_EVENT));
}

/** Subscribes a mounted Terminal to synchronous discrete-layout fit requests. */
export function onSyncTerminalFit(listener: () => void): () => void {
  window.addEventListener(SYNC_TERMINAL_FIT_EVENT, listener);
  return () => window.removeEventListener(SYNC_TERMINAL_FIT_EVENT, listener);
}
