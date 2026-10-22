import { ApplicationShortcuts } from './features/shortcuts/application-shortcuts';
import { useShortcutHandler } from './features/shortcuts/shortcut-dispatch';
import { WorkspaceShell } from './features/shell/workspace-shell';
import { Toaster } from '@hearth/ui/components/sonner';
import { useTheme } from './theme/theme-provider';
import { useAppStore } from './store/app-store';
import { SettingsPage } from './features/settings/settings-page';
import { SshAuthenticationDialog } from './features/settings/ssh-settings';
import { ChatContextTargetDialog } from './features/chat/chat-context-target';
import { cn } from '@hearth/ui/lib/utils';
import { memo, useCallback, useEffect, useState } from 'react';
import { GlobalSearchPalette } from './features/search/global-search-palette';
import { WindowsHeader } from './features/shell/windows-header';

const RetainedWorkspaceShell = memo(WorkspaceShell);
const STARTUP_SPLASH_EXIT_MS = 180;

/** Removes the parser-rendered startup surface after the initial Workspace snapshot settles. */
function dismissStartupSplash(): void {
  const splash = document.getElementById('startup-splash');
  if (!splash || splash.hasAttribute('data-exiting')) return;
  splash.setAttribute('data-exiting', '');
  splash.setAttribute('aria-hidden', 'true');
  const remove = () => splash.remove();
  splash.addEventListener('transitionend', remove, { once: true });
  window.setTimeout(remove, STARTUP_SPLASH_EXIT_MS);
}

export function App() {
  const { resolvedTheme } = useTheme();
  const activeView = useAppStore((state) => state.activeView);
  const workspaceLoading = useAppStore((state) => state.workspaceLoading);
  const [searchOpen, setSearchOpen] = useState(false);
  useShortcutHandler('navigation.quickOpen', () => {
    setSearchOpen((open) => !open);
    return true;
  });
  const openSearch = useCallback(() => setSearchOpen(true), []);

  useEffect(() => {
    if (!workspaceLoading) dismissStartupSplash();
  }, [workspaceLoading]);

  return (
    <>
      {window.hearth.getPlatform() === 'win32' ? <WindowsHeader /> : null}
      <div
        className={cn(
          'grid h-svh min-h-0 overflow-hidden',
          window.hearth.getPlatform() === 'win32' && 'windows-app-content',
        )}
      >
        {/* Preserve Workbench geometry so retained editors do not observe a zero-size layout while Settings is open. */}
        <div
          className={cn(
            'col-start-1 row-start-1 h-svh min-h-0',
            activeView !== 'workbench' && 'invisible pointer-events-none',
          )}
          aria-hidden={activeView !== 'workbench'}
          inert={activeView !== 'workbench'}
          data-app-surface="workbench"
        >
          <RetainedWorkspaceShell onOpenSearch={openSearch} />
        </div>
        {activeView === 'settings' ? (
          <div className="z-50 col-start-1 row-start-1 h-svh min-h-0" data-app-surface="settings">
            <SettingsPage />
          </div>
        ) : null}
      </div>
      <ApplicationShortcuts />
      <Toaster theme={resolvedTheme} richColors closeButton />
      <ChatContextTargetDialog />
      <SshAuthenticationDialog />
      <GlobalSearchPalette open={searchOpen} onOpenChange={setSearchOpen} />
    </>
  );
}
