import { expect, test } from 'bun:test';
import { isComposerMenuKey } from '../src/renderer/features/chat/chat-composer-keyboard';

const input = (key: string, modifiers = {}) => ({
  key,
  shiftKey: false,
  metaKey: false,
  ctrlKey: false,
  altKey: false,
  isComposing: false,
  ...modifiers,
});

test('completion menus retain plain navigation, confirmation, and dismissal keys', () => {
  for (const key of ['ArrowUp', 'ArrowDown', 'Enter', 'Tab', 'Escape'])
    expect(isComposerMenuKey(input(key))).toBe(true);
  for (const key of ['ArrowLeft', 'ArrowRight', 'Backspace', 'Home', 'End', 'a'])
    expect(isComposerMenuKey(input(key))).toBe(false);
});

test('completion menus yield modified arrows to text movement and selection', () => {
  for (const key of ['ArrowUp', 'ArrowDown'])
    for (const modifiers of [
      { shiftKey: true },
      { metaKey: true },
      { metaKey: true, shiftKey: true },
      { altKey: true },
      { altKey: true, shiftKey: true },
      { ctrlKey: true },
      { ctrlKey: true, shiftKey: true },
    ])
      expect(isComposerMenuKey(input(key, modifiers))).toBe(false);
});

test('modified Enter and Tab never confirm a completion', () => {
  for (const key of ['Enter', 'Tab'])
    for (const modifier of ['shiftKey', 'metaKey', 'ctrlKey', 'altKey'])
      expect(isComposerMenuKey(input(key, { [modifier]: true }))).toBe(false);
});

test('IME candidate navigation and confirmation remain outside the completion menu', () => {
  for (const key of ['ArrowUp', 'ArrowDown', 'Enter', 'Tab', 'Escape'])
    expect(isComposerMenuKey(input(key, { isComposing: true }))).toBe(false);
});
