import type { GitDecorationEntry } from '@hearth/contracts';

export type FileExplorerGitDecorationKind =
  | 'added'
  | 'copied'
  | 'deleted'
  | 'modified'
  | 'renamed'
  | 'type-changed'
  | 'unmerged'
  | 'unknown'
  | 'untracked';

export interface FileExplorerGitDecoration {
  className: string;
  kind: FileExplorerGitDecorationKind;
  label: string;
}

const DECORATIONS: Record<FileExplorerGitDecorationKind, FileExplorerGitDecoration> = {
  added: { kind: 'added', label: 'A', className: 'text-git-added' },
  copied: { kind: 'copied', label: 'C', className: 'text-git-renamed' },
  deleted: { kind: 'deleted', label: 'D', className: 'text-git-deleted' },
  modified: { kind: 'modified', label: 'M', className: 'text-git-modified' },
  renamed: { kind: 'renamed', label: 'R', className: 'text-git-renamed' },
  'type-changed': { kind: 'type-changed', label: 'T', className: 'text-git-modified' },
  unmerged: { kind: 'unmerged', label: 'U', className: 'text-git-conflict' },
  unknown: { kind: 'unknown', label: '?', className: 'text-muted-foreground' },
  untracked: { kind: 'untracked', label: 'U', className: 'text-git-added' },
};

const STATUS_PRIORITY: Record<FileExplorerGitDecorationKind, number> = {
  unmerged: 7,
  deleted: 6,
  modified: 5,
  'type-changed': 5,
  added: 4,
  untracked: 4,
  renamed: 3,
  copied: 2,
  unknown: 1,
};

/** Resolves the single display status for one transport entry. */
function decorationForEntry(entry: GitDecorationEntry): FileExplorerGitDecoration {
  return DECORATIONS[entry.area === 'untracked' ? 'untracked' : entry.status];
}

/** Keeps the higher-priority status without sorting or allocating intermediate arrays. */
function dominant(
  current: FileExplorerGitDecoration | undefined,
  candidate: FileExplorerGitDecoration,
): FileExplorerGitDecoration {
  return !current || STATUS_PRIORITY[candidate.kind] > STATUS_PRIORITY[current.kind]
    ? candidate
    : current;
}

/** Returns whether any path segment is hidden by the dotfile preference. */
function isDotfilePath(path: string): boolean {
  let start = 0;
  for (;;) {
    const end = path.indexOf('/', start);
    const segment = path.slice(start, end < 0 ? path.length : end);
    if (segment.startsWith('.')) return true;
    if (end < 0) return false;
    start = end + 1;
  }
}

/** Builds direct-file and visible-directory decorations in one bounded pass. */
export function buildFileExplorerGitDecorations(
  entries: readonly GitDecorationEntry[],
  visibleDirectories: ReadonlySet<string>,
  showDotfiles: boolean,
): ReadonlyMap<string, FileExplorerGitDecoration> {
  const result = new Map<string, FileExplorerGitDecoration>();
  for (const entry of entries) {
    if (!showDotfiles && isDotfilePath(entry.path)) continue;
    const decoration = decorationForEntry(entry);
    result.set(entry.path, dominant(result.get(entry.path), decoration));
    if (decoration.kind === 'deleted') continue;

    let separator = entry.path.lastIndexOf('/');
    while (separator > 0) {
      const directory = entry.path.slice(0, separator);
      if (visibleDirectories.has(directory)) {
        result.set(directory, dominant(result.get(directory), decoration));
      }
      separator = directory.lastIndexOf('/');
    }
  }
  return result;
}
