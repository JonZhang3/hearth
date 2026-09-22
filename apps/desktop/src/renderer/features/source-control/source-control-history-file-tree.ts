import type { GitFileArea, GitFileStatus } from '@hearth/contracts';

import { projectSourceControlFileTree } from './source-control-file-tree';

export interface CommitFileChange {
  path: string;
  previousPath?: string;
  status: GitFileStatus;
  area?: GitFileArea;
}

export type CommitFileDisplayRow =
  | {
      id: string;
      kind: 'directory';
      scope: string;
      depth: number;
      path: string;
      label: string;
      fileCount: number;
      expanded: boolean;
      collapseKeys: readonly string[];
    }
  | {
      id: string;
      kind: 'file';
      scope: string;
      depth: number;
      path: string;
      label: string;
      secondaryLabel: string;
      fileCount: 1;
      expanded: false;
      file: CommitFileChange;
    };

/** Creates a stable key that isolates the same directory path across history scopes. */
export function getHistoryDirectoryExpansionKey(scope: string, path: string): string {
  return `${scope}:${path}`;
}

/** Creates one commit file row with list-specific parent-path context when requested. */
function createFileRow(
  scope: string,
  file: CommitFileChange,
  depth: number,
  showParentPath: boolean,
): Extract<CommitFileDisplayRow, { kind: 'file' }> {
  const pathParts = file.path.split('/');
  const label = pathParts.pop() ?? file.path;
  return {
    id: `history-file:${scope}:${file.area ?? 'commit'}:${file.path}`,
    kind: 'file',
    scope,
    depth,
    path: file.path,
    label,
    secondaryLabel: showParentPath ? pathParts.join('/') : '',
    fileCount: 1,
    expanded: false,
    file,
  };
}

/** Projects one history scope's changed files into the selected list or compact tree presentation. */
export function projectHistoryFileRows(
  files: readonly CommitFileChange[],
  mode: 'tree' | 'list',
  scope: string,
  collapsedPaths: ReadonlySet<string>,
): CommitFileDisplayRow[] {
  if (mode === 'list') {
    return files
      .toSorted((left, right) => left.path.localeCompare(right.path))
      .map((file) => createFileRow(scope, file, 1, true));
  }

  const rows: CommitFileDisplayRow[] = [];
  for (const projected of projectSourceControlFileTree(files, (path) =>
    collapsedPaths.has(getHistoryDirectoryExpansionKey(scope, path)),
  )) {
    if (projected.kind === 'file') {
      rows.push(createFileRow(scope, projected.file, projected.depth, false));
      continue;
    }
    const collapseKeys = projected.compactPaths.map((path) =>
      getHistoryDirectoryExpansionKey(scope, path),
    );
    rows.push({
      id: `history-directory:${scope}:${projected.path}`,
      kind: 'directory',
      scope,
      depth: projected.depth,
      path: projected.path,
      label: projected.label,
      fileCount: projected.descendants.length,
      expanded: projected.expanded,
      collapseKeys,
    });
  }
  return rows;
}
