import {
  ProviderAccountIdSchema,
  ProviderAccountStateSchema,
  type ProviderAccountCancelResult,
  type ProviderAccountId,
  type ProviderAccountState,
  type ProviderInstanceConfig,
  type ProviderInstanceId,
  type ProviderManagedAccountSummary,
  type ProviderSystemAccountSummary,
} from '@hearth/contracts';
import { spawn, spawnSync, type ChildProcess } from 'node:child_process';
import { createHash, randomUUID } from 'node:crypto';
import {
  chmodSync,
  copyFileSync,
  existsSync,
  lstatSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  realpathSync,
  renameSync,
  rmSync,
  rmdirSync,
  statSync,
  symlinkSync,
  unlinkSync,
  writeFileSync,
} from 'node:fs';
import { homedir, userInfo } from 'node:os';
import { dirname, isAbsolute, join, resolve } from 'node:path';
import { KeyedOperationQueue } from './keyed-operation-queue.ts';
import { expandHome, providerEnvironment } from './providers/shared.ts';
import type { RuntimeStorage, StoredProviderAccount } from './storage.ts';

const LOGIN_TIMEOUT_MS = 600_000;
const MAX_COMMAND_OUTPUT = 8_000;
const KEYCHAIN_TIMEOUT_MS = 5_000;
const MANAGED_MARKER = '.hearth-managed-provider-account';
const LEGACY_CLAUDE_KEYCHAIN_SERVICE = 'Claude Code-credentials';
/** Codex state that references account-owned threads and must never be shared between accounts. */
const CODEX_ACCOUNT_DIRECTORIES = [
  'sessions',
  'archived_sessions',
  'sqlite',
  'shell_snapshots',
  'worktrees',
  'cache',
  'logs',
] as const;
/** User-authored Codex configuration that every managed account keeps reading from the shared home. */
const CODEX_SHARED_ENTRIES = [
  'config.toml',
  'AGENTS.md',
  'AGENTS.override.md',
  'hooks.json',
  'keybindings.json',
  'prompts',
  'rules',
  'skills',
  'plugins',
] as const;
/** Claude files that carry one account's identity or credentials. */
const CLAUDE_ACCOUNT_ENTRIES = new Set([
  '.credentials.json',
  '.claude.json',
  '.config.json',
  MANAGED_MARKER,
]);
/** User-scoped Claude state that lives beside the identity in `.claude.json`. */
const CLAUDE_SHARED_STATE_KEYS = ['mcpServers'] as const;
const CLAUDE_SHARED_PROJECT_KEYS = [
  'mcpServers',
  'enabledMcpjsonServers',
  'disabledMcpjsonServers',
  'mcpContextUris',
  'hasTrustDialogAccepted',
] as const;

type SupportedProviderConfig = ProviderInstanceConfig & { kind: 'codex' | 'claude' };
type CommandOptions = {
  env: NodeJS.ProcessEnv;
  timeoutMs: number;
  signal?: AbortSignal;
  interactive?: boolean;
  onOutput?: (output: string) => void;
  onInput?: (write: ((value: string) => void) | undefined) => void;
  completionProbe?: () => boolean | Promise<boolean>;
  completionProbeIntervalMs?: number;
  completionExitGraceMs?: number;
};

type ManagedAuthSnapshot = {
  files: Map<string, string | null>;
  claudeKeychain: string | null;
};

type ProviderAccountIdentity = Pick<
  ProviderManagedAccountSummary,
  'email' | 'organizationId' | 'organizationName' | 'workspaceId' | 'workspaceName'
>;

export type ProviderAccountExecution = {
  accountId: ProviderAccountId | null;
  config: ProviderInstanceConfig;
  environmentOverrides: NodeJS.ProcessEnv;
};

export type ClaudeAccountCredential = {
  raw: string | null;
  write(raw: string): Promise<void>;
};

export class ProviderAccountLoginError extends Error {
  readonly status: 'cancelled' | 'timed_out';

  constructor(status: 'cancelled' | 'timed_out', message: string) {
    super(message);
    this.status = status;
  }
}

function isManagedAccountConfig(config: ProviderInstanceConfig): config is SupportedProviderConfig {
  return config.kind === 'codex' || config.kind === 'claude';
}

/** Owns managed Provider credentials and the account selected for future executions. */
export class ProviderAccountService {
  private readonly storage: RuntimeStorage;
  private readonly operations = new KeyedOperationQueue<ProviderInstanceId>();
  private readonly loginControllers = new Map<ProviderInstanceId, AbortController>();
  private readonly loginTasks = new Map<string, Promise<ProviderAccountState>>();
  private readonly removing = new Set<ProviderAccountId>();
  private readonly root: string;
  private readonly loginOutput = new Map<ProviderInstanceId, string>();
  private readonly loginInput = new Map<ProviderInstanceId, (value: string) => void>();

  constructor(storage: RuntimeStorage, root: string) {
    this.storage = storage;
    this.root = resolve(root);
    mkdirSync(this.root, { recursive: true, mode: 0o700 });
    chmodSync(this.root, 0o700);
  }

  progress(id: ProviderInstanceId): { text: string; active: boolean } {
    return { text: this.loginOutput.get(id) ?? '', active: this.loginControllers.has(id) };
  }
  input(id: ProviderInstanceId, value: string): void {
    const write = this.loginInput.get(id);
    if (!write || !this.loginControllers.has(id))
      throw new Error('Provider sign-in is not awaiting input.');
    write(value + '\n');
  }
  private interaction(
    config: SupportedProviderConfig,
  ): Pick<CommandOptions, 'onOutput' | 'onInput'> {
    this.loginOutput.delete(config.instanceId);
    return {
      onOutput: (text) => this.loginOutput.set(config.instanceId, text.slice(-32768)),
      onInput: (write) => {
        if (write) this.loginInput.set(config.instanceId, write);
        else {
          this.loginInput.delete(config.instanceId);
          this.loginOutput.delete(config.instanceId);
        }
      },
    };
  }

