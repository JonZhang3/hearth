import type { GitFileArea, GitFileChange } from '@hearth/contracts';

import { projectSourceControlFileTree } from './source-control-file-tree';

// Keep working changes before staged changes in both list and tree views.
const AREA_ORDER: readonly GitFileArea[] = [
  'conflict',
  'committed',
  'unstaged',
  'untracked',
  'staged',
];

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
  treeView: boolean;
  collapseKeys: readonly string[];
  change?: GitFileChange;
  actions: SourceControlActionPaths;
}

/** Returns the operations permitted for one area and a complete descendant set. */
function createActionPaths(
  area: GitFileArea,
  changes: readonly GitFileChange[],
): SourceControlActionPaths {
  const paths = changes.map((change) => change.path);
  switch (area) {
    case 'conflict':
      return { discard: [], stage: paths, unstage: [] };
    case 'staged':
      return { discard: [], stage: [], unstage: paths };
    case 'unstaged':
    case 'untracked':
      return { discard: paths, stage: paths, unstage: [] };
    default:
      return { discard: [], stage: [], unstage: [] };
  }
}

/** Creates a file row with an optional parent-directory label for list presentation. */
function createFileRow(
  change: GitFileChange,
  depth: number,
  showParentPath: boolean,
): SourceControlTreeRow {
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
    treeView: !showParentPath,
    collapseKeys: [],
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
    const areaEntries = entriesByArea
      .get(area)
      ?.toSorted((left, right) => left.path.localeCompare(right.path));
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
      treeView: mode === 'tree',
      collapseKeys: [],
      actions: createActionPaths(area, areaEntries),
    });
    if (!expanded) continue;
    if (mode === 'list') {
      rows.push(...areaEntries.map((change) => createFileRow(change, 1, true)));
      continue;
    }

    for (const projected of projectSourceControlFileTree(areaEntries, (path) =>
      collapsedPaths.has(`${area}:${path}`),
    )) {
      if (projected.kind === 'file') {
        rows.push(createFileRow(projected.file, projected.depth, false));
        continue;
      }
      const collapseKeys = projected.compactPaths.map((path) => `${area}:${path}`);
      rows.push({
        id: `directory:${area}:${projected.path}`,
        kind: 'directory',
        area,
        depth: projected.depth,
        label: projected.label,
        secondaryLabel: '',
        path: projected.path,
        fileCount: projected.descendants.length,
        expanded: projected.expanded,
        treeView: true,
        collapseKeys,
        actions: createActionPaths(area, projected.descendants),
      });
    }
  }
  return rows;
}

/** Preserves visible changes when Git moves files between areas or compacts directory chains. */
export function reconcileSourceControlDisclosure(
  previousRows: readonly SourceControlTreeRow[],
  entries: readonly GitFileChange[],
  collapsedPaths: ReadonlySet<string>,
  collapsedAreas: ReadonlySet<GitFileArea>,
): { paths: Set<string>; areas: Set<GitFileArea> } | undefined {
  const paths = new Set(collapsedPaths);
  const areas = new Set(collapsedAreas);
  const nextFiles = new Set(entries.map((entry) => `file:${entry.area}:${entry.path}`));
  const movedVisiblePaths = new Set(
    previousRows
      .filter((row) => row.kind === 'file' && row.area !== 'committed' && !nextFiles.has(row.id))
      .map((row) => row.path),
  );
  for (const entry of entries) {
    if (entry.area === 'committed' || !movedVisiblePaths.has(entry.path)) continue;
    areas.delete(entry.area);
    const parts = entry.path.split('/');
    for (let depth = 1; depth < parts.length; depth++)
      paths.delete(`${entry.area}:${parts.slice(0, depth).join('/')}`);
  }

  const expandedDirectoryKeys = new Set(
    previousRows.flatMap((row) =>
      row.kind === 'directory' && row.expanded ? row.collapseKeys : [],
    ),
  );
  for (const row of projectSourceControlRows(entries, 'tree', new Set(), areas)) {
    if (row.kind !== 'directory') continue;
    // A previously expanded parent must not inherit a collapsed child's state after compaction.
    if (row.collapseKeys.slice(0, -1).some((key) => expandedDirectoryKeys.has(key)))
      for (const key of row.collapseKeys) paths.delete(key);
  }
  return paths.size !== collapsedPaths.size || areas.size !== collapsedAreas.size
    ? { paths, areas }
    : undefined;
}
