import { useGitHubState } from '../github/github-state';
import { toast } from '@hearth/ui/components/toast';
import { userErrorMessage } from '../../user-error-message';
import type { WorkspaceId } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';

let navigationGeneration = 0;

/** Cross-Tab navigation reveals the source Workspace in Main without moving its floating Tab. */
export async function navigateWorkspace(
  workspaceId: WorkspaceId,
  action: () => void | Promise<void>,
  isCurrent: () => boolean = () => true,
) {
  const generation = ++navigationGeneration;
  try {
    const model = useAppStore.getState();
    const workspace = model.projects
      .flatMap((project) => project.workspaces)
      .find((workspace) => workspace.id === workspaceId);
    if (!workspace || !isCurrent()) return false;
    await window.hearth.detachedTabs.focusMain();
    const current = useAppStore.getState();
    // Native focus is asynchronous; a newer navigation must keep ownership of Main.
    if (
      !isCurrent() ||
      generation !== navigationGeneration ||
      current.workspaceSession?.workspaceId !== model.workspaceSession?.workspaceId ||
      current.selectingWorkspaceId !== model.selectingWorkspaceId
    )
      return false;
    if (current.workspaceSession?.workspaceId !== workspaceId || current.selectingWorkspaceId)
      await current.selectWorkspace(workspace);
    const selected = useAppStore.getState();
    // Selection may return without switching after cancellation, failure or supersession.
    if (
      !isCurrent() ||
      generation !== navigationGeneration ||
      selected.workspaceSession?.workspaceId !== workspaceId ||
      selected.selectingWorkspaceId
    )
      return false;
    useGitHubState.getState().setTasksOpen(false);
    await action();
    return true;
  } catch (error) {
    toast.error(userErrorMessage(error, 'userErrors.project'));
    return false;
  }
}
