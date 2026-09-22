import type { GitDiffResult, GitDiffSource, GitDiffTab } from '@hearth/contracts';

export type GitDiffViewState =
  | { status: 'loading' }
  | {
      status: 'ready';
      original: string;
      modified: string;
      modifiedBaseline?: GitDiffResult['modifiedBaseline'];
    }
  | { status: 'patch'; patch: string }
  | { status: 'empty'; kind: 'binary' | 'too-large' | 'missing' }
  | { status: 'error' };

/** Returns a stable identity for a Git diff source across persisted session reparses. */
export function gitDiffSourceIdentity(source: GitDiffSource): string {
  const reference =
    source.kind === 'status'
      ? source.area
      : source.kind === 'committed'
        ? source.target
        : source.kind === 'commit'
          ? source.commit
          : source.kind === 'chat-checkpoint'
            ? `${source.threadId}:${source.messageId}`
            : `${source.threadId}:${source.activityId}`;
  return JSON.stringify([
    source.kind,
    reference,
    source.path,
    'previousPath' in source ? (source.previousPath ?? null) : null,
  ]);
}

/** Identifies the Runtime request independently from shell and Source Control presentation state. */
export function gitDiffRequestIdentity(tab: Pick<GitDiffTab, 'workspaceId' | 'source'>): string {
  return JSON.stringify([tab.workspaceId, gitDiffSourceIdentity(tab.source)]);
}

/** Converts a Runtime diff result while preserving the current object for an unchanged snapshot. */
export function mergeGitDiffResult(
  current: GitDiffViewState,
  result: GitDiffResult,
): GitDiffViewState {
  if (result.state === 'patch') {
    const patch = result.patch ?? '';
    return current.status === 'patch' && current.patch === patch
      ? current
      : { status: 'patch', patch };
  }
  if (result.state === 'text') {
    const original = result.original ?? '';
    const modified = result.modified ?? '';
    if (
      current.status === 'ready' &&
      current.original === original &&
      current.modified === modified &&
      JSON.stringify(current.modifiedBaseline) === JSON.stringify(result.modifiedBaseline)
    )
      return current;
    return { status: 'ready', original, modified, modifiedBaseline: result.modifiedBaseline };
  }
  if (current.status === 'empty' && current.kind === result.state) return current;
  return { status: 'empty', kind: result.state };
}

/** Keeps an already rendered snapshot visible when a background refresh fails. */
export function mergeGitDiffRefreshError(current: GitDiffViewState): GitDiffViewState {
  return current.status === 'loading' ? { status: 'error' } : current;
}
