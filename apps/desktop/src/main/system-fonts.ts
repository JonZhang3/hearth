import { createRequire } from 'node:module';
import { join } from 'node:path';

type FontEnumerator = () => Promise<string[]>;

/** Deduplicates names without exposing font files or style variants to the Renderer. */
export function normalizeSystemFontFamilies(fonts: readonly string[]): string[] {
  const names = new Map<string, string>();
  for (const font of fonts) {
    const name = font.trim();
    if (!name || /[\u0000-\u001f\u007f]/.test(name)) continue;
    const key = name.toLowerCase();
    if (!names.has(key)) names.set(key, name);
  }
  return [...names.values()].sort((a, b) => a.localeCompare(b));
}

/** Shares concurrent requests but allows the next picker refresh to discover newly installed fonts. */
export function createSystemFontCatalog(enumerate: FontEnumerator) {
  let pending: Promise<string[]> | undefined;
  return (): Promise<string[]> => {
    pending ??= enumerate()
      .then(normalizeSystemFontFamilies)
      .finally(() => {
        pending = undefined;
      });
    return pending;
  };
}

/** The complete package is a resource because its helpers must exist outside the Vite bundle/ASAR. */
export function createNativeFontCatalog(packaged: boolean, resourcesPath: string) {
  return createSystemFontCatalog(async () => {
    const requireFontList = createRequire(__filename);
    const fontList = requireFontList(
      packaged ? join(resourcesPath, 'font-list', 'index.js') : 'font-list',
    ) as typeof import('font-list');
    return fontList.getFonts({ disableQuoting: true });
  });
}
