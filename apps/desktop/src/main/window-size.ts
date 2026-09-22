import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';

export interface WindowSize {
  width: number;
  height: number;
}

export interface WindowState extends WindowSize {
  maximized: boolean;
}

export interface WindowSizeConstraints {
  defaultSize: WindowSize;
  minSize: WindowSize;
  maxSize: WindowSize;
}

/** Reads the last normal window size and maximized state within the current display limits. */
export function readWindowState(filePath: string, constraints: WindowSizeConstraints): WindowState {
  try {
    const value: unknown = JSON.parse(readFileSync(filePath, 'utf8'));
    if (!isWindowState(value)) return createDefaultWindowState(constraints);
    return {
      ...constrainWindowSize(value, constraints),
      maximized: value.maximized ?? false,
    };
  } catch {
    return createDefaultWindowState(constraints);
  }
}

/** Persists normal bounds and maximized state without interrupting app shutdown on write failure. */
export function writeWindowState(filePath: string, state: WindowState): boolean {
  try {
    mkdirSync(path.dirname(filePath), { recursive: true });
    writeFileSync(filePath, JSON.stringify(state), 'utf8');
    return true;
  } catch {
    return false;
  }
}

/** Creates a non-maximized fallback state constrained to the current display. */
function createDefaultWindowState(constraints: WindowSizeConstraints): WindowState {
  return {
    ...constrainWindowSize(constraints.defaultSize, constraints),
    maximized: false,
  };
}

/** Keeps persisted dimensions valid when display topology or application minimums change. */
export function constrainWindowSize(
  size: WindowSize,
  constraints: WindowSizeConstraints,
): WindowSize {
  const maxWidth = Math.max(constraints.minSize.width, constraints.maxSize.width);
  const maxHeight = Math.max(constraints.minSize.height, constraints.maxSize.height);
  return {
    width: Math.min(Math.max(Math.round(size.width), constraints.minSize.width), maxWidth),
    height: Math.min(Math.max(Math.round(size.height), constraints.minSize.height), maxHeight),
  };
}

/** Accepts current state files and legacy files that contain only normal dimensions. */
function isWindowState(value: unknown): value is WindowSize & { maximized?: boolean } {
  if (!value || typeof value !== 'object') return false;
  const candidate = value as Partial<WindowState>;
  return (
    Number.isFinite(candidate.width) &&
    Number.isFinite(candidate.height) &&
    candidate.width! > 0 &&
    candidate.height! > 0 &&
    (candidate.maximized === undefined || typeof candidate.maximized === 'boolean')
  );
}
