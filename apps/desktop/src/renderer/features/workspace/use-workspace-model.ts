import { useShallow } from 'zustand/react/shallow';

import { useAppStore } from '../../store/app-store';

/** Selects the Workspace domain without subscribing the Shell to unrelated settings state. */
export function useWorkspaceModel() {
  return useAppStore(
    useShallow((state) => {
      const workspaceId = state.application?.currentWorkspaceId;
      const projectId = state.application?.currentProjectId;
      return {
        projects: state.projects,
        application: state.application,
        workspaceSession: state.workspaceSession,
        currentWorkspace: workspaceId
          ? state.projects
              .flatMap(({ workspaces }) => workspaces)
              .find((workspace) => workspace.id === workspaceId)
          : undefined,
        currentProject: projectId
          ? state.projects.find(({ project }) => project.id === projectId)?.project
          : undefined,
        loading: state.workspaceLoading,
        error: state.workspaceError,
        addLocalProject: state.addLocalProject,
        cloneProject: state.cloneProject,
        addRemoteProject: state.addRemoteProject,
        createProject: state.createProject,
        syncProject: state.syncProject,
        selectWorkspace: state.selectWorkspace,
        showStandaloneChat: state.showStandaloneChat,
        createTab: state.createTab,
        createProviderTerminal: state.createProviderTerminal,
        updateBrowserTab: state.updateBrowserTab,
        activateTab: state.activateTab,
        pinTab: state.pinTab,
        closeTab: state.closeTab,
        terminalCloseConfirmation: state.terminalCloseConfirmation,
        confirmTerminalClose: state.confirmTerminalClose,
        cancelTerminalClose: state.cancelTerminalClose,
        chatCloseConfirmation: state.chatCloseConfirmation,
        confirmChatClose: state.confirmChatClose,
        cancelChatClose: state.cancelChatClose,
        fileCloseConfirmation: state.fileCloseConfirmation,
        confirmFileClose: state.confirmFileClose,
        cancelFileClose: state.cancelFileClose,
        applicationCloseConfirmation: state.applicationCloseConfirmation,
        confirmApplicationClose: state.confirmApplicationClose,
        cancelApplicationClose: state.cancelApplicationClose,
        reorderTabs: state.reorderTabs,
        reorderSidebarTabs: state.reorderSidebarTabs,
        moveTab: state.moveTab,
        setWorkspaceSplitRatio: state.setWorkspaceSplitRatio,
        resolveDefaultTerminalTitle: state.resolveDefaultTerminalTitle,
        setTerminalTitle: state.setTerminalTitle,
        setSidebarTool: state.setWorkspaceSidebarTool,
        closeSidebarTool: state.closeWorkspaceSidebarTool,
        setSidebarVisible: state.setWorkspaceSidebarVisible,
        setSidebarWidth: state.setWorkspaceSidebarWidth,
      };
    }),
  );
}
