import type { GitHistoryItem } from '@hearth/contracts';

export const HISTORY_GRAPH_COLORS = [
  'current',
  'upstream',
  'base',
  'comparison',
  'lane-1',
  'lane-2',
  'lane-3',
  'lane-4',
  'lane-5',
] as const;

export type HistoryGraphColor = (typeof HISTORY_GRAPH_COLORS)[number];

export interface HistoryGraphLane {
  id: string;
  color: HistoryGraphColor;
}

export interface HistoryGraphRow {
  item: GitHistoryItem;
  inputLanes: readonly HistoryGraphLane[];
  outputLanes: readonly HistoryGraphLane[];
  nodeLane: number;
  nodeColor: HistoryGraphColor;
  referenceColors: Readonly<Record<string, HistoryGraphColor>>;
  gapBefore: boolean;
}

export interface HistoryGraphAnchors {
  currentHead?: string;
  currentRef?: string;
  upstreamHead?: string;
  upstreamRef?: string;
  baseHead?: string;
  baseRef?: string;
  comparisonHead?: string;
  comparisonRef?: string;
  selectedRefs?: readonly string[];
}

export interface HistoryGraphState {
  lanes: readonly HistoryGraphLane[];
  previousItem?: GitHistoryItem;
  colorIndex?: number;
}

export const EMPTY_HISTORY_GRAPH_STATE: HistoryGraphState = { lanes: [], colorIndex: -1 };
const HISTORY_GRAPH_LANE_COLORS = HISTORY_GRAPH_COLORS.slice(4);

/** Builds semantic colors first and marks other selected refs to inherit their node lane. */
function createReferenceColorMap(
  anchors?: HistoryGraphAnchors,
): Map<string, HistoryGraphColor | undefined> {
  const colors = new Map<string, HistoryGraphColor | undefined>();
  if (anchors?.currentRef) colors.set(anchors.currentRef, 'current');
  if (anchors?.upstreamRef) colors.set(anchors.upstreamRef, 'upstream');
  if (anchors?.baseRef) colors.set(anchors.baseRef, 'base');
  if (anchors?.comparisonRef) colors.set(anchors.comparisonRef, 'comparison');
  for (const ref of anchors?.selectedRefs ?? []) {
    if (!colors.has(ref)) colors.set(ref, undefined);
  }
  return colors;
}

/** Maps semantic commit identities so detached or undecorated refs retain their intended color. */
function createHeadColorMap(anchors?: HistoryGraphAnchors): Map<string, HistoryGraphColor> {
  const colors = new Map<string, HistoryGraphColor>();
  if (anchors?.currentHead) colors.set(anchors.currentHead, 'current');
  if (anchors?.upstreamHead) colors.set(anchors.upstreamHead, 'upstream');
  if (anchors?.baseHead) colors.set(anchors.baseHead, 'base');
  if (anchors?.comparisonHead) colors.set(anchors.comparisonHead, 'comparison');
  return colors;
}

/** Returns the first explicit semantic color attached to one commit. */
function getLabelColor(
  item: GitHistoryItem,
  referenceColors: ReadonlyMap<string, HistoryGraphColor | undefined>,
  headColors: ReadonlyMap<string, HistoryGraphColor>,
): HistoryGraphColor | undefined {
  for (const ref of item.refs) {
    const color = referenceColors.get(ref.fullName);
    if (color) return color;
  }
  return headColors.get(item.id);
}

/** Maps active refs to the exact lane color rendered at their commit. */
function getReferenceColors(
  item: GitHistoryItem,
  colors: ReadonlyMap<string, HistoryGraphColor | undefined>,
  nodeColor: HistoryGraphColor,
): Readonly<Record<string, HistoryGraphColor>> {
  return Object.fromEntries(
    item.refs.flatMap((ref) => {
      if (!colors.has(ref.fullName)) return [];
      return [[ref.fullName, colors.get(ref.fullName) ?? nodeColor]];
    }),
  );
}

