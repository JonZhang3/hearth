import { createRuntimeReadyEvent, RuntimeHost, RuntimeRpcServer } from '@hearth/runtime';
import { connectSimulatorStream } from './simulator-runtime-stream';
import { randomUUID } from 'node:crypto';
import { isAbsolute, join } from 'node:path';
import { RuntimeInstanceIdSchema } from '@hearth/contracts';
import { providerBaseEnvironment } from '../../../packages/runtime/src/provider-base-environment';
import type { SkillCliResult } from '../../../packages/runtime/src/skill-maintenance';
import { registerRuntimeSignalHandlers } from './runtime-signals';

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
// Metadata SDK calls run with isolated account environments in a bundled worker.
process.env.HEARTH_CLAUDE_TITLE_WORKER = join(__dirname, 'claude-title-worker.js');

let host: RuntimeHost | undefined;
let rpcServer: RuntimeRpcServer | undefined;

/** Initializes storage and accepts the dedicated RPC MessagePort from Main. */
async function start(): Promise<void> {
  host = new RuntimeHost(databasePath, historyPath, runtimeInstanceId, workRoot);
  process.parentPort?.on('message', (event) => {
    if (event.data?.type === 'simulator.connect' && event.ports[0] && host)
      connectSimulatorStream(host.simulators, event.data.target, event.ports[0]);
  });
  let releaseMcpStartup!: () => void;
  host.providers.mcp.setStartupGate(
    new Promise<void>((resolve) => {
      releaseMcpStartup = resolve;
    }),
  );
  process.parentPort?.on('message', (event) => {
    if (event.data?.type === 'mcp.renderer.ready') releaseMcpStartup();
  });
  const vaultPending = new Map<
    string,
    {
      resolve(value: string): void;
      reject(error: Error): void;
      timer: ReturnType<typeof setTimeout>;
    }
  >();
  const vaultRequest = (operation: string, value: string): Promise<string> =>
    new Promise((resolve, reject) => {
      const id = randomUUID();
      const timer = setTimeout(() => {
        vaultPending.delete(id);
        reject(new Error('MCP_SECURE_STORAGE_UNAVAILABLE'));
      }, 30_000);
      vaultPending.set(id, { resolve, reject, timer });
      process.parentPort?.postMessage({ type: 'mcp.vault.request', id, operation, value });
    });
  host.github.setVault({
    encrypt: (value) => vaultRequest('encrypt', value),
    decrypt: (value) => vaultRequest('decrypt', value),
    openAuthorization: async (value) => {
      await vaultRequest('openAuthorization', value);
    },
  });
  host.providers.mcp.setSecretVault({
    encrypt: (value) => vaultRequest('encrypt', value),
    decrypt: (value) => vaultRequest('decrypt', value),
    openAuthorization: async (value) => {
      await vaultRequest('openAuthorization', value);
    },
  });
  process.parentPort?.on('message', (event) => {
    const message = event.data;
    if (message?.type !== 'mcp.vault.result') return;
    const pending = vaultPending.get(message.id);
    if (!pending) return;
    vaultPending.delete(message.id);
    clearTimeout(pending.timer);
    if (message.error) pending.reject(new Error('MCP_SECURE_STORAGE_UNAVAILABLE'));
    else if (typeof message.result === 'string') pending.resolve(message.result);
    else pending.reject(new Error('MCP_SECURE_STORAGE_UNAVAILABLE'));
  });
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
  process.parentPort?.on('message', (event) => {
    if (event.data?.type === 'workspace.ready') host?.workspaceReady();
  });
  await host.start(true);
  process.parentPort?.postMessage(createRuntimeReadyEvent(runtimeInstanceId));

  process.parentPort?.on('message', (event) => {
    const message = event.data as { type?: string } | undefined;
    const port = event.ports[0];
    if (message?.type !== 'runtime.connect') return;
    if (!port || !host || rpcServer) {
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