  list(): Promise<ProviderAccountState[]> {
    return Promise.all(
      this.storage
        .listProviders()
        .filter(isManagedAccountConfig)
        .map((config) => this.snapshot(config)),
    );
  }

  add(providerInstanceId: ProviderInstanceId): Promise<ProviderAccountState> {
    return this.runLogin(`add\0${providerInstanceId}`, providerInstanceId, async (signal) => {
      const config = this.requireSupportedConfig(providerInstanceId);
      const accountId = ProviderAccountIdSchema.parse(randomUUID());
      const authPath = this.createManagedPath(config, accountId);
      try {
        const identity = await this.login(config, authPath, signal);
        this.assertNoDuplicate(config, identity);
        const timestamp = new Date().toISOString();
        this.storage.saveProviderAccount({
          accountId,
          providerInstanceId,
          provider: config.kind,
          ...identity,
          authStatus: 'authenticated',
          createdAt: timestamp,
          updatedAt: timestamp,
          lastAuthenticatedAt: timestamp,
          authPath,
        });
        return await this.snapshot(config);
      } catch (error) {
        await this.removeManagedPath(config, accountId, authPath);
        throw error;
      }
    });
  }

  cancelAdd(providerInstanceId: ProviderInstanceId): ProviderAccountCancelResult {
    const controller = this.loginControllers.get(providerInstanceId);
    if (!controller) return { cancelled: false };
    controller.abort();
    return { cancelled: true };
  }

  reauthenticate(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId,
  ): Promise<ProviderAccountState> {
    const key = `reauthenticate\0${providerInstanceId}\0${accountId}`;
    return this.runLogin(key, providerInstanceId, async (signal) => {
      const config = this.requireSupportedConfig(providerInstanceId);
      const account = this.requireAccount(providerInstanceId, accountId);
      this.assertOwnedPath(config, accountId, account.authPath);
      const previousAuth = await readManagedAuthSnapshot(config.kind, account.authPath);
      try {
        const identity = await this.login(config, account.authPath, signal);
        this.assertNoDuplicate(config, identity, accountId);
        const timestamp = new Date().toISOString();
        this.storage.saveProviderAccount({
          ...account,
          ...identity,
          authStatus: 'authenticated',
          updatedAt: timestamp,
          lastAuthenticatedAt: timestamp,
        });
        return await this.snapshot(config);
      } catch (error) {
        await restoreManagedAuthSnapshot(config.kind, account.authPath, previousAuth);
        throw error;
      }
    });
  }

  select(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId | null,
  ): Promise<ProviderAccountState> {
    return this.operations.enqueue(providerInstanceId, () => {
      const config = this.requireSupportedConfig(providerInstanceId);
      if (accountId) this.requireAccount(providerInstanceId, accountId);
      this.storage.saveProviderAccountSelection(providerInstanceId, accountId);
      return this.snapshot(config);
    });
  }

  /**
   * Removes one account after `teardown` has stopped every process that still uses it.
   * The account is unavailable to new executions for the whole operation.
   */
  remove(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId,
    teardown?: () => Promise<void>,
  ): Promise<ProviderAccountState> {
    return this.operations.enqueue(providerInstanceId, async () => {
      const config = this.requireSupportedConfig(providerInstanceId);
      const account = this.requireAccount(providerInstanceId, accountId);
      this.removing.add(accountId);
      try {
        await teardown?.();
        if (this.storage.getProviderAccountSelection(providerInstanceId) === accountId)
          this.storage.saveProviderAccountSelection(providerInstanceId, null);
        this.storage.deleteProviderAccount(accountId);
      } finally {
        this.removing.delete(accountId);
      }
      await this.removeManagedPath(config, accountId, account.authPath);
      return this.snapshot(config);
    });
  }

  removeAll(providerInstanceId: ProviderInstanceId): Promise<void> {
    return this.operations.enqueue(providerInstanceId, async () => {
      const config = this.storage
        .listProviders()
        .find((entry) => entry.instanceId === providerInstanceId);
      if (!config || !isManagedAccountConfig(config)) return;
      for (const account of this.storage.listProviderAccounts(providerInstanceId)) {
        this.storage.deleteProviderAccount(account.accountId);
        await this.removeManagedPath(config, account.accountId, account.authPath);
      }
      this.storage.saveProviderAccountSelection(providerInstanceId, null);
    });
  }

  activeAccountId(providerInstanceId: ProviderInstanceId): ProviderAccountId | null {
    const selected = this.storage.getProviderAccountSelection(providerInstanceId);
    if (!selected) return null;
    if (this.hasAccount(providerInstanceId, selected)) return selected;
    if (!this.removing.has(selected))
      this.storage.saveProviderAccountSelection(providerInstanceId, null);
    return null;
  }

  hasAccount(providerInstanceId: ProviderInstanceId, accountId: ProviderAccountId): boolean {
    return (
      !this.removing.has(accountId) &&
      this.storage.getProviderAccount(accountId)?.providerInstanceId === providerInstanceId
    );
  }

  resolveExecution(
    config: ProviderInstanceConfig,
    requestedAccountId?: ProviderAccountId | null,
  ): ProviderAccountExecution {
    if (!isManagedAccountConfig(config))
      return { accountId: null, config, environmentOverrides: {} };
    const accountId =
      requestedAccountId === undefined
        ? this.activeAccountId(config.instanceId)
        : requestedAccountId;
    if (!accountId) return { accountId: null, config, environmentOverrides: {} };
    const account = this.requireAccount(config.instanceId, accountId);
    this.assertOwnedPath(config, accountId, account.authPath);
    if (config.kind === 'codex') {
      this.prepareCodexHome(config, account.authPath);
      return {
        accountId,
        config: { ...config, homePath: account.authPath, shadowHomePath: undefined },
        environmentOverrides: codexAccountEnvironment(account.authPath),
      };
    }
    this.prepareClaudeConfig(config, account.authPath);
    return {
      accountId,
      config,
      environmentOverrides: claudeAccountEnvironment(account.authPath),
    };
  }

