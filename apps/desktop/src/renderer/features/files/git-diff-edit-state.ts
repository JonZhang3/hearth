import type { GitDiffSource, WorkspaceId } from '@hearth/contracts';

export interface GitDiffWorkingCopy {
  workspaceId: WorkspaceId;
  relativePath: string;
  content: string;
  savedContent: string;
  revision: number;
  savedRevision: number;
}

/** Diff surfaces are read-only; old drafts migrate to ordinary file tabs. */
export function isEditableGitDiffSource(
  source: GitDiffSource,
): source is Extract<GitDiffSource, { kind: 'status'; area: 'unstaged' }> {
  return false;
}

/** Refreshes a clean snapshot while preserving an unsaved diff draft. */
export function syncGitDiffWorkingCopy(
  current: GitDiffWorkingCopy | undefined,
  owner: Pick<GitDiffWorkingCopy, 'workspaceId' | 'relativePath'>,
  modifiedContent: string,
): GitDiffWorkingCopy {
  if (
    !current ||
    current.workspaceId !== owner.workspaceId ||
    current.relativePath !== owner.relativePath
  ) {
    return {
      ...owner,
      content: modifiedContent,
      savedContent: modifiedContent,
      revision: 0,
      savedRevision: 0,
    };
  }
  if (current.content !== current.savedContent || current.savedContent === modifiedContent)
    return current;
  const revision = current.revision + 1;
  return {
    ...current,
    content: modifiedContent,
    savedContent: modifiedContent,
    revision,
    savedRevision: revision,
  };
}
