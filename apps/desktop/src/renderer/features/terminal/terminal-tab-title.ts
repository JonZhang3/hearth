/** Returns the final directory component for POSIX and Windows paths. */
export function terminalDirectoryName(cwd: string): string {
  const trimmed = cwd.replace(/[\\/]+$/u, "");
  if (!trimmed) return cwd;
  return trimmed.split(/[\\/]/u).at(-1) ?? cwd;
}

/** Builds the canonical title for a terminal after Runtime resolves its shell and cwd. */
export function createTerminalTabTitle(shellName: string, cwd: string): string {
  return `${shellName} in ${terminalDirectoryName(cwd)}`;
}
