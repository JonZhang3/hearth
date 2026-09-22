import fs from 'node:fs';
import { describe, expect, test } from 'bun:test';

import {
  SCROLLBAR_PREFERENCE_STORAGE_KEY,
  SCROLLBAR_THUMB_SIZE,
  SCROLLBAR_TRACK_SIZE,
  applyScrollbarVisibility,
  readStoredScrollbarPreference,
  resolveScrollbarVisibility,
  writeStoredScrollbarPreference,
} from '../src/renderer/theme/scrollbar-state';

function memoryStorage(initial: Record<string, string> = {}) {
  const values = new Map(Object.entries(initial));
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => {
      values.set(key, value);
    },
    values,
  };
}

describe('Renderer scrollbar preferences', () => {
  test('shares one scrollbar geometry across custom surfaces', () => {
    expect(SCROLLBAR_TRACK_SIZE).toBe(12);
    expect(SCROLLBAR_THUMB_SIZE).toBe(6);
  });

  test('styles unmarked native surfaces without custom global scrollbars or wheel interception', () => {
    const rendererCss = fs.readFileSync(
      new URL('../src/renderer/index.css', import.meta.url),
      'utf8',
    );
    const themeCss = fs.readFileSync(
      new URL('../../../packages/ui/src/styles/globals.css', import.meta.url),
      'utf8',
    );
    const markdownSource = fs.readFileSync(
      new URL('../src/renderer/features/files/markdown-preview.tsx', import.meta.url),
      'utf8',
    );
    const virtualTreeSource = fs.readFileSync(
      new URL('../src/renderer/components/virtual-tree/virtual-tree.tsx', import.meta.url),
      'utf8',
    );

    expect(themeCss).toContain('--scrollbar-track-size: 12px;');
    expect(themeCss).toContain('--scrollbar-thumb-size: 6px;');
    expect(themeCss).toContain('--scrollbar-thumb-min-size: 28px;');
    expect(themeCss).toContain('--scrollbar-thumb-radius: 3px;');
    expect(rendererCss).toContain(':where(*) {');
    expect(rendererCss).toContain('html[data-scrollbar-visibility="transient"] :where(*)');
    expect(rendererCss).toContain(':where([data-scrollbar-active])');
    expect(rendererCss).toContain(
      ':where(.no-scrollbar, .no-scrollbar *, .scrollbar-hide, .scrollbar-hide *)',
    );
    expect(rendererCss).toContain('scrollbar-color: transparent var(--scrollbar-track);');
    expect(rendererCss).toContain('border-radius: var(--scrollbar-thumb-radius);');
    expect(rendererCss).toContain(':is(:active, .xterm-active, .active)');
    expect(rendererCss).not.toContain('.virtual-tree-scrollbar');
    expect(rendererCss).not.toContain('::-webkit-scrollbar');
    expect(rendererCss).not.toContain('scrollbar-gutter');
    expect(markdownSource).toContain('className="app-scrollbar markdown-preview');
    expect(virtualTreeSource).toContain(
      'className="app-scrollbar relative h-full w-full overflow-auto [overflow-anchor:none]"',
    );
    expect(virtualTreeSource).toContain(
      "addEventListener('scroll', handleScroll, { passive: true })",
    );
    expect(virtualTreeSource).not.toContain("addEventListener('wheel'");
    expect(virtualTreeSource).not.toContain('preventDefault()');
  });

  test('accepts only supported stored preferences and otherwise follows the system', () => {
    expect(readStoredScrollbarPreference(memoryStorage())).toBe('system');
    expect(
      readStoredScrollbarPreference(
        memoryStorage({ [SCROLLBAR_PREFERENCE_STORAGE_KEY]: 'always' }),
      ),
    ).toBe('always');
    expect(
      readStoredScrollbarPreference(
        memoryStorage({ [SCROLLBAR_PREFERENCE_STORAGE_KEY]: 'when-scrolling' }),
      ),
    ).toBe('when-scrolling');
    expect(
      readStoredScrollbarPreference(
        memoryStorage({ [SCROLLBAR_PREFERENCE_STORAGE_KEY]: 'invalid' }),
      ),
    ).toBe('system');
  });

  test('resolves explicit choices independently from the latest system value', () => {
    expect(resolveScrollbarVisibility('system', 'always')).toBe('always');
    expect(resolveScrollbarVisibility('system', 'transient')).toBe('transient');
    expect(resolveScrollbarVisibility('always', 'transient')).toBe('always');
    expect(resolveScrollbarVisibility('when-scrolling', 'always')).toBe('transient');
  });

  test('applies and persists the selected policy without requiring browser storage', () => {
    const root = { dataset: {} } as unknown as HTMLElement;
    const storage = memoryStorage();
    applyScrollbarVisibility('always', root);
    writeStoredScrollbarPreference('when-scrolling', storage);
    expect(root.dataset.scrollbarVisibility).toBe('always');
    expect(storage.values.get(SCROLLBAR_PREFERENCE_STORAGE_KEY)).toBe('when-scrolling');
  });
});
