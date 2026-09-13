import type { BrowserRecentEntry, BrowserTab, WorkspaceSession } from '@hearth/contracts';
import { memo } from 'react';
import { BrowserTabView } from './browser-tab-view';
import { visibleWorkspaceTabIds } from '../shell/workspace-tab-surfaces';

const EMPTY_RECENT_ENTRIES: readonly BrowserRecentEntry[] = Object.freeze([]);

interface RetainedBrowserLayerProps {
  currentSession?: WorkspaceSession;
  floatingTabId?: string;
  workbenchVisible: boolean;
}

/** Keeps browser guests mounted while switching tabs so page state and history remain intact. */
function RetainedBrowserLayerComponent({ currentSession, floatingTabId, workbenchVisible }: RetainedBrowserLayerProps) {
  const browsers = currentSession?.tabs.filter((tab): tab is BrowserTab => tab.kind === 'browser' && tab.status === 'ready') ?? [];
  const visibleTabIds = visibleWorkspaceTabIds(currentSession, workbenchVisible);
  const visibleTabIdSet = new Set(visibleTabIds);
  if (floatingTabId) visibleTabIdSet.add(floatingTabId);
  return <>{browsers.map((tab) => {
    const visible = visibleTabIdSet.has(tab.id);
    return <div key={tab.id} className="absolute top-0 left-0 min-h-0 min-w-0" style={{ display: visible ? 'flex' : 'none', pointerEvents: visible ? 'auto' : 'none' }} aria-hidden={!visible} inert={!visible} data-browser-view-key={tab.id} data-workspace-retained-surface={tab.id}>
      <BrowserTabView
        tab={tab}
        visible={visible}
        recentEntries={visible && tab.url === 'about:blank'
          ? currentSession?.browser.recentEntries ?? EMPTY_RECENT_ENTRIES
          : EMPTY_RECENT_ENTRIES}
      />
    </div>;
  })}</>;
}

/** Isolates retained Browser views from Sidebar tool and preference updates. */
export const RetainedBrowserLayer = memo(RetainedBrowserLayerComponent, (previous, next) => {
  const previousSession = previous.currentSession;
  const nextSession = next.currentSession;
  return previous.workbenchVisible === next.workbenchVisible
    && previousSession?.workspaceId === nextSession?.workspaceId
    && previous.floatingTabId === next.floatingTabId
    && previousSession?.tabs === nextSession?.tabs
    && previousSession?.tabGroups === nextSession?.tabGroups
    && previousSession?.sidebar.visible === nextSession?.sidebar.visible
    && previousSession?.sidebar.activeTabId === nextSession?.sidebar.activeTabId
    && previousSession?.browser.recentEntries === nextSession?.browser.recentEntries;
});
