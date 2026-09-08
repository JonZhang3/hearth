import { expect, test } from 'bun:test';
import {
  buildWindowsJobHelperArgs,
  buildWslLaunchArgs,
  recognizeTerminalAgentProcess,
  resolvePackagedNodePtyPath,
} from './terminal-execution-target';

test('node-pty uses workspace resolution when Electron resources do not contain the packaged copy', () => {
  const result = resolvePackagedNodePtyPath('/Electron.app/Contents/Resources', () => false);
  expect(result).toBeUndefined();
});

test('node-pty uses the copied packaged resource when it exists', () => {
  const result = resolvePackagedNodePtyPath('/Hearth.app/Contents/Resources', () => true);
  expect(result).toBe('/Hearth.app/Contents/Resources/node-pty/lib/index.js');
});

test('WSL wrapper passes distro, lease, and cwd only as argv data', () => {
  const result = buildWslLaunchArgs('Ubuntu; unsafe', 'lease-1', 'C:\\Work Tree\\repo; touch /tmp/no');
  expect(result.leasePath).toBe('/tmp/hearth-terminal-lease-1.lease');
  expect(result.terminal.slice(0, 4)).toEqual(['-d', 'Ubuntu; unsafe', '--', 'sh']);
  expect(result.terminal.at(-1)).toBe('C:\\Work Tree\\repo; touch /tmp/no');
  expect(result.heartbeat.slice(0, 4)).toEqual(['-d', 'Ubuntu; unsafe', '--', 'sh']);
  expect(result.terminal[5]).toContain('15');
  expect(result.heartbeat[5]).toContain('revoke');
});

test('Windows Job Object helper enables kill-on-close and passes PID as argv data', () => {
  const args = buildWindowsJobHelperArgs(4242);
  expect(args.at(-1)).toBe('4242');
  expect(args[4]).toContain('0x00002000');
  expect(args[4]).toContain('AssignProcessToJobObject');
});

test('foreground Agent recognition accepts native binaries and fixed interpreter entrypoints', () => {
  expect(recognizeTerminalAgentProcess('/opt/homebrew/bin/codex')).toBe('codex');
  expect(recognizeTerminalAgentProcess('/usr/bin/node', '/usr/bin/node /opt/lib/node_modules/@openai/codex/bin/codex.js')).toBe('codex');
  expect(recognizeTerminalAgentProcess('/usr/bin/node', '/tmp/project/codex-notes.js')).toBeUndefined();
  expect(recognizeTerminalAgentProcess('/usr/bin/node', '/tmp/project/server.js --help /opt/lib/node_modules/@openai/codex/bin/codex.js')).toBeUndefined();
});
