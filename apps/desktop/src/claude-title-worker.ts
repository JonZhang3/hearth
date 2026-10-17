import { parentPort, workerData } from 'node:worker_threads';
import { loadClaudeSdk } from '../../../packages/runtime/src/providers/sdk-loader.ts';

// A separate bundle keeps the SDK available in packaged apps without exposing
// account-specific environment changes to the shared Runtime process.
void (async () => {
  const sdk = await loadClaudeSdk();
  if (workerData.title !== undefined) {
    await sdk.renameSession(workerData.sessionId, workerData.title, { dir: workerData.cwd });
    return;
  }
  const info = await sdk.getSessionInfo(workerData.sessionId, { dir: workerData.cwd });
  return info?.customTitle || (info?.summary !== info?.firstPrompt ? info?.summary : undefined);
})().then(
  (value) => parentPort?.postMessage({ value }),
  (error) => parentPort?.postMessage({ error: String(error) }),
);
