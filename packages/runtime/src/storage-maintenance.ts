import { Worker } from 'node:worker_threads';

/** Full integrity scans use a separate read-only SQLite connection, never the RPC event loop. */
export async function checkStorageIntegrity(path: string, signal: AbortSignal): Promise<void> {
  if (path === ':memory:' || signal.aborted) return;
  const worker = new Worker(
    `
    const { parentPort, workerData } = require('node:worker_threads');
    const { DatabaseSync } = require('node:sqlite');
    const db = new DatabaseSync(workerData, { readOnly: true });
    try { parentPort.postMessage(!!db.prepare('PRAGMA foreign_key_check').get()); }
    finally { db.close(); }
  `,
    { eval: true, workerData: path },
  );
  const abort = () => {
    void worker.terminate();
  };
  signal.addEventListener('abort', abort, { once: true });
  try {
    await new Promise<void>((resolve, reject) => {
      worker.once('message', (invalid) =>
        invalid
          ? reject(new Error('Hearth SQLite integrity check found invalid foreign key references.'))
          : resolve(),
      );
      worker.once('error', reject);
      worker.once('exit', (code) =>
        signal.aborted || code === 0
          ? resolve()
          : reject(new Error(`Storage check worker exited (${code}).`)),
      );
      if (signal.aborted) abort();
    });
  } finally {
    signal.removeEventListener('abort', abort);
    await worker.terminate();
  }
}
