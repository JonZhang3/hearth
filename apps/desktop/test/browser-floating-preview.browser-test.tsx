import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { MorphingTabs } from '@hearth/ui/components/motion/morphing-tabs';
import { useEffect, useRef, useState } from 'react';
import { BrowserTabSchema, WorkspaceIdSchema } from '@hearth/contracts';
import { initializeI18n } from '../src/renderer/i18n';
import { BrowserFloatingPreview } from '../src/renderer/features/browser/browser-floating-preview';
import {
  BrowserFloatingTabIndicator,
  BrowserFloatingTabPlaceholder,
} from '../src/renderer/features/browser/browser-floating-tab-state';
import { useBrowserWorkspaceState } from '../src/renderer/features/browser/browser-workspace-state';
import { useBrowserRestoredFrame } from '../src/renderer/features/browser/use-browser-restored-frame';
import { WorkspaceSurfacePlane } from '../src/renderer/features/shell/workspace-tab-surfaces';
import { WorkspaceToolsResizeHandle } from '../src/renderer/features/shell/workspace-tools-resize-handle';

const workspaceId = WorkspaceIdSchema.parse('floating-browser-fixture');
const tab = BrowserTabSchema.parse({
  id: 'floating-browser',
  kind: 'browser',
  title: 'Retained Browser',
  status: 'ready',
  workspaceId,
  url: 'about:blank',
  profileId: 'fixture',
  viewport: { mode: 'fill' },
  zoom: 1,
  colorScheme: 'system',
  createdAt: new Date(0).toISOString(),
});
const page =
  'data:text/html,' +
  encodeURIComponent(
    '<style>body{background:white;font:20px system-ui;height:1600px}</style><h1>Retained Browser</h1><input value="initial"><p>This page keeps its JavaScript state while floating.</p>',
  );
let mounts = 0;
let setBrowserVisible: (visible: boolean) => void = () => {};
function Guest({ visible }: { visible: boolean }) {
  const webviewRef = useRef<Electron.WebviewTag>(null);
  const floating = useBrowserWorkspaceState(
    (state) => state.floatingByWorkspace[workspaceId]?.tabId === tab.id,
  );
  const restoring = useBrowserRestoredFrame({
    floating,
    visible,
    guestReady: true,
    tabId: tab.id,
    webviewRef,
  });
  useEffect(() => {
    mounts++;
  }, []);
  return (
    <div
      data-workspace-retained-surface={tab.id}
      data-workspace-tab-anchor={tab.id}
      className="pointer-events-auto absolute left-0 top-0 flex overflow-hidden bg-canvas"
      style={{ display: visible ? 'flex' : 'none' }}
    >
      {navigator.userAgent.includes('Electron') ? (
        <webview
          ref={webviewRef}
          data-browser-restoring-frame={restoring ? '' : undefined}
          src={page}
          style={{ width: '100%', height: '100%' }}
        />
      ) : (
        <iframe
          title="Retained Browser"
          src={page}
          style={{ width: '100%', height: '100%', border: 0 }}
        />
      )}
    </div>
  );
}
function Fixture() {
  const rootRef = useRef<HTMLDivElement>(null);
  const preview = useBrowserWorkspaceState((state) => state.floatingByWorkspace[workspaceId]);
  const [sidebarWidth, setSidebarWidth] = useState(340);
  const [browserVisible, updateBrowserVisible] = useState(true);
  useEffect(() => {
    setBrowserVisible = updateBrowserVisible;
  }, []);
  const guestVisible = browserVisible || Boolean(preview);
  return (
    <div
      ref={rootRef}
      data-workspace-surface-root
      className="relative size-full overflow-hidden bg-canvas"
    >
      <WorkspaceSurfacePlane
        floatingClosing={preview?.closingId !== undefined}
        layoutRootRef={rootRef}
        anchorRevision={preview?.tabId ?? 'docked'}
        floatingTabId={preview?.tabId}
        tabIds={guestVisible ? [tab.id] : []}
      >
        <Guest visible={guestVisible} />
      </WorkspaceSurfacePlane>
      <div className="absolute inset-y-0 left-0 w-56 bg-panel">
        <p>Left Sidebar</p>
        <button>Sidebar action</button>
        <span className="relative inline-flex size-4">
          <BrowserFloatingTabIndicator tab={tab} />
        </span>
      </div>
      <div data-workspace-tab-layout-root className="absolute inset-y-0 right-0 left-56">
        <div
          data-workspace-content-clip
          className="overflow-hidden rounded-panel"
          style={{ position: 'absolute', left: 24, top: 64, width: 520, height: 520 }}
        >
          <div data-workspace-tab-anchor={tab.id} className="flex size-full flex-col">
            <MorphingTabs
              ariaLabel="Browser fixture tabs"
              className="h-full"
              items={[
                {
                  id: tab.id,
                  label: tab.title,
                  contentTransition: 'lightweight',
                  content: <BrowserFloatingTabPlaceholder tab={tab} />,
                },
              ]}
              value={tab.id}
            />
          </div>
        </div>
        <aside
          data-workspace-tools-sidebar
          className="absolute inset-y-0 right-0 bg-well"
          style={{ width: sidebarWidth }}
        >
          <WorkspaceToolsResizeHandle
            width={sidebarWidth}
            maxWidth={600}
            onWidthCommit={setSidebarWidth}
          />
        </aside>
      </div>
      <BrowserFloatingPreview
        workspaceId={workspaceId}
        tab={tab}
        onRestore={() => useBrowserWorkspaceState.getState().closeFloating(workspaceId)}
      />
    </div>
  );
}
async function mount() {
  await initializeI18n(['en']);
  createRoot(document.querySelector('#root')!).render(
    <TooltipProvider>
      <Fixture />
    </TooltipProvider>,
  );
  Object.assign(window, {
    floatingBrowserFixture: {
      setBrowserVisible: (visible: boolean) => setBrowserVisible(visible),
      open: () => useBrowserWorkspaceState.getState().openFloating(workspaceId, tab.id),
      close: () => useBrowserWorkspaceState.getState().closeFloating(workspaceId),
      reset: () =>
        useBrowserWorkspaceState
          .getState()
          .resizeFloating(workspaceId, tab.id, { width: 400, height: 280 }, { x: 300, y: 250 }),
      mounts: () => mounts,
    },
  });
}
void mount();
