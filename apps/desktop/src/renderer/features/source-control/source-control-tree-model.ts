import type { GitFileArea, GitFileChange } from '@hearth/contracts';

const AREA_ORDER: readonly GitFileArea[] = ['conflict', 'committed', 'staged', 'unstaged', 'untracked'];

export interface SourceControlActionPaths {
  discard: readonly string[];
  stage: readonly string[];
  unstage: readonly string[];
}

export interface SourceControlTreeRow {
  id: string;
  kind: 'area' | 'directory' | 'file';
  area: GitFileArea;
  depth: number;
  label: string;
  secondaryLabel: string;
  path: string;
  fileCount: number;
  expanded: boolean;
  change?: GitFileChange;
  actions: SourceControlActionPaths;
}

interface DirectoryNode {
  name: string;
  path: string;
  directories: Map<string, DirectoryNode>;
  files: GitFileChange[];
  descendants: GitFileChange[];
}

/** Returns the operations permitted for one area and a complete descendant set. */
function createActionPaths(area: GitFileArea, changes: readonly GitFileChange[]): SourceControlActionPaths {
  const paths = changes.map((change) => change.path);
  switch (area) {
    case 'conflict': return { discard: [], stage: paths, unstage: [] };
    case 'staged': return { discard: [], stage: [], unstage: paths };
    case 'unstaged':
    case 'untracked': return { discard: paths, stage: paths, unstage: [] };
    default: return { discard: [], stage: [], unstage: [] };
  }
}

/** Inserts one changed file into a path trie while retaining descendants for bulk actions. */
function insertChange(root: DirectoryNode, change: GitFileChange): void {
  const parts = change.path.split('/');
  let node = root;
  node.descendants.push(change);
  for (let index = 0; index < parts.length - 1; index += 1) {
    const name = parts[index] ?? '';
    const path = parts.slice(0, index + 1).join('/');
    let child = node.directories.get(name);
    if (!child) {
      child = { name, path, directories: new Map(), files: [], descendants: [] };
      node.directories.set(name, child);
    }
    child.descendants.push(change);
    node = child;
  }
  node.files.push(change);
}

/** Projects directory descendants unless the user explicitly collapsed their area-scoped path. */
function projectDirectory(
  rows: SourceControlTreeRow[],
  node: DirectoryNode,
  area: GitFileArea,
  depth: number,
  collapsedPaths: ReadonlySet<string>,
): void {
  const expansionKey = `${area}:${node.path}`;
  const expanded = !collapsedPaths.has(expansionKey);
  rows.push({
    id: `directory:${expansionKey}`,
    kind: 'directory',
    area,
    depth,
    label: node.name,
    secondaryLabel: '',
    path: node.path,
    fileCount: node.descendants.length,
    expanded,
    actions: createActionPaths(area, node.descendants),
  });
  if (!expanded) return;
  for (const child of [...node.directories.values()].sort((left, right) => left.name.localeCompare(right.name))) {
    projectDirectory(rows, child, area, depth + 1, collapsedPaths);
  }
  for (const change of node.files.toSorted((left, right) => left.path.localeCompare(right.path))) {
    rows.push(createFileRow(change, depth + 1, false));
  }
}

/** Creates a file row with an optional parent-directory label for list presentation. */
function createFileRow(change: GitFileChange, depth: number, showParentPath: boolean): SourceControlTreeRow {
  const pathParts = change.path.split('/');
  const label = pathParts.pop() ?? change.path;
  return {
    id: `file:${change.area}:${change.path}`,
    kind: 'file',
    area: change.area,
    depth,
    label,
    secondaryLabel: showParentPath ? pathParts.join('/') : '',
    path: change.path,
    fileCount: 1,
    expanded: false,
    change,
    actions: createActionPaths(change.area, [change]),
  };
}

/** Builds stable area, directory and file rows for both Changes presentation modes. */
export function projectSourceControlRows(
  entries: readonly GitFileChange[],
  mode: 'tree' | 'list',
  collapsedPaths: ReadonlySet<string>,
  collapsedAreas: ReadonlySet<GitFileArea>,
): SourceControlTreeRow[] {
  const entriesByArea = new Map<GitFileArea, GitFileChange[]>();
  for (const entry of entries) {
    const group = entriesByArea.get(entry.area);
    if (group) group.push(entry);
    else entriesByArea.set(entry.area, [entry]);
  }

  const rows: SourceControlTreeRow[] = [];
  for (const area of AREA_ORDER) {
    const areaEntries = entriesByArea.get(area)?.toSorted((left, right) => left.path.localeCompare(right.path));
    if (!areaEntries?.length) continue;
    const expanded = !collapsedAreas.has(area);
    rows.push({
      id: `area:${area}`,
      kind: 'area',
      area,
      depth: 0,
      label: area,
      secondaryLabel: '',
      path: '',
      fileCount: areaEntries.length,
      expanded,
      actions: createActionPaths(area, areaEntries),
    });
    if (!expanded) continue;
    if (mode === 'list') {
      rows.push(...areaEntries.map((change) => createFileRow(change, 1, true)));
      continue;
    }

    const root: DirectoryNode = { name: '', path: '', directories: new Map(), files: [], descendants: [] };
    for (const change of areaEntries) insertChange(root, change);
    for (const directory of [...root.directories.values()].sort((left, right) => left.name.localeCompare(right.name))) {
      projectDirectory(rows, directory, area, 1, collapsedPaths);
    }
    for (const change of root.files.toSorted((left, right) => left.path.localeCompare(right.path))) {
      rows.push(createFileRow(change, 1, false));
    }
  }
  return rows;
}
