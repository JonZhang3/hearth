import { describe, expect, test } from 'bun:test';

import {
  createTerminalTabTitle,
  terminalDirectoryName,
} from '../src/renderer/features/terminal/terminal-tab-title';

describe('Terminal tab titles', () => {
  test('uses the resolved shell and POSIX cwd directory name', () => {
    expect(createTerminalTabTitle('zsh', '/workspace/hearth')).toBe('zsh in hearth');
  });

  test('supports Windows paths and trailing separators', () => {
    expect(terminalDirectoryName('C:\\workspaces\\hearth\\')).toBe('hearth');
    expect(createTerminalTabTitle('pwsh.exe', 'C:\\workspaces\\hearth')).toBe('pwsh.exe in hearth');
  });
});
