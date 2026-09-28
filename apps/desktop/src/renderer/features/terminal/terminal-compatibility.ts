/** Returns an explicit XTGETTCAP failure so terminal apps do not wait for an unsupported query. */
export function unsupportedTerminalCapabilityResponse(query: string): string {
  return `\x1bP0+r${query}\x1b\\`;
}

/** WebGL is disabled on macOS because alternate-screen TUIs can leave its canvas stale. */
export function shouldAttachTerminalWebgl(platform: NodeJS.Platform): boolean {
  return platform !== 'darwin';
}
