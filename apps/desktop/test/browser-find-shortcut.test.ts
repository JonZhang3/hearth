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

test('Browser Tab switching forwards only bounded keys from the initiating guest', async () => {
  const { isBrowserTabSwitcherNavigation: accepts } =
    await import('../src/main/browser-tab-switcher-shortcut');
  const session = { guestId: 7, releaseKey: 'Control' };
  expect(accepts(7, session, { type: 'keyUp', key: 'Control' })).toBe(true);
  expect(accepts(8, session, { type: 'keyUp', key: 'Control' })).toBe(false);
  expect(accepts(7, undefined, { type: 'keyUp', key: 'Control' })).toBe(false);
  expect(accepts(7, session, { type: 'keyUp', key: 'Shift' })).toBe(false);
  expect(accepts(7, session, { type: 'keyDown', key: 'a' })).toBe(false);
  for (const name of ['Tab', 'Enter', 'Escape', 'ArrowDown', 'ArrowUp'])
    expect(accepts(7, session, { type: 'keyDown', key: name })).toBe(true);
});
