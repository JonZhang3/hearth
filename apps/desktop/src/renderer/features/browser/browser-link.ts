/** Browser tabs accept credential-free website URLs; fragments and queries retain their meaning. */
export function browserWebsiteUrl(value: string | undefined): string | undefined {
  if (!value) return undefined;
  try {
    const url = new URL(value);
    if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password)
      return undefined;
    return value;
  } catch {
    return undefined;
  }
}

/** Match the desktop platform's primary modifier without treating macOS Control-click as Cmd-click. */
export function opensInSystemBrowser(
  event: { metaKey: boolean; ctrlKey: boolean },
  platform: string,
): boolean {
  return platform === 'darwin' ? event.metaKey : event.ctrlKey;
}
