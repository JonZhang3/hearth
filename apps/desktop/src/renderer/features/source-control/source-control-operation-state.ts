import type { WorkspaceId } from '@hearth/contracts';

const busyWorkspaces = new Set<WorkspaceId>();
const listeners = new Map<WorkspaceId, Set<() => void>>();

function publish(workspaceId: WorkspaceId): void {
  for (const listener of listeners.get(workspaceId) ?? []) listener();
}

export function getSourceControlOperationBusy(workspaceId: WorkspaceId): boolean {
  return busyWorkspaces.has(workspaceId);
}

export function subscribeSourceControlOperation(
  workspaceId: WorkspaceId,
  listener: () => void,
): () => void {
  const workspaceListeners = listeners.get(workspaceId) ?? new Set();
  workspaceListeners.add(listener);
  listeners.set(workspaceId, workspaceListeners);
  return () => {
    workspaceListeners.delete(listener);
    if (workspaceListeners.size === 0) listeners.delete(workspaceId);
  };
}

/** Serializes Renderer-owned Source Control mutations for one Workspace. */
export async function runSourceControlOperation(
  workspaceId: WorkspaceId,
  operation: () => Promise<void>,
): Promise<boolean> {
  if (busyWorkspaces.has(workspaceId)) return false;
  busyWorkspaces.add(workspaceId);
  publish(workspaceId);
  try {
    await operation();
    return true;
  } finally {
    busyWorkspaces.delete(workspaceId);
    publish(workspaceId);
  }
}