  /** Reads and updates one Claude account credential without exposing it outside Runtime. */
  async claudeCredential(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId | null,
  ): Promise<ClaudeAccountCredential> {
    const config = this.requireSupportedConfig(providerInstanceId);
    if (config.kind !== 'claude') throw new Error('Provider account is not Claude.');
    if (accountId) {
      const account = this.requireAccount(providerInstanceId, accountId);
      this.assertOwnedPath(config, accountId, account.authPath);
      const filePath = join(account.authPath, '.credentials.json');
      const file = readOptionalFile(filePath);
      if (file)
        return {
          raw: file,
          write: async (raw) => writeCredentialFile(filePath, raw),
        };
      const raw = await readClaudeKeychainCredential(account.authPath);
      return { raw, write: (next) => writeClaudeKeychainCredential(account.authPath, next) };
    }

    const configDir = sharedClaudeConfigDir(config);
    const filePath = join(configDir, '.credentials.json');
    const file = readOptionalFile(filePath);
    if (file)
      return {
        raw: file,
        write: async (raw) => writeCredentialFile(filePath, raw),
      };
    const service = systemClaudeKeychainService(config);
    const raw = await readKeychainCredential(service);
    return { raw, write: (next) => writeKeychainCredential(service, next) };
  }

  /** Resolves the Runtime-owned Codex home for one explicit account target. */
  codexHome(providerInstanceId: ProviderInstanceId, accountId: ProviderAccountId | null): string {
    const config = this.requireSupportedConfig(providerInstanceId);
    if (config.kind !== 'codex') throw new Error('Provider account is not Codex.');
    if (!accountId) return sharedCodexHome(config);
    const account = this.requireAccount(providerInstanceId, accountId);
    return this.assertOwnedPath(config, accountId, account.authPath);
  }

  private async snapshot(config: SupportedProviderConfig): Promise<ProviderAccountState> {
    const accounts = await Promise.all(
      this.storage.listProviderAccounts(config.instanceId).map(async (account) => {
        let authStatus: ProviderManagedAccountSummary['authStatus'] = 'unavailable';
        try {
          this.assertOwnedPath(config, account.accountId, account.authPath);
          const authenticated =
            config.kind === 'codex'
              ? existsSync(join(account.authPath, 'auth.json'))
              : await hasClaudeCredential(account.authPath);
          authStatus = authenticated ? 'authenticated' : 'reauthentication_required';
        } catch {
          authStatus = 'unavailable';
        }
        return { ...stripAuthPath(account), authStatus };
      }),
    );
    const activeAccountId = this.activeAccountId(config.instanceId);
    return ProviderAccountStateSchema.parse({
      providerInstanceId: config.instanceId,
      provider: config.kind,
      accounts,
      activeAccountId,
      systemDefault: await readSystemAccount(config),
    });
  }

  private requireSupportedConfig(providerInstanceId: ProviderInstanceId): SupportedProviderConfig {
    const config = this.storage
      .listProviders()
      .find((entry) => entry.instanceId === providerInstanceId);
    if (!config) throw new Error('Provider instance does not exist.');
    if (!isManagedAccountConfig(config))
      throw new Error('This Provider does not support managed accounts.');
    return config;
  }

  /** Shares one in-flight sign-in per key and exposes its controller to `cancelAdd`. */
  private runLogin(
    key: string,
    providerInstanceId: ProviderInstanceId,
    operation: (signal: AbortSignal) => Promise<ProviderAccountState>,
  ): Promise<ProviderAccountState> {
    const existing = this.loginTasks.get(key);
    if (existing) return existing;
    const task = this.operations.enqueue(providerInstanceId, async () => {
      const controller = new AbortController();
      this.loginControllers.set(providerInstanceId, controller);
      try {
        return await operation(controller.signal);
      } finally {
        if (this.loginControllers.get(providerInstanceId) === controller)
          this.loginControllers.delete(providerInstanceId);
      }
    });
    this.loginTasks.set(key, task);
    void task
      .finally(() => {
        if (this.loginTasks.get(key) === task) this.loginTasks.delete(key);
      })
      .catch(() => undefined);
    return task;
  }

  private requireAccount(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId,
  ): StoredProviderAccount {
    const account = this.removing.has(accountId)
      ? undefined
      : this.storage.getProviderAccount(accountId);
    if (!account || account.providerInstanceId !== providerInstanceId)
      throw new Error('Provider account does not exist.');
    return account;
  }

  private createManagedPath(config: SupportedProviderConfig, accountId: ProviderAccountId): string {
    const authPath = join(this.root, config.kind, config.instanceId, accountId, 'auth');
    mkdirSync(authPath, { recursive: true, mode: 0o700 });
    chmodSync(authPath, 0o700);
    writeFileSync(join(authPath, MANAGED_MARKER), `${config.instanceId}\n${accountId}\n`, {
      encoding: 'utf8',
      mode: 0o600,
    });
    if (config.kind === 'codex') this.prepareCodexHome(config, authPath);
    else this.prepareClaudeConfig(config, authPath);
    return this.assertOwnedPath(config, accountId, authPath);
  }

  /** Links user configuration from the shared Codex home while keeping threads per account. */
  private prepareCodexHome(config: SupportedProviderConfig, managedHome: string): void {
    const sharedHome = sharedCodexHome(config);
    for (const name of CODEX_SHARED_ENTRIES)
      linkSharedEntry(join(sharedHome, name), join(managedHome, name));
    for (const name of CODEX_ACCOUNT_DIRECTORIES) {
      const path = join(managedHome, name);
      const state = lstatOptional(path);
      if (!state) {
        mkdirSync(path, { recursive: true });
        continue;
      }
      if (state.isDirectory()) continue;
      if (!state.isSymbolicLink())
        throw new Error(`Managed Codex home entry ${name} conflicts with account state.`);
      removeLinkEntry(path);
      mkdirSync(path, { recursive: true });
    }
  }

