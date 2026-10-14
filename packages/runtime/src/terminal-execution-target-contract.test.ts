import { expect, test } from 'bun:test';
import { spawn } from 'node:child_process';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  buildWindowsJobHelperArgs,
  buildWslLaunchArgs,
  ensurePosixAgentRunner,
  recognizeTerminalAgentProcess,
  resolvePackagedNodePtyPath,
  terminalEnvironment,
} from './terminal-execution-target';

test('Provider PTY environment replaces host variables while ordinary shells retain them', () => {
  const previous = process.env.HEARTH_TEST_FOREIGN_ENV;
  process.env.HEARTH_TEST_FOREIGN_ENV = 'foreign';
  try {
    expect(terminalEnvironment({ INSTANCE_TOKEN: 'bound' }, true)).toEqual({
      INSTANCE_TOKEN: 'bound',
      TERM: 'xterm-256color',
      COLORTERM: 'truecolor',
    });
    expect(terminalEnvironment().HEARTH_TEST_FOREIGN_ENV).toBe('foreign');
  } finally {
    if (previous === undefined) delete process.env.HEARTH_TEST_FOREIGN_ENV;
    else process.env.HEARTH_TEST_FOREIGN_ENV = previous;
  }
});

/** Waits for a bounded asynchronous condition without hiding runner failures. */
async function waitForCondition(
  condition: () => boolean,
  detail: () => string,
  timeoutMs = 2_000,
): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (!condition()) {
    if (Date.now() >= deadline)
      throw new Error(`Timed out waiting for the Provider runner: ${detail()}`);
    await new Promise<void>((resolve) => setTimeout(resolve, 10));
  }
}

test('node-pty uses workspace resolution when Electron resources do not contain the packaged copy', () => {
  const result = resolvePackagedNodePtyPath('/Electron.app/Contents/Resources', () => false);
  expect(result).toBeUndefined();
});

test('node-pty uses the copied packaged resource when it exists', () => {
  const result = resolvePackagedNodePtyPath('/Hearth.app/Contents/Resources', () => true);
  expect(result).toBe('/Hearth.app/Contents/Resources/node-pty/lib/index.js');
});

test('WSL wrapper passes distro, lease, cwd, and hook coordinates only as argv data', () => {
  const result = buildWslLaunchArgs(
    'Ubuntu; unsafe',
    'lease-1',
    'C:\\Work Tree\\repo; touch /tmp/no',
    {
      HEARTH_AGENT_SESSION_ENDPOINT_FILE: '/home/user/.cache/hearth/endpoint.env',
      HEARTH_AGENT_SESSION_TOKEN: 'token; unsafe',
    },
  );
  expect(result.leasePath).toBe('/tmp/hearth-terminal-lease-1.lease');
  expect(result.terminal.slice(0, 4)).toEqual(['-d', 'Ubuntu; unsafe', '--', 'sh']);
  expect(result.terminal.slice(-6)).toEqual([
    '/tmp/hearth-terminal-lease-1.lease',
    '/tmp/hearth-terminal-lease-1.pid',
    'C:\\Work Tree\\repo; touch /tmp/no',
    '/home/user/.cache/hearth/endpoint.env',
    'token; unsafe',
    '',
  ]);
  expect(result.heartbeat.slice(0, 4)).toEqual(['-d', 'Ubuntu; unsafe', '--', 'sh']);
  expect(result.terminal[5]).toContain('15');
  expect(result.terminal[5]).toContain('hook_endpoint_file="$HOME/$hook_endpoint_file"');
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
  expect(
    recognizeTerminalAgentProcess(
      '/usr/bin/node',
      '/usr/bin/node /opt/lib/node_modules/@openai/codex/bin/codex.js',
    ),
  ).toBe('codex');
  expect(
    recognizeTerminalAgentProcess('/usr/bin/node', '/tmp/project/codex-notes.js'),
  ).toBeUndefined();
  expect(
    recognizeTerminalAgentProcess(
      '/usr/bin/node',
      '/tmp/project/server.js --help /opt/lib/node_modules/@openai/codex/bin/codex.js',
    ),
  ).toBeUndefined();
});

test('local Provider runner waits for one explicit Terminal-ready signal', async () => {
  if (process.platform === 'win32') return;
  const directory = await mkdtemp(join(tmpdir(), 'hearth-agent-ready-'));
  const statePath = join(directory, 'state');
  const readyPath = join(directory, 'ready');
  const runnerPath = ensurePosixAgentRunner(join(directory, 'runners'));
  const child = spawn(
    '/bin/sh',
    [
      runnerPath,
      statePath,
      readyPath,
      '/bin/sh',
      'unknown',
      directory,
      '0',
      '',
      '/bin/sh',
      '-c',
      'printf HEARTH_AGENT_STARTED',
    ],
    { cwd: directory, stdio: ['pipe', 'pipe', 'pipe'] },
  );
  let output = '';
  child.stdout.on('data', (data) => {
    output += data.toString('utf8');
  });
  try {
    await new Promise<void>((resolve) => setTimeout(resolve, 50));
    expect(output).not.toContain('HEARTH_AGENT_STARTED');

    await writeFile(readyPath, 'ready\n', { mode: 0o600 });
    await waitForCondition(
      () => output.includes('HEARTH_AGENT_STARTED'),
      () => JSON.stringify(output),
    );
  } finally {
    child.kill('SIGKILL');
    await rm(directory, { recursive: true, force: true });
  }
});

test('Provider runner scopes managed MCP config to the Agent and restores the continuation shell', async () => {
  if (process.platform === 'win32') return;
  const directory = await mkdtemp(join(tmpdir(), 'hearth-agent-mcp-env-'));
  const statePath = join(directory, 'state');
  const readyPath = join(directory, 'ready');
  await writeFile(readyPath, 'ready');
  const child = spawn(
    '/bin/sh',
    [
      ensurePosixAgentRunner(directory),
      statePath,
      readyPath,
      '/bin/sh',
      'unknown',
      directory,
      '0',
      '',
      '/bin/sh',
      '-c',
      'printf "AGENT:%s:%s\n" "$OPENCODE_CONFIG_CONTENT" "${HEARTH_TERMINAL_MCP_CONFIG-unset}"',
    ],
    {
      cwd: directory,
      env: {
        ...process.env,
        OPENCODE_CONFIG_CONTENT: 'native-config',
        HEARTH_TERMINAL_MCP_CONFIG: 'proxy-config',
      },
      stdio: ['pipe', 'pipe', 'pipe'],
    },
  );
  let output = '';
  child.stdout.on('data', (data) => {
    output += data.toString();
  });
  try {
    await waitForCondition(
      () => output.includes('starting login shell'),
      () => output,
    );
    child.stdin.write(
      'printf "SHELL:%s:%s\\n" "$OPENCODE_CONFIG_CONTENT" "${HEARTH_TERMINAL_MCP_CONFIG-unset}"\n',
    );
    await waitForCondition(
      () => output.includes('SHELL:native-config:unset'),
      () => output,
    );
    expect(output).toContain('AGENT:proxy-config:unset');
  } finally {
    child.kill('SIGKILL');
    await rm(directory, { recursive: true, force: true });
  }
});
