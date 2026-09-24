import { expect, test } from 'bun:test';
import { isBrowserFindShortcut } from '../src/main/browser-find-shortcut';

const key = { type: 'keyDown', key: 'f', shift: false, alt: false, meta: false, control: false };

test('Browser guest find follows the host platform modifier', () => {
  expect(isBrowserFindShortcut({ ...key, meta: true }, 'darwin')).toBe(true);
  expect(isBrowserFindShortcut({ ...key, control: true }, 'win32')).toBe(true);
  expect(isBrowserFindShortcut({ ...key, control: true }, 'linux')).toBe(true);
  expect(isBrowserFindShortcut({ ...key, meta: true, shift: true }, 'darwin')).toBe(false);
  expect(isBrowserFindShortcut({ ...key, control: true, type: 'keyUp' }, 'win32')).toBe(false);
});
