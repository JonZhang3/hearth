import { expect, test } from 'bun:test';

import {
  shouldAttachTerminalWebgl,
  unsupportedTerminalCapabilityResponse,
} from '../src/renderer/features/terminal/terminal-compatibility';

test('rejects unsupported XTGETTCAP queries with the original capability payload', () => {
  expect(unsupportedTerminalCapabilityResponse('4d73')).toBe('\x1bP0+r4d73\x1b\\');
});

test('uses the DOM renderer on macOS to keep alternate-screen TUIs visible', () => {
  expect(shouldAttachTerminalWebgl('darwin')).toBeFalse();
  expect(shouldAttachTerminalWebgl('linux')).toBeTrue();
  expect(shouldAttachTerminalWebgl('win32')).toBeTrue();
});
