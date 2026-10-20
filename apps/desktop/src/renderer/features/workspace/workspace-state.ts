import type { TerminalCloseGuardResult, WorkspaceSession, WorkspaceId } from '@hearth/contracts';
import { removeWorkspaceTabFromSession } from '@hearth/core';

export interface TerminalCloseConfirmation {
  workspaceId?: WorkspaceId;
  tabId: string;
  processes: TerminalCloseGuardResult[];
}

/** Returns tabs in the requested order only when every current tab appears exactly once. */
export function reorderTabsById<T extends { id: string }>(
  tabs: readonly T[],
  orderedIds: readonly string[],
): T[] | undefined {
  if (tabs.length !== orderedIds.length || new Set(orderedIds).size !== orderedIds.length)
    return undefined;
  const tabsById = new Map(tabs.map((tab) => [tab.id, tab]));
  const reordered = orderedIds.map((id) => tabsById.get(id));
  if (reordered.some((tab) => !tab)) return undefined;
  return reordered as T[];
}

/** Compares Runtime normalization results without replacing equivalent Renderer state. */
export function workspaceSessionsEqual(left: WorkspaceSession, right: WorkspaceSession): boolean {
  return JSON.stringify(left) === JSON.stringify(right);
}

/** Normalizes reconstructable resources without creating product content on application launch. */
export function prepareWorkspaceForWindowOpen(session: WorkspaceSession): WorkspaceSession {
  const tabs = session.tabs.map((tab) =>
    tab.kind === 'browser' && tab.status === 'placeholder'
      ? {
          id: tab.id,
          kind: 'browser' as const,
          title: tab.title,
          status: 'ready' as const,
          workspaceId: session.workspaceId,
          url: 'about:blank',
          profileId: 'default',
          viewport: { mode: 'fill' as const },
          zoom: 1,
          colorScheme: 'system' as const,
          createdAt: tab.createdAt,
        }
      : tab,
  );
  const normalized = tabs.some((tab, index) => tab !== session.tabs[index])
    ? { ...session, tabs, updatedAt: new Date().toISOString() }
    : session;
  return normalized;
}

/** Removes one tab from the latest Workspace snapshot and repairs the active selection. */
export function removeWorkspaceTab(
  session: WorkspaceSession,
  tabId: string,
): WorkspaceSession | undefined {
  return removeWorkspaceTabFromSession(session, tabId);
}
