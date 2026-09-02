import type { IMarker } from "@xterm/xterm";

/** Returns whether the active xterm buffer has content above its visible viewport. */
export function hasTerminalScrollbarOverflow(baseY: number): boolean {
  return baseY > 0;
}

/** Resolves a valid viewport line when xterm disposes a marker during scrollback reflow. */
export function resolveTerminalScrollLine(
  marker: Pick<IMarker, "isDisposed" | "line"> | undefined,
  fallbackLine: number,
  baseY: number,
): number {
  const markerLine = marker && !marker.isDisposed && marker.line >= 0
    ? marker.line
    : undefined;
  return Math.min(Math.max(0, baseY), Math.max(0, markerLine ?? fallbackLine));
}
