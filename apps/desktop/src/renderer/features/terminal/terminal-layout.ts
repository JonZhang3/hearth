export interface TerminalDimensions {
  cols: number;
  rows: number;
}

export interface TerminalGeometryStability {
  dimensions?: TerminalDimensions;
  changedAt?: number;
  consecutiveSamples: number;
}

export const INITIAL_TERMINAL_GEOMETRY_SETTLE_MS = 200;
export const MAX_INITIAL_TERMINAL_MEASURE_RETRY_FRAMES = 8;
export const MAX_RUNTIME_GEOMETRY_STABILITY_FRAMES = 8;
export const MIN_TERMINAL_FIT_WIDTH_PX = 48;
export const MIN_TERMINAL_FIT_HEIGHT_PX = 24;
export const MIN_TERMINAL_FIT_COLS = 8;
export const MIN_TERMINAL_FIT_ROWS = 4;

export type RuntimeTerminalFitDecision = "abort" | "complete" | "fit" | "wait";
export type InitialTerminalMeasurementDecision = "ready" | "retry" | "wait";

/** Returns a fresh empty state so invalid measurements cannot reuse prior geometry. */
export function createTerminalGeometryStability(): TerminalGeometryStability {
  return { consecutiveSamples: 0 };
}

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
export function isMeasurableTerminalBounds(
  bounds: Pick<DOMRect, "height" | "width">,
): boolean {
  return (
    bounds.width >= MIN_TERMINAL_FIT_WIDTH_PX &&
    bounds.height >= MIN_TERMINAL_FIT_HEIGHT_PX
  );
}

/** Decides whether initial measurement can proceed, needs a bounded metric retry, or should await layout. */
export function decideInitialTerminalMeasurement(
  bounds: Pick<DOMRect, "height" | "width">,
  proposed: TerminalDimensions | undefined,
): InitialTerminalMeasurementDecision {
  if (!isMeasurableTerminalBounds(bounds)) return "wait";
  if (!isUsableTerminalDimensions(proposed)) return "retry";
  return proposed.cols >= MIN_TERMINAL_FIT_COLS && proposed.rows >= MIN_TERMINAL_FIT_ROWS
    ? "ready"
    : "wait";
}

/** Rejects hidden and transiently tiny layouts before they can resize xterm or the PTY. */
export function isMeasurableTerminalGeometry(
  bounds: Pick<DOMRect, "height" | "width">,
  proposed: TerminalDimensions | undefined,
): proposed is TerminalDimensions {
  return decideInitialTerminalMeasurement(bounds, proposed) === "ready";
}

/** Decides whether a bounded animation-frame sampler should fit, wait, or stop. */
export function decideRuntimeTerminalFit(
  current: TerminalDimensions,
  previous: TerminalDimensions | undefined,
  proposed: TerminalDimensions | undefined,
  sampledFrames: number,
  maxFrames = MAX_RUNTIME_GEOMETRY_STABILITY_FRAMES,
): RuntimeTerminalFitDecision {
  if (!isUsableTerminalDimensions(proposed)) {
    return "abort";
  }
  if (current.cols === proposed.cols && current.rows === proposed.rows) {
    return "complete";
  }
  const stable = Boolean(
    isUsableTerminalDimensions(previous) &&
      previous.cols === proposed.cols &&
      previous.rows === proposed.rows,
  );
  return stable || sampledFrames >= maxFrames ? "fit" : "wait";
}

/** Records one geometry sample and restarts stability when the grid changes. */
export function sampleTerminalGeometry(
  current: TerminalGeometryStability,
  dimensions: TerminalDimensions | undefined,
  sampledAt: number,
): TerminalGeometryStability {
  if (!isUsableTerminalDimensions(dimensions)) {
    return createTerminalGeometryStability();
  }
  if (
    current.dimensions?.cols === dimensions.cols &&
    current.dimensions.rows === dimensions.rows
  ) {
    return {
      ...current,
      consecutiveSamples: current.consecutiveSamples + 1,
    };
  }
  return {
    dimensions: { ...dimensions },
    changedAt: sampledAt,
    consecutiveSamples: 1,
  };
}

/** Returns stable dimensions only after two matching samples and the quiet period. */
export function settledTerminalDimensions(
  stability: TerminalGeometryStability,
  sampledAt: number,
  settleMs = INITIAL_TERMINAL_GEOMETRY_SETTLE_MS,
): TerminalDimensions | undefined {
  if (
    !stability.dimensions ||
    stability.changedAt === undefined ||
    stability.consecutiveSamples < 2 ||
    sampledAt - stability.changedAt < settleMs
  ) {
    return undefined;
  }
  return stability.dimensions;
}
