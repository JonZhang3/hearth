import type { Workspace } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';
import { useSshWorkspaceState } from '../../store/ssh-workspace-state';

/** Resolves a Workspace's SSH binding and live connection state; `profileId` is undefined for local Workspaces. */
export function useWorkspaceSshStatus(
  workspace: Pick<Workspace, 'id' | 'projectId' | 'bindingId'>,
) {
  const profileId = useAppStore((state) => {
    const binding = state.projects
      .find((entry) => entry.project.id === workspace.projectId)
      ?.hostBindings?.find((entry) => entry.id === workspace.bindingId);
    return binding?.host.kind === 'ssh' ? binding.host.connectionProfileId : undefined;
  });
  const connection = useSshWorkspaceState((state) =>
    profileId ? state.connections[profileId] : undefined,
  );
  const workspaceError = useSshWorkspaceState((state) => state.workspaceErrors[workspace.id]);
  const checking = useSshWorkspaceState((state) => state.checkingWorkspaces[workspace.id]);
  const error =
    workspaceError && workspaceError.connectionProfileId === profileId
      ? workspaceError.error
      : connection?.error;
  const status = checking ? 'connecting' : error ? 'error' : connection?.status;
  return { profileId, status, error };
}
