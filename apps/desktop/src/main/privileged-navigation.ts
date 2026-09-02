import type { WebContents } from 'electron';

type OpenExternal = (url: string) => Promise<unknown>;

/** Normalizes browser-safe external URLs and rejects privileged or unsupported protocols. */
export function normalizeExternalUrl(value: string): string | undefined {
  try {
    const url = new URL(value);
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.toString() : undefined;
  } catch {
    return undefined;
  }
}

/** Allows only the development Renderer origin to perform an in-window document navigation. */
function isAllowedDevelopmentNavigation(value: string, rendererUrl: string | undefined): boolean {
  if (!rendererUrl) return false;
  try {
    return new URL(value).origin === new URL(rendererUrl).origin;
  } catch {
    return false;
  }
}

/** Prevents remote documents from inheriting the privileged preload of an application window. */
export function installPrivilegedNavigationPolicy(
  contents: Pick<WebContents, 'on' | 'setWindowOpenHandler'>,
  openExternal: OpenExternal,
  developmentRendererUrl?: string,
): void {
  const openInBrowser = (value: string): void => {
    const externalUrl = normalizeExternalUrl(value);
    if (externalUrl) void openExternal(externalUrl).catch(() => undefined);
  };

  contents.setWindowOpenHandler(({ url }) => {
    openInBrowser(url);
    return { action: 'deny' };
  });

  contents.on('will-navigate', (event, url) => {
    if (isAllowedDevelopmentNavigation(url, developmentRendererUrl)) return;
    openInBrowser(url);
    event.preventDefault();
  });
}
