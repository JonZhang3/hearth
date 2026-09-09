import { describe, expect, test } from 'bun:test';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { RuntimeInstanceIdSchema, TerminalPaneIdSchema, TerminalTabIdSchema, WorkspaceIdSchema, type ProviderInstanceId, type WorkspaceSession } from '@hearth/contracts';
import { createWorkspaceSession } from '@hearth/core';
import { shouldReplayPriorTerminalHistory, shouldRetainInactiveAgentRecovery, terminalTitleAfterAgentExit, TerminalManager, waitForExitOrTimeout } from './terminal-manager.ts';
import type { TerminalAgentRecoveryRecord } from './storage.ts';

describe('Terminal close lifecycle', () => {
  test('does not let an in-flight process audit delete the shutdown checkpoint', async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-recovery-shutdown-'));
    let record: TerminalAgentRecoveryRecord | undefined = {
      workspaceId: 'workspace-1', tabId: 'tab-1', paneId: 'pane-1',
      agentKind: 'codex', providerSessionId: 'conversation-1', cwd: directory,
      config: {}, status: 'live', capturedAt: new Date().toISOString(), updatedAt: new Date().toISOString(),
    };
    let finishAudit!: (value: { requiresConfirmation: boolean }) => void;
    const inspection = new Promise<{ requiresConfirmation: boolean }>((resolve) => { finishAudit = resolve; });
    let inspections = 0;
    const manager = new TerminalManager(
      RuntimeInstanceIdSchema.parse('runtime-test'),
      {
        getTerminalAgentRecovery: () => record,
        saveTerminalAgentRecovery: (next: TerminalAgentRecoveryRecord) => { record = next; },
        deleteTerminalAgentRecovery: () => { record = undefined; },
        listWorkspaceSessions: () => [],
      } as never,
      { publish: () => undefined } as never, {} as never, directory,
      { preserveRecoveryOnEnd: () => undefined } as never,
      () => { throw new Error('No new launch is expected during shutdown.'); },
    );
    const internals = manager as unknown as {
      sessions: Map<string, unknown>;
      auditAgentRecoveryRecords(): Promise<void>;
    };
    internals.sessions.set('terminal-1', {
      session: { id: 'terminal-1', workspaceId: 'workspace-1', tabId: 'tab-1', paneId: 'pane-1', target: { kind: 'local' }, state: 'running' },
      process: { inspectClose: () => ++inspections === 1 ? inspection : Promise.resolve({ requiresConfirmation: true }) },
    });
    // Simulate successful teardown while the older process inspection is still pending.
    manager.close = async ({ sessionId }) => {
      internals.sessions.clear();
      return { sessionId, state: 'exited', forced: false };
    };
    try {
      const audit = internals.auditAgentRecoveryRecords();
      await manager.shutdownAll();
      expect(record?.status).toBe('quit');
      finishAudit({ requiresConfirmation: false });
      await audit;
      expect(record).toMatchObject({ status: 'quit', providerSessionId: 'conversation-1' });
      await manager.closeAll();
      expect(record?.providerSessionId).toBe('conversation-1');
    } finally {
      finishAudit({ requiresConfirmation: false });
      internals.sessions.clear();
      await manager.closeAll();
      await rm(directory, { recursive: true, force: true });
    }
  });

  test('keeps a Provider launch transient and removes it when the unopened Tab closes', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-provider-terminal');
    let workspaceSession = createWorkspaceSession(workspaceId);
    const historyDirectory = await mkdtemp(join(tmpdir(), 'hearth-provider-terminal-'));
    const manager = new TerminalManager(
      RuntimeInstanceIdSchema.parse('runtime-test'),
      {
        getWorkspace: () => ({ id: workspaceId, availability: 'available' }),
        listWorkspaceSessions: () => [],
        deleteTerminalAgentRecovery: () => undefined,
      } as never,
      { publish: () => undefined } as never,
      {} as never,
      historyDirectory,
      {} as never,
      () => { throw new Error('The launch should not be resolved before Terminal attach.'); },
    );
    const tabId = TerminalTabIdSchema.parse('terminal-provider');
    const paneId = TerminalPaneIdSchema.parse('pane-provider');
    try {
      const result = manager.createProviderTab({
        workspaceId,
        tabId,
        paneId,
        targetGroupId: workspaceSession.focusedGroupId,
        providerInstanceId: 'codex' as ProviderInstanceId,
      }, {
        getWorkspace: () => workspaceSession,
        updateWorkspace: (next: WorkspaceSession) => (workspaceSession = next),
      } as never, 'Codex');

      expect(result.workspaceSession.tabs[0]).toMatchObject({ id: tabId, title: 'Codex', kind: 'terminal' });
      expect((manager as unknown as { pendingProviderLaunches: Map<string, unknown> }).pendingProviderLaunches.size).toBe(1);

      await manager.closeTab({ workspaceId, tabId, confirmedRunningProcess: false });
      expect((manager as unknown as { pendingProviderLaunches: Map<string, unknown> }).pendingProviderLaunches.size).toBe(0);
    } finally {
      await manager.closeAll();
      await rm(historyDirectory, { recursive: true, force: true });
    }
  });

  test('returns immediately when the process has already exited', async () => {
    const startedAt = performance.now();
    expect(await waitForExitOrTimeout(Promise.resolve(), 2_000)).toBe(true);
    expect(performance.now() - startedAt).toBeLessThan(100);
  });

  test('reports a process that remains alive through the grace period', async () => {
    expect(await waitForExitOrTimeout(new Promise<void>(() => {}), 5)).toBe(false);
  });

  test('retains unfinished recovery points for the next Runtime but not normal inactive sessions', () => {
    expect(shouldRetainInactiveAgentRecovery('failed')).toBeTrue();
    expect(shouldRetainInactiveAgentRecovery('claimed')).toBeTrue();
    expect(shouldRetainInactiveAgentRecovery('live')).toBeFalse();
    expect(shouldRetainInactiveAgentRecovery('quit')).toBeFalse();
  });

  test('lets a Provider-native resume redraw its conversation without replaying prior ANSI', () => {
    expect(shouldReplayPriorTerminalHistory(true, false)).toBeFalse();
    expect(shouldReplayPriorTerminalHistory(true, true)).toBeTrue();
    expect(shouldReplayPriorTerminalHistory(false, false)).toBeTrue();
  });

  test('keeps a shell title and replaces an absent or Provider-owned title after Agent exit', () => {
    expect(terminalTitleAfterAgentExit('zsh in hearth', 'codex', 'zsh', '/work/hearth')).toBe('zsh in hearth');
    expect(terminalTitleAfterAgentExit('Codex', 'codex', 'zsh', '/work/hearth')).toBe('zsh in hearth');
    expect(terminalTitleAfterAgentExit(undefined, 'codex', '/bin/zsh', '/work/hearth')).toBe('zsh in hearth');
  });
});
