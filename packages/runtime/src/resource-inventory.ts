import { basename } from 'node:path';
import type { InternalProcessRegistry } from './internal-process-registry.ts';
import type { ResourceInventory, ResourceSourceRoot } from './resource-monitor.ts';
import type { RuntimeStorage } from './storage.ts';
import type { TerminalManager } from './terminal-manager.ts';
import type { ScriptManager } from './script-manager.ts';

/** Uses explicit runtime ownership, never cwd matching or tab visibility, for attribution. */
export function collectResourceInventory(
  storage: Pick<RuntimeStorage, 'listProjects' | 'getChatThread'>,
  terminals: Pick<TerminalManager, 'ownership' | 'list'>,
  scripts: Pick<ScriptManager, 'listRuns'>,
  internal: InternalProcessRegistry,
  runtimePid = process.pid,
): ResourceInventory {
  const workspaces = storage.listProjects().flatMap(({ project, workspaces }) =>
    workspaces.map((workspace) => ({
      workspaceId: workspace.id,
      workspaceName: workspace.displayName || workspace.branch || basename(workspace.path),
      projectId: project.id,
      projectName: project.name,
    })),
  );
  const sessions = new Map(terminals.list({}).sessions.map((session) => [session.id, session]));
  const runs = new Map(
    scripts
      .listRuns()
      .filter((run) => run.sessionId)
      .map((run) => [run.sessionId!, run]),
  );
  const roots: ResourceSourceRoot[] = terminals.ownership
    .list()
    .filter((record) => record.state !== 'exited' && record.state !== 'failed')
    .map((record) => {
      const session = sessions.get(record.sessionId);
      const script = runs.get(record.sessionId);
      return {
        id: `terminal:${record.sessionId}`,
        workspaceId: record.workspaceId,
        kind: script ? 'script' : session?.agent ? 'agent' : 'terminal',
        label:
          script?.name ||
          session?.agent?.customTitle ||
          session?.agent?.chatTitle ||
          session?.terminalTitle ||
          '',
        // Remote process IDs are in a different PID namespace; only exclude the local bridge.
        pid:
          record.ownershipScope.kind === 'ssh-transport'
            ? record.ownershipScope.localProcess.pid
            : record.rootProcess?.pid,
        unsupported: record.target.kind !== 'local',
      };
    });
  for (const entry of internal.list()) {
    const thread = entry.threadId ? storage.getChatThread(entry.threadId) : undefined;
    roots.push({
      id: entry.id,
      pid: entry.pid,
      workspaceId: thread?.workspaceId,
      kind: thread ? 'chat' : 'service',
      label: thread?.title || entry.label || '',
    });
  }
  roots.push({ id: 'runtime', kind: 'runtime', label: 'Runtime', pid: runtimePid });
  return { workspaces, roots };
}
