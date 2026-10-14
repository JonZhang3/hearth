import type { GitFileArea } from '@hearth/contracts';

import {
  calculateVirtualTreeAnchoredScrollTop,
  clampVirtualTreeScrollTop,
} from '../../components/virtual-tree/virtual-tree-model';
import type { SourceControlTreeRow } from './source-control-tree-model';

/** A deferred collapse is safe only when every destination-visible row is already mounted. */
export function isClosingChangeViewportCovered(
  rows: readonly SourceControlTreeRow[],
  offsets: ReadonlyMap<string, number>,
  mountedIds: ReadonlySet<string>,
  rowHeight: number,
  viewport: { scrollTop: number; height: number },
): boolean {
  return rows.every((row, index) => {
    const offset = offsets.get(row.id);
    if (offset === undefined) return true;
    const top = index * rowHeight + offset - viewport.scrollTop;
    return top >= viewport.height || top + rowHeight <= 0 || mountedIds.has(row.id);
  });
}

/** Moves surviving rows toward their collapsed positions while exiting rows remain mounted. */
export function getClosingChangeRowOffsets(
  rows: readonly SourceControlTreeRow[],
  closingAreas: ReadonlySet<GitFileArea>,
  rowHeight: number,
  viewport?: { scrollTop: number; height: number },
): Map<string, number> {
  const offsets = new Map<string, number>();
  let exitingRows = 0;
  for (const row of rows) {
    if (row.kind !== 'area' && closingAreas.has(row.area)) {
      exitingRows += 1;
      continue;
    }
    offsets.set(row.id, exitingRows === 0 ? 0 : -exitingRows * rowHeight);
  }
  if (viewport && exitingRows > 0) {
    const finalRows = rows.filter((row) => offsets.has(row.id));
    const topIndex = Math.floor(viewport.scrollTop / rowHeight);
    const anchor = rows[topIndex];
    const nextAnchorIndex = anchor ? finalRows.findIndex((row) => row.id === anchor.id) : -1;
    // Match VirtualTree's anchor restoration, including clamping when the scroll range shrinks.
    const nextScrollTop =
      nextAnchorIndex >= 0
        ? calculateVirtualTreeAnchoredScrollTop(
            nextAnchorIndex,
            viewport.scrollTop - topIndex * rowHeight,
            finalRows.length,
            rowHeight,
            viewport.height,
          )
        : clampVirtualTreeScrollTop(
            viewport.scrollTop,
            finalRows.length,
            rowHeight,
            viewport.height,
          );
    const scrollOffset = viewport.scrollTop - nextScrollTop;
    for (const [id, offset] of offsets) offsets.set(id, offset + scrollOffset);
  }
  return offsets;
}
