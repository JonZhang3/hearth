import { strict as assert } from 'node:assert';
import { execFile } from 'node:child_process';
import { createRequire } from 'node:module';
import test from 'node:test';
import { promisify } from 'node:util';

const runtimeRequire = createRequire(new URL('../package.json', import.meta.url));
const pty = runtimeRequire('node-pty');
const execFileAsync = promisify(execFile);

test(
  'node-pty streams Local output, resizes, and reports exit',
  { skip: process.platform === 'win32' },
  async () => {
    const child = pty.spawn(process.env.SHELL || '/bin/zsh', ['-l'], {
      name: 'xterm-256color',
      cols: 80,
      rows: 24,
      cwd: process.cwd(),
      env: process.env,
    });
    let output = '';
    const dataDisposable = child.onData((data) => {
      output += data;
    });
    let timeout;
    try {
      child.resize(100, 30);
      child.write("printf 'HEARTH_LOCAL_PTY_OK\\n'; exit\r");
      const result = await Promise.race([
        new Promise((resolve) => child.onExit(resolve)),
        new Promise((_, reject) => {
          timeout = setTimeout(() => reject(new Error('Local PTY test timed out.')), 5_000);
        }),
      ]);
      assert.equal(result.exitCode, 0);
      assert.match(output, /HEARTH_LOCAL_PTY_OK/);
    } finally {
      clearTimeout(timeout);
      dataDisposable.dispose();
      try {
        child.kill();
      } catch {
        /* Process may already be gone. */
      }
    }
  },
);

test(
  'Local PTY distinguishes an idle shell from a foreground command and closes on hangup',
  { skip: process.platform === 'win32' },
  async () => {
    const child = pty.spawn(process.env.SHELL || '/bin/zsh', ['-l'], {
      name: 'xterm-256color',
      cols: 80,
      rows: 24,
      cwd: process.cwd(),
      env: process.env,
    });
    let timeout;
    try {
      assert.equal(await waitForIdleShell(child.pid), child.pid);
      child.write('sleep 10\r');
      const foregroundGroup = await waitForForegroundCommand(child.pid);
      assert.notEqual(foregroundGroup, child.pid);

      const startedAt = performance.now();
      process.kill(-child.pid, 'SIGHUP');
      await Promise.race([
        new Promise((resolve) => child.onExit(resolve)),
        new Promise((_, reject) => {
          timeout = setTimeout(() => reject(new Error('PTY hangup timed out.')), 1_000);
        }),
      ]);
      assert.ok(performance.now() - startedAt < 500);
    } finally {
      clearTimeout(timeout);
      try {
        child.kill();
      } catch {
        /* Process may already be gone. */
      }
    }
  },
);

async function foregroundProcessGroup(pid) {
  const { stdout } = await execFileAsync('/bin/ps', ['-o', 'tpgid=', '-p', String(pid)]);
  return Number(stdout.trim());
}

async function waitForForegroundCommand(pid) {
  for (let attempt = 0; attempt < 20; attempt += 1) {
    const processGroup = await foregroundProcessGroup(pid);
    if (processGroup > 0 && processGroup !== pid) return processGroup;
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
  throw new Error('Foreground command did not start.');
}

async function waitForIdleShell(pid) {
  for (let attempt = 0; attempt < 20; attempt += 1) {
    const processGroup = await foregroundProcessGroup(pid);
    if (processGroup === pid) return processGroup;
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
  throw new Error('Interactive shell did not become ready.');
}
