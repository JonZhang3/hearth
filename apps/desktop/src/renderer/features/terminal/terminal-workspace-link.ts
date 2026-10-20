import type { TerminalLinkClassification } from '@hearth/contracts';

import { useAppStore } from '../../store/app-store';

type ResolvedWorkspaceTarget = Extract<
  TerminalLinkClassification,
  { status: 'resolved'; scope: 'workspace' }
>;
let workspaceLinkGeneration = 0;

/** Activates a resolved Workspace target without opening files after a superseding navigation. */
export async function openTerminalWorkspaceTarget(target: ResolvedWorkspaceTarget): Promise<void> {
  const generation = ++workspaceLinkGeneration;
  const initialState = useAppStore.getState();
  const workspace = initialState.projects
    .flatMap(({ workspaces }) => workspaces)
    .find(({ id }) => id === target.workspaceId);
  if (!workspace) return;

  await window.hearth.detachedTabs?.focusMain?.();
  await initialState.selectWorkspace(workspace);

  // A newer link operation or Workspace selection invalidates this action while its session is loading.
  const activeState = useAppStore.getState();
  if (generation !== workspaceLinkGeneration) return;
  if (activeState.workspaceSession?.workspaceId !== target.workspaceId) return;
  if (target.kind === 'file' && target.relativePath) {
    await activeState.openFile(
      target.relativePath,
      target.relativePath.split('/').at(-1) ?? target.relativePath,
    );
  }
}
