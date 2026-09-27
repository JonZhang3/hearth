import { createRuntimeReadyEvent, RuntimeHost, RuntimeRpcServer } from '@hearth/runtime';
import { randomUUID } from 'node:crypto';
import { isAbsolute, join } from 'node:path';
import { RuntimeInstanceIdSchema } from '@hearth/contracts';
import { registerRuntimeSignalHandlers } from './runtime-signals';
import { resolveRuntimeShellPath } from './runtime-shell-path';

if (!process.parentPort) {
  throw new Error('Hearth runtime must be started as an Electron UtilityProcess.');
}

const dataRoot = process.env.HEARTH_DATA_ROOT;
if (!dataRoot || !isAbsolute(dataRoot))
  throw new Error('HEARTH_DATA_ROOT must be an absolute path.');
const workRoot = process.env.HEARTH_WORK_ROOT;
if (!workRoot || !isAbsolute(workRoot))
  throw new Error('HEARTH_WORK_ROOT must be an absolute path.');
const databasePath = join(dataRoot, 'hearth.sqlite3');
const historyPath = join(dataRoot, 'terminal-history');
const runtimeInstanceId = RuntimeInstanceIdSchema.parse(randomUUID());

let host: RuntimeHost | undefined;
let rpcServer: RuntimeRpcServer | undefined;

/** Initializes storage and accepts the dedicated RPC MessagePort from Main. */
async function start(): Promise<void> {
  const shellPath = await resolveRuntimeShellPath();
  if (shellPath) process.env.PATH = shellPath;
  host = new RuntimeHost(databasePath, historyPath, runtimeInstanceId, workRoot);
  await host.start();
  process.parentPort?.postMessage(createRuntimeReadyEvent(runtimeInstanceId));

  process.parentPort?.once('message', (event) => {
    const message = event.data as { type?: string } | undefined;
    const port = event.ports[0];
    if (message?.type !== 'runtime.connect' || !port || !host) {
      throw new Error('Hearth runtime did not receive its MessagePort.');
    }
    rpcServer = new RuntimeRpcServer(host, port);
    rpcServer.start();
  });
}

async function shutdown(): Promise<void> {
  rpcServer?.close();
  await host?.close();
}

registerRuntimeSignalHandlers(process, shutdown);

void start().catch((error) => {
  console.error('Hearth runtime failed to start.', error);
  process.exitCode = 1;
});
