import { delimiter, join } from 'node:path';

/** Adds packaged external Runtime modules without changing development resolution. */
export function resolveRuntimeModuleSearchPath(
  isPackaged: boolean,
  resourcesPath: string,
  inheritedNodePath: string | undefined,
): string | undefined {
  if (!isPackaged) return inheritedNodePath;
  return [join(resourcesPath, 'node_modules'), inheritedNodePath].filter(Boolean).join(delimiter);
}
