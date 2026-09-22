/** Reads an OSC 7 file URL and applies POSIX, drive-letter, and known UNC path rules. */
export function parseTerminalCwd(
  value: string,
  platform: string,
  currentCwd = '',
): string | undefined {
  try {
    const url = new URL(value);
    if (url.protocol !== 'file:') return undefined;
    const pathname = decodeURIComponent(url.pathname);
    if (platform !== 'win32') return pathname;

    const drivePath = pathname.replace(/^\/([A-Za-z]:[\/])/, '$1');
    if (drivePath !== pathname) return drivePath;

    const uncHost = /^\\\\([^\\]+)\\/u.exec(currentCwd)?.[1];
    if (uncHost && url.hostname.toLowerCase() === uncHost.toLowerCase()) {
      return `\\\\${url.hostname}${pathname.replaceAll('/', '\\')}`;
    }
    return pathname;
  } catch {
    return undefined;
  }
}
