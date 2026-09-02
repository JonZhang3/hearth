/** Joins a Workspace root with a normalized file path without exposing Node.js path APIs to Renderer. */
export function absoluteFilePath(workspacePath: string, relativePath: string): string {
  const separator = workspacePath.includes('\\') ? '\\' : '/';
  const root = workspacePath.replace(/[\\/]+$/, '');
  const child = relativePath.replace(/^[\\/]+/, '').replaceAll(/[\\/]/g, separator);
  return child ? `${root}${separator}${child}` : root;
}
