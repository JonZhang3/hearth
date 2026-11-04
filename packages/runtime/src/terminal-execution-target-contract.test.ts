import { expect, test } from 'bun:test';
import { spawn } from 'node:child_process';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ensurePosixAgentRunner, resolvePackagedNodePtyPath } from './terminal-execution-target';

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
