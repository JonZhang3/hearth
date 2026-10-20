import { toast } from '@hearth/ui/components/sonner';
import { userErrorMessage } from '../../user-error-message';
import type { WorkspaceId } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';

let navigationGeneration = 0;

/** Cross-Tab navigation reveals the source Workspace in Main without moving its floating Tab. */
export async function navigateWorkspace(
  workspaceId: WorkspaceId,
  action: () => void | Promise<void>,
) {
  const generation = ++navigationGeneration;
  try {
    const model = useAppStore.getState();
    const workspace = model.projects
      .flatMap((project) => project.workspaces)
      .find((workspace) => workspace.id === workspaceId);
    if (!workspace) return;
    await window.hearth.detachedTabs.focusMain();
    const current = useAppStore.getState();
    // Native focus is asynchronous; a newer navigation must keep ownership of Main.
    if (
      generation !== navigationGeneration ||
      current.workspaceSession?.workspaceId !== model.workspaceSession?.workspaceId ||
      current.selectingWorkspaceId !== model.selectingWorkspaceId
    )
      return;
    if (current.workspaceSession?.workspaceId !== workspaceId || current.selectingWorkspaceId)
      await current.selectWorkspace(workspace);
    const selected = useAppStore.getState();
    // Selection may return without switching after cancellation, failure or supersession.
    if (
      generation !== navigationGeneration ||
      selected.workspaceSession?.workspaceId !== workspaceId ||
      selected.selectingWorkspaceId
    )
      return;
    await action();
  } catch (error) {
    toast.error(userErrorMessage(error, 'userErrors.project'));
  }
}
