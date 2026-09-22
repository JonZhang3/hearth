import { expect, test } from 'bun:test';
import { TerminalTabSchema } from '@hearth/contracts';
import { createTerminalTab, createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';
import { TerminalManager } from './terminal-manager';

test('closing one Agent preserves the sibling Pane and collapses its split', async () => {
  const tab = createTerminalTab({ id: 'agent-tab', paneId: 'agent-pane' });
  const sibling = createTerminalTab({ id: 'other-tab', paneId: 'other-pane' }).panes[0]!;
  const split = TerminalTabSchema.parse({
    ...tab,
    panes: [...tab.panes, sibling],
    layout: {
      kind: 'split',
      direction: 'horizontal',
      ratio: 0.5,
      first: tab.layout,
      second: { kind: 'leaf', paneId: sibling.id },
    },
  });
  let workspace = createWorkspaceSession('agent-workspace' as never);
  workspace = insertWorkspaceTab(workspace, split, workspace.focusedGroupId);
  const closed: unknown[] = [];
  // Keep process teardown observable while exercising the real Workspace mutation.
  const manager = {
    require: () => ({
      session: {
        workspaceId: workspace.workspaceId,
        tabId: tab.id,
        paneId: tab.activePaneId,
        agent: { providerSessionId: 'native-thread' },
      },
    }),
    close: async (input: unknown) => {
      closed.push(input);
    },
  };
  const result = await TerminalManager.prototype.manageAgent.call(
    manager as never,
    { sessionId: 'agent-session' as never, providerSessionId: 'native-thread', action: 'close' },
    {
      getWorkspace: () => workspace,
      updateWorkspace: (next: typeof workspace) => (workspace = next),
    } as never,
  );
  expect(closed).toEqual([
    { sessionId: 'agent-session', deleteHistory: true, confirmedRunningProcess: true },
  ]);
  expect(result.tabs).toHaveLength(1);
  expect(TerminalTabSchema.parse(result.tabs[0])).toMatchObject({
    panes: [sibling],
    activePaneId: sibling.id,
    layout: { kind: 'leaf', paneId: sibling.id },
  });
});

test('rejects stale Agent actions after the CLI resumes a different conversation', async () => {
  let closed = false;
  const manager = {
    require: () => ({ session: { agent: { providerSessionId: 'new-thread' } } }),
    close: async () => {
      closed = true;
    },
  };
  await expect(
    TerminalManager.prototype.manageAgent.call(
      manager as never,
      { sessionId: 'agent-session' as never, providerSessionId: 'old-thread', action: 'close' },
      {} as never,
    ),
  ).rejects.toThrow('conversation has changed');
  expect(closed).toBeFalse();
});
