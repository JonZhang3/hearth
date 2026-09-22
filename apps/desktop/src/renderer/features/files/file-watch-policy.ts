import type { WorkspaceSession } from '@hearth/contracts';

/** Keeps file watching active while any mounted Workspace surface depends on filesystem state. */
export function workspaceNeedsFileWatch(session: WorkspaceSession | undefined): boolean {
  if (!session) return false;
  const hasOpenFile = session.tabs.some((tab) => tab.kind === 'file' && tab.status === 'ready');
  const hasOpenMutableFileDiff = session.tabs.some(
    (tab) => tab.kind === 'git-diff' && tab.status === 'ready' && tab.source.kind === 'status',
  );
  const hasVisibleExplorer =
    session.sidebar.visible && session.sidebar.activeTool === 'file-explorer';
  const hasVisibleSourceControl =
    session.sidebar.visible && session.sidebar.activeTool === 'source-control';
  return hasOpenFile || hasOpenMutableFileDiff || hasVisibleExplorer || hasVisibleSourceControl;
}

/** Keeps shallow Git metadata polling active only for surfaces backed by mutable refs or index state. */
export function workspaceNeedsGitWatch(session: WorkspaceSession | undefined): boolean {
  if (!session) return false;
  const hasOpenMutableGitDiff = session.tabs.some(
    (tab) =>
      tab.kind === 'git-diff' &&
      tab.status === 'ready' &&
      (tab.source.kind === 'status' || tab.source.kind === 'committed'),
  );
  const hasVisibleExplorer =
    session.sidebar.visible && session.sidebar.activeTool === 'file-explorer';
  const hasVisibleSourceControl =
    session.sidebar.visible && session.sidebar.activeTool === 'source-control';
  return hasOpenMutableGitDiff || hasVisibleExplorer || hasVisibleSourceControl;
}
