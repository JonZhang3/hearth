import { describe, expect, test } from 'bun:test';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { RuntimeInstanceIdSchema, TerminalPaneIdSchema, TerminalTabIdSchema, WorkspaceIdSchema, type ProviderInstanceId, type WorkspaceSession } from '@hearth/contracts';
import { createWorkspaceSession } from '@hearth/core';
import { shouldRetainInactiveAgentRecovery, terminalTitleAfterAgentExit, TerminalManager, waitForExitOrTimeout } from './terminal-manager.ts';

describe('Terminal close lifecycle', () => {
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

  test('retains failed recovery points for the next Runtime but not normal inactive sessions', () => {
    expect(shouldRetainInactiveAgentRecovery('failed')).toBeTrue();
    expect(shouldRetainInactiveAgentRecovery('live')).toBeFalse();
    expect(shouldRetainInactiveAgentRecovery('quit')).toBeFalse();
    expect(shouldRetainInactiveAgentRecovery('claimed')).toBeFalse();
  });

  test('keeps a shell title and replaces an absent or Provider-owned title after Agent exit', () => {
    expect(terminalTitleAfterAgentExit('zsh in hearth', 'codex', 'zsh', '/work/hearth')).toBe('zsh in hearth');
    expect(terminalTitleAfterAgentExit('Codex', 'codex', 'zsh', '/work/hearth')).toBe('zsh in hearth');
    expect(terminalTitleAfterAgentExit(undefined, 'codex', '/bin/zsh', '/work/hearth')).toBe('zsh in hearth');
  });
});
