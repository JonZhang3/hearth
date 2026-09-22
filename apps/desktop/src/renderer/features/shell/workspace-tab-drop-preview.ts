export type WorkspaceTabDropZone = 'left' | 'right' | 'up' | 'down' | 'center';

export interface WorkspaceDropPoint {
  x: number;
  y: number;
}

export interface WorkspaceDropRect {
  left: number;
  top: number;
  width: number;
  height: number;
}

export interface WorkspaceTabInsertionItem {
  index: number;
  tabId: string;
  rect: WorkspaceDropRect;
}

export interface WorkspaceTabInsertionTarget {
  anchorTabId: string | null;
  index: number;
  side: 'left' | 'right';
  rect: WorkspaceDropRect;
}

const HORIZONTAL_EDGE_RATIO = 0.2;
const VERTICAL_EDGE_RATIO = 0.2;
const INSERTION_INDICATOR_WIDTH = 2;
const INSERTION_INDICATOR_INSET = 4;

/** Builds a layout-neutral indicator rectangle on one edge of a Tab. */
function workspaceTabInsertionIndicatorRect(
  boundaryX: number,
  sourceRect: WorkspaceDropRect,
): WorkspaceDropRect {
  return {
    left: boundaryX - INSERTION_INDICATOR_WIDTH / 2,
    top: sourceRect.top + INSERTION_INDICATOR_INSET,
    width: INSERTION_INDICATOR_WIDTH,
    height: Math.max(0, sourceRect.height - INSERTION_INDICATOR_INSET * 2),
  };
}

/** Resolves the insertion edge of one explicitly targeted Tab. */
function resolveWorkspaceTabInsertionAtItem(
  item: WorkspaceTabInsertionItem,
  positionX: number,
  targetRect = item.rect,
): WorkspaceTabInsertionTarget {
  const side = positionX < targetRect.left + targetRect.width / 2 ? 'left' : 'right';
  return {
    anchorTabId: item.tabId,
    index: item.index + (side === 'right' ? 1 : 0),
    side,
    rect: workspaceTabInsertionIndicatorRect(
      item.rect.left + (side === 'right' ? item.rect.width : 0),
      item.rect,
    ),
  };
}

/** Returns whether a viewport point is inside the supplied rectangle. */
export function workspaceDropRectContains(
  rect: WorkspaceDropRect,
  point: WorkspaceDropPoint,
): boolean {
  return (
    point.x >= rect.left &&
    point.x <= rect.left + rect.width &&
    point.y >= rect.top &&
    point.y <= rect.top + rect.height
  );
}

/** Resolves one drop zone while reserving the Tab header for reorder interactions. */
export function resolveWorkspaceTabDropZone(
  panelRect: WorkspaceDropRect,
  bodyRect: WorkspaceDropRect,
  point: WorkspaceDropPoint,
): WorkspaceTabDropZone | null {
  if (!workspaceDropRectContains(panelRect, point) || !workspaceDropRectContains(bodyRect, point))
    return null;

  const localX = point.x - panelRect.left;
  const horizontalEdge = panelRect.width * HORIZONTAL_EDGE_RATIO;
  if (localX < horizontalEdge) return 'left';
  if (localX > panelRect.width - horizontalEdge) return 'right';

  if (bodyRect.height <= 0) return 'center';
  const localY = point.y - bodyRect.top;
  const verticalEdge = bodyRect.height * VERTICAL_EDGE_RATIO;
  if (localY < verticalEdge) return 'up';
  if (localY > bodyRect.height - verticalEdge) return 'down';
  return 'center';
}

/** Resolves insertion feedback from the actual collision target and live pointer. */
export function resolveWorkspaceTabInsertionFromTabTarget(
  items: readonly WorkspaceTabInsertionItem[],
  draggedTabId: string,
  targetTabId: string,
  pointerX: number,
  targetRect?: WorkspaceDropRect,
): WorkspaceTabInsertionTarget | null {
  if (draggedTabId === targetTabId) return null;
  const targetPosition = items.findIndex((item) => item.tabId === targetTabId);
  const target = items[targetPosition];
  if (!target) return null;

  const insertion = resolveWorkspaceTabInsertionAtItem(target, pointerX, targetRect);
  const next = insertion.side === 'right' ? items[targetPosition + 1] : undefined;
  return next
    ? {
        ...insertion,
        rect: workspaceTabInsertionIndicatorRect(next.rect.left, next.rect),
      }
    : insertion;
}

/** Returns viewport bounds for a global preview covering the complete target region. */
export function resolveWorkspaceDropPreviewRect(
  panelRect: WorkspaceDropRect,
  zone: WorkspaceTabDropZone,
): WorkspaceDropRect {
  if (zone === 'left' || zone === 'right') {
    const width = panelRect.width / 2;
    return {
      left: panelRect.left + (zone === 'right' ? width : 0),
      top: panelRect.top,
      width,
      height: panelRect.height,
    };
  }
  if (zone === 'up' || zone === 'down') {
    const height = panelRect.height / 2;
    return {
      left: panelRect.left,
      top: panelRect.top + (zone === 'down' ? height : 0),
      width: panelRect.width,
      height,
    };
  }
  return panelRect;
}
