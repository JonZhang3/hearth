export interface SourceControlPathFile {
  path: string;
}

export interface SourceControlDirectoryProjection<TFile extends SourceControlPathFile> {
  kind: 'directory';
  depth: number;
  label: string;
  path: string;
  compactPaths: readonly string[];
  descendants: readonly TFile[];
  expanded: boolean;
}

export interface SourceControlFileProjection<TFile extends SourceControlPathFile> {
  kind: 'file';
  depth: number;
  file: TFile;
}

export type SourceControlPathProjection<TFile extends SourceControlPathFile> =
  SourceControlDirectoryProjection<TFile> | SourceControlFileProjection<TFile>;

interface SourceControlDirectoryNode<TFile extends SourceControlPathFile> {
  name: string;
  path: string;
  directories: Map<string, SourceControlDirectoryNode<TFile>>;
  files: TFile[];
  descendants: TFile[];
}

/** Inserts one changed file into a path trie while retaining complete directory descendants. */
function insertFile<TFile extends SourceControlPathFile>(
  root: SourceControlDirectoryNode<TFile>,
  file: TFile,
): void {
  const parts = file.path.split('/');
  let node = root;
  node.descendants.push(file);
  for (let index = 0; index < parts.length - 1; index += 1) {
    const name = parts[index] ?? '';
    const path = parts.slice(0, index + 1).join('/');
    let child = node.directories.get(name);
    if (!child) {
      child = { name, path, directories: new Map(), files: [], descendants: [] };
      node.directories.set(name, child);
    }
    child.descendants.push(file);
    node = child;
  }
  node.files.push(file);
}

/** Collects the visible compact-folder chain until files or a directory branch require a separate row. */
function collectCompactDirectory<TFile extends SourceControlPathFile>(
  start: SourceControlDirectoryNode<TFile>,
): { node: SourceControlDirectoryNode<TFile>; label: string; paths: string[] } {
  const names = [start.name];
  const paths = [start.path];
  let node = start;
  while (node.files.length === 0 && node.directories.size === 1) {
    const child = node.directories.values().next().value;
    if (!child) break;
    node = child;
    names.push(node.name);
    paths.push(node.path);
  }
  return { node, label: names.join('/'), paths };
}

/** Projects one compact directory row and its visible descendants at display-relative depths. */
function projectDirectory<TFile extends SourceControlPathFile>(
  rows: SourceControlPathProjection<TFile>[],
  start: SourceControlDirectoryNode<TFile>,
  depth: number,
  isCollapsed: (path: string) => boolean,
): void {
  const compact = collectCompactDirectory(start);
  const expanded = !compact.paths.some(isCollapsed);
  rows.push({
    kind: 'directory',
    depth,
    label: compact.label,
    path: compact.node.path,
    compactPaths: compact.paths,
    descendants: compact.node.descendants,
    expanded,
  });
  if (!expanded) return;
  for (const child of [...compact.node.directories.values()].toSorted((left, right) =>
    left.name.localeCompare(right.name),
  )) {
    projectDirectory(rows, child, depth + 1, isCollapsed);
  }
  for (const file of compact.node.files.toSorted((left, right) =>
    left.path.localeCompare(right.path),
  )) {
    rows.push({ kind: 'file', depth: depth + 1, file });
  }
}

/** Builds the compact directory projection shared by Source Control tree presentations. */
export function projectSourceControlFileTree<TFile extends SourceControlPathFile>(
  files: readonly TFile[],
  isCollapsed: (path: string) => boolean,
): SourceControlPathProjection<TFile>[] {
  const root: SourceControlDirectoryNode<TFile> = {
    name: '',
    path: '',
    directories: new Map(),
    files: [],
    descendants: [],
  };
  for (const file of files) insertFile(root, file);

  const rows: SourceControlPathProjection<TFile>[] = [];
  for (const directory of [...root.directories.values()].toSorted((left, right) =>
    left.name.localeCompare(right.name),
  )) {
    projectDirectory(rows, directory, 1, isCollapsed);
  }
  for (const file of root.files.toSorted((left, right) => left.path.localeCompare(right.path))) {
    rows.push({ kind: 'file', depth: 1, file });
  }
  return rows;
}
