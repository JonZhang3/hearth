import { expect, test } from 'bun:test';
import { TerminalKeyboardMode } from './terminal-keyboard-mode';

test('tracks keyboard negotiation across output chunks and snapshot restoration', () => {
  const mode = new TerminalKeyboardMode();
  mode.scan('\x1b[>');
  mode.scan('1u');
  expect(mode.active).toBe(true);
  mode.scan('\x1b[>3u\x1b[<u');
  expect(mode.currentFlags).toBe(1);
  const restored = new TerminalKeyboardMode();
  restored.restore(mode.currentFlags);
  expect(restored.active).toBe(true);
  mode.scan('\x1b[<u');
  expect(mode.active).toBe(false);
});

test('ignores control-looking text inside OSC and keeps screen-local flags', () => {
  const mode = new TerminalKeyboardMode();
  mode.scan('\x1b]0;title \x1b[>1u\x07');
  expect(mode.active).toBe(false);
  mode.scan('\x1b[>1u\x1b[?1049h');
  expect(mode.active).toBe(false);
  mode.scan('\x1b[=3u\x1b[?1049l');
  expect(mode.currentFlags).toBe(1);
  mode.scan('\x1bc');
  expect(mode.active).toBe(false);
});

test('applies Kitty set, OR, and clear modes across split output', () => {
  const mode = new TerminalKeyboardMode();
  mode.scan('\x1b[=1;');
  mode.scan('2u');
  expect(mode.currentFlags).toBe(1);
  mode.scan('\x1b[=2;2u');
  expect(mode.currentFlags).toBe(3);
  mode.scan('\x1b[=1;3u');
  expect(mode.currentFlags).toBe(2);
  mode.scan('\x1b[=8;1u');
  expect(mode.currentFlags).toBe(8);
  mode.scan('\x1b[=4;0u');
  expect(mode.currentFlags).toBe(4);
  mode.scan('\x1b[=1;4u');
  expect(mode.currentFlags).toBe(4);
});

test('pops the requested count and clears an exhausted Kitty stack', () => {
  const mode = new TerminalKeyboardMode();
  mode.scan('\x1b[>1u\x1b[>2u\x1b[>3u');
  mode.scan('\x1b[<2u');
  expect(mode.currentFlags).toBe(1);
  mode.scan('\x1b[<u');
  expect(mode.currentFlags).toBe(0);
});
