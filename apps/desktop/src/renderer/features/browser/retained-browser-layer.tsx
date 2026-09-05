import type { BrowserRecentEntry, BrowserTab, WorkspaceSession } from '@hearth/contracts';
import { BrowserTabView } from './browser-tab-view';

const EMPTY_RECENT_ENTRIES: readonly BrowserRecentEntry[] = Object.freeze([]);

interface RetainedBrowserLayerProps {
  currentSession?: WorkspaceSession;
  workbenchVisible: boolean;
}

/** Keeps browser guests mounted while switching tabs so page state and history remain intact. */
export function RetainedBrowserLayer({ currentSession, workbenchVisible }: RetainedBrowserLayerProps) {
  const browsers = currentSession?.tabs.filter((tab): tab is BrowserTab => tab.kind === 'browser' && tab.status === 'ready') ?? [];
  return <>{browsers.map((tab) => {
    const visible = workbenchVisible && currentSession?.activeTabId === tab.id;
    return <div key={tab.id} className="absolute inset-0 z-10 min-h-0 min-w-0" style={{ display: visible ? 'flex' : 'none', pointerEvents: visible ? 'auto' : 'none' }} aria-hidden={!visible} inert={!visible} data-browser-view-key={tab.id}>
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
