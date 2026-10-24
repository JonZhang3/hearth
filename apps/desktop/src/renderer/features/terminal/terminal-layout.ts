export interface TerminalDimensions {
  cols: number;
  rows: number;
}

export const MIN_TERMINAL_FIT_WIDTH_PX = 48;
export const MIN_TERMINAL_FIT_HEIGHT_PX = 24;
export const MIN_TERMINAL_FIT_COLS = 8;
export const MIN_TERMINAL_FIT_ROWS = 4;

export type InitialTerminalMeasurementDecision = 'ready' | 'retry' | 'wait';

/** Accepts only complete positive grid dimensions that are safe to pass to a PTY. */
export function isUsableTerminalDimensions(
  dimensions: TerminalDimensions | undefined,
): dimensions is TerminalDimensions {
  return Boolean(
    dimensions &&
    Number.isInteger(dimensions.cols) &&
    dimensions.cols > 0 &&
    Number.isInteger(dimensions.rows) &&
    dimensions.rows > 0,
  );
}

/** Separates a genuinely visible Terminal surface from hidden or transiently tiny layouts. */
export function isMeasurableTerminalBounds(bounds: Pick<DOMRect, 'height' | 'width'>): boolean {
  return bounds.width >= MIN_TERMINAL_FIT_WIDTH_PX && bounds.height >= MIN_TERMINAL_FIT_HEIGHT_PX;
}

/** Decides whether initial measurement can proceed, needs a bounded metric retry, or should await layout. */
export function decideInitialTerminalMeasurement(
  bounds: Pick<DOMRect, 'height' | 'width'>,
  proposed: TerminalDimensions | undefined,
): InitialTerminalMeasurementDecision {
  if (!isMeasurableTerminalBounds(bounds)) return 'wait';
  if (!isUsableTerminalDimensions(proposed)) return 'retry';
  return proposed.cols >= MIN_TERMINAL_FIT_COLS && proposed.rows >= MIN_TERMINAL_FIT_ROWS
    ? 'ready'
    : 'wait';
}

/** Rejects hidden and transiently tiny layouts before they can resize xterm or the PTY. */
export function isMeasurableTerminalGeometry(
  bounds: Pick<DOMRect, 'height' | 'width'>,
  proposed: TerminalDimensions | undefined,
): proposed is TerminalDimensions {
  return decideInitialTerminalMeasurement(bounds, proposed) === 'ready';
}
