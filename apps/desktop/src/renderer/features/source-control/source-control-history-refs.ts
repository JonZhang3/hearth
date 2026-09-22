import type { GitHistoryRef } from '@hearth/contracts';

export interface DisplayHistoryRef {
  ref: GitHistoryRef;
}

const SIMPLE_REMOTE_HEAD_REF = /^refs\/remotes\/[^/]+\/HEAD(?:\s+->\s+.+)?$/;

/** Identifies a remote's symbolic default pointer without hiding a nested branch named HEAD. */
function isRemoteHeadRef(ref: GitHistoryRef, remoteNames: readonly string[]): boolean {
  if (ref.kind !== 'remote') return false;
  if (SIMPLE_REMOTE_HEAD_REF.test(ref.fullName)) return true;
  return remoteNames.some((remoteName) => {
    const value = ref.fullName.slice(`refs/remotes/${remoteName}/`.length);
    return (
      ref.fullName.startsWith(`refs/remotes/${remoteName}/`) &&
      (value === 'HEAD' || value.startsWith('HEAD -> '))
    );
  });
}

/** Resolves a remote branch name using configured remotes instead of guessing at slash boundaries. */
function resolveRemoteBranchName(
  ref: GitHistoryRef,
  remoteNames: readonly string[],
): string | undefined {
  if (ref.kind !== 'remote') return undefined;
  for (const remoteName of remoteNames) {
    const prefix = `refs/remotes/${remoteName}/`;
    if (ref.fullName.startsWith(prefix)) return ref.fullName.slice(prefix.length);
  }
  return undefined;
}

/** Filters, deduplicates, and sorts refs attached to one commit. */
export function getDisplayHistoryRefs(
  refs: readonly GitHistoryRef[],
  remoteNames: readonly string[],
): DisplayHistoryRef[] {
  const candidates = refs
    .filter((ref) => !isRemoteHeadRef(ref, remoteNames))
    .map((ref) => ({ ref, remoteBranchName: resolveRemoteBranchName(ref, remoteNames) }));
  const localBranchNames = new Set(
    candidates.filter(({ ref }) => ref.kind === 'local').map(({ ref }) => ref.name),
  );
  const matchingRemoteCounts = new Map<string, number>();
  for (const { ref, remoteBranchName } of candidates) {
    if (ref.kind !== 'remote' || !remoteBranchName || !localBranchNames.has(remoteBranchName))
      continue;
    matchingRemoteCounts.set(
      remoteBranchName,
      (matchingRemoteCounts.get(remoteBranchName) ?? 0) + 1,
    );
  }

  return candidates
    .filter(
      ({ ref, remoteBranchName }) =>
        ref.kind !== 'remote' ||
        !remoteBranchName ||
        !localBranchNames.has(remoteBranchName) ||
        matchingRemoteCounts.get(remoteBranchName) !== 1,
    )
    .toSorted((left, right) => {
      const rank = (ref: GitHistoryRef): number =>
        ref.isHead ? 0 : ref.kind === 'local' ? 1 : ref.kind === 'remote' ? 2 : 3;
      return (
        rank(left.ref) - rank(right.ref) || left.ref.fullName.localeCompare(right.ref.fullName)
      );
    })
    .map(({ ref }) => ({ ref }));
}

/** Limits ref metadata according to the graph's existing responsive width tier. */
export function getVisibleHistoryRefLimit(laneLimit: number): number {
  if (laneLimit <= 4) return 0;
  if (laneLimit <= 6) return 1;
  return 2;
}
