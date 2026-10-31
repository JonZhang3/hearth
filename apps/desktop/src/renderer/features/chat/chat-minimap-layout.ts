import type { ChatTimelineRow } from './chat-timeline';

export interface MinimapMeasurement {
  start: number;
  end: number;
}

export interface MinimapAnchor {
  row: Extract<ChatTimelineRow, { type: 'message' }>;
  index: number;
  number: number;
  position: number;
}

export interface MinimapGroup {
  id: string;
  position: number;
  hitStart: number;
  anchors: MinimapAnchor[];
}

export interface MinimapLayout {
  height: number;
  groups: MinimapGroup[];
  segments: Array<{ start: number; end: number; miniStart: number; miniEnd: number }>;
}

/** Gives each question an equal slot, independent of reply length or tool activity. */
export function buildMinimapLayout(
  rows: readonly ChatTimelineRow[],
  measurements: readonly MinimapMeasurement[],
  availableHeight: number,
): MinimapLayout {
  const anchors: MinimapAnchor[] = [];
  rows.forEach((row, index) => {
    if (row.type === 'message' && row.value.role === 'user')
      anchors.push({ row, index, number: anchors.length + 1, position: 0 });
  });
  const height = availableHeight > 0 ? anchors.length * 10 : 0;
  if (!height || !anchors.length) return { height: 0, groups: [], segments: [] };

  const slotHeight = height / anchors.length;
  const segments: MinimapLayout['segments'] = [];
  anchors.forEach((anchor, index) => {
    anchor.position = (index + 0.5) * slotHeight;
    const start = index === 0 ? 0 : anchor.index;
    const end = anchors[index + 1]?.index ?? rows.length;
    // Keep a monotonic mapping through each turn so track dragging remains reversible.
    for (let rowIndex = start; rowIndex < end; rowIndex++) {
      const measurement = measurements[rowIndex];
      if (measurement)
        segments.push({
          ...measurement,
          miniStart: (index + (rowIndex - start) / (end - start)) * slotHeight,
          miniEnd: (index + (rowIndex - start + 1) / (end - start)) * slotHeight,
        });
    }
  });

  const groups = anchors.map((anchor) => ({
    id: anchor.row.id,
    position: anchor.position,
    hitStart: anchor.position - slotHeight / 2,
    anchors: [anchor],
  }));
  return { height, segments, groups };
}

/** Projects real scroll offsets into compact structural slots without expanding long replies. */
export function minimapContentPosition(
  layout: MinimapLayout,
  offset: number,
  scrollHeight: number,
): number {
  const { segments, height } = layout;
  if (!segments.length)
    return Math.max(0, Math.min(height, (offset / Math.max(1, scrollHeight)) * height));
  if (offset <= segments[0]!.start) return 0;
  let low = 0;
  let high = segments.length - 1;
  while (low < high) {
    const middle = Math.floor((low + high) / 2);
    if (segments[middle]!.end < offset) low = middle + 1;
    else high = middle;
  }
  const segment = segments[low]!;
  if (offset > segment.end) return height;
  const fraction = Math.max(
    0,
    Math.min(1, (offset - segment.start) / Math.max(1, segment.end - segment.start)),
  );
  return segment.miniStart + fraction * (segment.miniEnd - segment.miniStart);
}

/** Inverts the structural thumb position while preserving the pointer's fractional grab point. */
export function minimapPointerScrollTop(
  layout: MinimapLayout,
  pointer: number,
  scrollHeight: number,
  clientHeight: number,
  grabRatio: number,
): number {
  let low = 0;
  let high = Math.max(0, scrollHeight - clientHeight);
  const point = (offset: number) => {
    const thumb = minimapThumbGeometry(layout.height, scrollHeight, clientHeight, offset, layout);
    return thumb.top + thumb.height * grabRatio;
  };
  if (pointer <= point(low)) return low;
  if (pointer >= point(high)) return high;
  for (let iteration = 0; iteration < 24; iteration++) {
    const middle = (low + high) / 2;
    if (point(middle) < pointer) low = middle;
    else high = middle;
  }
  return (low + high) / 2;
}

/** Tracks the visible structural range, with a smaller minimum for short overviews. */
export function minimapThumbGeometry(
  trackHeight: number,
  scrollHeight: number,
  clientHeight: number,
  scrollTop: number,
  layout?: MinimapLayout,
) {
  if (layout) {
    const start = minimapContentPosition(layout, scrollTop, scrollHeight);
    const end = minimapContentPosition(layout, scrollTop + clientHeight, scrollHeight);
    const height = Math.min(trackHeight, Math.max(Math.min(24, trackHeight / 3), end - start));
    return {
      height,
      top: Math.max(0, Math.min(trackHeight - height, start)),
      ratio: Math.max(0, Math.min(1, scrollTop / Math.max(1, scrollHeight - clientHeight))),
    };
  }
  const height = Math.min(
    trackHeight,
    Math.max(24, (trackHeight * clientHeight) / Math.max(1, scrollHeight)),
  );
  const ratio = Math.max(0, Math.min(1, scrollTop / Math.max(1, scrollHeight - clientHeight)));
  return { height, top: ratio * (trackHeight - height), ratio };
}
