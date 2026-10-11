import { describe, expect, test } from 'bun:test';
import {
  ProjectIdSchema,
  ScriptIdSchema,
  TerminalSessionIdSchema,
  WorkspaceIdSchema,
  type ScriptDefinition,
  type WorkspaceSession,
} from '@hearth/contracts';
import { createWorkspaceSession } from '@hearth/core';
import { ScriptManager } from './script-manager.ts';
import type { RuntimeEventBus } from './event-bus.ts';
import type { SessionSnapshotStore } from './session-store.ts';
import type { RuntimeStorage } from './storage.ts';
import type { TerminalManager } from './terminal-manager.ts';

function createHarness(interruptScriptRun = () => true, hasScript = true) {
  const projectId = ProjectIdSchema.parse('project-1');
  const workspaceId = WorkspaceIdSchema.parse('workspace-1');
  const scriptId = ScriptIdSchema.parse('5e9b55aa-0263-4429-b2f2-723d338f1304');
  let script: ScriptDefinition | undefined = hasScript
    ? {
        id: scriptId,
        projectId,
        name: 'Develop',
        command: 'bun run dev',
        createdAt: '2026-09-28T00:00:00.000Z',
        updatedAt: '2026-09-28T00:00:00.000Z',
      }
    : undefined;
  let workspaceSession = createWorkspaceSession(workspaceId);
  const launches: Array<{ runId: string; command: string }> = [];
  const cancelled: string[] = [];
  const storage = {
    getProject: (id: string) => (id === projectId ? { id: projectId } : undefined),
    getWorkspace: (id: string) =>
      id === workspaceId
        ? { id: workspaceId, projectId, availability: 'available' as const }
        : undefined,
    getScript: (id: string) => (id === scriptId ? script : undefined),
    listScripts: () => (script ? [script] : []),
    saveScript: (value: ScriptDefinition) => (script = value),
    deleteScript: () => true,
  } as unknown as RuntimeStorage;
  const sessions = {
    getWorkspace: () => workspaceSession,
    updateWorkspace: (value: WorkspaceSession) => (workspaceSession = value),
  } as unknown as SessionSnapshotStore;
  const events = { publish: () => undefined } as unknown as RuntimeEventBus;
  const terminals = {
    registerScriptLaunch: (value: { runId: string; command: string }) => launches.push(value),
    cancelScriptLaunch: (runId: string) => cancelled.push(runId),
    interruptScriptRun,
  } as unknown as TerminalManager;
  const manager = new ScriptManager(storage, events, sessions, terminals);
  return {
    manager,
    projectId,
    workspaceId,
    scriptId,
    session: () => workspaceSession,
    launches,
    cancelled,
    terminals,
  };
}

