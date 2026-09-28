import { describe, expect, test } from 'bun:test';
import { TerminalOsc133Scanner } from './terminal-osc133.ts';

describe('Terminal OSC 133 scanner', () => {
  test('recognizes command boundaries split across chunks and both terminators', () => {
    const events: string[] = [];
    const scanner = new TerminalOsc133Scanner(
      () => events.push('started'),
      () => events.push('finished'),
    );
    scanner.scan('text\x1b]13');
    scanner.scan('3;C\x07more\x1b]133;D;0\x1b\\');
    expect(events).toEqual(['started', 'finished']);
  });

  test('ignores unrelated OSC sequences', () => {
    const events: string[] = [];
    const scanner = new TerminalOsc133Scanner(
      () => events.push('started'),
      () => events.push('finished'),
    );
    scanner.scan('\x1b]0;Codex\x07\x1b]133;A\x07');
    expect(events).toEqual([]);
  });

  test('reports prompt markers separately from command completion', () => {
    const events: string[] = [];
    const scanner = new TerminalOsc133Scanner(
      () => events.push('started'),
      () => events.push('finished'),
      () => events.push('prompt'),
    );

    scanner.scan('\x1b]133;D\x1b\\\x1b]133;A\x1b\\');

    expect(events).toEqual(['finished', 'prompt']);
  });
});
