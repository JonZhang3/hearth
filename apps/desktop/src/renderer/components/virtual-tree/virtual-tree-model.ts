export interface VirtualTreePoolRange {
  end: number;
  start: number;
}

/** Calculates the physical row count required for one viewport and its overscan. */
export function calculateVirtualTreePoolSize(
  rowCount: number,
  viewportHeight: number,
  rowHeight: number,
  overscan: number,
): number {
  const visibleCount = Math.ceil(Math.max(0, viewportHeight) / rowHeight) + 1;
  return Math.min(Math.max(0, rowCount), visibleCount + overscan * 2);
}

/** Calculates one fixed-capacity render band with optional directional bias. */
export function calculateVirtualTreePoolRange(
  rowCount: number,
  scrollTop: number,
  viewportHeight: number,
  rowHeight: number,
  overscan: number,
  lookAhead = 0,
  direction = 0,
  maximumRows = Number.POSITIVE_INFINITY,
): VirtualTreePoolRange {
  const visibleCount = Math.ceil(Math.max(0, viewportHeight) / rowHeight) + 1;
  const capacity = Math.min(rowCount, visibleCount + overscan * 2, Math.max(0, maximumRows));
  const firstVisible = Math.floor(Math.max(0, scrollTop) / rowHeight);
  const directionalOffset = direction === 0 ? 0 : Math.round(lookAhead / rowHeight) * Math.sign(direction);
  const start = Math.min(
    Math.max(0, rowCount - capacity),
    Math.max(0, firstVisible - overscan + directionalOffset),
  );
  return { start, end: start + capacity };
}

/** Clamps a native scroll offset to the current fixed-height content. */
export function clampVirtualTreeScrollTop(
  scrollTop: number,
  rowCount: number,
  rowHeight: number,
  viewportHeight: number,
): number {
  return Math.min(
    Math.max(0, scrollTop),
    Math.max(0, rowCount * rowHeight - Math.max(0, viewportHeight)),
  );
}

/** Keeps an indexed row visible using the browser viewport as the authoritative position. */
export function calculateVirtualTreeScrollTopForIndex(
  index: number,
  rowCount: number,
  rowHeight: number,
  viewportHeight: number,
  currentScrollTop: number,
): number {
  if (index < 0 || index >= rowCount) return currentScrollTop;
  const rowTop = index * rowHeight;
  const rowBottom = rowTop + rowHeight;
  if (rowTop < currentScrollTop) return rowTop;
  if (rowBottom > currentScrollTop + viewportHeight) {
    return clampVirtualTreeScrollTop(rowBottom - viewportHeight, rowCount, rowHeight, viewportHeight);
  }
  return currentScrollTop;
}

/** Restores one logical top-row anchor after rows are inserted, removed, or reordered. */
export function calculateVirtualTreeAnchoredScrollTop(
  nextAnchorIndex: number,
  rowOffset: number,
  rowCount: number,
  rowHeight: number,
  viewportHeight: number,
): number {
  return clampVirtualTreeScrollTop(
    nextAnchorIndex * rowHeight + rowOffset,
    rowCount,
    rowHeight,
    viewportHeight,
  );
}
