import type { WorkspaceSession } from '@hearth/contracts';
import { removeWorkspaceTabFromSession } from '@hearth/core';

/** Uses both identities so closures cannot affect a tab in a different Workspace. */
export const terminalViewKey = (workspaceId: string, tabId: string): string =>
  `${workspaceId}\0${tabId}`;

/** Applies confirmed closures across retained views without replacing unrelated local drafts. */
export function applyTerminatedTerminalTabs(
  state: { workspaceSession?: WorkspaceSession; closedTerminalViewKeys: Record<string, true> },
  closedTabs: readonly { workspaceId: string; tabId: string }[],
) {
  let workspaceSession = state.workspaceSession;
  const closedTerminalViewKeys = { ...state.closedTerminalViewKeys };
  for (const tab of closedTabs) {
    closedTerminalViewKeys[terminalViewKey(tab.workspaceId, tab.tabId)] = true;
    if (workspaceSession?.workspaceId === tab.workspaceId)
      workspaceSession =
        removeWorkspaceTabFromSession(workspaceSession, tab.tabId) ?? workspaceSession;
  }
  return { workspaceSession, closedTerminalViewKeys };
}