  /** Links shared Claude configuration and mirrors user-scoped MCP state into the account. */
  private prepareClaudeConfig(config: SupportedProviderConfig, managedConfig: string): void {
    const sharedConfig = sharedClaudeConfigDir(config);
    removeDanglingLinks(managedConfig);
    if (existsSync(sharedConfig)) {
      for (const entry of readdirSync(sharedConfig, { withFileTypes: true })) {
        if (CLAUDE_ACCOUNT_ENTRIES.has(entry.name)) continue;
        linkSharedEntry(join(sharedConfig, entry.name), join(managedConfig, entry.name));
      }
    }
    syncClaudeSharedState(sharedClaudeStatePath(config), join(managedConfig, '.claude.json'));
  }

  private assertOwnedPath(
    config: SupportedProviderConfig,
    accountId: ProviderAccountId,
    candidate: string,
  ): string {
    const canonical = resolve(candidate);
    if (!isExpectedManagedPath(this.root, config, accountId, canonical))
      throw new Error('Managed Provider account path is outside its owned root.');
    const markerPath = join(canonical, MANAGED_MARKER);
    if (!existsSync(markerPath)) throw new Error('Managed Provider account marker is missing.');
    const marker = readFileSync(markerPath, 'utf8').trim().split(/\r?\n/);
    if (marker[0] !== config.instanceId || marker[1] !== accountId)
      throw new Error('Managed Provider account marker does not match its owner.');
    return canonical;
  }

  private async removeManagedPath(
    config: SupportedProviderConfig,
    accountId: ProviderAccountId,
    candidate: string,
  ): Promise<void> {
    let owned: string;
    try {
      owned = this.assertOwnedPath(config, accountId, candidate);
    } catch (error) {
      if (!isExpectedManagedPath(this.root, config, accountId, candidate)) {
        console.warn('Refusing to remove an unsafe managed Provider account path.', error);
        return;
      }
      if (!existsSync(candidate)) return;
      console.warn('Refusing to remove an untrusted managed Provider account path.', error);
      return;
    }
    if (config.kind === 'claude') await deleteClaudeKeychainCredential(owned);
    try {
      // Shared entries are links; removing the tree never follows them into user configuration.
      rmSync(dirname(owned), { recursive: true, force: true });
    } catch (error) {
      console.warn('Failed to remove a managed Provider account path.', error);
    }
  }

  private async login(
    config: SupportedProviderConfig,
    authPath: string,
    signal: AbortSignal,
  ): Promise<ProviderAccountIdentity> {
    if (config.kind === 'codex') {
      const initialAuth = readOptionalFile(join(authPath, 'auth.json'));
      await runCommand(
        config.binaryPath,
        process.env.HEARTH_REMOTE_RELAY ? ['login', '--device-auth'] : ['login'],
        {
          ...this.interaction(config),
          env: providerEnvironment(config, codexAccountEnvironment(authPath)),
          timeoutMs: LOGIN_TIMEOUT_MS,
          signal,
          interactive: true,
          completionProbe: () =>
            credentialChanged(initialAuth, readOptionalFile(join(authPath, 'auth.json'))),
          completionProbeIntervalMs: 500,
          completionExitGraceMs: 5_000,
        },
      );
      const identity = readCodexIdentity(authPath);
      if (!identity)
        throw new Error('Codex login completed, but the account email was unavailable.');
      return identity;
    }
    return this.loginClaude(config, authPath, signal);
  }

  /**
   * Claude scopes both its configuration and its macOS Keychain item to the account directory,
   * so login never reads or rewrites the system default credential.
   */
  private async loginClaude(
    config: SupportedProviderConfig,
    authPath: string,
    signal: AbortSignal,
  ): Promise<ProviderAccountIdentity> {
    throwIfLoginAborted(signal);
    const env = providerEnvironment(config, claudeAccountEnvironment(authPath));
    const initialCredential = await readClaudeCredentialFingerprint(authPath);
    await runCommand(config.binaryPath, ['auth', 'login', '--claudeai'], {
      ...this.interaction(config),
      env,
      timeoutMs: LOGIN_TIMEOUT_MS,
      signal,
      interactive: true,
      completionProbe: async () =>
        credentialChanged(initialCredential, await readClaudeCredentialFingerprint(authPath)),
      completionProbeIntervalMs: 1_000,
      completionExitGraceMs: 5_000,
    });
    const status = await runCommand(config.binaryPath, ['auth', 'status', '--json'], {
      env,
      timeoutMs: 20_000,
    });
    return readClaudeIdentity(status, authPath);
  }

  private assertNoDuplicate(
    config: SupportedProviderConfig,
    identity: ProviderAccountIdentity,
    except?: ProviderAccountId,
  ): void {
    const duplicate = this.storage.listProviderAccounts(config.instanceId).some((account) => {
      if (account.accountId === except) return false;
      if (config.kind === 'codex' && identity.workspaceId)
        return account.workspaceId === identity.workspaceId;
      return (
        account.email.toLowerCase() === identity.email.toLowerCase() &&
        account.organizationId === identity.organizationId
      );
    });
    if (duplicate) throw new Error('This Provider account is already added.');
  }
}

function stripAuthPath(account: StoredProviderAccount): ProviderManagedAccountSummary {
  const { authPath: _authPath, ...summary } = account;
  return summary;
}

function codexAccountEnvironment(authPath: string): NodeJS.ProcessEnv {
  return {
    CODEX_HOME: authPath,
    OPENAI_API_KEY: undefined,
    CODEX_API_KEY: undefined,
    CODEX_ACCESS_TOKEN: undefined,
  };
}

