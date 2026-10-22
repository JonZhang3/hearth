import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import { createPortal } from 'react-dom';
import { createInstance } from 'i18next';
import { I18nextProvider } from 'react-i18next';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { HostEnvironmentContext } from '@hearth/ui/lib/host-environment';
import { WindowsHeader } from '../../src/renderer/features/shell/windows-header';
import { DetachedWindowHeader } from '../../src/renderer/features/detached-tabs/detached-window-header';
import type { DetachedTabTarget } from '@hearth/contracts';
import en from '../../src/i18n/locales/en.json';
import '../../src/renderer/index.css';

const i18n = createInstance();
await i18n.init({ lng: 'en', resources: { en: { translation: en } } });
const target = { workspaceId: 'workspace', tabId: 'tab', generation: 1 } as DetachedTabTarget;

function Fixture() {
  const [child, setChild] = useState<Window | null>(null);
  Object.assign(window, {
    chromeFixture: {
      detach: () => {
        const host = window.open('about:blank', 'header-fixture')!;
        host.document.title = 'Hearth Windows Detached Header regression';
        for (const style of document.head.querySelectorAll('style,link[rel="stylesheet"]'))
          host.document.head.append(style.cloneNode(true));
        host.document.documentElement.className = document.documentElement.className;
        setChild(host);
      },
      child: () => child,
    },
  });
  return (
    <I18nextProvider i18n={i18n}>
      <TooltipProvider>
        <WindowsHeader />
        <div className="windows-app-content grid">
          <div data-app-surface="workbench" className="h-svh">
            <div className="workspace-shell-with-status-bar flex h-svh min-h-svh bg-canvas text-foreground">
              <aside data-slot="sidebar-container" className="fixed inset-y-0 h-svh w-48 bg-canvas">
                <div data-window-header-spacer className="h-13" />
                <span>Workspace</span>
              </aside>
              <main className="ml-48 flex min-h-0 flex-1 flex-col bg-panel p-4">
                <input aria-label="Editor" defaultValue="Keep editor focus" />
                <div className="flex-1" />
                <footer data-status-bar>Status</footer>
              </main>
            </div>
          </div>
        </div>
        {child
          ? createPortal(
              <HostEnvironmentContext
                value={{
                  window: child,
                  document: child.document,
                  overlayContainer: child.document.body,
                  onMove: () => () => {},
                }}
              >
                <DetachedWindowHeader title="Terminal" target={target} />
              </HostEnvironmentContext>,
              child.document.body,
            )
          : null}
      </TooltipProvider>
    </I18nextProvider>
  );
}

createRoot(document.getElementById('root')!).render(<Fixture />);
