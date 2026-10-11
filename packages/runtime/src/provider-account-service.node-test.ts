import { strict as assert } from 'node:assert';
import {
  chmodSync,
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { ProviderAccountIdSchema, ProviderInstanceConfigSchema } from '@hearth/contracts';
import { ProviderAccountLoginError, ProviderAccountService } from './provider-account-service.ts';
import { RuntimeStorage } from './storage.ts';
import { providerEnvironment } from './providers/shared.ts';

test(
  'managed Codex accounts isolate auth and threads, share user configuration, and reject duplicates',
  { skip: process.platform === 'win32' },
  async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-provider-accounts-'));
    try {
      const storage = new RuntimeStorage(join(directory, 'runtime.sqlite3'));
      const sharedHome = join(directory, 'system-codex');
      const binaryPath = join(directory, 'fake-codex');
      const claims = Buffer.from(
        JSON.stringify({
          email: 'person@example.com',
          'https://api.openai.com/auth': { chatgpt_account_id: 'workspace-1' },
        }),
      ).toString('base64url');
      const systemClaims = Buffer.from(JSON.stringify({ email: 'system@example.com' })).toString(
        'base64url',
      );
      mkdirSync(join(sharedHome, 'skills', '.system'), { recursive: true });
      writeFileSync(join(sharedHome, 'skills', 'shared-skill.md'), 'shared');
      writeFileSync(join(sharedHome, 'AGENTS.md'), 'global instructions');
      writeFileSync(join(sharedHome, 'config.toml'), 'model = "shared"\n');
      writeFileSync(
        join(sharedHome, 'auth.json'),
        JSON.stringify({ tokens: { id_token: `x.${systemClaims}.x` } }),
      );
      writeFileSync(
        binaryPath,
        [
          '#!/bin/sh',
          'set -eu',
          'if [ "$1" = "login" ]; then',
          '  mkdir -p "$CODEX_HOME"',
          `  printf '%s' '{"tokens":{"id_token":"x.${claims}.x"}}' > "$CODEX_HOME/auth.json"`,
          '  exit 0',
          'fi',
          'exit 2',
        ].join('\n'),
        { mode: 0o700 },
      );
      chmodSync(binaryPath, 0o700);
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'codex-managed',
        kind: 'codex',
        displayName: 'Codex Managed',
        enabled: true,
        binaryPath,
        homePath: sharedHome,
      });
      storage.upsertProvider(config);
      const service = new ProviderAccountService(storage, join(directory, 'provider-accounts'));

      const adding = service.add(config.instanceId);
      assert.equal(service.add(config.instanceId), adding);
      const added = await adding;
      assert.equal(added.accounts.length, 1);
      assert.equal(added.accounts[0]?.email, 'person@example.com');
      assert.equal(added.accounts[0]?.workspaceId, 'workspace-1');
      assert.equal(added.activeAccountId, null);
      assert.equal(added.systemDefault.email, 'system@example.com');
      assert.equal(added.systemDefault.authStatus, 'authenticated');

      await service.select(config.instanceId, added.accounts[0]!.accountId);
      const execution = service.resolveExecution(config);
      const managedHome = execution.config.homePath!;
      assert.equal(execution.accountId, added.accounts[0]!.accountId);
      assert.equal(execution.environmentOverrides.CODEX_HOME, managedHome);
      assert.equal(execution.environmentOverrides.OPENAI_API_KEY, undefined);
      assert.ok(existsSync(join(managedHome, 'auth.json')));
      assert.notEqual(
        readFileSync(join(managedHome, 'auth.json'), 'utf8'),
        readFileSync(join(sharedHome, 'auth.json'), 'utf8'),
      );
      assert.equal(readFileSync(join(managedHome, 'AGENTS.md'), 'utf8'), 'global instructions');
      assert.equal(readFileSync(join(managedHome, 'skills', 'shared-skill.md'), 'utf8'), 'shared');
      assert.ok(lstatSync(join(managedHome, 'config.toml')).isSymbolicLink());
      writeFileSync(join(sharedHome, 'config.toml'), 'model = "updated"\n');
      assert.equal(readFileSync(join(managedHome, 'config.toml'), 'utf8'), 'model = "updated"\n');
      assert.equal(lstatSync(join(managedHome, 'sessions')).isSymbolicLink(), false);

      await assert.rejects(service.add(config.instanceId), /already added/i);
      assert.equal((await service.list())[0]?.accounts.length, 1);

      // Account-only content in a formerly isolated directory is preserved instead of replaced.
      const movedSharedHome = join(directory, 'moved-system-codex');
      mkdirSync(join(movedSharedHome, 'plugins'), { recursive: true });
      const movedConfig = ProviderInstanceConfigSchema.parse({
        ...config,
        homePath: movedSharedHome,
      });
      rmSync(join(managedHome, 'plugins'), { force: true });
      mkdirSync(join(managedHome, 'plugins'));
      writeFileSync(join(managedHome, 'plugins', 'account-only.txt'), 'kept');
      storage.upsertProvider(movedConfig);
      service.resolveExecution(movedConfig);
      assert.equal(readFileSync(join(managedHome, 'plugins', 'account-only.txt'), 'utf8'), 'kept');
      assert.equal(existsSync(join(managedHome, 'AGENTS.md')), false);

      const systemDefault = await service.select(config.instanceId, null);
      assert.equal(systemDefault.activeAccountId, null);
      assert.equal(service.resolveExecution(config).accountId, null);

      const removed = await service.remove(config.instanceId, added.accounts[0]!.accountId);
      assert.equal(removed.accounts.length, 0);
      assert.equal(existsSync(join(managedHome, '..')), false);
      assert.equal(readFileSync(join(sharedHome, 'skills', 'shared-skill.md'), 'utf8'), 'shared');
      storage.close();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  },
);

