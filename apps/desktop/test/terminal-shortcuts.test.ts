import { expect, test } from 'bun:test';

import { resolveTerminalShortcutAction } from '../src/renderer/features/terminal/terminal-shortcuts';

const event = {
  altKey: false,
  ctrlKey: false,
  key: 'c',
  metaKey: false,
  shiftKey: false,
};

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
