import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';
import { Worker } from 'node:worker_threads';

/** SDK metadata helpers read process.env: isolate each account instead of mutating Runtime's environment. */
export async function claudeSessionTitle(
  env: NodeJS.ProcessEnv,
  sessionId: string,
  cwd: string,
  title?: string,
): Promise<string | undefined> {
  const bundledWorker = process.env.HEARTH_CLAUDE_TITLE_WORKER;
  const sdk = bundledWorker
    ? undefined
    : pathToFileURL(
        createRequire(typeof __filename === 'string' ? __filename : import.meta.url).resolve(
          '@anthropic-ai/claude-agent-sdk',
        ),
      ).href;
  const worker = new Worker(
    bundledWorker ??
      `
    const { parentPort, workerData } = require('node:worker_threads');
    (async () => {
      const sdk = await import(workerData.sdk);
      if (workerData.title !== undefined) {
        await sdk.renameSession(workerData.sessionId, workerData.title, { dir: workerData.cwd });
        return;
      }
      const info = await sdk.getSessionInfo(workerData.sessionId, { dir: workerData.cwd });
      return info?.customTitle || (info?.summary !== info?.firstPrompt ? info?.summary : undefined);
    })().then(value => parentPort.postMessage({ value }), error => parentPort.postMessage({ error: String(error) }));
  `,
    { eval: !bundledWorker, env, workerData: { sdk, sessionId, cwd, title } },
  );
  let timeout: ReturnType<typeof setTimeout> | undefined;
  try {
    return await new Promise<string | undefined>((resolve, reject) => {
      timeout = setTimeout(
        () => reject(new Error('Claude title metadata request timed out.')),
        10_000,
      );
      worker.once('message', (result) =>
        result.error ? reject(new Error(result.error)) : resolve(result.value),
      );
      worker.once('error', reject);
      worker.once('exit', (code) => reject(new Error(`Claude title worker exited (${code}).`)));
    });
  } finally {
    clearTimeout(timeout);
    await worker.terminate();
  }
}
