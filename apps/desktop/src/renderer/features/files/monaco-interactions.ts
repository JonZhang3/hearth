export const SELECTION_CLICK_DRAG_THRESHOLD = 4;

export interface PointerCoordinates {
  clientX: number;
  clientY: number;
}

/** Returns whether a pointer moved far enough to be treated as a text drag instead of a click. */
export function exceedsSelectionDragThreshold(
  origin: PointerCoordinates,
  current: PointerCoordinates,
  threshold = SELECTION_CLICK_DRAG_THRESHOLD,
): boolean {
  const deltaX = current.clientX - origin.clientX;
  const deltaY = current.clientY - origin.clientY;
  return deltaX * deltaX + deltaY * deltaY > threshold * threshold;
}

/** Reports whether Monaco should use selected text instead of its empty-selection whole-line behavior. */
export function hasSelectedText(selections: readonly { isEmpty(): boolean }[] | null): boolean {
  return selections?.some((selection) => !selection.isEmpty()) ?? false;
}
