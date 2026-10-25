import { describe, expect, test } from 'bun:test';
import { execFile } from 'node:child_process';
import { mkdtempSync, mkdirSync, writeFileSync, rmSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { promisify } from 'node:util';
import { probeAgentRuntime } from '../../../packages/runtime/src/agent-session-bridge';

describe('shared Runtime shell environment', () => {
  test('does not launch a shell on Windows', async () => {
    let calls = 0;
    const probe = await probeAgentRuntime({
      platform: 'win32',
      environment: { PATH: '' },
      runShell: async () => {
        calls++;
        return '';
      },
    });
    expect(calls).toBe(0);
    expect(probe.path).toBeUndefined();
  });
  test('reads PATH and config roots in one noisy login-shell invocation', async () => {
    let calls = 0;
    const probe = await probeAgentRuntime({
      platform: 'darwin',
      environment: { PATH: '', SHELL: '/bin/zsh' },
      runShell: async (shell, args) => {
        calls++;
        expect(shell).toBe('/bin/zsh');
        expect(args.slice(0, 3)).toEqual(['-l', '-i', '-c']);
        return 'welcome\n__HEARTH_AGENT_ENV__/custom/bin\0/custom/codex\0/custom/claude\0\0\0\0\0\0\0';
      },
    });
    expect(calls).toBe(1);
    expect(probe.path).toBe('/custom/bin');
    expect(probe.environment.CODEX_HOME).toBe('/custom/codex');
    expect(probe.environment.CLAUDE_CONFIG_DIR).toBe('/custom/claude');
  });
  const shells = [
    '/bin/sh',
    '/bin/bash',
    '/bin/zsh',
    process.env.HEARTH_TEST_FISH_PATH ?? '/opt/homebrew/bin/fish',
  ];
  for (const shell of shells)
    test.skipIf(!existsSync(shell))(
      `reads exported login environment through ${shell}`,
      async () => {
        const root = mkdtempSync(join(tmpdir(), 'hearth-shell-probe-'));
        const binaryDirectory = join(root, "tools with 'quotes'");
        const executable = join(binaryDirectory, 'codex');
        const configRoot = join(root, "config with 'quotes'");
        mkdirSync(binaryDirectory);
        writeFileSync(executable, '#!/bin/sh\nexit 0\n', { mode: 0o700 });
        let calls = 0;
        try {
          const probe = await probeAgentRuntime({
            platform: 'darwin',
            environment: { PATH: '/inherited', SHELL: shell, HOME: root },
            runShell: async (selected, args, environment) => {
              calls++;
              // Isolate user startup files; the login shell still parses the actual probe command.
              const flags = selected.endsWith('/fish')
                ? ['--no-config']
                : selected.endsWith('/zsh')
                  ? ['-f']
                  : selected.endsWith('/bash')
                    ? ['--noprofile', '--norc']
                    : [];
              return (
                await promisify(execFile)(selected, [...flags, ...args], {
                  env: { ...environment, PATH: binaryDirectory, CODEX_HOME: configRoot },
                  timeout: 5_000,
                })
              ).stdout;
            },
          });
          expect(calls).toBe(1);
          expect(probe.path?.split(':')).toContain(binaryDirectory);
          expect(probe.environment.CODEX_HOME).toBe(configRoot);
          expect(probe.executables.codex).toBe(executable);
        } finally {
          rmSync(root, { recursive: true, force: true });
        }
      },
    );

  test('malformed output and shell failure retain the inherited environment', async () => {
    for (const runShell of [
      async () => 'invalid',
      async () => {
        throw new Error('timeout');
      },
    ]) {
      const probe = await probeAgentRuntime({
        platform: 'darwin',
        environment: { PATH: '/inherited', CODEX_HOME: '/home/codex' },
        runShell,
      });
      expect(probe.path).toBe('/inherited');
      expect(probe.environment.CODEX_HOME).toBe('/home/codex');
    }
  });

  test.skipIf(process.platform === 'win32')(
    'real probe failures, output limits and timeout retain the inherited environment',
    async () => {
      const root = mkdtempSync(join(tmpdir(), 'hearth-shell-failure-'));
      const shell = join(root, 'shell');
      try {
        for (const script of [
          'exit 1',
          '/usr/bin/head -c 70000 /dev/zero',
          '/usr/bin/head -c 70000 /dev/zero >&2',
          "trap '' TERM; /bin/sleep 30",
        ]) {
          // Emit valid data first so rejected probes cannot accidentally pass via malformed output.
          writeFileSync(
            shell,
            `#!/bin/sh\nprintf '__HEARTH_AGENT_ENV__/discovered\\0/config\\0\\0\\0\\0\\0\\0\\0\\0'\n${script}\n`,
            { mode: 0o700 },
          );
          const probe = await probeAgentRuntime({
            environment: { PATH: '/inherited', SHELL: shell, CODEX_HOME: '/inherited-config' },
          });
          expect(probe.path).toBe('/inherited');
          expect(probe.environment.CODEX_HOME).toBe('/inherited-config');
        }
      } finally {
        rmSync(root, { recursive: true, force: true });
      }
    },
    10_000,
  );
});
