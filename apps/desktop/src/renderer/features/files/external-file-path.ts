/** Resolves local Markdown references without granting access or confusing host paths with URLs. */
export function resolveExternalFilePath(sourcePath: string, href: string): string | undefined {
  if (
    !href ||
    href.startsWith('#') ||
    (/^(?!file:)[a-z][a-z\d+.-]*:/i.test(href) && !/^[A-Za-z]:[\\/]/.test(href))
  )
    return undefined;
  try {
    const source = sourcePath.replaceAll('\\', '/');
    const base = `file://${source.startsWith('/') ? '' : '/'}${source.split('/').map(encodeURIComponent).join('/')}`;
    const normalizedHref = href.replaceAll('\\', '/');
    const url = new URL(
      /^[A-Za-z]:\//.test(normalizedHref) ? `file:///${normalizedHref}` : normalizedHref,
      base,
    );
    if (url.protocol !== 'file:' || (url.host && url.host !== 'localhost')) return undefined;
    const path = decodeURIComponent(url.pathname);
    if (path.includes('\0')) return undefined;
    return /^\/[A-Za-z]:\//.test(path) ? path.slice(1) : path;
  } catch {
    return undefined;
  }
}
