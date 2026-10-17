import { expect, test } from 'bun:test';
import { spawn } from 'node:child_process';
import { mkdtemp, realpath, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import {
  parseLocalFileUrl,
  parseMacProcessCwd,
  resolveLocalProcessCwd,
} from './terminal-execution-target';

test('parses the cwd field from macOS process inspection output', () => {
  expect(parseMacProcessCwd('p123\nfcwd\nn/workspace/project\n')).toBe('/workspace/project');
  expect(parseMacProcessCwd('p123\n')).toBeUndefined();
});

test('accepts local OSC 7 paths and rejects remote POSIX hosts', () => {
  expect(parseLocalFileUrl('file://localhost/tmp/my%20project', 'darwin')).toBe('/tmp/my project');
  expect(parseLocalFileUrl('file://remote-host/tmp/project', 'linux')).toBeUndefined();
});

test('normalizes Windows drive and known UNC paths', () => {
  expect(parseLocalFileUrl('file:///C:/workspaces/project', 'win32')).toBe('C:/workspaces/project');
  expect(parseLocalFileUrl('file://server/share/project', 'win32', '\\\\server\\share\\old')).toBe(
    '\\\\server\\share\\project',
  );
});

test('reads the owned process CWD on supported POSIX platforms', async () => {
  if (process.platform !== 'darwin' && process.platform !== 'linux') return;
  const directory = await mkdtemp(join(tmpdir(), 'hearth-terminal-cwd-'));
  const child = spawn(process.execPath, ['-e', 'setTimeout(() => {}, 10_000)'], { cwd: directory });
  try {
    expect(await resolveLocalProcessCwd(child.pid!, process.platform)).toBe(
      await realpath(directory),
    );
  } finally {
    child.kill();
    await rm(directory, { recursive: true, force: true });
  }
});
