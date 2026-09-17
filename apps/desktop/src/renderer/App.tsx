import { WorkspaceShell } from './features/shell/workspace-shell';
import { Toaster } from '@hearth/ui/components/sonner';
import { useTheme } from './theme/theme-provider';
import { useAppStore } from './store/app-store';
import { SettingsPage } from './features/settings/settings-page';
import { ChatContextTargetDialog } from './features/chat/chat-context-target';
import { cn } from '@hearth/ui/lib/utils';
import { memo, useCallback, useState } from 'react';
import { GlobalSearchPalette } from './features/search/global-search-palette';

const RetainedWorkspaceShell = memo(WorkspaceShell);

export function App() {
  const { resolvedTheme } = useTheme();
  const activeView = useAppStore((state) => state.activeView);
  const [searchOpen, setSearchOpen] = useState(false);
  const openSearch = useCallback(() => setSearchOpen(true), []);

  return (
    <>
      <div className="grid h-svh min-h-0 overflow-hidden">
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
      <Toaster theme={resolvedTheme} richColors />
      <ChatContextTargetDialog />
      <GlobalSearchPalette open={searchOpen} onOpenChange={setSearchOpen} />
    </>
  );
}
