import { discoverScriptCommands } from './script-discovery.ts';
import { assertLocalWorkspace } from './workspace-execution.ts';
import {
  ScriptCreateInputSchema,
  ScriptCreateManyInputSchema,
  type ScriptCreateManyInput,
  ScriptDefinitionSchema,
  ScriptIdSchema,
  ScriptRunIdSchema,
  ScriptRunSchema,
  ScriptUpdateInputSchema,
  TerminalPaneIdSchema,
  TerminalTabIdSchema,
  type ProjectId,
  type ScriptCreateInput,
  type ScriptDefinition,
  type ScriptId,
  type ScriptRun,
  type ScriptRunInput,
  type ScriptRunResult,
  type ScriptStopResult,
  type ScriptUpdateInput,
  type TerminalSessionId,
  type WorkspaceId,
} from '@hearth/contracts';
import { createTerminalTab, insertWorkspaceTab } from '@hearth/core';
import { randomUUID } from 'node:crypto';
import { HearthRuntimeError } from './errors.ts';
import type { RuntimeEventBus } from './event-bus.ts';
import type { SessionSnapshotStore } from './session-store.ts';
import type { RuntimeStorage } from './storage.ts';
import type { TerminalManager, TerminalScriptLifecycle } from './terminal-manager.ts';

const STOP_TIMEOUT_MS = 5_000;
const MAX_ACTIVE_RUNS = 100;

function normalizeFields<T extends { name: string; command: string }>(input: T): T {
  const name = input.name.trim();
  const command = input.command.trimEnd();
  if (!name || !command.trim()) {
    throw new HearthRuntimeError('SCRIPT_INVALID', 'Command name and command must not be empty.');
  }
  return { ...input, name, command };
}

/** Owns persisted Project scripts and ephemeral command executions. */
export class ScriptManager implements TerminalScriptLifecycle {
  private readonly runs = new Map<string, ScriptRun>();
  private readonly stopWaiters = new Map<string, Set<() => void>>();

  constructor(
    private readonly storage: RuntimeStorage,
    private readonly events: RuntimeEventBus,
    private readonly sessions: SessionSnapshotStore,
    private readonly terminals: TerminalManager,
  ) {}

  list(projectId: ProjectId): ScriptDefinition[] {
    this.requireProject(projectId);
    return this.storage.listScripts(projectId);
  }

  create(input: ScriptCreateInput): ScriptDefinition {
    const parsed = normalizeFields(ScriptCreateInputSchema.parse(input));
    this.requireProject(parsed.projectId);
    const now = new Date().toISOString();
    return this.storage.saveScript(
      ScriptDefinitionSchema.parse({
        ...parsed,
        id: ScriptIdSchema.parse(randomUUID()),
        createdAt: now,
        updatedAt: now,
      }),
    );
  }

  createMany(input: ScriptCreateManyInput) {
    const parsed = ScriptCreateManyInputSchema.parse(input);
    this.requireProject(parsed.projectId);
    const now = new Date().toISOString();
    return this.storage.saveNewScripts(
      parsed.items.map((item) =>
        ScriptDefinitionSchema.parse({
          ...normalizeFields(item),
          projectId: parsed.projectId,
          id: randomUUID(),
          createdAt: now,
          updatedAt: now,
        }),
      ),
    );
  }

  async discover(workspaceId: WorkspaceId) {
    assertLocalWorkspace(this.storage, workspaceId);
    const workspace = this.storage.getWorkspace(workspaceId);
    if (!workspace || workspace.availability !== 'available')
      throw new HearthRuntimeError('WORKSPACE_NOT_AVAILABLE', 'The Workspace is unavailable.');
    return discoverScriptCommands(workspace.path);
  }

  update(input: ScriptUpdateInput): ScriptDefinition {
    const parsed = normalizeFields(ScriptUpdateInputSchema.parse(input));
    const current = this.requireScript(parsed.scriptId);
    this.assertMutable(current);
    return this.storage.saveScript(
      ScriptDefinitionSchema.parse({
        ...current,
        name: parsed.name,
        command: parsed.command,
        workingDirectory: parsed.workingDirectory ?? current.workingDirectory,
        updatedAt: new Date().toISOString(),
      }),
    );
  }

  delete(scriptId: ScriptId): { removed: boolean } {
    const script = this.storage.getScript(scriptId);
    if (!script) return { removed: false };
    this.assertMutable(script);
    return { removed: this.storage.deleteScript(scriptId) };
  }

