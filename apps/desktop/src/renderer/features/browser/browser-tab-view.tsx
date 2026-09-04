import { ArrowLeft01Icon, ArrowRight02Icon, BrowserIcon, Cancel01Icon, Refresh01Icon, Search01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { BrowserTab } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { cn } from '@hearth/ui/lib/utils';
import { useCallback, useEffect, useRef, useState } from 'react';

import { useAppStore } from '../../store/app-store';

/** Converts address-bar input into an allowed browser URL or a web search. */
export function resolveBrowserAddress(input: string): string {
  const value = input.trim();
  if (!value) return 'about:blank';
  if (value === 'about:blank') return value;
  if (/^https?:\/\//i.test(value)) return value;
  if (/^[\w.-]+(?::\d+)?(?:\/.*)?$/.test(value)) return `https://${value}`;
  return `https://www.google.com/search?q=${encodeURIComponent(value)}`;
}

/** Keeps guest storage isolated while allowing explicit durable profiles. */
export function browserPartition(tab: BrowserTab): string {
  if (tab.profileId === 'private') return `hearth-browser-private-${tab.id}`;
  if (tab.profileId === 'workspace') return `persist:hearth-browser-workspace-${tab.workspaceId}`;
  return 'persist:hearth-browser-default';
}

/** Hosts one isolated Chromium guest and persists only navigation controls. */
export function BrowserTabView({ tab }: { tab: BrowserTab }) {
  const webviewRef = useRef<Electron.WebviewTag>(null);
  const zoomRef = useRef(tab.zoom);
  zoomRef.current = tab.zoom;
  const updateBrowserTab = useAppStore((state) => state.updateBrowserTab);
  const [address, setAddress] = useState(tab.url === 'about:blank' ? '' : tab.url);
  const [loading, setLoading] = useState(false);
  const [canGoBack, setCanGoBack] = useState(false);
  const [canGoForward, setCanGoForward] = useState(false);
  const hasWebview = tab.url !== 'about:blank';
  const partition = browserPartition(tab);

  const persistNavigation = useCallback((url: string, title?: string) => {
    setAddress(url === 'about:blank' ? '' : url);
    void updateBrowserTab(tab.id, {
      url,
      ...(title && title !== tab.title ? { title } : {}),
    });
  }, [tab.id, tab.title, updateBrowserTab]);

  useEffect(() => {
    if (!hasWebview) return;
    const webview = webviewRef.current;
    if (!webview) return;
    const syncHistory = (): void => {
      setCanGoBack(webview.canGoBack());
      setCanGoForward(webview.canGoForward());
    };
    const handleStart = (): void => setLoading(true);
    const handleStop = (): void => {
      setLoading(false);
      syncHistory();
      persistNavigation(webview.getURL() || 'about:blank', webview.getTitle());
    };
    const handleNavigate = (): void => {
      syncHistory();
      const url = webview.getURL();
      if (url) setAddress(url);
    };
    const handleDomReady = (): void => applyBrowserZoom(webview, zoomRef.current);
    webview.addEventListener('did-start-loading', handleStart);
    webview.addEventListener('did-stop-loading', handleStop);
    webview.addEventListener('did-navigate', handleNavigate);
    webview.addEventListener('did-navigate-in-page', handleNavigate);
    webview.addEventListener('dom-ready', handleDomReady);
    return () => {
      webview.removeEventListener('did-start-loading', handleStart);
      webview.removeEventListener('did-stop-loading', handleStop);
      webview.removeEventListener('did-navigate', handleNavigate);
      webview.removeEventListener('did-navigate-in-page', handleNavigate);
      webview.removeEventListener('dom-ready', handleDomReady);
    };
  }, [hasWebview, partition, persistNavigation]);

  useEffect(() => {
    setLoading(false);
    setCanGoBack(false);
    setCanGoForward(false);
  }, [hasWebview, partition]);

  useEffect(() => {
    if (!hasWebview || !webviewRef.current) return;
    applyBrowserZoom(webviewRef.current, tab.zoom);
  }, [hasWebview, partition, tab.zoom]);

  const navigate = (): void => {
    const url = resolveBrowserAddress(address);
    setAddress(url === 'about:blank' ? '' : url);
    const webview = webviewRef.current;
    if (webview) {
      webview.loadURL(url).catch(() => undefined);
      return;
    }
    void updateBrowserTab(tab.id, { url });
  };
  const viewport = tab.viewport.mode === 'responsive' ? tab.viewport : undefined;

  return <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col bg-background">
    <div className="flex shrink-0 items-center gap-1 border-b bg-muted/30 px-2 py-1.5">
      <Button variant="ghost" size="icon-sm" aria-label="Back" disabled={!canGoBack} onClick={() => webviewRef.current?.goBack()}><HugeiconsIcon icon={ArrowLeft01Icon} /></Button>
      <Button variant="ghost" size="icon-sm" aria-label="Forward" disabled={!canGoForward} onClick={() => webviewRef.current?.goForward()}><HugeiconsIcon icon={ArrowRight02Icon} /></Button>
      <Button variant="ghost" size="icon-sm" aria-label={loading ? 'Stop' : 'Reload'} onClick={() => loading ? webviewRef.current?.stop() : webviewRef.current?.reload()}>
        <HugeiconsIcon icon={loading ? Cancel01Icon : Refresh01Icon} />
      </Button>
      <form className="min-w-0 flex-1" onSubmit={(event) => { event.preventDefault(); navigate(); }}>
        <input
          value={address}
          onChange={(event) => setAddress(event.target.value)}
          placeholder="Search or enter address"
          aria-label="Address"
          className="h-8 w-full rounded-md border border-input bg-background px-3 text-[length:var(--ui-font-size)] outline-none focus-visible:ring-2 focus-visible:ring-ring"
        />
      </form>
      <select aria-label="Browser profile" value={tab.profileId} onChange={(event) => void updateBrowserTab(tab.id, { profileId: event.target.value })} className="h-8 rounded-md border border-input bg-background px-2 text-xs">
        <option value="default">Default</option>
        <option value="workspace">Workspace</option>
        <option value="private">Private</option>
      </select>
      <select aria-label="Viewport" value={viewport ? `${viewport.width}x${viewport.height}` : 'fill'} onChange={(event) => {
        const [width, height] = event.target.value.split('x').map(Number);
        void updateBrowserTab(tab.id, { viewport: event.target.value === 'fill' ? { mode: 'fill' } : { mode: 'responsive', width, height } });
      }} className="h-8 rounded-md border border-input bg-background px-2 text-xs">
        <option value="fill">Fill</option>
        <option value="390x844">Mobile</option>
        <option value="768x1024">Tablet</option>
        <option value="1440x900">Desktop</option>
      </select>
      <select aria-label="Zoom" value={String(tab.zoom)} onChange={(event) => void updateBrowserTab(tab.id, { zoom: Number(event.target.value) })} className="h-8 rounded-md border border-input bg-background px-2 text-xs">
        {[0.5, 0.75, 1, 1.25, 1.5, 2].map((zoom) => <option key={zoom} value={zoom}>{Math.round(zoom * 100)}%</option>)}
      </select>
    </div>
    <div className={cn('app-scrollbar flex min-h-0 flex-1 justify-center overflow-auto', viewport && 'bg-muted/50 p-4')}>
      {!hasWebview ? (
        <div className="flex min-h-full w-full items-center justify-center px-6">
          <form className="w-full max-w-xl" onSubmit={(event) => { event.preventDefault(); navigate(); }}>
            <div className="mb-5 flex justify-center text-muted-foreground/70">
              <HugeiconsIcon icon={BrowserIcon} className="size-10" strokeWidth={1.4} aria-hidden="true" />
            </div>
            <label className="flex h-11 items-center gap-2 rounded-xl border border-input bg-background px-3 shadow-sm focus-within:ring-2 focus-within:ring-ring">
              <HugeiconsIcon icon={Search01Icon} className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
              <input
                value={address}
                onChange={(event) => setAddress(event.target.value)}
                placeholder="Search or enter address"
                aria-label="Address"
                className="min-w-0 flex-1 bg-transparent text-[length:var(--ui-font-size)] outline-none"
              />
            </label>
          </form>
        </div>
      ) : (
        <webview
          key={partition}
          ref={webviewRef}
          src={tab.url}
          partition={partition}
          className="min-h-0 bg-white shadow-sm"
          style={viewport ? { width: viewport.width, minHeight: viewport.height, height: viewport.height } : { width: '100%', height: '100%' }}
        />
      )}
    </div>
  </div>;
}

/** Applies Zoom when the guest is ready and tolerates the brief pre-attachment window. */
function applyBrowserZoom(webview: Electron.WebviewTag, zoom: number): void {
  try {
    webview.setZoomFactor(zoom);
  } catch {
    // The dom-ready listener retries after Chromium finishes attaching the guest.
  }
}