test('account removal hides the account from executions while teardown runs', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-remove-provider-account-'));
  try {
    const storage = new RuntimeStorage(join(directory, 'runtime.sqlite3'));
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex-remove-account',
      kind: 'codex',
      displayName: 'Codex Remove Account',
      enabled: true,
      binaryPath: 'codex',
      homePath: join(directory, 'system-codex'),
    });
    storage.upsertProvider(config);
    const service = new ProviderAccountService(storage, join(directory, 'provider-accounts'));
    const timestamp = new Date().toISOString();
    const accountId = ProviderAccountIdSchema.parse('cccccccc-cccc-4ccc-8ccc-cccccccccccc');
    storage.saveProviderAccount({
      accountId,
      providerInstanceId: config.instanceId,
      provider: 'codex',
      email: 'remove@example.com',
      organizationId: null,
      organizationName: null,
      workspaceId: 'workspace-remove',
      workspaceName: null,
      authStatus: 'authenticated',
      createdAt: timestamp,
      updatedAt: timestamp,
      lastAuthenticatedAt: timestamp,
      authPath: join(directory, 'provider-accounts', 'codex', config.instanceId, accountId, 'auth'),
    });
    storage.saveProviderAccountSelection(config.instanceId, accountId);
    let observed: { hasAccount: boolean; active: string | null } | undefined;
    await service.remove(config.instanceId, accountId, async () => {
      observed = {
        hasAccount: service.hasAccount(config.instanceId, accountId),
        active: service.activeAccountId(config.instanceId),
      };
    });
    assert.deepEqual(observed, { hasAccount: false, active: null });
    assert.equal(storage.getProviderAccountSelection(config.instanceId), null);
    storage.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('account removal clears records without deleting missing or untrusted credential paths', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-missing-provider-account-'));
  try {
    const storage = new RuntimeStorage(join(directory, 'runtime.sqlite3'));
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex-missing-account',
      kind: 'codex',
      displayName: 'Codex Missing Account',
      enabled: true,
      binaryPath: 'codex',
      homePath: join(directory, 'system-codex'),
    });
    storage.upsertProvider(config);
    const accountsRoot = join(directory, 'provider-accounts');
    const service = new ProviderAccountService(storage, accountsRoot);
    const timestamp = new Date().toISOString();
    const accountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
    const authPath = join(accountsRoot, 'codex', config.instanceId, accountId, 'auth');
    storage.saveProviderAccount({
      accountId,
      providerInstanceId: config.instanceId,
      provider: 'codex',
      email: 'missing@example.com',
      organizationId: null,
      organizationName: null,
      workspaceId: 'workspace-missing',
      workspaceName: null,
      authStatus: 'unavailable',
      createdAt: timestamp,
      updatedAt: timestamp,
      lastAuthenticatedAt: timestamp,
      authPath,
    });
    storage.saveProviderAccountSelection(config.instanceId, accountId);

    const removed = await service.remove(config.instanceId, accountId);
    assert.equal(removed.accounts.length, 0);
    assert.equal(removed.activeAccountId, null);
    assert.equal(storage.getProviderAccount(accountId), undefined);

    const untrustedAccountId = ProviderAccountIdSchema.parse(
      'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb',
    );
    const untrustedAuthPath = join(
      accountsRoot,
      'codex',
      config.instanceId,
      untrustedAccountId,
      'auth',
    );
    mkdirSync(untrustedAuthPath, { recursive: true });
    writeFileSync(join(untrustedAuthPath, 'unowned.txt'), 'keep');
    storage.saveProviderAccount({
      accountId: untrustedAccountId,
      providerInstanceId: config.instanceId,
      provider: 'codex',
      email: 'untrusted@example.com',
      organizationId: null,
      organizationName: null,
      workspaceId: 'workspace-untrusted',
      workspaceName: null,
      authStatus: 'unavailable',
      createdAt: timestamp,
      updatedAt: timestamp,
      lastAuthenticatedAt: timestamp,
      authPath: untrustedAuthPath,
    });
    const originalWarn = console.warn;
    console.warn = () => undefined;
    try {
      const untrustedRemoved = await service.remove(config.instanceId, untrustedAccountId);
      assert.equal(untrustedRemoved.accounts.length, 0);
    } finally {
      console.warn = originalWarn;
    }
    assert.equal(storage.getProviderAccount(untrustedAccountId), undefined);
    assert.equal(readFileSync(join(untrustedAuthPath, 'unowned.txt'), 'utf8'), 'keep');
    storage.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test(
  'managed Claude accounts retain shared configuration and require explicit selection',
  { skip: process.platform === 'win32' },
  async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-claude-accounts-'));
    try {
      const storage = new RuntimeStorage(join(directory, 'runtime.sqlite3'));
      const systemHome = join(directory, 'system-home');
      const sharedConfig = join(systemHome, '.claude');
      const binaryPath = join(directory, 'fake-claude');
      mkdirSync(join(sharedConfig, 'projects'), { recursive: true });
      writeFileSync(join(sharedConfig, 'settings.json'), '{"theme":"dark"}', { mode: 0o600 });
      writeFileSync(
        join(systemHome, '.claude.json'),
        JSON.stringify({
          oauthAccount: { emailAddress: 'system@example.com' },
          mcpServers: { docs: { command: 'docs-mcp' } },
          projects: { '/repo': { mcpServers: { local: { command: 'local-mcp' } } } },
        }),
      );
      writeFileSync(
        binaryPath,
        [
          '#!/bin/sh',
          'set -eu',
          'if [ "$1" = "auth" ] && [ "$2" = "login" ]; then',
          '  mkdir -p "$CLAUDE_CONFIG_DIR"',
          `  printf '%s' '{"claudeAiOauth":{"email":"person@example.com"}}' > "$CLAUDE_CONFIG_DIR/.credentials.json"`,
          '  exit 0',
          'fi',
          'if [ "$1" = "auth" ] && [ "$2" = "status" ]; then',
          `  printf '%s' '{"email":"person@example.com","organizationUuid":"org-1","organizationName":"Team"}'`,
          '  exit 0',
          'fi',
          'exit 2',
        ].join('\n'),
        { mode: 0o700 },
      );
      chmodSync(binaryPath, 0o700);
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'claude-managed',
        kind: 'claude',
        displayName: 'Claude Managed',
        enabled: true,
        binaryPath,
        homePath: systemHome,
      });
      storage.upsertProvider(config);
      const service = new ProviderAccountService(storage, join(directory, 'provider-accounts'));

      const added = await service.add(config.instanceId);
      assert.equal(added.activeAccountId, null);
      assert.equal(added.accounts[0]?.organizationName, 'Team');
      assert.equal(added.accounts[0]?.authStatus, 'authenticated');
      await service.select(config.instanceId, added.accounts[0]!.accountId);
      const execution = service.resolveExecution(config);
      const managedConfig = execution.environmentOverrides.CLAUDE_CONFIG_DIR!;
      assert.equal(execution.accountId, added.accounts[0]!.accountId);
      assert.ok(lstatSync(join(managedConfig, 'settings.json')).isSymbolicLink());
      assert.equal(readFileSync(join(managedConfig, 'settings.json'), 'utf8'), '{"theme":"dark"}');
      assert.equal(
        realpathSync(join(managedConfig, 'projects')),
        realpathSync(join(sharedConfig, 'projects')),
      );
      const state = JSON.parse(readFileSync(join(managedConfig, '.claude.json'), 'utf8'));
      assert.deepEqual(state.mcpServers, { docs: { command: 'docs-mcp' } });
      assert.deepEqual(state.projects['/repo'].mcpServers, { local: { command: 'local-mcp' } });
      assert.equal(state.oauthAccount, undefined);
      assert.equal(existsSync(join(managedConfig, '.credentials.json')), true);
      assert.equal(execution.environmentOverrides.ANTHROPIC_API_KEY, undefined);
      storage.close();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  },
);