  run(input: ScriptRunInput): ScriptRunResult {
    const workspace = this.storage.getWorkspace(input.workspaceId);
    if (!workspace || workspace.availability !== 'available') {
      throw new HearthRuntimeError(
        'WORKSPACE_NOT_AVAILABLE',
        'The selected Workspace is unavailable.',
      );
    }
    if (input.definition) {
      const definition = ScriptDefinitionSchema.parse(input.definition);
      if (definition.id !== input.scriptId || definition.projectId !== workspace.projectId)
        throw new HearthRuntimeError(
          'SCRIPT_WORKSPACE_MISMATCH',
          'The command does not belong to the selected Workspace.',
        );
      const persisted = this.storage.getScript(definition.id);
      if (persisted && persisted.projectId !== workspace.projectId)
        throw new HearthRuntimeError(
          'SCRIPT_WORKSPACE_MISMATCH',
          'The command identity belongs to another Project.',
        );
      // Persist the transferred definition under the same identity so stop and reattachment still work.
      this.storage.saveScript(definition);
    }
    const script = this.requireScript(input.scriptId);
    if (workspace.projectId !== script.projectId) {
      throw new HearthRuntimeError(
        'SCRIPT_WORKSPACE_MISMATCH',
        'The command does not belong to the selected Workspace.',
      );
    }
    const current = this.sessions.getWorkspace(input.workspaceId);
    if (!current.tabGroups.some(({ id }) => id === input.targetGroupId)) {
      throw new HearthRuntimeError(
        'WORKSPACE_TAB_GROUP_NOT_FOUND',
        'The selected Tab Group is unavailable.',
      );
    }
    const existing = [...this.runs.values()].find(
      (run) => run.scriptId === script.id && run.workspaceId === input.workspaceId,
    );
    if (existing) {
      return { disposition: 'existing', run: existing, workspaceSession: current };
    }
    if (this.runs.size >= MAX_ACTIVE_RUNS) {
      throw new HearthRuntimeError(
        'SCRIPT_RUN_LIMIT',
        'Close a running command Terminal before starting another command.',
      );
    }

    const runId = ScriptRunIdSchema.parse(randomUUID());
    const tabId = TerminalTabIdSchema.parse(randomUUID());
    const paneId = TerminalPaneIdSchema.parse(randomUUID());
    const now = new Date().toISOString();
    const run = ScriptRunSchema.parse({
      id: runId,
      scriptId: script.id,
      projectId: script.projectId,
      workspaceId: input.workspaceId,
      name: script.name,
      state: 'starting',
      tabId,
      paneId,
      createdAt: now,
      updatedAt: now,
    });
    const tab = createTerminalTab({ id: tabId, paneId, title: script.name });
    this.runs.set(run.id, run);
    try {
      this.terminals.registerScriptLaunch({
        workspaceId: input.workspaceId,
        tabId,
        paneId,
        runId,
        command: script.command,
        workingDirectory: script.workingDirectory,
      });
      const workspaceSession = this.sessions.updateWorkspace(
        insertWorkspaceTab(current, tab, input.targetGroupId),
      );
      this.publish();
      return { disposition: 'created', run, workspaceSession };
    } catch (error) {
      this.runs.delete(run.id);
      this.terminals.cancelScriptLaunch(run.id);
      throw error;
    }
  }

  listRuns(workspaceId?: WorkspaceId): ScriptRun[] {
    return [...this.runs.values()].filter((run) => !workspaceId || run.workspaceId === workspaceId);
  }

  hasRunsForWorkspaces(workspaceIds: ReadonlySet<WorkspaceId>): boolean {
    return [...this.runs.values()].some((run) => workspaceIds.has(run.workspaceId));
  }

  async stop(scriptId: ScriptId, workspaceId: WorkspaceId): Promise<ScriptStopResult> {
    const run = [...this.runs.values()].find(
      (candidate) => candidate.scriptId === scriptId && candidate.workspaceId === workspaceId,
    );
    if (!run) return { status: 'not-running' };
    const stopping = ScriptRunSchema.parse({
      ...run,
      state: 'stopping',
      updatedAt: new Date().toISOString(),
    });
    this.runs.set(run.id, stopping);
    this.publish();
    if (!this.terminals.interruptScriptRun(run.id)) {
      this.terminals.cancelScriptLaunch(run.id);
      this.finished(run.id);
      return { status: 'stopped' };
    }
    const stopped = await this.waitForFinish(run.id, STOP_TIMEOUT_MS);
    if (stopped) return { status: 'stopped' };
    const current = this.runs.get(run.id);
    if (current) {
      this.runs.set(
        run.id,
        ScriptRunSchema.parse({
          ...current,
          state: 'running',
          updatedAt: new Date().toISOString(),
        }),
      );
      this.publish();
    }
    return { status: 'still-running' };
  }

  started(runId: string, sessionId: TerminalSessionId): void {
    const current = this.runs.get(runId);
    if (!current) return;
    this.runs.set(
      runId,
      ScriptRunSchema.parse({
        ...current,
        state: 'running',
        sessionId,
        updatedAt: new Date().toISOString(),
      }),
    );
    this.publish();
  }

  finished(runId: string): void {
    if (!this.runs.delete(runId)) return;
    for (const resolve of this.stopWaiters.get(runId) ?? []) resolve();
    this.stopWaiters.delete(runId);
    this.publish();
  }

  private assertMutable(script: ScriptDefinition): void {
    if ([...this.runs.values()].some((run) => run.scriptId === script.id)) {
      throw new HearthRuntimeError(
        'SCRIPT_IN_USE',
        'Stop the running command before editing or deleting it.',
      );
    }
  }

  private requireProject(projectId: ProjectId): void {
    if (!this.storage.getProject(projectId)) {
      throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
    }
  }

  private requireScript(scriptId: ScriptId): ScriptDefinition {
    const script = this.storage.getScript(scriptId);
    if (!script) {
      throw new HearthRuntimeError('SCRIPT_NOT_FOUND', `Command ${scriptId} does not exist.`);
    }
    return script;
  }

  private publish(): void {
    this.events.publish({
      type: 'script.runs.changed',
      eventId: randomUUID(),
      createdAt: new Date().toISOString(),
      runs: this.listRuns(),
    });
  }

  private waitForFinish(runId: string, timeoutMs: number): Promise<boolean> {
    if (!this.runs.has(runId)) return Promise.resolve(true);
    return new Promise((resolve) => {
      const finish = () => {
        clearTimeout(timer);
        resolve(true);
      };
      const waiters = this.stopWaiters.get(runId) ?? new Set<() => void>();
      waiters.add(finish);
      this.stopWaiters.set(runId, waiters);
      const timer = setTimeout(() => {
        waiters.delete(finish);
        if (waiters.size === 0) this.stopWaiters.delete(runId);
        resolve(!this.runs.has(runId));
      }, timeoutMs);
      timer.unref?.();
    });
  }
}
