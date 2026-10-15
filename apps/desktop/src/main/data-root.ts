import { isAbsolute, join } from 'node:path';

/** Resolves the isolated Hearth data root for development or packaged execution. */
export function resolveHearthDataRoot(
  homeDirectory: string,
  isPackaged: boolean,
  testRoot?: string,
): string {
  if (!isPackaged && testRoot && isAbsolute(testRoot)) return join(testRoot, 'runtime');
  return join(homeDirectory, isPackaged ? '.hearth' : '.hearth-dev');
}

/** Resolves the managed worktree root independently from resettable application state. */
export function resolveHearthWorkRoot(
  homeDirectory: string,
  isPackaged: boolean,
  testRoot?: string,
): string {
  if (!isPackaged && testRoot && isAbsolute(testRoot)) return join(testRoot, 'work');
  return join(homeDirectory, isPackaged ? 'hearth' : 'hearth-dev', 'work');
}

/** Returns the default parent directory used by Project creation and clone forms. */
export function resolveDefaultProjectParentDirectory(homeDirectory: string): string {
  return join(homeDirectory, 'hearth');
}
