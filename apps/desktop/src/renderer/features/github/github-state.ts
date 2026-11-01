import { create } from 'zustand';
import type { GitHubCommand, GitHubResult } from '@hearth/contracts';
import { desktopI18n } from '../../i18n';

export const useGitHubState = create<{
  connection?: NonNullable<GitHubResult['connection']>;
  tasksOpen: boolean;
  requestedWorkspace?: import('@hearth/contracts').WorkspaceId;
  setTasksOpen(open: boolean): void;
}>((set) => ({ tasksOpen: false, setTasksOpen: (tasksOpen) => set({ tasksOpen }) }));

/** Updates connection state without exposing credentials to Renderer. */
export async function github(command: GitHubCommand): Promise<GitHubResult> {
  const result = await window.hearth.github.execute(command);
  if (result.connection)
    useGitHubState.setState({
      connection: result.connection,
      ...(!result.connection.enabled ? { tasksOpen: false } : {}),
    });
  return result;
}
export function githubError(error: unknown): string {
  const message = error instanceof Error ? error.message : String(error);
  const code = message.match(/GITHUB_[A-Z_]+/)?.[0];
  return desktopI18n.t(`github.errors.${code ?? 'GITHUB_REQUEST_FAILED'}`, {
    defaultValue: desktopI18n.t('github.errors.GITHUB_REQUEST_FAILED'),
  });
}