function claudeAccountEnvironment(authPath: string): NodeJS.ProcessEnv {
  return {
    CLAUDE_CONFIG_DIR: authPath,
    CLAUDE_SECURESTORAGE_CONFIG_DIR: authPath,
    ANTHROPIC_API_KEY: undefined,
    ANTHROPIC_AUTH_TOKEN: undefined,
    CLAUDE_CODE_OAUTH_TOKEN: undefined,
    AWS_BEARER_TOKEN_BEDROCK: undefined,
  };
}

/** Resolves the Codex home that the system default account uses. */
function sharedCodexHome(config: ProviderInstanceConfig): string {
  const env = providerEnvironment(config);
  const home = env.CODEX_HOME;
  return home && isAbsolute(home) ? home : join(env.HOME || env.USERPROFILE || homedir(), '.codex');
}

/** Resolves the same Claude configuration directory used by the instance CLI. */
function sharedClaudeConfigDir(config: ProviderInstanceConfig): string {
  const env = providerEnvironment(config);
  return (
    inheritedClaudeConfigDir(config) ?? join(env.HOME || env.USERPROFILE || homedir(), '.claude')
  );
}

/** Only an explicit instance binding can relocate the Claude configuration directory. */
function inheritedClaudeConfigDir(config: ProviderInstanceConfig): string | undefined {
  const directory = providerEnvironment(config).CLAUDE_CONFIG_DIR;
  return directory && isAbsolute(directory) ? directory : undefined;
}

/** Claude stores `.claude.json` outside `.claude` unless the config directory is relocated. */
function sharedClaudeStatePath(config: ProviderInstanceConfig): string {
  const env = providerEnvironment(config);
  return join(
    inheritedClaudeConfigDir(config) ?? env.HOME ?? env.USERPROFILE ?? homedir(),
    '.claude.json',
  );
}

function isDefinitiveAbsence(error: unknown): boolean {
  const code = (error as NodeJS.ErrnoException | undefined)?.code;
  return code === 'ENOENT' || code === 'ENOTDIR';
}

function lstatOptional(path: string): ReturnType<typeof lstatSync> | undefined {
  try {
    return lstatSync(path);
  } catch (error) {
    if (isDefinitiveAbsence(error)) return undefined;
    throw error;
  }
}

/**
 * Points one managed entry at its shared source so later edits stay visible to every account.
 * Real account-owned data is never discarded: only empty directories and plain files are replaced.
 */
function linkSharedEntry(source: string, target: string): void {
  const sourceState = statOptional(source);
  const targetState = lstatOptional(target);
  if (!sourceState) {
    if (targetState?.isSymbolicLink()) removeLinkEntry(target);
    return;
  }
  const directory = sourceState.isDirectory();
  if (targetState?.isSymbolicLink()) {
    if (sameRealPath(source, target)) return;
    removeLinkEntry(target);
  } else if (targetState?.isDirectory()) {
    if (!directory || !isShadowedDirectory(target, source)) return;
    rmSync(target, { recursive: true, force: true });
  } else if (targetState) {
    if (directory) return;
    if (process.platform === 'win32') {
      copyFileSync(source, target);
      return;
    }
    unlinkSync(target);
  }
  if (directory) {
    symlinkSync(source, target, process.platform === 'win32' ? 'junction' : 'dir');
    return;
  }
  try {
    symlinkSync(source, target, 'file');
  } catch (error) {
    // Windows file links require elevated rights; a copy keeps the account usable.
    if (process.platform !== 'win32') throw error;
    copyFileSync(source, target);
  }
}

function statOptional(path: string): ReturnType<typeof statSync> | undefined {
  try {
    return statSync(path);
  } catch (error) {
    if (isDefinitiveAbsence(error)) return undefined;
    throw error;
  }
}

/**
 * Reports whether an account directory only holds entries the shared directory also provides,
 * such as an empty folder or Provider-installed defaults, so linking it loses nothing.
 */
function isShadowedDirectory(target: string, source: string): boolean {
  return readdirSync(target).every((name) => existsSync(join(source, name)));
}

function sameRealPath(left: string, right: string): boolean {
  try {
    return realpathSync(left) === realpathSync(right);
  } catch {
    return false;
  }
}

/** Drops links whose shared source has been deleted so the account mirrors the shared layout. */
function removeDanglingLinks(directory: string): void {
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    if (!entry.isSymbolicLink()) continue;
    const path = join(directory, entry.name);
    if (!existsSync(path)) removeLinkEntry(path);
  }
}

/** Copies user-scoped MCP and trust state into the account without touching its identity fields. */
function syncClaudeSharedState(sharedPath: string, managedPath: string): void {
  // Both files can be large, so skip the parse and rewrite while neither has changed.
  const signature = claudeStateSignature(sharedPath, managedPath);
  if (claudeStateSignatures.get(managedPath) === signature) return;
  writeClaudeSharedState(sharedPath, managedPath);
  claudeStateSignatures.set(managedPath, claudeStateSignature(sharedPath, managedPath));
}

const claudeStateSignatures = new Map<string, string>();

function claudeStateSignature(sharedPath: string, managedPath: string): string {
  return [sharedPath, managedPath]
    .map((path) => {
      const state = statOptional(path);
      return state ? `${state.mtimeMs}:${state.size}` : 'missing';
    })
    .join('|');
}