/** Projects accumulated commits into stable topology lanes in display order. */
export function projectHistoryGraphPage(
  items: readonly GitHistoryItem[],
  initialState: HistoryGraphState = EMPTY_HISTORY_GRAPH_STATE,
  filtered = false,
  anchors?: HistoryGraphAnchors,
): { rows: HistoryGraphRow[]; state: HistoryGraphState } {
  if (filtered) return projectFilteredHistory(items, initialState, anchors);

  const rows: HistoryGraphRow[] = [];
  const referenceColors = createReferenceColorMap(anchors);
  const headColors = createHeadColorMap(anchors);
  const itemById = new Map(items.map((item) => [item.id, item]));
  let lanes = initialState.lanes.map((lane) => ({ ...lane }));
  let previousItem = initialState.previousItem;
  let colorIndex = initialState.colorIndex ?? -1;

  for (const item of items) {
    const inputLanes = lanes.map((lane) => ({ ...lane }));
    const outputLanes: HistoryGraphLane[] = [];
    let firstParentAdded = false;

    if (item.parentIds.length > 0) {
      for (const lane of inputLanes) {
        if (lane.id === item.id) {
          if (!firstParentAdded) {
            outputLanes.push({
              id: item.parentIds[0] ?? item.id,
              color: getLabelColor(item, referenceColors, headColors) ?? lane.color,
            });
            firstParentAdded = true;
          }
          continue;
        }
        outputLanes.push({ ...lane });
      }
    }

    for (
      let parentIndex = firstParentAdded ? 1 : 0;
      parentIndex < item.parentIds.length;
      parentIndex += 1
    ) {
      let color = parentIndex === 0 ? getLabelColor(item, referenceColors, headColors) : undefined;
      if (parentIndex > 0) {
        const parent = itemById.get(item.parentIds[parentIndex] ?? '');
        if (parent) color = getLabelColor(parent, referenceColors, headColors);
      }
      if (!color) {
        colorIndex = (colorIndex + 1) % HISTORY_GRAPH_LANE_COLORS.length;
        color = HISTORY_GRAPH_LANE_COLORS[colorIndex] ?? 'lane-1';
      }
      outputLanes.push({ id: item.parentIds[parentIndex] ?? item.id, color });
    }

    const inputIndex = inputLanes.findIndex((lane) => lane.id === item.id);
    const nodeLane = inputIndex === -1 ? inputLanes.length : inputIndex;
    const nodeColor =
      outputLanes[nodeLane]?.color ??
      inputLanes[nodeLane]?.color ??
      getLabelColor(item, referenceColors, headColors) ??
      'lane-1';
    rows.push({
      item,
      inputLanes,
      outputLanes,
      nodeLane,
      nodeColor,
      referenceColors: getReferenceColors(item, referenceColors, nodeColor),
      gapBefore: false,
    });
    lanes = outputLanes;
    previousItem = item;
  }

  return { rows, state: { lanes, previousItem, colorIndex } };
}

/** Uses one honest search lane and marks omitted topology instead of joining unrelated matches. */
function projectFilteredHistory(
  items: readonly GitHistoryItem[],
  initialState: HistoryGraphState,
  anchors?: HistoryGraphAnchors,
): { rows: HistoryGraphRow[]; state: HistoryGraphState } {
  const rows: HistoryGraphRow[] = [];
  const colors = createReferenceColorMap(anchors);
  const headColors = createHeadColorMap(anchors);
  let previousItem = initialState.previousItem;
  for (const item of items) {
    const gapBefore = Boolean(previousItem && !previousItem.parentIds.includes(item.id));
    const nodeColor = getLabelColor(item, colors, headColors) ?? 'lane-1';
    rows.push({
      item,
      inputLanes: previousItem ? [{ id: item.id, color: nodeColor }] : [],
      outputLanes: item.parentIds.length
        ? [{ id: item.parentIds[0] ?? item.id, color: nodeColor }]
        : [],
      nodeLane: 0,
      nodeColor,
      referenceColors: getReferenceColors(item, colors, nodeColor),
      gapBefore,
    });
    previousItem = item;
  }
  const lastItem = items.at(-1);
  return {
    rows,
    state: {
      lanes: lastItem?.parentIds.length
        ? [{ id: lastItem.parentIds[0] ?? '', color: rows.at(-1)?.nodeColor ?? 'current' }]
        : [],
      previousItem,
      colorIndex: initialState.colorIndex ?? -1,
    },
  };
}
