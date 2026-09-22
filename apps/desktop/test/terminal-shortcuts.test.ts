import { expect, test } from 'bun:test';

import { resolveTerminalShortcutAction } from '../src/renderer/features/terminal/terminal-shortcuts';

const event = {
  altKey: false,
  ctrlKey: false,
  key: 'c',
  metaKey: false,
  shiftKey: false,
};

test('copies selected Terminal text with the configured platform modifier', () => {
  expect(resolveTerminalShortcutAction({ ...event, metaKey: true }, 'darwin')).toBe('copy');
  expect(resolveTerminalShortcutAction({ ...event, ctrlKey: true, shiftKey: true }, 'win32')).toBe(
    'copy',
  );
});

test('preserves shell control keys on Windows and Linux', () => {
  expect(resolveTerminalShortcutAction({ ...event, ctrlKey: true }, 'linux')).toBeUndefined();
  expect(
    resolveTerminalShortcutAction({ ...event, key: 'a', ctrlKey: true }, 'win32'),
  ).toBeUndefined();
  expect(
    resolveTerminalShortcutAction({ ...event, key: 'v', ctrlKey: true }, 'linux'),
  ).toBeUndefined();
});

test('resolves Select All and Paste without accepting extra modifiers', () => {
  expect(
    resolveTerminalShortcutAction({ ...event, key: 'a', ctrlKey: true, shiftKey: true }, 'win32'),
  ).toBe('select-all');
  expect(resolveTerminalShortcutAction({ ...event, key: 'v', metaKey: true }, 'darwin')).toBe(
    'paste',
  );
  expect(
    resolveTerminalShortcutAction({ ...event, key: 'v', ctrlKey: true, shiftKey: true }, 'linux'),
  ).toBe('paste');
});
