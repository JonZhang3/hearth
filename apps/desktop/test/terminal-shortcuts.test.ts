import { expect, test } from 'bun:test';
import { canCopyTerminalApplication } from '../src/renderer/features/terminal/terminal-clipboard';

import {
  isTerminalPasteShortcut,
  resolveTerminalShortcutAction,
} from '../src/renderer/features/terminal/terminal-shortcuts';

const event = {
  altKey: false,
  ctrlKey: false,
  key: 'c',
  metaKey: false,
  shiftKey: false,
};

test('forwards copy only to running supported TUIs with mouse-owned selections', () => {
  const cases = [
    ['claude', true, 'drag', true],
    ['codex', true, 'drag', true],
    ['claude', false, 'drag', false],
    ['codex', false, 'drag', false],
    ['claude', true, 'none', false],
    ['codex', true, 'none', false],
    ['opencode', true, 'drag', false],
    [undefined, true, 'drag', false],
  ] as const;
  for (const [agentKind, writable, mouseTrackingMode, supported] of cases) {
    const applicationCopy = canCopyTerminalApplication(agentKind, writable, mouseTrackingMode);
    expect(
      resolveTerminalShortcutAction({ ...event, metaKey: true }, 'darwin', 0, {
        hasSelection: false,
        applicationCopy,
      }),
    ).toEqual(supported ? { kind: 'input', data: '\x1b[99;6u' } : undefined);
    expect(
      resolveTerminalShortcutAction({ ...event, metaKey: true }, 'darwin', 0, {
        hasSelection: true,
        applicationCopy,
      }),
    ).toEqual({ kind: 'copy' });
    expect(
      resolveTerminalShortcutAction({ ...event, ctrlKey: true }, 'linux', 0, {
        hasSelection: false,
        applicationCopy,
      }),
    ).toBeUndefined();
  }
});

test('copies selected Terminal text with the configured platform modifier', () => {
  expect(resolveTerminalShortcutAction({ ...event, metaKey: true }, 'darwin')).toEqual({
    kind: 'copy',
  });
  expect(
    resolveTerminalShortcutAction({ ...event, ctrlKey: true, shiftKey: true }, 'win32'),
  ).toEqual({ kind: 'copy' });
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

test('resolves Select All while keeping paste outside TUI key encoding', () => {
  expect(
    resolveTerminalShortcutAction({ ...event, key: 'a', ctrlKey: true, shiftKey: true }, 'win32'),
  ).toEqual({ kind: 'select-all' });
  expect(
    resolveTerminalShortcutAction({ ...event, key: 'v', metaKey: true }, 'darwin'),
  ).toBeUndefined();
  expect(
    resolveTerminalShortcutAction({ ...event, key: 'v', ctrlKey: true, shiftKey: true }, 'linux'),
  ).toBeUndefined();
  expect(isTerminalPasteShortcut({ ...event, key: 'v', metaKey: true }, 'darwin')).toBe(true);
  expect(isTerminalPasteShortcut({ ...event, key: 'V', metaKey: true }, 'darwin')).toBe(true);
  expect(
    isTerminalPasteShortcut({ ...event, key: 'v', ctrlKey: true, shiftKey: true }, 'linux'),
  ).toBe(true);
  expect(
    isTerminalPasteShortcut({ ...event, key: 'v', ctrlKey: true, shiftKey: true }, 'win32'),
  ).toBe(true);
  expect(isTerminalPasteShortcut({ ...event, key: 'v', ctrlKey: true }, 'linux')).toBe(false);
});

test('routes find to the active Terminal', () => {
  expect(resolveTerminalShortcutAction({ ...event, key: 'f', metaKey: true }, 'darwin')).toEqual({
    kind: 'find',
  });
  expect(resolveTerminalShortcutAction({ ...event, key: 'f', ctrlKey: true }, 'linux')).toEqual({
    kind: 'find',
  });
});

test('encodes modified Enter without changing plain Enter', () => {
  const shiftEnter = { ...event, key: 'Enter', shiftKey: true };
  expect(resolveTerminalShortcutAction(shiftEnter, 'darwin', 0)).toEqual({
    kind: 'input',
    data: '\x1b\r',
  });
  expect(resolveTerminalShortcutAction(shiftEnter, 'win32', 1)).toEqual({
    kind: 'input',
    data: '\x1b[13;2u',
  });
  expect(
    resolveTerminalShortcutAction({ ...shiftEnter, shiftKey: false }, 'linux', 1),
  ).toBeUndefined();
  expect(
    resolveTerminalShortcutAction({ ...shiftEnter, shiftKey: false, ctrlKey: true }, 'linux', 1),
  ).toEqual({ kind: 'input', data: '\x1b[13;5u' });
});

test('preserves Kitty Enter press, repeat, and release events', () => {
  const shiftEnter = { ...event, key: 'Enter', shiftKey: true };
  expect(resolveTerminalShortcutAction({ ...shiftEnter, type: 'keydown' }, 'darwin', 3)).toEqual({
    kind: 'input',
    data: '\x1b[13;2u',
  });
  expect(
    resolveTerminalShortcutAction({ ...shiftEnter, type: 'keydown', repeat: true }, 'darwin', 3),
  ).toEqual({ kind: 'input', data: '\x1b[13;2:2u' });
  expect(resolveTerminalShortcutAction({ ...shiftEnter, type: 'keyup' }, 'darwin', 3)).toEqual({
    kind: 'input',
    data: '\x1b[13;2:3u',
  });
  expect(
    resolveTerminalShortcutAction(
      { ...shiftEnter, shiftKey: false, ctrlKey: true, type: 'keyup' },
      'linux',
      3,
    ),
  ).toEqual({ kind: 'input', data: '\x1b[13;5:3u' });
  expect(
    resolveTerminalShortcutAction({ ...shiftEnter, type: 'keyup' }, 'darwin', 1),
  ).toBeUndefined();
  expect(
    resolveTerminalShortcutAction({ ...shiftEnter, type: 'keyup' }, 'darwin', 0),
  ).toBeUndefined();
});

test('routes copy according to selection ownership without sending a cancel character', () => {
  const command = { ...event, metaKey: true };
  expect(
    resolveTerminalShortcutAction(command, 'darwin', 0, {
      hasSelection: false,
      applicationCopy: true,
    }),
  ).toEqual({ kind: 'input', data: '\x1b[99;6u' });
  expect(
    resolveTerminalShortcutAction(command, 'darwin', 0, {
      hasSelection: false,
      applicationCopy: false,
    }),
  ).toBeUndefined();
  expect(
    resolveTerminalShortcutAction(command, 'darwin', 3, {
      hasSelection: true,
      applicationCopy: true,
    }),
  ).toEqual({ kind: 'copy' });
});
