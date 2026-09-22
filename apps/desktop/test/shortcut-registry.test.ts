import { describe, expect, test } from 'bun:test';

import {
  formatShortcut,
  getShortcutBinding,
  matchesKeyboardShortcut,
  matchesPointerShortcut,
} from '../src/renderer/features/shortcuts/shortcut-registry';

const keyboardEvent = {
  key: 's',
  altKey: false,
  ctrlKey: false,
  metaKey: false,
  shiftKey: false,
};

const pointerEvent = {
  button: 0,
  altKey: false,
  ctrlKey: false,
  metaKey: false,
  shiftKey: false,
};

describe('shortcut registry', () => {
  test('stores platform-specific default bindings', () => {
    expect(getShortcutBinding('navigation.quickOpen', 'darwin')).toEqual({
      type: 'keyboard',
      key: 'p',
      modifiers: ['meta'],
    });
    expect(getShortcutBinding('navigation.quickOpen', 'linux')).toEqual({
      type: 'keyboard',
      key: 'p',
      modifiers: ['ctrl'],
    });
    expect(getShortcutBinding('editor.replace', 'darwin')).toEqual({
      type: 'keyboard',
      key: 'f',
      modifiers: ['alt', 'meta'],
    });
    expect(getShortcutBinding('editor.replace', 'win32')).toEqual({
      type: 'keyboard',
      key: 'h',
      modifiers: ['ctrl'],
    });
    expect(getShortcutBinding('editor.replace', 'linux')).toEqual({
      type: 'keyboard',
      key: 'h',
      modifiers: ['ctrl'],
    });
  });

  test('formats macOS shortcuts with conventional symbols', () => {
    expect(formatShortcut('editor.copy', 'darwin')).toBe('⌘C');
    expect(formatShortcut('terminal.copy', 'darwin')).toBe('⌘C');
    expect(formatShortcut('editor.replace', 'darwin')).toBe('⌥⌘F');
    expect(formatShortcut('terminal.openLinkInApp', 'darwin')).toBe('⌘Click');
    expect(formatShortcut('terminal.openLinkInSystem', 'darwin')).toBe('⇧⌘Click');
  });

  test('formats Windows and Linux shortcuts with conventional names', () => {
    expect(formatShortcut('editor.copy', 'win32')).toBe('Ctrl+C');
    expect(formatShortcut('terminal.copy', 'linux')).toBe('Ctrl+Shift+C');
    expect(formatShortcut('editor.replace', 'linux')).toBe('Ctrl+H');
    expect(formatShortcut('terminal.openLinkInApp', 'win32')).toBe('Ctrl+Click');
    expect(formatShortcut('terminal.openLinkInSystem', 'linux')).toBe('Ctrl+Shift+Click');
  });

  test('matches keyboard commands only on their configured platform', () => {
    expect(
      matchesKeyboardShortcut('file.save', { ...keyboardEvent, metaKey: true }, 'darwin'),
    ).toBeTrue();
    expect(
      matchesKeyboardShortcut('file.save', { ...keyboardEvent, ctrlKey: true }, 'darwin'),
    ).toBeFalse();
    expect(
      matchesKeyboardShortcut('file.save', { ...keyboardEvent, ctrlKey: true }, 'win32'),
    ).toBeTrue();
    expect(
      matchesKeyboardShortcut(
        'file.save',
        { ...keyboardEvent, ctrlKey: true, altKey: true },
        'linux',
      ),
    ).toBeFalse();
  });

  test('keeps non-macOS Terminal commands behind shifted control bindings', () => {
    expect(
      matchesKeyboardShortcut(
        'terminal.selectAll',
        { ...keyboardEvent, key: 'a', ctrlKey: true },
        'linux',
      ),
    ).toBeFalse();
    expect(
      matchesKeyboardShortcut(
        'terminal.selectAll',
        {
          ...keyboardEvent,
          key: 'a',
          ctrlKey: true,
          shiftKey: true,
        },
        'linux',
      ),
    ).toBeTrue();
  });

  test('matches pointer commands without accepting alternate modifiers', () => {
    expect(
      matchesPointerShortcut(
        'terminal.openLinkInApp',
        { ...pointerEvent, metaKey: true },
        'darwin',
      ),
    ).toBeTrue();
    expect(
      matchesPointerShortcut(
        'terminal.openLinkInApp',
        { ...pointerEvent, ctrlKey: true },
        'darwin',
      ),
    ).toBeFalse();
    expect(
      matchesPointerShortcut(
        'terminal.openLinkInSystem',
        { ...pointerEvent, metaKey: true, shiftKey: true },
        'darwin',
      ),
    ).toBeTrue();
    expect(
      matchesPointerShortcut(
        'terminal.openLinkInSystem',
        { ...pointerEvent, ctrlKey: true, shiftKey: true },
        'win32',
      ),
    ).toBeTrue();
  });
});
