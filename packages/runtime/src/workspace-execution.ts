import type { ExecutionHost, ProjectHostBinding, WorkspaceId } from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';
import type { RuntimeStorage } from './storage.ts';

/** Resolves the durable owner; an unavailable remote host never implies local execution. */
export function resolveWorkspaceBinding(
  storage: RuntimeStorage,
  workspaceId: WorkspaceId,
): ProjectHostBinding {
  const workspace = storage.getWorkspace(workspaceId);
  if (!workspace)
    throw new HearthRuntimeError('WORKSPACE_NOT_FOUND', 'The Workspace does not exist.');
  const binding = workspace.bindingId
    ? storage.getProjectHostBinding(workspace.bindingId)
    : storage.getLocalProjectBinding(workspace.projectId);
  if (!binding || binding.projectId !== workspace.projectId)
    throw new HearthRuntimeError(
      'WORKSPACE_HOST_UNRESOLVED',
      'The Workspace execution host cannot be resolved.',
    );
  return binding;
}

export function resolveWorkspaceHost(
  storage: RuntimeStorage,
  workspaceId: WorkspaceId,
): ExecutionHost {
  return resolveWorkspaceBinding(storage, workspaceId).host;
}

/** Guards services that touch this process's filesystem and process table. */
export function assertLocalWorkspace(storage: RuntimeStorage, workspaceId: WorkspaceId): void {
  if (resolveWorkspaceHost(storage, workspaceId).kind !== 'local')
    throw new HearthRuntimeError(
      'REMOTE_EXECUTION_REQUIRED',
      'This operation must run on the Workspace SSH host.',
      true,
    );
}
