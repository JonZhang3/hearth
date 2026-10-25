import { strict as assert } from 'node:assert';
import { execFile } from 'node:child_process';
import { createRequire } from 'node:module';
import test from 'node:test';
import { promisify } from 'node:util';
import { mkdtemp, rm, symlink, mkdir, realpath, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const runtimeRequire = createRequire(new URL('../package.json', import.meta.url));
const pty = runtimeRequire('node-pty');
const execFileAsync = promisify(execFile);

test(
  'Runtime shell discovery preserves the launching terminal foreground group and Ctrl+C',
  { skip: process.platform !== 'darwin' },
  async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-probe-pty-'));
    let child;
    try {
      const compiled = join(directory, 'agent-bridge.mjs');
      await execFileAsync('bun', [
        'build',
        fileURLToPath(new URL('./agent-session-bridge.ts', import.meta.url)),
        '--target=node',
        '--outfile',
        compiled,
      ]);
      await writeFile(join(directory, '.zshrc'), 'export CODEX_HOME=/hearth-probe-found\n');
      const script = `
        import assert from 'node:assert/strict';
        import { execFileSync } from 'node:child_process';
        import { probeAgentRuntime } from ${JSON.stringify(pathToFileURL(compiled).href)};
        const foreground = () => execFileSync('/bin/ps', ['-p', String(process.pid), '-o', 'tpgid='], { encoding: 'utf8' }).trim();
        const before = foreground();
        process.on('SIGINT', () => { console.log('PROBE_SIGINT'); process.exit(0); });
        const probe = await probeAgentRuntime();
        assert.equal(probe.environment.CODEX_HOME, '/hearth-probe-found');
        assert.equal(foreground(), before, 'Shell discovery changed the foreground process group');
        console.log('PROBE_READY');
        setTimeout(() => process.exit(2), 3000);
      `;
      child = pty.spawn(process.execPath, ['--input-type=module', '-e', script], {
        name: 'xterm-256color',
        cols: 80,
        rows: 24,
        cwd: directory,
        env: { PATH: '/usr/bin:/bin', HOME: directory, ZDOTDIR: directory, SHELL: '/bin/zsh' },
      });
      let output = '';
      let interrupted = false;
      await new Promise((resolve, reject) => {
        const timeout = setTimeout(
          () => reject(new Error(`Probe PTY timed out: ${output}`)),
          10000,
        );
        child.onData((data) => {
          output += data;
          if (!interrupted && output.includes('PROBE_READY')) {
            interrupted = true;
            child.write('\x03');
          }
        });
        child.onExit(({ exitCode }) => {
          clearTimeout(timeout);
          exitCode === 0 ? resolve() : reject(new Error(`Probe exited ${exitCode}: ${output}`));
        });
      });
      assert.match(output, /PROBE_SIGINT/);
    } finally {
      try {
        child?.kill();
      } catch {}
      await rm(directory, { recursive: true, force: true });
    }
  },
);

test(
  'Provider PTY receives instance bindings without inheriting host secrets',
  { skip: process.platform === 'win32' },
  async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-provider-pty-env-'));
    const previous = process.env.HEARTH_TEST_FOREIGN_ENV;
    process.env.HEARTH_TEST_FOREIGN_ENV = 'foreign';
    let child;
    try {
      // Run the production TypeScript adapter under Node, which owns node-pty in Runtime.
      const compiled = join(directory, 'terminal-target.mjs');
      await execFileAsync('bun', [
        'build',
        fileURLToPath(new URL('./terminal-execution-target.ts', import.meta.url)),
        '--target=node',
        '--outfile',
        compiled,
      ]);
      await symlink(
        fileURLToPath(new URL('../node_modules', import.meta.url)),
        join(directory, 'node_modules'),
        'dir',
      );
      const { LocalExecutionTargetAdapter } = await import(pathToFileURL(compiled).href);
      child = await new LocalExecutionTargetAdapter(directory).spawn(
        { target: { kind: 'local' }, cols: 80, rows: 24 },
        directory,
        {
          replaceEnvironment: true,
          environment: { PATH: '/usr/bin:/bin', INSTANCE_TOKEN: 'bound' },
          agentLaunch: {
            agent: 'claude',
            executable: '/bin/sh',
            args: [
              '-c',
              'printf "ENV_RESULT:%s:%s\\n" "$INSTANCE_TOKEN" "${HEARTH_TEST_FOREIGN_ENV-unset}"',
            ],
          },
        },
      );
      let output = '';
      const dispose = child.onData((data) => {
        output += data;
      });
      try {
        child.releaseAgentLaunch();
        const deadline = Date.now() + 5000;
        while (!output.includes('ENV_RESULT:bound:unset') && Date.now() < deadline)
          await new Promise((resolve) => setTimeout(resolve, 20));
        assert.match(output, /ENV_RESULT:bound:unset/);
        assert.doesNotMatch(output, /ENV_RESULT:bound:foreign/);
      } finally {
        dispose();
      }
    } finally {
      child?.signal('SIGKILL');
      child?.releaseOwnershipHelper(true);
      if (previous === undefined) delete process.env.HEARTH_TEST_FOREIGN_ENV;
      else process.env.HEARTH_TEST_FOREIGN_ENV = previous;
      await rm(directory, { recursive: true, force: true });
    }
  },
);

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

test(
  'a discovered command runs in its resolved subpackage directory in a real PTY',
  { skip: process.platform === 'win32' },
  async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-script-cwd-'));
    let child;
    try {
      await mkdir(join(directory, 'packages/app'), { recursive: true });
      const { resolveScriptWorkingDirectory } = await import('./script-working-directory.ts');
      const cwd = await resolveScriptWorkingDirectory(directory, 'packages/app');
      child = pty.spawn('/bin/sh', ['-c', 'printf "HEARTH_CWD:%s\\n" "$PWD"'], {
        name: 'xterm-256color',
        cols: 80,
        rows: 24,
        cwd,
        env: { PATH: '/usr/bin:/bin' },
      });
      let output = '';
      await new Promise((resolve, reject) => {
        const timeout = setTimeout(() => reject(new Error('PTY cwd probe timed out')), 5000);
        child.onData((data) => {
          output += data;
        });
        child.onExit(({ exitCode }) => {
          clearTimeout(timeout);
          exitCode === 0 ? resolve() : reject(new Error(`PTY exited ${exitCode}`));
        });
      });
      assert.ok(output.includes(`HEARTH_CWD:${await realpath(join(directory, 'packages/app'))}`));
    } finally {
      try {
        child?.kill();
      } catch {}
      await rm(directory, { recursive: true, force: true });
    }
  },
);
