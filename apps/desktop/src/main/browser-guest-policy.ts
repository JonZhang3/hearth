const BROWSER_PARTITION =
  /^(?:persist:)?hearth-browser-(?:default(?:-ssh-[A-Za-z0-9_-]+)?|workspace-[A-Za-z0-9_-]+|private-[A-Za-z0-9_-]+)$/;

/** Allows only product-owned guest partitions with bounded identifier characters. */
export function isAllowedBrowserPartition(partition: string): boolean {
  return BROWSER_PARTITION.test(partition);
}

/** Allows ordinary web navigation while retaining an explicit empty start page. */
export function isAllowedBrowserGuestUrl(value: string): boolean {
  if (value === 'about:blank') return true;
  try {
    const protocol = new URL(value).protocol;
    return protocol === 'https:' || protocol === 'http:';
  } catch {
    return false;
  }
}
