import { expect, test } from 'bun:test';
import { ProviderInstanceConfigSchema } from '@hearth/contracts';

import { runCommandResult } from './shared';
import { mkdtemp, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

test.skipIf(process.platform !== 'win32')(
  'installed Windows CLI shims are probed for every Provider without interpreting arguments as commands',
  async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth provider probe '));
    try {
      await writeFile(
        join(root, 'probe.cjs'),
        'console.log(JSON.stringify(process.argv.slice(2)))',
      );
      await writeFile(
        join(root, 'agent.cmd'),
        `@echo off\r\n"${process.execPath}" "%~dp0probe.cjs" %*\r\n`,
      );
      const args = ['--version', 'with spaces', 'a&echo injected', '(parentheses)', '"quoted"'];
      for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const) {
        const result = await runCommandResult(
          'agent',
          args,
          config(kind),
          AbortSignal.timeout(5000),
          root,
          { PATH: root },
        );
        expect(result.exitCode).toBe(0);
        expect(JSON.parse(result.stdout)).toEqual(args);
      }
    } finally {
      await rm(root, { recursive: true, force: true });
    }
  },
);

function config(kind: 'codex' | 'claude' | 'opencode' | 'pi', bindings = {}) {
  return ProviderInstanceConfigSchema.parse({
    instanceId: kind,
    kind,
    displayName: kind,
    enabled: true,
    binaryPath: process.execPath,
    environmentVariables: bindings,
  });
}

async function withEnvironment(values: NodeJS.ProcessEnv, run: () => void | Promise<void>) {
  const previous = Object.fromEntries(Object.keys(values).map((key) => [key, process.env[key]]));
  try {
    for (const [key, value] of Object.entries(values)) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
    await run();
  } finally {
    for (const [key, value] of Object.entries(previous)) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
  }
}

test('actual CLI probes for every Provider only receive bound credentials and configuration', async () => {
  await withEnvironment(
    {
      ANTHROPIC_BASE_URL: 'https://foreign.invalid',
      ANTHROPIC_MODEL: 'foreign-model',
      ANTHROPIC_AUTH_TOKEN: 'fake-startup-token',
      HEARTH_TEST_BOUND: 'fake-instance-token',
    },
    async () => {
      const code =
        'console.log(JSON.stringify({model:process.env.ANTHROPIC_MODEL,url:process.env.ANTHROPIC_BASE_URL,token:process.env.ANTHROPIC_AUTH_TOKEN}))';
      for (const kind of ['codex', 'claude', 'opencode', 'pi'] as const) {
        const probe = await runCommandResult(
          process.execPath,
          ['-e', code],
          config(kind),
          AbortSignal.timeout(5000),
        );
        expect(probe.exitCode).toBe(0);
        expect(JSON.parse(probe.stdout)).toEqual({});
      }
      const probe = await runCommandResult(
        process.execPath,
        ['-e', code],
        config('codex', { ANTHROPIC_AUTH_TOKEN: 'HEARTH_TEST_BOUND' }),
        AbortSignal.timeout(5000),
      );
      expect(JSON.parse(probe.stdout)).toEqual({ token: 'fake-instance-token' });
    },
  );
});
