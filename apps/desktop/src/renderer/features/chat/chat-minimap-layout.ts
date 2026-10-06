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

/** Includes failures hidden inside collapsed process rows. */
export function minimapRowFailed(row: ChatTimelineRow): boolean {
  if (row.type === 'activity') return row.value.kind === 'error';
  if (row.type === 'tool-group') return row.summary.failed;
  if (row.type === 'turn-fold') return row.hidden.some(minimapRowFailed);
  return row.type === 'message' && row.value.status === 'failed';
}

export interface MinimapLayout {
  height: number;
  groups: MinimapGroup[];
  bands: Array<{ position: number; kind: 'reply' | 'tool' | 'error' }>;
  segments: Array<{ start: number; end: number; miniStart: number; miniEnd: number }>;
}

/** Counts Provider items rather than rendered text height; collapsed work retains its density. */
function minimapRowUnits(row: ChatTimelineRow): number {
  if (row.type === 'tool-group') return Math.min(16, Math.max(1, row.values.length));
  if (row.type === 'turn-fold' && !row.expanded)
    return Math.min(
      16,
      Math.max(
        1,
        row.hidden.reduce((sum, item) => sum + minimapRowUnits(item), 0),
      ),
    );
  return 1;
}

/** Uses natural 12px slots and only compresses when the overview exceeds available space. */
export function buildMinimapLayout(
  rows: readonly ChatTimelineRow[],
  measurements: readonly MinimapMeasurement[],
  availableHeight: number,
): MinimapLayout {
  const units = rows.map(minimapRowUnits);
  const naturalHeight = units.reduce((sum, count) => sum + count * 12, 0);
  const height = Math.max(0, Math.min(availableHeight, naturalHeight));
  const scale = height / Math.max(1, naturalHeight);
  const bands = new Map<number, 'reply' | 'tool' | 'error'>();
  const groups: MinimapGroup[] = [];
  const segments: MinimapLayout['segments'] = [];
  let number = 0;
  let slot = 0;
  rows.forEach((row, index) => {
    const count = units[index]!;
    const start = slot * 12 * scale;
    const end = (slot + count) * 12 * scale;
    const position = (slot * 12 + 6) * scale;
    const measurement = measurements[index];
    if (measurement) segments.push({ ...measurement, miniStart: start, miniEnd: end });
    if (row.type === 'message' && row.value.role === 'user') {
      const anchor: MinimapAnchor = { row, index, number: ++number, position };
      const previous = groups.at(-1);
      const hitStart = Math.floor(position / 12) * 12;
      if (previous && previous.hitStart === hitStart) {
        previous.anchors.push(anchor);
        previous.position = (previous.anchors[0]!.position + position) / 2;
      } else groups.push({ id: row.id, position, hitStart, anchors: [anchor] });
    }
    const kind = minimapRowFailed(row) ? 'error' : row.type === 'message' ? 'reply' : 'tool';
    for (let unit = 0; unit < count; unit++) {
      const y = Math.floor((((slot + unit) * 12 + 6) * scale) / 2) * 2;
      const current = bands.get(y);
      if (!current || kind === 'error' || (current === 'tool' && kind === 'reply'))
        bands.set(y, kind);
    }
    slot += count;
  });
  return {
    height,
    segments,
    groups,
    bands: [...bands].map(([position, kind]) => ({ position, kind })),
  };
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