test(
  'managed account login can be cancelled without retaining partial state',
  { skip: process.platform === 'win32' },
  async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-cancel-provider-login-'));
    try {
      const storage = new RuntimeStorage(join(directory, 'runtime.sqlite3'));
      const binaryPath = join(directory, 'fake-codex');
      writeFileSync(binaryPath, ['#!/bin/sh', 'while :; do sleep 1; done'].join('\n'), {
        mode: 0o700,
      });
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'codex-cancel-login',
        kind: 'codex',
        displayName: 'Codex Cancel Login',
        enabled: true,
        binaryPath,
        homePath: join(directory, 'system-codex'),
      });
      storage.upsertProvider(config);
      const accountsRoot = join(directory, 'provider-accounts');
      const service = new ProviderAccountService(storage, accountsRoot);

      const login = service.add(config.instanceId);
      await new Promise((resolvePromise) => setTimeout(resolvePromise, 50));
      assert.deepEqual(service.cancelAdd(config.instanceId), { cancelled: true });
      await assert.rejects(
        login,
        (error: unknown) =>
          error instanceof ProviderAccountLoginError && error.status === 'cancelled',
      );
      assert.equal((await service.list())[0]?.accounts.length, 0);
      assert.deepEqual(readdirSync(join(accountsRoot, 'codex', config.instanceId)), []);
      storage.close();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  },
);

