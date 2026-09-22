import { expect, test } from 'bun:test';
import { Terminal } from '@xterm/headless';
import {
  findTerminalFileLinks,
  isPrimaryTerminalLinkActivation,
  terminalLinkRange,
} from '../src/renderer/features/terminal/terminal-file-links';

test('finds local paths and separates source positions', () => {
  expect(findTerminalFileLinks('at ./src/index.ts:12:4 and /tmp/output.log')).toEqual([
    { text: './src/index.ts:12:4', pathText: './src/index.ts', line: 12, column: 4, startIndex: 3 },
    { text: '/tmp/output.log', pathText: '/tmp/output.log', startIndex: 27 },
  ]);
});

test('does not classify an HTTP URL as a file path', () => {
  expect(findTerminalFileLinks('https://example.com/docs')).toEqual([]);
});

test('finds a bare filename for Runtime existence validation', () => {
  expect(findTerminalFileLinks('failed in package.json')).toEqual([
    { text: 'package.json', pathText: 'package.json', startIndex: 10 },
  ]);
});

test('finds quoted and shell-escaped paths containing spaces', () => {
  expect(findTerminalFileLinks('"./my project/file.ts" ./other\\ file.ts')).toEqual([
    { text: './my project/file.ts', pathText: './my project/file.ts', startIndex: 1 },
    { text: './other\\ file.ts', pathText: './other file.ts', startIndex: 23 },
  ]);
});

test('opens link actions only for the primary mouse button', () => {
  expect(isPrimaryTerminalLinkActivation({ button: 0 })).toBeTrue();
  expect(isPrimaryTerminalLinkActivation({ button: 2 })).toBeFalse();
});

test('maps UTF-16 link offsets through wide and emoji terminal cells', async () => {
  const terminal = new Terminal({ cols: 20, rows: 2, allowProposedApi: true });
  try {
    const text = '😀 前 ./文件.ts';
    await new Promise<void>((resolve) => terminal.write(text, resolve));
    const line = terminal.buffer.active.getLine(0);
    const [link] = findTerminalFileLinks(text);
    expect(line).toBeDefined();
    expect(link).toBeDefined();
    expect(
      terminalLinkRange(
        [line!],
        0,
        link!.startIndex,
        link!.startIndex + link!.text.length - 1,
        terminal.cols,
      ),
    ).toEqual({ start: { x: 6, y: 1 }, end: { x: 14, y: 1 } });
  } finally {
    terminal.dispose();
  }
});

test('maps links across a wide-character wrap without inserting padding cells', async () => {
  const terminal = new Terminal({ cols: 8, rows: 2, allowProposedApi: true });
  try {
    const text = '前 ./文件.ts';
    await new Promise<void>((resolve) => terminal.write(text, resolve));
    const lines = [terminal.buffer.active.getLine(0), terminal.buffer.active.getLine(1)].filter(
      (line) => line !== undefined,
    );
    const [link] = findTerminalFileLinks(text);
    expect(lines[1]?.isWrapped).toBeTrue();
    expect(link).toBeDefined();
    expect(
      terminalLinkRange(
        lines,
        0,
        link!.startIndex,
        link!.startIndex + link!.text.length - 1,
        terminal.cols,
      ),
    ).toEqual({ start: { x: 4, y: 1 }, end: { x: 5, y: 2 } });
  } finally {
    terminal.dispose();
  }
});
