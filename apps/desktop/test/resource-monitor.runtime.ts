import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import {
  ProjectIdSchema,
  RuntimeInstanceIdSchema,
  TerminalPaneIdSchema,
  TerminalTabIdSchema,
  WorkspaceIdSchema,
} from '@hearth/contracts';
import { SessionSnapshotStore } from '../../../packages/runtime/src/session-store';
import { registerRuntimeSignalHandlers } from '../src/runtime-signals';
import { RuntimeStorage } from '../../../packages/runtime/src/storage';
import { TerminalManager } from '../../../packages/runtime/src/terminal-manager';
import type { AgentSessionBridge } from '../../../packages/runtime/src/agent-session-bridge';
import { SshTargetManager } from '../../../packages/runtime/src/ssh-target-manager';
import { RuntimeEventBus } from '../../../packages/runtime/src/event-bus';
import { ResourceMonitor } from '../../../packages/runtime/src/resource-monitor';
import { collectResourceInventory } from '../../../packages/runtime/src/resource-inventory';
import { InternalProcessRegistry } from '../../../packages/runtime/src/internal-process-registry';
import { RuntimeRpcServer } from '../../../packages/runtime/src/rpc-server';
import type { RuntimeHost } from '../../../packages/runtime/src/host';

// The fixture uses real PTYs and SQLite in an isolated UtilityProcess, with no Provider launches.
const directory = process.env.HEARTH_RESOURCE_TEST_DIR!;
const storage = new RuntimeStorage(join(directory, 'test.sqlite3'));
const runtimeId = RuntimeInstanceIdSchema.parse(crypto.randomUUID());
const snapshots = new SessionSnapshotStore(storage);
const events = new RuntimeEventBus(runtimeId);
// Agent hooks are outside this fixture's scope. Never start the real bridge: it reconciles user CLI settings.
const bridge = {
  getConfigurationEnvironment: () => ({}),
  getLaunchEnvironment: () => ({}),
  register: () => ({ token: 'resource-fixture', env: {}, replay: () => undefined }),
  unregister: () => undefined,
  preserveRecoveryOnEnd: () => undefined,
} as unknown as AgentSessionBridge;
const terminals = new TerminalManager(
  runtimeId,
  storage,
  events,
  new SshTargetManager(storage),
  join(directory, 'history'),
  bridge,
  () => {
    throw new Error('No Provider launch expected');
  },
);
const monitor = new ResourceMonitor({
  runtimeInstanceId: runtimeId,
  inventory: () =>
    collectResourceInventory(
      storage,
      terminals,
      { listRuns: () => [] },
      new InternalProcessRegistry(),
    ),
});
const projectId = ProjectIdSchema.parse('resource-project');
const now = new Date().toISOString();
storage.saveProject({
  id: projectId,
  name: 'Resource verification',
  rootPath: directory,
  vcs: 'none',
  createdAt: now,
  updatedAt: now,
});
const workspaces = ['a', 'b'].map((suffix) => {
  const path = join(directory, suffix);
  mkdirSync(path, { recursive: true });
  return {
    id: WorkspaceIdSchema.parse(`resource-${suffix}`),
    projectId,
    path,
    branch: null,
    head: null,
    isMainWorktree: suffix === 'a',
    availability: 'available' as const,
    displayName: `Workspace ${suffix.toUpperCase()}`,
  };
});
storage.syncWorkspaces(projectId, workspaces);

async function start() {
  for (const workspace of workspaces) {
    const { session } = await terminals.create({
      workspaceId: workspace.id,
      tabId: TerminalTabIdSchema.parse(`${workspace.id}-tab`),
      paneId: TerminalPaneIdSchema.parse(`${workspace.id}-pane`),
      target: { kind: 'local' },
      cwd: { kind: 'workspace' },
      cols: 80,
      rows: 24,
    });
    terminals.ready({ sessionId: session.id });
    await delay(1000);
    terminals.write({ sessionId: session.id, data: 'sleep 120\r' });
  }
  const deadline = Date.now() + 15000;
  while (
    !(await monitor.getSnapshot()).workspaces
      .filter((workspace) => ['resource-a', 'resource-b'].includes(workspace.workspaceId))
      .every((workspace) =>
        workspace.sources[0]?.processes.some((process) => process.name === 'sleep'),
      )
  ) {
    if (Date.now() > deadline) throw new Error('PTY command did not start');
    await delay(1100);
  }
  storage.syncWorkspaces(projectId, [
    ...workspaces,
    {
      ...workspaces[0]!,
      id: WorkspaceIdSchema.parse('resource-empty'),
      path: join(directory, 'empty'),
      isMainWorktree: false,
      displayName: 'Empty workspace',
    },
  ]);
  const emptyProjectId = ProjectIdSchema.parse('resource-empty-project');
  storage.saveProject({
    id: emptyProjectId,
    name: 'Empty project',
    rootPath: join(directory, 'empty-project'),
    vcs: 'none',
    createdAt: now,
    updatedAt: now,
  });
  storage.syncWorkspaces(emptyProjectId, [
    {
      ...workspaces[0]!,
      id: WorkspaceIdSchema.parse('resource-empty-project-workspace'),
      projectId: emptyProjectId,
      path: join(directory, 'empty-project'),
      displayName: 'Empty project workspace',
    },
  ]);
  process.parentPort!.on('message', async (event) => {
    if (event.data?.type === 'runtime.connect') {
      new RuntimeRpcServer(
        {
          events,
          handle: (request) => {
            if (request.method === 'terminal.terminateAll')
              return terminals.terminateAll(snapshots);
            if (request.method === 'terminal.create') return terminals.create(request.params);
            if (request.method === 'terminal.getSnapshot')
              return terminals.getSnapshot(request.params);
            if (request.method === 'terminal.ready') return terminals.ready(request.params);
            if (request.method === 'terminal.resize') return terminals.resize(request.params);
            if (request.method === 'terminal.ackData') return terminals.acknowledge(request.params);
            if (request.method === 'terminal.setVisibility')
              return terminals.setVisibility(request.params);
            if (request.method === 'runtime.flush') {
              snapshots.flush();
              terminals.flush();
              return null;
            }
            if (request.method !== 'resources.getSnapshot') throw new Error('Unexpected test RPC');
            return monitor.getSnapshot(request.params.applicationProcesses);
          },
        } as RuntimeHost,
        event.ports[0]!,
      ).start();
    }
    if (event.data?.type === 'shutdown') {
      await shutdown();
      process.exit(0);
    }
  });
  // Let the startup-only snapshot expire before the host adds native application metrics.
  await delay(1100);
  process.parentPort!.postMessage({ type: 'ready', runtimeInstanceId: runtimeId });
}
async function shutdown() {
  await monitor.close();
  await terminals.closeAll();
  snapshots.close();
  events.close();
  storage.close();
}
registerRuntimeSignalHandlers(process, shutdown);
void start().catch((error) => {
  console.error(error);
  process.exit(1);
});