test(
  'managed Codex login completes after credentials are written even if the CLI lingers',
  { skip: process.platform === 'win32' },
  async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-lingering-provider-login-'));
    try {
      const storage = new RuntimeStorage(join(directory, 'runtime.sqlite3'));
      const binaryPath = join(directory, 'fake-codex');
      const claims = Buffer.from(JSON.stringify({ email: 'linger@example.com' })).toString(
        'base64url',
      );
      writeFileSync(
        binaryPath,
        [
          '#!/bin/sh',
          'set -eu',
          'mkdir -p "$CODEX_HOME"',
          `printf '%s' '{"tokens":{"id_token":"x.${claims}.x"}}' > "$CODEX_HOME/auth.json"`,
          'sleep 30',
        ].join('\n'),
        { mode: 0o700 },
      );
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'codex-lingering-login',
        kind: 'codex',
        displayName: 'Codex Lingering Login',
        enabled: true,
        binaryPath,
        homePath: join(directory, 'system-codex'),
      });
      storage.upsertProvider(config);
      const service = new ProviderAccountService(storage, join(directory, 'provider-accounts'));

      const startedAt = Date.now();
      const state = await service.add(config.instanceId);
      assert.equal(state.accounts[0]?.email, 'linger@example.com');
      assert.ok(Date.now() - startedAt < 15_000);
      storage.close();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  },
);

