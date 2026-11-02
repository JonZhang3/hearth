import { ApplicationShortcuts } from './features/shortcuts/application-shortcuts';
import { useShortcutHandler } from './features/shortcuts/shortcut-dispatch';
import { WorkspaceShell } from './features/shell/workspace-shell';
import { Toaster } from '@hearth/ui/components/toast';
import { useTranslation } from 'react-i18next';
import { useAppStore } from './store/app-store';
import { SshAuthenticationDialog } from './features/settings/ssh-settings';
import { ChatContextTargetDialog } from './features/chat/chat-context-target';
import { AppViewSurfaces } from './app-view-surfaces';
import { lazy, Suspense, memo, useCallback, useEffect, useRef, useState } from 'react';
import { scheduleGpuEffectWarmup } from './gpu-effect-warmup';
import { loadSettingsPage, scheduleSettingsPreload } from './features/settings/settings-loader';
import { WindowsHeader, type WindowsHeaderSidebar } from './features/shell/windows-header';

const SettingsPage = lazy(() =>
  loadSettingsPage().then((module) => ({ default: module.SettingsPage })),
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
  const [windowsSidebar, setWindowsSidebar] = useState<WindowsHeaderSidebar>();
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

  useEffect(() => {
    if (workspaceLoading) return;
    return scheduleSettingsPreload();
  }, [workspaceLoading]);

  return (
    <>
      {window.hearth.getPlatform() === 'win32' ? (
        <WindowsHeader sidebar={activeView === 'workbench' ? windowsSidebar : undefined} />
      ) : null}
      <AppViewSurfaces
        settingsOpen={activeView === 'settings'}
        className={window.hearth.getPlatform() === 'win32' ? 'windows-app-content' : undefined}
        workbench={
          <RetainedWorkspaceShell
            onOpenSearch={openSearch}
            onSidebarChange={
              window.hearth.getPlatform() === 'win32' ? setWindowsSidebar : undefined
            }
          />
        }
        settings={(onReady) => (
          <Suspense fallback={null}>
            <SettingsPage onReady={onReady} />
          </Suspense>
        )}
      />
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