function writeClaudeSharedState(sharedPath: string, managedPath: string): void {
  const shared = readJsonObject(sharedPath);
  const current = readJsonObject(managedPath);
  if (!shared && !current) return;
  const next: Record<string, unknown> = { ...current };
  for (const key of CLAUDE_SHARED_STATE_KEYS) {
    if (shared && key in shared) next[key] = shared[key];
    else delete next[key];
  }
  const sharedProjects = asRecord(shared?.projects);
  if (sharedProjects) {
    const projects: Record<string, unknown> = { ...asRecord(next.projects) };
    for (const [path, value] of Object.entries(sharedProjects)) {
      const sharedProject = asRecord(value);
      if (!sharedProject) continue;
      const project: Record<string, unknown> = { ...asRecord(projects[path]) };
      for (const key of CLAUDE_SHARED_PROJECT_KEYS)
        if (key in sharedProject) project[key] = sharedProject[key];
      projects[path] = project;
    }
    next.projects = projects;
  }
  const serialized = JSON.stringify(next, null, 2);
  if (current && JSON.stringify(current, null, 2) === serialized) return;
  const temporary = `${managedPath}.${process.pid}.${randomUUID()}.tmp`;
  writeFileSync(temporary, serialized, { encoding: 'utf8', mode: 0o600 });
  renameSync(temporary, managedPath);
}

function throwIfLoginAborted(signal: AbortSignal): void {
  if (signal.aborted)
    throw new ProviderAccountLoginError('cancelled', 'Provider sign-in was cancelled.');
}

function readOptionalFile(path: string): string | null | undefined {
  try {
    return readFileSync(path, 'utf8');
  } catch (error) {
    return isDefinitiveAbsence(error) ? null : undefined;
  }
}

function writeCredentialFile(path: string, contents: string): void {
  const temporary = `${path}.${process.pid}.${randomUUID()}.tmp`;
  writeFileSync(temporary, contents, { encoding: 'utf8', mode: 0o600 });
  renameSync(temporary, path);
}

function credentialChanged(
  initial: string | null | undefined,
  current: string | null | undefined,
): boolean {
  return initial !== undefined && current !== undefined && current !== null && current !== initial;
}

async function readClaudeCredentialFingerprint(
  authPath: string,
): Promise<string | null | undefined> {
  const credentialFile = readOptionalFile(join(authPath, '.credentials.json'));
  if (credentialFile === undefined) return undefined;
  const scopedCredential = await readClaudeKeychainCredential(authPath);
  if (credentialFile === null && scopedCredential === null) return null;
  return createHash('sha256')
    .update(JSON.stringify([credentialFile, scopedCredential]))
    .digest('hex');
}

async function hasClaudeCredential(authPath: string): Promise<boolean> {
  if (existsSync(join(authPath, '.credentials.json'))) return true;
  const found = await Promise.all(claudeKeychainServices(authPath).map(keychainItemExists));
  return found.includes(true);
}

/** Reports the system default identity from local files without launching the Provider CLI. */
async function readSystemAccount(
  config: SupportedProviderConfig,
): Promise<ProviderSystemAccountSummary> {
  try {
    if (config.kind === 'codex') {
      const home = sharedCodexHome(config);
      if (!existsSync(join(home, 'auth.json')))
        return { authStatus: 'unknown', email: null, label: null };
      const identity = readCodexIdentity(home);
      return {
        authStatus: 'authenticated',
        email: validEmail(identity?.email),
        label: identity?.workspaceName ?? identity?.organizationName ?? null,
      };
    }
    const configDir = sharedClaudeConfigDir(config);
    const oauth = asRecord(readJsonObject(sharedClaudeStatePath(config))?.oauthAccount);
    const authenticated =
      existsSync(join(configDir, '.credentials.json')) ||
      (await keychainItemExists(systemClaudeKeychainService(config)));
    return {
      authStatus: authenticated ? 'authenticated' : 'unknown',
      email: authenticated
        ? validEmail(readString(oauth, 'emailAddress') ?? readString(oauth, 'email'))
        : null,
      label: authenticated ? readString(oauth, 'organizationName') : null,
    };
  } catch {
    return { authStatus: 'unknown', email: null, label: null };
  }
}

function validEmail(value: string | null | undefined): string | null {
  return value && /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value) && value.length <= 320 ? value : null;
}

function removeLinkEntry(path: string): void {
  try {
    unlinkSync(path);
  } catch (error) {
    if (process.platform !== 'win32') throw error;
    rmdirSync(path);
  }
}

function isExpectedManagedPath(
  root: string,
  config: SupportedProviderConfig,
  accountId: ProviderAccountId,
  candidate: string,
): boolean {
  const expected = resolve(root, config.kind, config.instanceId, accountId, 'auth');
  const actual = resolve(candidate);
  return process.platform === 'win32'
    ? actual.toLowerCase() === expected.toLowerCase()
    : actual === expected;
}

function readCodexIdentity(authPath: string): ProviderAccountIdentity | null {
  const auth = readJsonObject(join(authPath, 'auth.json'));
  const tokens = asRecord(auth?.tokens);
  const claims = decodeJwt(readString(tokens, 'id_token'));
  const accessClaims = decodeJwt(readString(tokens, 'access_token'));
  const accountClaims = asRecord(claims?.['https://api.openai.com/auth']);
  const accessAccountClaims = asRecord(accessClaims?.['https://api.openai.com/auth']);
  const email =
    readString(auth, 'email') ?? readString(claims, 'email') ?? readString(accessClaims, 'email');
  if (!email) return null;
  return {
    email,
    organizationId:
      readString(claims, 'organization_id') ??
      readString(accountClaims, 'organization_id') ??
      readString(accessAccountClaims, 'organization_id'),
    organizationName:
      readString(claims, 'organization_name') ??
      readString(accountClaims, 'organization_name') ??
      readString(accessAccountClaims, 'organization_name'),
    workspaceId:
      readString(auth, 'account_id') ??
      readString(claims, 'chatgpt_account_id') ??
      readString(accountClaims, 'chatgpt_account_id') ??
      readString(accessClaims, 'chatgpt_account_id') ??
      readString(accessAccountClaims, 'chatgpt_account_id'),
    workspaceName:
      readString(claims, 'workspace_name') ??
      readString(accountClaims, 'workspace_name') ??
      readString(accessAccountClaims, 'workspace_name'),
  };
}

