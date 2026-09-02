import {
  decideRuntimeTerminalFit,
  isUsableTerminalDimensions,
  type TerminalDimensions,
} from "./terminal-layout";

export interface StableTerminalFitSchedulerOptions {
  cancelFrame: (handle: number) => void;
  canMeasure: (dimensions: TerminalDimensions | undefined) => boolean;
  fit: () => boolean;
  getCurrent: () => TerminalDimensions;
  measure: () => TerminalDimensions | undefined;
  requestFrame: (callback: () => void) => number;
}

/** Coalesces layout notifications into one bounded stable-grid fit operation. */
export function createStableTerminalFitScheduler(
  options: StableTerminalFitSchedulerOptions,
) {
  // Keep browser callbacks detached from the options object. Calling native Web APIs
  // as object methods changes their receiver and can throw `Illegal invocation`.
  const { cancelFrame, requestFrame } = options;
  let pendingFrame: number | undefined;
  let disposed = false;

  const request = () => {
    if (disposed) return;
    if (pendingFrame !== undefined) return;

    let previous = options.measure();
    if (!options.canMeasure(previous)) return;
    let sampledFrames = 0;

    const schedule = () => {
      pendingFrame = requestFrame(() => {
        if (disposed) return;
        const proposed = options.measure();
        sampledFrames += 1;
        if (!options.canMeasure(proposed)) {
          pendingFrame = undefined;
          return;
        }
        const decision = decideRuntimeTerminalFit(
          options.getCurrent(),
          previous,
          proposed,
          sampledFrames,
        );
        if (decision === "fit") {
          pendingFrame = undefined;
          options.fit();
          return;
        }
        if (decision === "abort" || decision === "complete") {
          pendingFrame = undefined;
          return;
        }
        if (isUsableTerminalDimensions(proposed)) previous = proposed;
        schedule();
      });
    };

    schedule();
  };

  return {
    /** Cancels pending work without running fit or settled callbacks. */
    cancel: () => {
      disposed = true;
      if (pendingFrame !== undefined) cancelFrame(pendingFrame);
      pendingFrame = undefined;
    },
    request,
    /** Applies a known discrete layout immediately. */
    runSynchronously: () => {
      if (disposed) return;
      if (pendingFrame !== undefined) cancelFrame(pendingFrame);
      pendingFrame = undefined;
      options.fit();
    },
  };
}
