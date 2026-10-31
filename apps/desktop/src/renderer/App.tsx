import { ApplicationShortcuts } from './features/shortcuts/application-shortcuts';
import { useShortcutHandler } from './features/shortcuts/shortcut-dispatch';
import { WorkspaceShell } from './features/shell/workspace-shell';
import { Toaster } from '@hearth/ui/components/toast';
import { useTranslation } from 'react-i18next';
import { useAppStore } from './store/app-store';
import { SshAuthenticationDialog } from './features/settings/ssh-settings';
import { ChatContextTargetDialog } from './features/chat/chat-context-target';
import { cn } from '@hearth/ui/lib/utils';
import { lazy, Suspense, memo, useCallback, useEffect, useRef, useState } from 'react';
import { scheduleGpuEffectWarmup } from './gpu-effect-warmup';
import { WindowsHeader } from './features/shell/windows-header';

const SettingsPage = lazy(() =>
  import('./features/settings/settings-page').then((module) => ({ default: module.SettingsPage })),
);
const GlobalSearchPalette = lazy(() =>
  import('./features/search/global-search-palette').then((module) => ({
    default: module.GlobalSearchPalette,
  })),
);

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
  const { t } = useTranslation();
  const activeView = useAppStore((state) => state.activeView);
  const workspaceLoading = useAppStore((state) => state.workspaceLoading);
  const warmupScheduled = useRef(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchMounted, setSearchMounted] = useState(false);
  useEffect(() => {
    if (searchOpen) setSearchMounted(true);
  }, [searchOpen]);
  useShortcutHandler('navigation.quickOpen', () => {
    setSearchOpen((open) => !open);
    return true;
  });
  const openSearch = useCallback(() => setSearchOpen(true), []);

  useEffect(() => {
    if (workspaceLoading) return;
    dismissStartupSplash();
    let second = 0;
    const first = requestAnimationFrame(() => {
      second = requestAnimationFrame(() => {
        window.hearth.lifecycle.notifyWorkspaceReady();
        performance.mark('hearth.workspace-ready');
        if (!warmupScheduled.current) {
          warmupScheduled.current = true;
          scheduleGpuEffectWarmup();
        }
      });
    });
    return () => {
      cancelAnimationFrame(first);
      cancelAnimationFrame(second);
    };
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
            <Suspense fallback={null}>
              <SettingsPage />
            </Suspense>
          </div>
        ) : null}
      </div>
      <ApplicationShortcuts />
      <Toaster label={t('settings.sections.notifications')} closeLabel={t('common.close')} />
      <ChatContextTargetDialog />
      <SshAuthenticationDialog />
      {searchOpen || searchMounted ? (
        <Suspense fallback={null}>
          <GlobalSearchPalette open={searchOpen} onOpenChange={setSearchOpen} />
        </Suspense>
      ) : null}
    </>
  );
}
