import { expect, test } from 'bun:test';
import { parseTerminalCwd } from '../src/renderer/features/terminal/terminal-cwd';

test('parses a local OSC 7 working directory', () => {
  expect(parseTerminalCwd('file://localhost/tmp/my%20project', 'darwin')).toBe('/tmp/my project');
});

test('removes the file URL root slash before a Windows drive path', () => {
  expect(parseTerminalCwd('file:///C:/workspaces/My%20Project', 'win32')).toBe(
    'C:/workspaces/My Project',
  );
  expect(parseTerminalCwd('file://workstation/D:/work/project', 'win32')).toBe('D:/work/project');
});

test('accepts a machine hostname in a POSIX OSC 7 URL', () => {
  expect(parseTerminalCwd('file://workstation/tmp/project', 'linux')).toBe('/tmp/project');
});

test('preserves a known Windows UNC host', () => {
  expect(
    parseTerminalCwd('file://server/share/new%20project', 'win32', '\\\\server\\share\\current'),
  ).toBe('\\\\server\\share\\new project');
});