test('account identity and credentials use only the instance-bound CLI directories', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-account-env-binding-'));
  const keys = [
    'CODEX_HOME',
    'CLAUDE_CONFIG_DIR',
    'HEARTH_TEST_CODEX_DIR',
    'HEARTH_TEST_CLAUDE_DIR',
    'HEARTH_TEST_HOME',
  ] as const;
  const previous = Object.fromEntries(keys.map((key) => [key, process.env[key]]));
  const storage = new RuntimeStorage(join(directory, 'runtime.sqlite3'));
  try {
    const ownHome = join(directory, 'own-home');
    const boundCodex = join(directory, 'bound-codex');
    const boundClaude = join(directory, 'bound-claude');
    process.env.CODEX_HOME = join(directory, 'foreign-codex');
    process.env.CLAUDE_CONFIG_DIR = join(directory, 'foreign-claude');
    process.env.HEARTH_TEST_HOME = ownHome;
    process.env.HEARTH_TEST_CODEX_DIR = boundCodex;
    process.env.HEARTH_TEST_CLAUDE_DIR = boundClaude;
    const defaultCodex = join(ownHome, '.codex');
    const defaultClaude = join(ownHome, '.claude');
    for (const root of [boundCodex, boundClaude, defaultCodex, defaultClaude])
      mkdirSync(root, { recursive: true });
    const auth = (email: string) =>
      JSON.stringify({
        tokens: { id_token: `x.${Buffer.from(JSON.stringify({ email })).toString('base64url')}.x` },
      });
    writeFileSync(join(defaultCodex, 'auth.json'), auth('default@example.com'));
    writeFileSync(join(boundCodex, 'auth.json'), auth('bound@example.com'));
    writeFileSync(join(defaultClaude, '.credentials.json'), 'default-credential');
    writeFileSync(join(boundClaude, '.credentials.json'), 'bound-credential');
    writeFileSync(
      join(ownHome, '.claude.json'),
      JSON.stringify({ oauthAccount: { emailAddress: 'default@example.com' } }),
    );
    writeFileSync(
      join(boundClaude, '.claude.json'),
      JSON.stringify({ oauthAccount: { emailAddress: 'bound@example.com' } }),
    );
    const codex = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex-env-test',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: 'codex',
      environmentVariables: { HOME: 'HEARTH_TEST_HOME' },
    });
    const claude = ProviderInstanceConfigSchema.parse({
      instanceId: 'claude-env-test',
      kind: 'claude',
      displayName: 'Claude',
      enabled: true,
      binaryPath: 'claude',
      environmentVariables: { HOME: 'HEARTH_TEST_HOME' },
    });
    storage.upsertProvider(codex);
    storage.upsertProvider(claude);
    const service = new ProviderAccountService(storage, join(directory, 'accounts'));
    assert.equal(service.codexHome(codex.instanceId, null), defaultCodex);
    assert.equal(
      (await service.claudeCredential(claude.instanceId, null)).raw,
      'default-credential',
    );
    assert.ok(
      (await service.list()).every((state) => state.systemDefault.email === 'default@example.com'),
    );
    codex.environmentVariables!.CODEX_HOME = 'HEARTH_TEST_CODEX_DIR';
    claude.environmentVariables!.CLAUDE_CONFIG_DIR = 'HEARTH_TEST_CLAUDE_DIR';
    storage.upsertProvider(codex);
    storage.upsertProvider(claude);
    assert.equal(service.codexHome(codex.instanceId, null), providerEnvironment(codex).CODEX_HOME);
    assert.equal((await service.claudeCredential(claude.instanceId, null)).raw, 'bound-credential');
    assert.ok(
      (await service.list()).every((state) => state.systemDefault.email === 'bound@example.com'),
    );
  } finally {
    storage.close();
    for (const key of keys) {
      if (previous[key] === undefined) delete process.env[key];
      else process.env[key] = previous[key];
    }
    rmSync(directory, { recursive: true, force: true });
  }
});
