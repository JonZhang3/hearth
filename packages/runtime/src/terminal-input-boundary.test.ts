import { describe, expect, test } from 'bun:test';
import { TerminalInputBoundaryScanner } from './terminal-input-boundary.ts';

describe('TerminalInputBoundaryScanner', () => {
  test('recognizes submit and interrupt input outside bracketed paste', () => {
    const scanner = new TerminalInputBoundaryScanner();
    expect(scanner.scan('codex\r')).toBe(true);
    expect(scanner.scan('\x03')).toBe(true);
    expect(scanner.scan('\x04')).toBe(true);
  });

  test('ignores line breaks inside bracketed paste across chunk boundaries', () => {
    const scanner = new TerminalInputBoundaryScanner();
    expect(scanner.scan('\x1b[20')).toBe(false);
    expect(scanner.scan('0~first\nsecond')).toBe(false);
    expect(scanner.scan('\x1b[201')).toBe(false);
    expect(scanner.scan('~\r')).toBe(true);
  });
});
