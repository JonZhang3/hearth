import type { TerminalCloseGuardResult, WorkspaceSession } from '@hearth/contracts';
import { createTerminalTab, insertWorkspaceTab, removeWorkspaceTabFromSession } from '@hearth/core';

import { DEFAULT_TAB_TITLES } from './tab-titles';

export interface TerminalCloseConfirmation {
  tabId: string;
  processes: TerminalCloseGuardResult[];
}

export type WindowOpenReason = 'initial' | 'reactivation';

/** Returns tabs in the requested order only when every current tab appears exactly once. */
export function reorderTabsById<T extends { id: string }>(tabs: readonly T[], orderedIds: readonly string[]): T[] | undefined {
  if (tabs.length !== orderedIds.length || new Set(orderedIds).size !== orderedIds.length) return undefined;
  const tabsById = new Map(tabs.map((tab) => [tab.id, tab]));
  const reordered = orderedIds.map((id) => tabsById.get(id));
  if (reordered.some((tab) => !tab)) return undefined;
  return reordered as T[];
}

/** Compares Runtime normalization results without replacing equivalent Renderer state. */
export function workspaceSessionsEqual(left: WorkspaceSession, right: WorkspaceSession): boolean {
  return JSON.stringify(left) === JSON.stringify(right);
}

/** Seeds a fresh Local Terminal only for an empty Workspace on a cold application launch. */
export function prepareWorkspaceForWindowOpen(
  session: WorkspaceSession,
  openReason: WindowOpenReason,
  createIds: () => { tabId: string; paneId: string } = () => ({ tabId: crypto.randomUUID(), paneId: crypto.randomUUID() }),
): WorkspaceSession {
  const tabs = session.tabs.map((tab) => tab.kind === 'browser' && tab.status === 'placeholder'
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
    : tab);
  const normalized = tabs.some((tab, index) => tab !== session.tabs[index])
    ? { ...session, tabs, updatedAt: new Date().toISOString() }
    : session;
  if (openReason !== 'initial' || normalized.tabs.length > 0) return normalized;
  const { tabId, paneId } = createIds();
  const tab = createTerminalTab({ id: tabId, paneId, title: DEFAULT_TAB_TITLES.terminal });
  return insertWorkspaceTab(normalized, tab);
}

/** Removes one tab from the latest Workspace snapshot and repairs the active selection. */
export function removeWorkspaceTab(session: WorkspaceSession, tabId: string): WorkspaceSession | undefined {
  return removeWorkspaceTabFromSession(session, tabId);
}