describe('ScriptManager', () => {
  test('imports a transferred command and keeps the same identity for stop and reattachment', () => {
    const harness = createHarness(() => true, false);
    const definition = {
      id: harness.scriptId,
      projectId: harness.projectId,
      name: 'Remote command',
      createdAt: '2026-09-28T00:00:00.000Z',
      updatedAt: '2026-09-28T00:00:00.000Z',
      command: 'printf "remote command\\n"',
    };
    const input = {
      scriptId: definition.id,
      workspaceId: harness.workspaceId,
      targetGroupId: harness.session().focusedGroupId,
      definition,
    };
    const result = harness.manager.run(input);
    expect(harness.launches[0]?.command).toBe(definition.command);
    expect(result.run.scriptId).toBe(definition.id);
    expect(harness.manager.run(input).disposition).toBe('existing');
    expect(harness.manager.list(harness.projectId)[0]?.command).toBe(definition.command);
  });

  test('rejects a transferred command from another Project before persisting or launching it', () => {
    const harness = createHarness();
    const definition = {
      ...harness.manager.list(harness.projectId)[0]!,
      projectId: ProjectIdSchema.parse('other'),
      command: 'unexpected',
    };
    expect(() =>
      harness.manager.run({
        scriptId: harness.scriptId,
        workspaceId: harness.workspaceId,
        targetGroupId: harness.session().focusedGroupId,
        definition,
      }),
    ).toThrow('does not belong');
    expect(harness.launches).toHaveLength(0);
    expect(harness.manager.list(harness.projectId)[0]?.command).toBe('bun run dev');
  });
  test('rolls back a rejected launch so a later retry creates a real run', () => {
    const harness = createHarness();
    const register = harness.terminals.registerScriptLaunch;
    harness.terminals.registerScriptLaunch = () => {
      throw new Error('Terminal management is in progress.');
    };
    const input = {
      scriptId: harness.scriptId,
      workspaceId: harness.workspaceId,
      targetGroupId: harness.session().focusedGroupId,
    };
    expect(() => harness.manager.run(input)).toThrow('management is in progress');
    expect(harness.manager.listRuns()).toHaveLength(0);
    expect(harness.session().tabs).toHaveLength(0);
    harness.terminals.registerScriptLaunch = register;
    expect(harness.manager.run(input).disposition).toBe('created');
    expect(harness.manager.listRuns()).toHaveLength(1);
    expect(harness.session().tabs).toHaveLength(1);
  });
  test('preserves multiline command syntax before terminal injection', () => {
    const harness = createHarness();
    const command = `cat <<'EOF'
hello
EOF`;
    harness.manager.update({ scriptId: harness.scriptId, name: 'Develop', command });
    harness.manager.run({
      scriptId: harness.scriptId,
      workspaceId: harness.workspaceId,
      targetGroupId: harness.session().focusedGroupId,
    });

    expect(harness.launches[0]?.command).toBe(command);
  });

  test('reuses one command run in the same Workspace', () => {
    const harness = createHarness();
    const targetGroupId = harness.session().focusedGroupId;
    const first = harness.manager.run({
      scriptId: harness.scriptId,
      workspaceId: harness.workspaceId,
      targetGroupId,
    });
    const second = harness.manager.run({
      scriptId: harness.scriptId,
      workspaceId: harness.workspaceId,
      targetGroupId,
    });

    expect(first.disposition).toBe('created');
    expect(second.disposition).toBe('existing');
    expect(second.run.id).toBe(first.run.id);
    expect(harness.launches).toHaveLength(1);
    expect(harness.session().tabs).toHaveLength(1);
  });

  test('stops an active command after its Terminal returns to the shell', async () => {
    const harness = createHarness();
    const result = harness.manager.run({
      scriptId: harness.scriptId,
      workspaceId: harness.workspaceId,
      targetGroupId: harness.session().focusedGroupId,
    });
    harness.manager.started(
      result.run.id,
      TerminalSessionIdSchema.parse('dc45be19-78d6-4c65-8505-2a2095d210b1'),
    );

    const stopped = harness.manager.stop(harness.scriptId, harness.workspaceId);
    harness.manager.finished(result.run.id);

    expect(await stopped).toEqual({ status: 'stopped' });
    expect(harness.manager.listRuns()).toHaveLength(0);
  });

  test('cancels a command stopped before its Terminal attaches', async () => {
    const harness = createHarness(() => false);
    const result = harness.manager.run({
      scriptId: harness.scriptId,
      workspaceId: harness.workspaceId,
      targetGroupId: harness.session().focusedGroupId,
    });

    await expect(harness.manager.stop(harness.scriptId, harness.workspaceId)).resolves.toEqual({
      status: 'stopped',
    });
    expect(harness.cancelled).toEqual([result.run.id]);
    expect(harness.manager.listRuns()).toHaveLength(0);
  });

  test('prevents editing or deleting an active command', () => {
    const harness = createHarness();
    harness.manager.run({
      scriptId: harness.scriptId,
      workspaceId: harness.workspaceId,
      targetGroupId: harness.session().focusedGroupId,
    });

    expect(() =>
      harness.manager.update({
        scriptId: harness.scriptId,
        name: 'Serve',
        command: 'bun run serve',
      }),
    ).toThrow('Stop the running command');
    expect(() => harness.manager.delete(harness.scriptId)).toThrow('Stop the running command');
  });
});
