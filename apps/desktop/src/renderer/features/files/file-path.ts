/** Joins a Workspace root with a normalized file path without exposing Node.js path APIs to Renderer. */
export function absoluteFilePath(workspacePath: string, relativePath: string): string {
  const separator = workspacePath.includes('\\') ? '\\' : '/';
  const root = workspacePath.replace(/[\\/]+$/, '');
  const child = relativePath.replace(/^[\\/]+/, '').replaceAll(/[\\/]/g, separator);
  return child ? `${root}${separator}${child}` : root;
}

/** Abbreviates only the supplied home directory and its descendants for display. */
export function homeRelativePath(path: string, homeDirectory: string | undefined): string {
  if (!homeDirectory) return path;
  const home = homeDirectory.replace(/[\\/]+$/, '');
  if (!home) return path;
  const windows = /^[a-z]:[\\/]/i.test(home);
  const normalize = (value: string) =>
    windows ? value.replaceAll('\\', '/').toLowerCase() : value;
  const candidate = normalize(path);
  const prefix = normalize(home);
  if (candidate === prefix) return '~';
  return candidate.startsWith(`${prefix}/`) ? `~${path.slice(home.length)}` : path;
}
