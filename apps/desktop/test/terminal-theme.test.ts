import { describe, expect, test } from 'bun:test';
import fs from 'node:fs';
import { TerminalPaneConfigSchema } from '@hearth/contracts';
import {
  BUILTIN_TERMINAL_THEME_IDS,
  defaultTerminalThemeId,
  getBuiltinTerminalTheme,
  TERMINAL_FONT_FAMILY,
  terminalPaneExecutionKey,
  terminalRgbaToHex,
  terminalThemeWithBackground,
} from '../src/renderer/features/terminal/terminal-theme';
import { SCROLLBAR_TRACK_SIZE } from '../src/renderer/theme/scrollbar-state';

describe('Terminal appearance', () => {
  test('keeps Chinese fallbacks after monospaced Terminal fonts', () => {
    expect(TERMINAL_FONT_FAMILY.indexOf('"SF Mono"')).toBeLessThan(
      TERMINAL_FONT_FAMILY.indexOf('"PingFang SC"'),
    );
    expect(TERMINAL_FONT_FAMILY.indexOf('"JetBrainsMono Nerd Font"')).toBeLessThan(
      TERMINAL_FONT_FAMILY.indexOf('"PingFang SC"'),
    );
    expect(TERMINAL_FONT_FAMILY).toContain('"Microsoft YaHei UI"');
    expect(TERMINAL_FONT_FAMILY).toContain('"Noto Sans Mono CJK SC"');
  });

  test('uses independent built-in themes with WebGL-compatible colors', () => {
    expect(defaultTerminalThemeId('light')).toBe('hearth-light');
    expect(defaultTerminalThemeId('dark')).toBe('hearth-dark');
    for (const id of BUILTIN_TERMINAL_THEME_IDS) {
      const theme = getBuiltinTerminalTheme(id);
      for (const key of [
        'background',
        'foreground',
        'cursor',
        'cursorAccent',
        'selectionBackground',
        'selectionForeground',
        'selectionInactiveBackground',
        'black',
        'red',
        'green',
        'yellow',
        'blue',
        'magenta',
        'cyan',
        'white',
        'brightBlack',
        'brightRed',
        'brightGreen',
        'brightYellow',
        'brightBlue',
        'brightMagenta',
        'brightCyan',
        'brightWhite',
      ] as const) {
        expect(theme[key]).toMatch(/^#[\da-f]{6}(?:[\da-f]{2})?$/i);
      }
    }
    const light = getBuiltinTerminalTheme('hearth-light');
    expect(light.background).toBe('#ffffff');
    expect(light.foreground).toBe('#2e3434');
    light.foreground = '#123456';
    expect(getBuiltinTerminalTheme('hearth-light').foreground).toBe('#2e3434');
  });

  test('serializes application selection colors to xterm-compatible alpha hex', () => {
    expect(terminalRgbaToHex(234, 88, 12, 102)).toBe('#ea580c66');
    expect(terminalRgbaToHex(173, 63, 22, 143)).toBe('#ad3f168f');
  });

  test('applies the Hex application background to xterm and its cursor contrast color', () => {
    const theme = getBuiltinTerminalTheme('hearth-dark');
    expect(terminalThemeWithBackground(theme, ' #0a0a0a ')).toMatchObject({
      background: '#0a0a0a',
      cursorAccent: '#0a0a0a',
    });
    expect(terminalThemeWithBackground(theme, 'oklch(0.145 0 0)')).toMatchObject({
      background: '#282c34',
      cursorAccent: '#282c34',
    });
  });

  test('defines xterm-compatible Hex background tokens for both color modes', () => {
    const css = fs.readFileSync(
      new URL('../../../packages/ui/src/styles/globals.css', import.meta.url),
      'utf8',
    );
    // xterm only parses Hex; the palette values themselves belong to the theme.
    expect(css).toMatch(/:root\s*\{[\s\S]*?--background:\s*#[0-9a-f]{6};/i);
    expect(css).toMatch(/\.dark\s*\{[\s\S]*?--background:\s*#[0-9a-f]{6};/i);
  });

  test('defines readable selection tokens for both color modes', () => {
    const css = fs.readFileSync(
      new URL('../../../packages/ui/src/styles/globals.css', import.meta.url),
      'utf8',
    );
    expect(css).toMatch(
      /:root\s*\{[\s\S]*?--selection:\s*color-mix\(in srgb, var\(--primary\) 40%, transparent\);/,
    );
    expect(css).toMatch(
      /:root\s*\{[\s\S]*?--selection-inactive:\s*color-mix\(in srgb, var\(--primary\) 24%, transparent\);/,
    );
    expect(css).toMatch(
      /\.dark\s*\{[\s\S]*?--selection:\s*color-mix\(in srgb, var\(--primary\) 56%, transparent\);/,
    );
    expect(css).toMatch(
      /\.dark\s*\{[\s\S]*?--selection-inactive:\s*color-mix\(in srgb, var\(--primary\) 32%, transparent\);/,
    );
  });

  test('uses the shared xterm scrollbar appearance', () => {
    const theme = getBuiltinTerminalTheme('hearth-dark');
    expect(SCROLLBAR_TRACK_SIZE).toBe(12);
    expect(theme.scrollbarSliderBackground).toBeUndefined();
    expect(theme.scrollbarSliderHoverBackground).toBeUndefined();
    expect(theme.scrollbarSliderActiveBackground).toBeUndefined();
    expect(theme.overviewRulerBorder).toBe('transparent');
  });

  test('keeps patched and already-mounted beta scrollbars on the shared track size', () => {
    const css = fs.readFileSync(new URL('../src/renderer/index.css', import.meta.url), 'utf8');
    expect(css).toMatch(/\.terminal-host \.xterm-viewport\s*\{[\s\S]*?overflow:\s*hidden;/);
    expect(css).toContain(':is(.xterm-scrollbar.xterm-vertical, .scrollbar.vertical)');
    expect(css).toContain(':is(.xterm-visible, .visible)');
    expect(css).toMatch(
      /\.xterm-scrollable-element[\s\S]*?width:\s*var\(--scrollbar-track-size\) !important;/,
    );
    expect(css).toContain('border-radius: var(--scrollbar-thumb-radius);');
    expect(css).toContain(':is(:active, .xterm-active, .active)');
  });

  test('execution identity ignores equivalent persistence clones', () => {
    const pane = TerminalPaneConfigSchema.parse({
      id: crypto.randomUUID(),
      target: { kind: 'local' },
      cwd: { kind: 'workspace' },
      createdAt: new Date().toISOString(),
    });
    expect(terminalPaneExecutionKey(pane)).toBe(terminalPaneExecutionKey(structuredClone(pane)));
    expect(terminalPaneExecutionKey(pane)).not.toBe(
      terminalPaneExecutionKey({ ...pane, cwd: { kind: 'fixed', path: '/tmp' } }),
    );
  });
});
