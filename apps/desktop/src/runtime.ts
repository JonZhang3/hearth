import { createRuntimeReadyEvent, RuntimeHost, RuntimeRpcServer } from '@hearth/runtime';
import { randomUUID } from 'node:crypto';
import { isAbsolute, join } from 'node:path';
import { RuntimeInstanceIdSchema } from '@hearth/contracts';
import { providerBaseEnvironment } from '../../../packages/runtime/src/provider-base-environment';
import type { SkillCliResult } from '../../../packages/runtime/src/skill-maintenance';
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
  const cliPending = new Map<
    string,
    { resolve: (result: SkillCliResult) => void; reject: (error: Error) => void }
  >();
  process.parentPort?.on('message', (event) => {
    const message = event.data;
    if (message?.type !== 'skills.cli.result') return;
    const pending = cliPending.get(message.id);
    if (!pending) return;
    cliPending.delete(message.id);
    if (message.error) pending.reject(new Error(message.error));
    else pending.resolve(message.result);
  });
  host.providers.setSkillCliRunner(
    (args) =>
      new Promise((resolve, reject) => {
        const id = randomUUID();
        const environment = providerBaseEnvironment(process.env);
        for (const name of [
          'XDG_STATE_HOME',
          'XDG_CONFIG_HOME',
          'GH_CONFIG_DIR',
          'GITHUB_TOKEN',
          'GH_TOKEN',
        ]) {
          if (process.env[name]) environment[name] = process.env[name]!;
        }
        environment.GH_HOST = 'github.com';
        environment.GIT_TERMINAL_PROMPT = '0';
        environment.NO_COLOR = '1';
        environment.DISABLE_TELEMETRY = '1';
        cliPending.set(id, { resolve, reject });
        process.parentPort?.postMessage({ type: 'skills.cli.run', id, args, environment });
      }),
  );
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
