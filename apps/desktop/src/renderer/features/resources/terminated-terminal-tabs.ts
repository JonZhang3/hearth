import type { WorkspaceSession } from '@hearth/contracts';
import { removeWorkspaceTabFromSession } from '@hearth/core';

/** Uses both identities so closures cannot affect a tab in a different Workspace. */
export const terminalViewKey = (workspaceId: string, tabId: string): string =>
  `${workspaceId}\0${tabId}`;

/** Applies confirmed closures across retained views without replacing unrelated local drafts. */
export function applyTerminatedTerminalTabs(
  state: {
    workspaceSession?: WorkspaceSession;
    workspaceSessions?: Record<string, WorkspaceSession>;
    closedTerminalViewKeys: Record<string, true>;
  },
  closedTabs: readonly { workspaceId: string; tabId: string }[],
) {
  let workspaceSession = state.workspaceSession;
  const workspaceSessions = state.workspaceSessions ? { ...state.workspaceSessions } : undefined;
  const closedTerminalViewKeys = { ...state.closedTerminalViewKeys };
  for (const tab of closedTabs) {
    closedTerminalViewKeys[terminalViewKey(tab.workspaceId, tab.tabId)] = true;
    const session = workspaceSessions?.[tab.workspaceId];
    if (session && workspaceSessions)
      workspaceSessions[tab.workspaceId] =
        removeWorkspaceTabFromSession(session, tab.tabId) ?? session;
    if (workspaceSession?.workspaceId === tab.workspaceId)
      workspaceSession =
        workspaceSessions?.[tab.workspaceId] ??
        removeWorkspaceTabFromSession(workspaceSession, tab.tabId) ??
        workspaceSession;
  }
  return {
    ...(workspaceSessions ? { workspaceSessions } : {}),
    workspaceSession,
    closedTerminalViewKeys,
  };
}
