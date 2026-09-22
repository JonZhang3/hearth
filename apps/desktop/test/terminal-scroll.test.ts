import { describe, expect, test } from 'bun:test';
import {
  hasTerminalScrollbarOverflow,
  resolveTerminalScrollLine,
} from '../src/renderer/features/terminal/terminal-scroll';

describe('Terminal scroll restoration', () => {
  test('shows a scrollbar only when the active buffer has scrollback', () => {
    expect(hasTerminalScrollbarOverflow(0)).toBe(false);
    expect(hasTerminalScrollbarOverflow(1)).toBe(true);
  });

  test('uses a live marker that followed reflow', () => {
    expect(resolveTerminalScrollLine({ isDisposed: false, line: 320 }, 240, 500)).toBe(320);
  });

  test('falls back when scrollback trimming disposes the marker', () => {
    expect(resolveTerminalScrollLine({ isDisposed: true, line: -1 }, 240, 500)).toBe(240);
  });

  test('clamps fallback positions to the active buffer', () => {
    expect(resolveTerminalScrollLine(undefined, -1, 500)).toBe(0);
    expect(resolveTerminalScrollLine(undefined, 800, 500)).toBe(500);
  });
});
