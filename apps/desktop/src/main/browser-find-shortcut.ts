interface BrowserFindKey {
  type: string;
  key: string;
  shift: boolean;
  alt: boolean;
  meta: boolean;
  control: boolean;
}

/** Resolves the page-find chord before a focused Browser guest consumes it. */
export function isBrowserFindShortcut(key: BrowserFindKey, platform: string): boolean {
  return (
    key.type === 'keyDown' &&
    key.key.toLowerCase() === 'f' &&
    !key.shift &&
    !key.alt &&
    (platform === 'darwin' ? key.meta && !key.control : key.control && !key.meta)
  );
}