function readClaudeIdentity(statusOutput: string, authPath: string): ProviderAccountIdentity {
  const status = parseJsonObject(statusOutput);
  const config = readFirstJsonObject([
    join(authPath, '.claude.json'),
    join(authPath, '.config.json'),
  ]);
  const oauth = asRecord(config?.oauthAccount);
  const credentials = readJsonObject(join(authPath, '.credentials.json'));
  const credentialOauth = asRecord(credentials?.claudeAiOauth);
  const email =
    // Newer CLIs nest identity under `account`, matching the Provider probe's status parser.
    readString(asRecord(status?.account), 'email') ??
    readString(status, 'email') ??
    readString(oauth, 'emailAddress') ??
    readString(oauth, 'email') ??
    readString(credentialOauth, 'email');
  if (!email) throw new Error('Claude login completed, but the account email was unavailable.');
  return {
    email,
    organizationId:
      readString(status, 'organizationUuid') ??
      readString(status, 'organizationId') ??
      readString(oauth, 'organizationUuid') ??
      readString(oauth, 'organizationId'),
    organizationName:
      readString(status, 'organizationName') ?? readString(oauth, 'organizationName'),
    workspaceId: null,
    workspaceName: null,
  };
}

function readFirstJsonObject(paths: string[]): Record<string, unknown> | null {
  for (const path of paths) {
    const value = readJsonObject(path);
    if (value) return value;
  }
  return null;
}

function readJsonObject(path: string): Record<string, unknown> | null {
  if (!existsSync(path)) return null;
  try {
    return parseJsonObject(readFileSync(path, 'utf8'));
  } catch {
    return null;
  }
}

