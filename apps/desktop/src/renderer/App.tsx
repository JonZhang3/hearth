import { WorkspaceShell } from './features/shell/workspace-shell';
import { Toaster } from '@hearth/ui/components/sonner';
import { useTheme } from './theme/theme-provider';
import { useAppStore } from './store/app-store';
import { SettingsPage } from './features/settings/settings-page';
import { ChatContextTargetDialog } from './features/chat/chat-context-target';

export function App() {
  const { resolvedTheme } = useTheme();
  const activeView = useAppStore((state) => state.activeView);

  return (
    <>
      <WorkspaceShell active={activeView === 'workbench'} />
      {activeView === 'settings' ? <SettingsPage /> : null}
      <Toaster theme={resolvedTheme} richColors />
      <ChatContextTargetDialog />
    </>
  );
}
