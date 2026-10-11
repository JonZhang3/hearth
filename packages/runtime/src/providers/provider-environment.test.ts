import { expect, test } from 'bun:test';
import { ProviderInstanceConfigSchema, ProviderInstanceIdSchema } from '@hearth/contracts';
import { providerBaseEnvironment } from '../provider-base-environment';
import { providerEnvironment, runCommandResult } from './shared';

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

test('public environment preserves system settings without forwarding arbitrary configuration', () => {
  const source = {
    PATH: '/tools',
    HOME: '/home/test',
    SystemRoot: 'C:\\Windows',
    LC_MESSAGES: 'en_US.UTF-8',
    https_proxy: 'http://proxy',
    NODE_EXTRA_CA_CERTS: '/cert.pem',
    ANTHROPIC_MODEL: 'foreign-model',
    SECRET: 'foreign-secret',
    NODE_OPTIONS: '--inspect',
    LC_SECRET: 'secret',
  };
  const result = providerBaseEnvironment(source);
  expect(result).toEqual({
    PATH: '/tools',
    HOME: '/home/test',
    SystemRoot: 'C:\\Windows',
    LC_MESSAGES: 'en_US.UTF-8',
    https_proxy: 'http://proxy',
    NODE_EXTRA_CA_CERTS: '/cert.pem',
  });
  expect(source.SECRET).toBe('foreign-secret');
});

test('bindings belong to an instance, regardless of the target variable name', async () => {
  await withEnvironment(
    {
      ANTHROPIC_MODEL: 'startup-model',
      ANTHROPIC_AUTH_TOKEN: 'startup-token',
      HEARTH_TEST_CODEX_MODEL: 'codex-task-model',
      HEARTH_TEST_CLAUDE_MODEL: 'claude-model',
      HEARTH_TEST_MISSING: undefined,
    },
    () => {
      const codex = providerEnvironment(
        config('codex', { ANTHROPIC_MODEL: 'HEARTH_TEST_CODEX_MODEL' }),
      );
      const claude = providerEnvironment(
        config('claude', { ANTHROPIC_MODEL: 'HEARTH_TEST_CLAUDE_MODEL' }),
      );
      const other = providerEnvironment({
        ...config('claude'),
        instanceId: ProviderInstanceIdSchema.parse('claude-other'),
      });
      expect(codex.ANTHROPIC_MODEL).toBe('codex-task-model');
      expect(claude.ANTHROPIC_MODEL).toBe('claude-model');
      expect(other.ANTHROPIC_MODEL).toBeUndefined();
      expect(codex.ANTHROPIC_AUTH_TOKEN).toBeUndefined();
      expect(process.env.ANTHROPIC_MODEL).toBe('startup-model');
      expect(
        providerEnvironment(config('claude', { ANTHROPIC_MODEL: 'HEARTH_TEST_MISSING' }))
          .ANTHROPIC_MODEL,
      ).toBeUndefined();
      expect(
        providerEnvironment(config('claude', { PATH: 'HEARTH_TEST_MISSING' })).PATH,
      ).toBeUndefined();
      expect(
        providerEnvironment(config('claude', { ANTHROPIC_MODEL: 'HEARTH_TEST_CLAUDE_MODEL' }), {
          ANTHROPIC_MODEL: 'account-model',
          ANTHROPIC_AUTH_TOKEN: undefined,
        }).ANTHROPIC_MODEL,
      ).toBe('account-model');
    },
  );
});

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
