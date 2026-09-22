export const SOURCE_CONTROL_SECTION_MIN_HEIGHTS = {
  changes: 224,
  commits: 160,
  branches: 160,
  remotes: 144,
} as const;

export const SOURCE_CONTROL_SECTION_KEYBOARD_STEP = 8;

export type SourceControlSectionId = keyof typeof SOURCE_CONTROL_SECTION_MIN_HEIGHTS;
export type ResizableSourceControlSectionId = Exclude<SourceControlSectionId, 'changes'>;

export interface SourceControlSectionPair {
  currentHeight: number;
  previousHeight: number;
}

interface ResizeSourceControlSectionPairInput extends SourceControlSectionPair {
  currentId: ResizableSourceControlSectionId;
  desiredCurrentHeight: number;
  previousId: SourceControlSectionId;
}

/** Keeps one Source Control boundary inside both adjacent sections' minimum heights. */
export function resizeSourceControlSectionPair({
  currentHeight,
  currentId,
  desiredCurrentHeight,
  previousHeight,
  previousId,
}: ResizeSourceControlSectionPairInput): SourceControlSectionPair {
  const pairHeight = currentHeight + previousHeight;
  const currentMinimum = SOURCE_CONTROL_SECTION_MIN_HEIGHTS[currentId];
  const previousMinimum = SOURCE_CONTROL_SECTION_MIN_HEIGHTS[previousId];

  // A clipped container can temporarily report an impossible pair. Preserve it until
  // normal flex layout restores enough room instead of producing a negative height.
  if (pairHeight < currentMinimum + previousMinimum) {
    return { currentHeight, previousHeight };
  }

  const nextCurrentHeight = Math.min(
    pairHeight - previousMinimum,
    Math.max(currentMinimum, desiredCurrentHeight),
  );
  return {
    currentHeight: nextCurrentHeight,
    previousHeight: pairHeight - nextCurrentHeight,
  };
}

/** Converts vertical pointer movement into the lower section's requested height. */
export function resizeSourceControlSectionPairFromPointer(
  pair: SourceControlSectionPair,
  currentId: ResizableSourceControlSectionId,
  previousId: SourceControlSectionId,
  startY: number,
  clientY: number,
): SourceControlSectionPair {
  return resizeSourceControlSectionPair({
    ...pair,
    currentId,
    previousId,
    desiredCurrentHeight: pair.currentHeight + startY - clientY,
  });
}

/** Applies the accessible keyboard contract for a horizontal section separator. */
export function resizeSourceControlSectionPairFromKey(
  pair: SourceControlSectionPair,
  currentId: ResizableSourceControlSectionId,
  previousId: SourceControlSectionId,
  key: string,
): SourceControlSectionPair {
  const pairHeight = pair.currentHeight + pair.previousHeight;
  let desiredCurrentHeight = pair.currentHeight;
  if (key === 'ArrowUp') desiredCurrentHeight += SOURCE_CONTROL_SECTION_KEYBOARD_STEP;
  else if (key === 'ArrowDown') desiredCurrentHeight -= SOURCE_CONTROL_SECTION_KEYBOARD_STEP;
  else if (key === 'Home') desiredCurrentHeight = SOURCE_CONTROL_SECTION_MIN_HEIGHTS[currentId];
  else if (key === 'End')
    desiredCurrentHeight = pairHeight - SOURCE_CONTROL_SECTION_MIN_HEIGHTS[previousId];
  else return pair;

  return resizeSourceControlSectionPair({
    ...pair,
    currentId,
    previousId,
    desiredCurrentHeight,
  });
}

interface ResizePreviousSourceControlSectionInput extends SourceControlSectionPair {
  availableGrowth: number;
  desiredPreviousHeight: number;
  previousId: Exclude<SourceControlSectionId, 'changes'>;
}

/** Resizes the expanded upper section while a collapsed lower section stays fixed. */
export function resizePreviousSourceControlSection({
  availableGrowth,
  currentHeight,
  desiredPreviousHeight,
  previousHeight,
  previousId,
}: ResizePreviousSourceControlSectionInput): SourceControlSectionPair {
  const previousMinimum = SOURCE_CONTROL_SECTION_MIN_HEIGHTS[previousId];
  return {
    currentHeight,
    previousHeight: Math.min(
      previousHeight + Math.max(0, availableGrowth),
      Math.max(previousMinimum, desiredPreviousHeight),
    ),
  };
}

/** Converts boundary movement into upper-section height while the lower header stays collapsed. */
export function resizePreviousSourceControlSectionFromPointer(
  pair: SourceControlSectionPair,
  previousId: Exclude<SourceControlSectionId, 'changes'>,
  availableGrowth: number,
  startY: number,
  clientY: number,
): SourceControlSectionPair {
  return resizePreviousSourceControlSection({
    ...pair,
    previousId,
    availableGrowth,
    desiredPreviousHeight: pair.previousHeight + clientY - startY,
  });
}

/** Applies keyboard movement to a boundary whose lower section is collapsed. */
export function resizePreviousSourceControlSectionFromKey(
  pair: SourceControlSectionPair,
  previousId: Exclude<SourceControlSectionId, 'changes'>,
  availableGrowth: number,
  key: string,
): SourceControlSectionPair {
  let desiredPreviousHeight = pair.previousHeight;
  if (key === 'ArrowUp') desiredPreviousHeight -= SOURCE_CONTROL_SECTION_KEYBOARD_STEP;
  else if (key === 'ArrowDown') desiredPreviousHeight += SOURCE_CONTROL_SECTION_KEYBOARD_STEP;
  else if (key === 'Home') desiredPreviousHeight = SOURCE_CONTROL_SECTION_MIN_HEIGHTS[previousId];
  else if (key === 'End') desiredPreviousHeight += availableGrowth;
  else return pair;

  return resizePreviousSourceControlSection({
    ...pair,
    previousId,
    availableGrowth,
    desiredPreviousHeight,
  });
}
