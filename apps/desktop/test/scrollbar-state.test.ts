import fs from 'node:fs';
import { describe, expect, test } from 'bun:test';

import { SCROLLBAR_THUMB_SIZE, SCROLLBAR_TRACK_SIZE } from '../src/renderer/theme/scrollbar-state';

describe('Renderer transient scrollbars', () => {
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
    expect(rendererCss).not.toContain('data-scrollbar-visibility');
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
});
