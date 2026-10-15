import type { GitDiffTab, GitDiffSource } from '@hearth/contracts';
export function diffFileKey(source: GitDiffSource): string {
  return `${source.kind === 'status' ? source.area : source.kind}:${source.path}`;
}

/** Keeps collection identity independent of the file most recently selected in Source Control. */
export function diffCollectionKey(tab: GitDiffTab): string {
  return JSON.stringify([
    tab.workspaceId,
    tab.collection ?? 'single',
    tab.collection === 'uncommitted'
      ? null
      : tab.collection === 'commit' && tab.source.kind === 'commit'
        ? tab.source.commit
        : tab.collection === 'turn' && tab.source.kind === 'chat-activity'
          ? [tab.source.threadId, tab.source.turnId]
          : tab.source,
  ]);
}

/** Snapshot cloning is not a navigation request; an explicit repeated click is. */
export function diffFocusRequest(tab: GitDiffTab): string {
  return JSON.stringify([tab.source, tab.focusRequest]);
}
