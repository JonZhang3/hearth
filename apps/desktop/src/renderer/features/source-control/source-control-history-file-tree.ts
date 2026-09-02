import type { GitFileStatus } from '@hearth/contracts';

export interface CommitFileChange {
  path: string;
  previousPath?: string;
  status: GitFileStatus;
}

export type CommitFileDisplayRow =
  | {
      id: string;
      kind: 'directory';
      commit: string;
      depth: number;
      path: string;
      label: string;
      fileCount: number;
      expanded: boolean;
    }
  | {
      id: string;
      kind: 'file';
      commit: string;
      depth: number;
      path: string;
      label: string;
      secondaryLabel: string;
      fileCount: 1;
      expanded: false;
      file: CommitFileChange;
    };

interface CommitDirectoryNode {
  name: string;
  path: string;
  directories: Map<string, CommitDirectoryNode>;
  files: CommitFileChange[];
  fileCount: number;
}

/** Creates a stable key that isolates the same directory path across different commits. */
export function getCommitDirectoryExpansionKey(commit: string, path: string): string {
  return `${commit}:${path}`;
}

/** Creates one commit file row with list-specific parent-path context when requested. */
function createFileRow(
  commit: string,
  file: CommitFileChange,
  depth: number,
  showParentPath: boolean,
): Extract<CommitFileDisplayRow, { kind: 'file' }> {
  const pathParts = file.path.split('/');
  const label = pathParts.pop() ?? file.path;
  return {
    id: `commit-file:${commit}:${file.path}`,
    kind: 'file',
    commit,
    depth,
    path: file.path,
    label,
    secondaryLabel: showParentPath ? pathParts.join('/') : '',
    fileCount: 1,
    expanded: false,
    file,
  };
}

/** Inserts a changed file into the commit-local directory tree. */
function insertFile(root: CommitDirectoryNode, file: CommitFileChange): void {
  const parts = file.path.split('/');
  let node = root;
  node.fileCount += 1;
  for (let index = 0; index < parts.length - 1; index += 1) {
    const name = parts[index] ?? '';
    const path = parts.slice(0, index + 1).join('/');
    let child = node.directories.get(name);
    if (!child) {
      child = { name, path, directories: new Map(), files: [], fileCount: 0 };
      node.directories.set(name, child);
    }
    child.fileCount += 1;
    node = child;
  }
  node.files.push(file);
}

/** Projects one directory and its visible descendants using commit-scoped collapse state. */
function projectDirectory(
  rows: CommitFileDisplayRow[],
  commit: string,
  node: CommitDirectoryNode,
  depth: number,
  collapsedPaths: ReadonlySet<string>,
): void {
  const expansionKey = getCommitDirectoryExpansionKey(commit, node.path);
  const expanded = !collapsedPaths.has(expansionKey);
  rows.push({
    id: `commit-directory:${expansionKey}`,
    kind: 'directory',
    commit,
    depth,
    path: node.path,
    label: node.name,
    fileCount: node.fileCount,
    expanded,
  });
  if (!expanded) return;
  for (const child of [...node.directories.values()].toSorted((left, right) => left.name.localeCompare(right.name))) {
    projectDirectory(rows, commit, child, depth + 1, collapsedPaths);
  }
  for (const file of node.files.toSorted((left, right) => left.path.localeCompare(right.path))) {
    rows.push(createFileRow(commit, file, depth + 1, false));
  }
}

/** Projects a commit's changed files into the selected list or directory-tree presentation. */
export function projectCommitFileRows(
  files: readonly CommitFileChange[],
  mode: 'tree' | 'list',
  commit: string,
  collapsedPaths: ReadonlySet<string>,
): CommitFileDisplayRow[] {
  if (mode === 'list') {
    return files
      .toSorted((left, right) => left.path.localeCompare(right.path))
      .map((file) => createFileRow(commit, file, 1, true));
  }

  const root: CommitDirectoryNode = { name: '', path: '', directories: new Map(), files: [], fileCount: 0 };
  for (const file of files) insertFile(root, file);
  const rows: CommitFileDisplayRow[] = [];
  for (const directory of [...root.directories.values()].toSorted((left, right) => left.name.localeCompare(right.name))) {
    projectDirectory(rows, commit, directory, 1, collapsedPaths);
  }
  for (const file of root.files.toSorted((left, right) => left.path.localeCompare(right.path))) {
    rows.push(createFileRow(commit, file, 1, false));
  }
  return rows;
}