function parseJsonObject(value: string): Record<string, unknown> | null {
  try {
    return asRecord(JSON.parse(value));
  } catch {
    return null;
  }
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

function readString(value: Record<string, unknown> | null, key: string): string | null {
  const candidate = value?.[key];
  return typeof candidate === 'string' && candidate.trim() ? candidate.trim() : null;
}

function decodeJwt(value: string | null): Record<string, unknown> | null {
  const payload = value?.split('.')[1];
  if (!payload) return null;
  try {
    return asRecord(JSON.parse(Buffer.from(payload, 'base64url').toString('utf8')));
  } catch {
    return null;
  }
}

function runCommand(program: string, args: string[], options: CommandOptions): Promise<string> {
  return new Promise((resolvePromise, rejectPromise) => {
    const visibleConsole =
      process.platform === 'win32' &&
      options.interactive === true &&
      !process.env.HEARTH_REMOTE_RELAY;
    const invocation = visibleConsole
      ? {
          program: process.env.ComSpec || 'cmd.exe',
          args: [
            '/d',
            '/s',
            '/c',
            `start "" /wait ${[program, ...args].map(windowsCommandQuote).join(' ')}`,
          ],
        }
      : { program, args };
    const child = spawn(invocation.program, invocation.args, {
      env: options.env,
      detached: process.platform !== 'win32',
      windowsHide: !visibleConsole,
      windowsVerbatimArguments: visibleConsole,
      stdio: visibleConsole
        ? 'inherit'
        : options.interactive
          ? ['pipe', 'pipe', 'pipe']
          : ['ignore', 'pipe', 'pipe'],
    });
    options.onInput?.((value) => {
      if (child.stdin?.writable) child.stdin.write(value);
    });
    child.stdin?.on('error', () => undefined);
    let output = '';
    let settled = false;
    const append = (chunk: Buffer | string): void => {
      if (settled) return;
      output = `${output}${chunk.toString()}`.slice(-MAX_COMMAND_OUTPUT);
      options.onOutput?.(output);
    };
    child.stdout?.on('data', append);
    child.stderr?.on('data', append);
    let credentialObserved = false;
    let probing = false;
    let completionExitGrace: NodeJS.Timeout | undefined;
    const timeout = setTimeout(() => {
      finish(
        options.interactive
          ? new ProviderAccountLoginError('timed_out', 'Provider sign-in took too long.')
          : new Error('Provider command took too long.'),
      );
    }, options.timeoutMs);
    const observeCredential = (): void => {
      if (settled || credentialObserved) return;
      credentialObserved = true;
      clearTimeout(timeout);
      if (completionProbe) clearInterval(completionProbe);
      completionExitGrace = setTimeout(() => {
        terminate(child);
        finish(undefined, 0);
      }, options.completionExitGraceMs ?? 5_000);
    };
    const completionProbe = options.completionProbe
      ? setInterval(() => {
          if (settled || credentialObserved || probing) return;
          probing = true;
          Promise.resolve()
            .then(() => options.completionProbe?.())
            .then(
              (observed) => {
                if (observed) observeCredential();
              },
              () => undefined,
            )
            .finally(() => {
              probing = false;
            });
        }, options.completionProbeIntervalMs ?? 1_000)
      : undefined;
    const abort = (): void =>
      finish(new ProviderAccountLoginError('cancelled', 'Provider sign-in was cancelled.'));
    const finish = (error?: Error, code?: number | null): void => {
      if (settled) return;
      settled = true;
      options.onInput?.(undefined);
      clearTimeout(timeout);
      if (completionProbe) clearInterval(completionProbe);
      if (completionExitGrace) clearTimeout(completionExitGrace);
      options.signal?.removeEventListener('abort', abort);
      if (error) {
        terminate(child);
        rejectPromise(error);
      } else if (code === 0 || credentialObserved) resolvePromise(output);
      else rejectPromise(new Error(output.trim() || `Provider command exited with code ${code}.`));
    };
    child.once('error', (error) => finish(error));
    child.once('close', (code) => finish(undefined, code));
    if (options.signal?.aborted) abort();
    else options.signal?.addEventListener('abort', abort, { once: true });
  });
}

function terminate(child: ChildProcess): void {
  if (child.exitCode !== null) return;
  try {
    if (process.platform === 'win32' && child.pid) {
      spawnSync('taskkill.exe', ['/pid', String(child.pid), '/t', '/f'], {
        windowsHide: true,
        timeout: 5_000,
      });
    } else if (child.pid) process.kill(-child.pid, 'SIGTERM');
    else child.kill('SIGTERM');
  } catch {
    try {
      child.kill('SIGKILL');
    } catch {
      // The process may have exited between the state check and the signal.
    }
  }
}

function windowsCommandQuote(value: string): string {
  return `"${value.replaceAll('"', '""')}"`;
}

async function readManagedAuthSnapshot(
  provider: 'codex' | 'claude',
  authPath: string,
): Promise<ManagedAuthSnapshot> {
  const names =
    provider === 'codex' ? ['auth.json'] : ['.credentials.json', '.claude.json', '.config.json'];
  return {
    files: new Map(
      names.map((name) => {
        const path = join(authPath, name);
        return [name, readOptionalFile(path) ?? null];
      }),
    ),
    claudeKeychain: provider === 'claude' ? await readClaudeKeychainCredential(authPath) : null,
  };
}

async function restoreManagedAuthSnapshot(
  provider: 'codex' | 'claude',
  authPath: string,
  snapshot: ManagedAuthSnapshot,
): Promise<void> {
  for (const [name, contents] of snapshot.files) {
    const path = join(authPath, name);
    if (contents === null) rmSync(path, { force: true });
    else writeFileSync(path, contents, { encoding: 'utf8', mode: 0o600 });
  }
  if (provider === 'claude') {
    if (snapshot.claudeKeychain === null) await deleteClaudeKeychainCredential(authPath);
    else await writeClaudeKeychainCredential(authPath, snapshot.claudeKeychain);
  }
}

/** Mirrors Claude's Keychain naming: a hash of the exact NFC-normalized configuration path. */
function claudeKeychainServiceFor(path: string): string {
  return `${LEGACY_CLAUDE_KEYCHAIN_SERVICE}-${createHash('sha256')
    .update(path.normalize('NFC'))
    .digest('hex')
    .slice(0, 8)}`;
}

function claudeKeychainServices(authPath: string): string[] {
  if (process.platform !== 'darwin') return [];
  const paths = [authPath];
  try {
    const canonical = realpathSync(authPath);
    if (canonical !== authPath) paths.push(canonical);
  } catch {
    // The raw path remains valid while cleaning up an incomplete login.
  }
  return [...new Set(paths.map(claudeKeychainServiceFor))];
}

function systemClaudeKeychainService(config: ProviderInstanceConfig): string {
  const inherited = inheritedClaudeConfigDir(config);
  return inherited ? claudeKeychainServiceFor(inherited) : LEGACY_CLAUDE_KEYCHAIN_SERVICE;
}

function claudeKeychainUser(): string {
  const fallback = 'claude-code-user';
  let value = process.env.USER || process.env.USERNAME;
  if (!value) {
    try {
      value = userInfo().username;
    } catch {
      return fallback;
    }
  }
  return /^[a-zA-Z0-9._-]+$/.test(value) ? value : fallback;
}

async function readClaudeKeychainCredential(authPath: string): Promise<string | null> {
  for (const service of claudeKeychainServices(authPath)) {
    const credential = await readKeychainCredential(service);
    if (credential) return credential;
  }
  return null;
}

async function writeClaudeKeychainCredential(authPath: string, credential: string): Promise<void> {
  const [service] = claudeKeychainServices(authPath);
  if (service) await writeKeychainCredential(service, credential);
}

async function deleteClaudeKeychainCredential(authPath: string): Promise<void> {
  for (const service of claudeKeychainServices(authPath))
    await runSecurity(['delete-generic-password', '-s', service, '-a', claudeKeychainUser()]);
}

async function keychainItemExists(service: string): Promise<boolean> {
  if (process.platform !== 'darwin') return false;
  const result = await runSecurity(['find-generic-password', '-s', service]);
  return result.status === 0;
}

async function readKeychainCredential(service: string): Promise<string | null> {
  if (process.platform !== 'darwin') return null;
  const result = await runSecurity([
    'find-generic-password',
    '-s',
    service,
    '-a',
    claudeKeychainUser(),
    '-w',
  ]);
  return result.status === 0 && result.stdout.trim() ? result.stdout.trim() : null;
}

/** Writes through `security -i` so the secret never appears in any process argument list. */
async function writeKeychainCredential(service: string, credential: string): Promise<void> {
  if (process.platform !== 'darwin') return;
  if (/[\r\n]/.test(credential)) throw new Error('Could not restore managed Claude credentials.');
  const command = [
    'add-generic-password',
    '-U',
    '-s',
    securityQuote(service),
    '-a',
    securityQuote(claudeKeychainUser()),
    '-w',
    securityQuote(credential),
  ].join(' ');
  const result = await runSecurity(['-i'], `${command}\n`);
  if (result.status !== 0) throw new Error('Could not restore managed Claude credentials.');
}

function securityQuote(value: string): string {
  return `"${value.replaceAll('\\', '\\\\').replaceAll('"', '\\"')}"`;
}

function runSecurity(
  args: string[],
  input?: string,
): Promise<{ status: number | null; stdout: string }> {
  return new Promise((resolvePromise) => {
    if (process.platform !== 'darwin') {
      resolvePromise({ status: null, stdout: '' });
      return;
    }
    const child = spawn('/usr/bin/security', args, {
      stdio: [input === undefined ? 'ignore' : 'pipe', 'pipe', 'ignore'],
    });
    let stdout = '';
    const timer = setTimeout(() => child.kill('SIGKILL'), KEYCHAIN_TIMEOUT_MS);
    child.stdout?.on('data', (chunk: Buffer) => {
      stdout += chunk.toString('utf8');
    });
    child.once('error', () => {
      clearTimeout(timer);
      resolvePromise({ status: null, stdout: '' });
    });
    child.once('close', (status) => {
      clearTimeout(timer);
      resolvePromise({ status, stdout });
    });
    if (input !== undefined) child.stdin?.end(input);
  });
}
