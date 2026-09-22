import { execFile, spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { constants } from 'node:fs';
import { access, readFile, realpath } from 'node:fs/promises';
import { homedir } from 'node:os';
import { delimiter, isAbsolute, join, resolve } from 'node:path';
import { promisify } from 'node:util';

import {
  ProviderMaintenancePreviewSchema,
  ProviderMaintenanceResolutionIdSchema,
  ProviderMaintenanceResultSchema,
  type ProviderInstanceConfig,
  type ProviderMaintenanceAction,
  type ProviderMaintenanceInfo,
  type ProviderMaintenancePrepareInput,
  type ProviderMaintenanceResolutionId,
} from '@hearth/contracts';

import { HearthRuntimeError } from './errors.ts';
import { providerEnvironment } from './providers/shared.ts';

const execFileAsync = promisify(execFile);
const RESOLUTION_TTL_MS = 60_000;
const MAINTENANCE_TIMEOUT_MS = 10 * 60_000;
const MAINTENANCE_OUTPUT_LIMIT = 10 * 1024;
const INSTALLER_DOWNLOAD_LIMIT = 2 * 1024 * 1024;
const INSTALLER_DOWNLOAD_TIMEOUT_MS = 30_000;
const DISCOVERY_TIMEOUT_MS = 4_000;
const DISCOVERY_CACHE_TTL_MS = 60 * 60_000;

type PackageManager = ProviderMaintenanceInfo['methods'][number]['packageManager'];

interface MaintenanceCommand {
  id: string;
  label: string;
  packageManager: PackageManager;
  actions: readonly ProviderMaintenanceAction[];
  command: string;
  args: readonly string[];
  commandPreview?: string;
  scriptUrl?: string;
  targetVersion?: string;
  releaseTag?: 'latest' | 'stable';
  direct: boolean;
  unavailableReason?: string;
}

interface MaintenanceResolution {
  expiresAt: number;
  input: ProviderMaintenancePrepareInput;
  command: MaintenanceCommand;
  kind: ProviderInstanceConfig['kind'];
  configFingerprint: string;
}

interface MaintenanceDiscovery {
  fingerprint: string;
  currentVersion: string | null;
  command: MaintenanceCommand;
  latestVersion: string | null;
  expiresAt: number;
}

export const PACKAGE_NAMES: Record<ProviderInstanceConfig['kind'], string> = {
  codex: '@openai/codex',
  claude: '@anthropic-ai/claude-code',
  opencode: 'opencode-ai',
  pi: '@earendil-works/pi-coding-agent',
};

function packageCommand(
  kind: ProviderInstanceConfig['kind'],
  manager: 'npm' | 'bun',
  action: ProviderMaintenanceAction,
): MaintenanceCommand {
  const packageName = PACKAGE_NAMES[kind];
  return manager === 'npm'
    ? {
        id: `${action}-npm-global`,
        label: 'npm',
        packageManager: 'npm',
        actions: [action],
        command: 'npm',
        args: ['install', '--global', packageName],
        direct: true,
      }
    : {
        id: `${action}-bun-global`,
        label: 'Bun',
        packageManager: 'bun',
        actions: [action],
        command: 'bun',
        args: ['add', '--global', packageName],
        direct: true,
      };
}

function nativeCommand(config: ProviderInstanceConfig, subcommand: string): MaintenanceCommand {
  return {
    id: 'update-official',
    label: config.displayName,
    packageManager: 'native',
    actions: ['update'],
    command: config.binaryPath,
    args: [subcommand],
    direct: true,
  };
}

function managerPackageCommand(
  config: ProviderInstanceConfig,
  manager: 'npm' | 'bun' | 'pnpm' | 'yarn',
  packageName: string,
): MaintenanceCommand {
  const definitions = {
    npm: { label: 'npm', command: 'npm', args: ['install', '--global', packageName] },
    bun: { label: 'Bun', command: 'bun', args: ['add', '--global', packageName] },
    pnpm: { label: 'pnpm', command: 'pnpm', args: ['add', '--global', packageName] },
    yarn: { label: 'Yarn', command: 'yarn', args: ['global', 'add', packageName] },
  } as const;
  return {
    id: 'update-official',
    packageManager: manager,
    actions: ['update'],
    direct: true,
    ...definitions[manager],
  };
}

function manualCommand(manager: 'apt' | 'dnf' | 'apk', commandPreview: string): MaintenanceCommand {
  return {
    id: 'update-manual',
    label: manager,
    packageManager: manager,
    actions: ['update'],
    command: manager,
    args: [],
    commandPreview,
    direct: false,
  };
}

/** Owns channel discovery, short-lived confirmations, and serialized update execution. */
export class ProviderMaintenanceManager {
  private readonly resolutions = new Map<ProviderMaintenanceResolutionId, MaintenanceResolution>();
  private readonly managerTails = new Map<string, Promise<void>>();
  private readonly discoveries = new Map<string, MaintenanceDiscovery>();
  private readonly checking = new Set<string>();

  constructor(
    private readonly getConfig: (instanceId: string) => ProviderInstanceConfig | undefined,
  ) {}

  info(config: ProviderInstanceConfig, currentVersion: string | null): ProviderMaintenanceInfo {
    const current = normalizeVersion(currentVersion);
    const discovery = this.currentDiscovery(config, current);
    const command = discovery?.command ?? this.fallbackUpdateCommand(config);
    const latestVersion = discovery?.latestVersion ?? null;
    const methods = current
      ? [this.publicMethod(command)]
      : [
          packageCommand(config.kind, 'npm', 'install'),
          packageCommand(config.kind, 'bun', 'install'),
        ].map((candidate) => this.publicMethod(candidate));
    return {
      methods,
      latestVersion,
      updateAvailable: Boolean(
        current && latestVersion && compareVersions(latestVersion, current) > 0,
      ),
      checking: this.checking.has(config.instanceId),
    };
  }

  /** Refreshes install-source and release-channel data for one Provider instance. */
  async refresh(config: ProviderInstanceConfig, currentVersion: string | null): Promise<void> {
    const current = normalizeVersion(currentVersion);
    const cached = this.currentDiscovery(config, current);
    if (cached && cached.expiresAt > Date.now()) return;
    this.checking.add(config.instanceId);
    try {
      const command = await this.resolveUpdateCommand(config);
      const latestVersion = await this.latestVersion(config, command).catch(
        () => cached?.latestVersion ?? null,
      );
      this.discoveries.set(config.instanceId, {
        fingerprint: this.fingerprint(config),
        currentVersion: current,
        command,
        latestVersion,
        expiresAt: Date.now() + DISCOVERY_CACHE_TTL_MS,
      });
    } catch {
      // Installation-channel discovery is ancillary and must not break Provider status refresh.
    } finally {
      this.checking.delete(config.instanceId);
    }
  }

  invalidate(instanceId: string): void {
    this.discoveries.delete(instanceId);
  }

  /** Resolves an allowlisted method into a one-time command preview. */
  async prepare(input: ProviderMaintenancePrepareInput) {
    const config = this.getConfig(input.instanceId);
    if (!config)
      throw new HearthRuntimeError(
        'PROVIDER_NOT_FOUND',
        `Provider instance ${input.instanceId} is not configured.`,
      );
    if (!config.enabled)
      throw new HearthRuntimeError(
        'PROVIDER_DISABLED',
        'Enable the Provider before running maintenance.',
      );
    const command =
      input.action === 'install'
        ? [
            packageCommand(config.kind, 'npm', 'install'),
            packageCommand(config.kind, 'bun', 'install'),
          ].find((candidate) => candidate.id === input.methodId)
        : input.methodId === 'update-official'
          ? await this.resolveUpdateCommand(config)
          : undefined;
    if (!command || !command.actions.includes(input.action))
      throw new HearthRuntimeError(
        'INVALID_PROVIDER_MAINTENANCE',
        'The selected Provider maintenance method is unavailable.',
      );
    if (!command.direct)
      throw new HearthRuntimeError(
        'PROVIDER_MAINTENANCE_MANUAL',
        command.unavailableReason ?? 'Run this update manually.',
      );
    const resolutionId = ProviderMaintenanceResolutionIdSchema.parse(randomUUID());
    const expiresAt = Date.now() + RESOLUTION_TTL_MS;
    this.resolutions.set(resolutionId, {
      expiresAt,
      input,
      command,
      kind: config.kind,
      configFingerprint: this.fingerprint(config),
    });
    const cleanup = setTimeout(() => this.resolutions.delete(resolutionId), RESOLUTION_TTL_MS);
    cleanup.unref();
    return ProviderMaintenancePreviewSchema.parse({
      resolutionId,
      instanceId: input.instanceId,
      action: input.action,
      methodLabel: command.label,
      commandPreview: this.preview(command),
      expiresAt: new Date(expiresAt).toISOString(),
    });
  }

  /** Revalidates and executes one confirmed maintenance resolution exactly once. */
  async execute(resolutionId: ProviderMaintenanceResolutionId) {
    const resolution = this.resolutions.get(resolutionId);
    this.resolutions.delete(resolutionId);
    if (!resolution || resolution.expiresAt < Date.now())
      throw new HearthRuntimeError(
        'PROVIDER_MAINTENANCE_EXPIRED',
        'The Provider maintenance confirmation expired.',
      );
    const config = this.getConfig(resolution.input.instanceId);
    if (
      !config ||
      config.kind !== resolution.kind ||
      this.fingerprint(config) !== resolution.configFingerprint
    ) {
      throw new HearthRuntimeError(
        'PROVIDER_MAINTENANCE_STALE',
        'The Provider configuration changed before maintenance started.',
      );
    }
    if (!config.enabled)
      throw new HearthRuntimeError(
        'PROVIDER_DISABLED',
        'Enable the Provider before running maintenance.',
      );
    const result = await this.serialize(resolution.command.packageManager, async () => {
      try {
        return resolution.command.scriptUrl
          ? await this.executeInstallerScript(resolution.command, config)
          : await execFileAsync(resolution.command.command, [...resolution.command.args], {
              env: providerEnvironment(config),
              timeout: MAINTENANCE_TIMEOUT_MS,
              maxBuffer: MAINTENANCE_OUTPUT_LIMIT,
              windowsHide: true,
            });
      } catch (error) {
        const record = error as { message?: string; stderr?: string };
        throw new HearthRuntimeError(
          'PROVIDER_MAINTENANCE_FAILED',
          String(record.stderr || record.message || 'Provider maintenance failed.').slice(
            0,
            MAINTENANCE_OUTPUT_LIMIT,
          ),
          true,
          config.kind,
        );
      }
    });
    this.invalidate(config.instanceId);
    return ProviderMaintenanceResultSchema.parse({
      instanceId: config.instanceId,
      action: resolution.input.action,
      stdout: String(result.stdout).slice(0, MAINTENANCE_OUTPUT_LIMIT),
      stderr: String(result.stderr).slice(0, MAINTENANCE_OUTPUT_LIMIT),
    });
  }

  private publicMethod(command: MaintenanceCommand): ProviderMaintenanceInfo['methods'][number] {
    return {
      id: command.id,
      label: command.label,
      packageManager: command.packageManager,
      actions: [...command.actions],
      direct: command.direct,
      ...(!command.direct ? { commandPreview: this.preview(command) } : {}),
      ...(command.unavailableReason ? { unavailableReason: command.unavailableReason } : {}),
    };
  }

  private currentDiscovery(
    config: ProviderInstanceConfig,
    currentVersion: string | null,
  ): MaintenanceDiscovery | undefined {
    const discovery = this.discoveries.get(config.instanceId);
    return discovery?.fingerprint === this.fingerprint(config) &&
      discovery.currentVersion === currentVersion
      ? discovery
      : undefined;
  }

  private fingerprint(config: ProviderInstanceConfig): string {
    return JSON.stringify([
      config.kind,
      config.binaryPath,
      config.homePath ?? null,
      config.shadowHomePath ?? null,
      config.agentDir ?? null,
      config.environmentVariables,
      config.enabled,
    ]);
  }

  private fallbackUpdateCommand(config: ProviderInstanceConfig): MaintenanceCommand {
    return nativeCommand(config, config.kind === 'opencode' ? 'upgrade' : 'update');
  }

  private async resolveUpdateCommand(config: ProviderInstanceConfig): Promise<MaintenanceCommand> {
    if (config.kind === 'pi') return nativeCommand(config, 'update');
    const executable = await resolveExecutable(config.binaryPath, providerEnvironment(config));
    const normalized = executable.replaceAll('\\', '/').toLowerCase();
    if (config.kind === 'opencode') {
      if (normalized.includes('/cellar/opencode/')) {
        return {
          id: 'update-official',
          label: 'Homebrew',
          packageManager: 'homebrew',
          actions: ['update'],
          command: 'brew',
          args: ['upgrade', 'opencode'],
          direct: true,
        };
      }
      const nodeManager = detectNodeManager(normalized, PACKAGE_NAMES.opencode);
      if (nodeManager) return managerPackageCommand(config, nodeManager, PACKAGE_NAMES.opencode);
      if (normalized.includes('/.opencode/bin/opencode')) {
        const targetVersion = await latestPackageVersion(PACKAGE_NAMES.opencode);
        return {
          id: 'update-official',
          label: 'OpenCode installer',
          packageManager: 'standalone',
          actions: ['update'],
          command: 'bash',
          args: ['-s', '--', '--version', targetVersion, '--no-modify-path'],
          commandPreview: `curl -fsSL https://opencode.ai/install | bash -s -- --version ${targetVersion} --no-modify-path`,
          scriptUrl: 'https://opencode.ai/install',
          targetVersion,
          direct: true,
        };
      }
      return nativeCommand(config, 'upgrade');
    }
    if (config.kind === 'codex') {
      if (normalized.includes('/caskroom/codex/'))
        return {
          id: 'update-official',
          label: 'Homebrew',
          packageManager: 'homebrew',
          actions: ['update'],
          command: 'brew',
          args: ['upgrade', '--cask', 'codex'],
          direct: true,
        };
      const nodeManager = detectNodeManager(normalized, PACKAGE_NAMES.codex);
      if (nodeManager) return managerPackageCommand(config, nodeManager, PACKAGE_NAMES.codex);
      if (
        normalized.includes('/.local/bin/codex') ||
        normalized.includes('/programs/openai/codex/') ||
        normalized.includes('/packages/standalone/')
      )
        return this.codexStandaloneCommand();
      return nativeCommand(config, 'update');
    }
    const claudeCask = normalized.includes('/caskroom/claude-code@latest/')
      ? 'claude-code@latest'
      : normalized.includes('/caskroom/claude-code/')
        ? 'claude-code'
        : undefined;
    if (claudeCask)
      return {
        id: 'update-official',
        label: 'Homebrew',
        packageManager: 'homebrew',
        actions: ['update'],
        command: 'brew',
        args: ['upgrade', '--cask', claudeCask],
        direct: true,
      };
    const nodeManager = detectNodeManager(normalized, PACKAGE_NAMES.claude);
    if (nodeManager) {
      const releaseTag = await claudeReleaseChannel(config);
      return {
        ...managerPackageCommand(config, nodeManager, `${PACKAGE_NAMES.claude}@${releaseTag}`),
        releaseTag,
      };
    }
    if (
      process.platform === 'win32' &&
      (await commandSucceeds('winget', ['list', '--id', 'Anthropic.ClaudeCode', '--exact'], config))
    ) {
      return {
        id: 'update-official',
        label: 'WinGet',
        packageManager: 'winget',
        actions: ['update'],
        command: 'winget',
        args: ['upgrade', '--id', 'Anthropic.ClaudeCode', '--exact'],
        direct: true,
      };
    }
    if (await ownsPackage('dpkg-query', ['--search', executable], 'claude-code', config))
      return manualCommand('apt', 'sudo apt update && sudo apt upgrade claude-code');
    if (
      await ownsPackage(
        'rpm',
        ['-qf', executable, '--queryformat', '%{NAME}'],
        'claude-code',
        config,
      )
    )
      return manualCommand('dnf', 'sudo dnf upgrade claude-code');
    if (await ownsPackage('apk', ['info', '--who-owns', executable], 'claude-code', config))
      return manualCommand('apk', 'sudo apk update && sudo apk upgrade claude-code');
    return nativeCommand(config, 'update');
  }

  private codexStandaloneCommand(): MaintenanceCommand {
    if (process.platform === 'win32') {
      return {
        id: 'update-official',
        label: 'Codex installer',
        packageManager: 'standalone',
        actions: ['update'],
        command: 'powershell',
        args: [
          '-ExecutionPolicy',
          'ByPass',
          '-Command',
          'irm https://chatgpt.com/codex/install.ps1 | iex',
        ],
        commandPreview:
          'powershell -ExecutionPolicy ByPass -c "irm https://chatgpt.com/codex/install.ps1 | iex"',
        direct: true,
      };
    }
    return {
      id: 'update-official',
      label: 'Codex installer',
      packageManager: 'standalone',
      actions: ['update'],
      command: 'sh',
      args: [],
      commandPreview: 'curl -fsSL https://chatgpt.com/codex/install.sh | sh',
      scriptUrl: 'https://chatgpt.com/codex/install.sh',
      direct: true,
    };
  }

  private async latestVersion(
    config: ProviderInstanceConfig,
    command: MaintenanceCommand,
  ): Promise<string | null> {
    if (config.kind === 'pi') {
      const body = (await fetchJson('https://pi.dev/api/latest-version')) as { version?: unknown };
      return typeof body.version === 'string' ? body.version : null;
    }
    if (command.packageManager === 'homebrew') {
      const packageName =
        command.args.at(-1) ?? (config.kind === 'codex' ? 'codex' : 'claude-code');
      const cask = command.args.includes('--cask');
      const output = await probeCommand(
        'brew',
        ['info', '--json=v2', ...(cask ? ['--cask'] : []), packageName],
        config,
      );
      const body = JSON.parse(output) as {
        casks?: Array<{ version?: unknown }>;
        formulae?: Array<{ versions?: { stable?: unknown } }>;
      };
      const version = cask ? body.casks?.[0]?.version : body.formulae?.[0]?.versions?.stable;
      return typeof version === 'string' ? version : null;
    }
    if (config.kind === 'opencode') {
      if (command.targetVersion) return command.targetVersion;
      return latestPackageVersion(PACKAGE_NAMES.opencode);
    }
    if (command.packageManager === 'apt')
      return parseCandidateVersion(
        await probeCommand('apt-cache', ['policy', 'claude-code'], config),
      );
    if (command.packageManager === 'dnf')
      return parseLabeledVersion(
        await probeCommand('dnf', ['info', 'claude-code'], config),
        'Version',
      );
    if (command.packageManager === 'apk') return null;
    const tag =
      command.releaseTag ??
      (config.kind === 'claude' ? await claudeReleaseChannel(config) : 'latest');
    const body = (await fetchJson(
      `https://registry.npmjs.org/${encodeURIComponent(PACKAGE_NAMES[config.kind])}/${tag}`,
    )) as { version?: unknown };
    return typeof body.version === 'string' ? body.version : null;
  }

  private preview(command: MaintenanceCommand): string {
    return (
      command.commandPreview ??
      [command.command, ...command.args].map(quotePreviewArgument).join(' ')
    );
  }

  private async executeInstallerScript(
    command: MaintenanceCommand,
    config: ProviderInstanceConfig,
  ): Promise<{ stdout: string; stderr: string }> {
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), INSTALLER_DOWNLOAD_TIMEOUT_MS);
    let body: Buffer;
    try {
      const response = await fetch(command.scriptUrl!, {
        redirect: 'follow',
        signal: controller.signal,
      });
      if (!response.ok) throw new Error(`Installer download failed with HTTP ${response.status}.`);
      const declaredSize = Number(response.headers.get('content-length'));
      if (Number.isFinite(declaredSize) && declaredSize > INSTALLER_DOWNLOAD_LIMIT)
        throw new Error('Installer script exceeded the allowed size.');
      if (!response.body) throw new Error('Installer download returned an empty response.');
      const reader = response.body.getReader();
      const chunks: Uint8Array[] = [];
      let received = 0;
      while (true) {
        const result = await reader.read();
        if (result.done) break;
        received += result.value.byteLength;
        if (received > INSTALLER_DOWNLOAD_LIMIT) {
          controller.abort();
          await reader.cancel().catch(() => undefined);
          throw new Error('Installer script exceeded the allowed size.');
        }
        chunks.push(result.value);
      }
      body = Buffer.concat(chunks, received);
    } finally {
      clearTimeout(timeout);
      controller.abort();
    }
    return new Promise((resolveResult, reject) => {
      const child = spawn(command.command, [...command.args], {
        env: providerEnvironment(config),
        windowsHide: true,
        stdio: ['pipe', 'pipe', 'pipe'],
      });
      let stdout = '';
      let stderr = '';
      child.stdout.setEncoding('utf8').on('data', (chunk: string) => {
        stdout = `${stdout}${chunk}`.slice(-MAINTENANCE_OUTPUT_LIMIT);
      });
      child.stderr.setEncoding('utf8').on('data', (chunk: string) => {
        stderr = `${stderr}${chunk}`.slice(-MAINTENANCE_OUTPUT_LIMIT);
      });
      const timeout = setTimeout(() => child.kill(), MAINTENANCE_TIMEOUT_MS);
      child.once('error', (error) => {
        clearTimeout(timeout);
        reject(error);
      });
      child.once('exit', (code) => {
        clearTimeout(timeout);
        if (code === 0) resolveResult({ stdout, stderr });
        else reject(Object.assign(new Error(`Installer exited with ${code ?? -1}.`), { stderr }));
      });
      child.stdin.end(body);
    });
  }

  private async serialize<T>(manager: string, operation: () => Promise<T>): Promise<T> {
    const previous = this.managerTails.get(manager) ?? Promise.resolve();
    let release!: () => void;
    const queued = new Promise<void>((resolveQueue) => {
      release = resolveQueue;
    });
    const tail = previous.then(() => queued);
    this.managerTails.set(manager, tail);
    await previous;
    try {
      return await operation();
    } finally {
      release();
      if (this.managerTails.get(manager) === tail) this.managerTails.delete(manager);
    }
  }
}

async function resolveExecutable(command: string, environment: NodeJS.ProcessEnv): Promise<string> {
  if (isAbsolute(command)) return realpath(command).catch(() => resolve(command));
  const extensions =
    process.platform === 'win32' ? (environment.PATHEXT ?? '.EXE;.CMD;.BAT').split(';') : [''];
  for (const directory of (environment.PATH ?? '').split(delimiter).filter(Boolean)) {
    for (const extension of extensions) {
      const candidate = join(directory, `${command}${extension}`);
      try {
        await access(candidate, process.platform === 'win32' ? constants.F_OK : constants.X_OK);
        return await realpath(candidate).catch(() => resolve(candidate));
      } catch {
        /* Continue through PATH in launch order. */
      }
    }
  }
  return command;
}

function detectNodeManager(
  path: string,
  packageName: string,
): 'npm' | 'bun' | 'pnpm' | 'yarn' | undefined {
  if (!path.includes(packageName.toLowerCase())) return undefined;
  if (path.includes('/.bun/') || path.includes('/bun/install/')) return 'bun';
  if (path.includes('/pnpm/') || path.includes('/.pnpm/')) return 'pnpm';
  if (path.includes('/yarn/')) return 'yarn';
  return 'npm';
}

async function commandSucceeds(
  command: string,
  args: string[],
  config: ProviderInstanceConfig,
): Promise<boolean> {
  try {
    await probeCommand(command, args, config);
    return true;
  } catch {
    return false;
  }
}

async function ownsPackage(
  command: string,
  args: string[],
  expected: string,
  config: ProviderInstanceConfig,
): Promise<boolean> {
  try {
    return (await probeCommand(command, args, config)).toLowerCase().includes(expected);
  } catch {
    return false;
  }
}

async function probeCommand(
  command: string,
  args: string[],
  config: ProviderInstanceConfig,
): Promise<string> {
  const result = await execFileAsync(command, args, {
    env: providerEnvironment(config),
    timeout: DISCOVERY_TIMEOUT_MS,
    maxBuffer: MAINTENANCE_OUTPUT_LIMIT,
    windowsHide: true,
  });
  return String(result.stdout);
}

async function fetchJson(url: string): Promise<unknown> {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), DISCOVERY_TIMEOUT_MS);
  try {
    const response = await fetch(url, {
      signal: controller.signal,
      headers: { Accept: 'application/json', 'User-Agent': 'Hearth' },
    });
    if (!response.ok) throw new Error(`Version source returned HTTP ${response.status}.`);
    return await response.json();
  } finally {
    clearTimeout(timeout);
  }
}

async function latestPackageVersion(packageName: string): Promise<string> {
  const body = (await fetchJson(
    `https://registry.npmjs.org/${encodeURIComponent(packageName)}/latest`,
  )) as { version?: unknown };
  const version = typeof body.version === 'string' ? normalizeVersion(body.version) : null;
  if (!version || (body.version !== version && body.version !== `v${version}`))
    throw new Error(`Package ${packageName} did not provide a valid latest version.`);
  return version;
}

async function claudeReleaseChannel(config: ProviderInstanceConfig): Promise<'latest' | 'stable'> {
  const environment = providerEnvironment(config);
  const base = environment.HOME || homedir();
  try {
    const settings = JSON.parse(await readFile(join(base, '.claude', 'settings.json'), 'utf8')) as {
      autoUpdatesChannel?: unknown;
    };
    return settings.autoUpdatesChannel === 'stable' ? 'stable' : 'latest';
  } catch {
    return 'latest';
  }
}

function quotePreviewArgument(value: string): string {
  return /^[A-Za-z0-9@/:._=-]+$/.test(value) ? value : JSON.stringify(value);
}

export function normalizeVersion(value: string | null | undefined): string | null {
  const match = value?.match(/\d+(?:\.\d+){1,3}/);
  return match?.[0] ?? null;
}

export function compareVersions(left: string, right: string): number {
  const leftParts = left.split('.').map(Number);
  const rightParts = right.split('.').map(Number);
  for (let index = 0; index < Math.max(leftParts.length, rightParts.length); index += 1) {
    const difference = (leftParts[index] ?? 0) - (rightParts[index] ?? 0);
    if (difference !== 0) return difference;
  }
  return 0;
}

function parseCandidateVersion(output: string): string | null {
  return normalizeVersion(output.match(/^\s*Candidate:\s*(.+)$/im)?.[1]);
}

function parseLabeledVersion(output: string, label: string): string | null {
  return normalizeVersion(output.match(new RegExp(`^\\s*${label}:\\s*(.+)$`, 'mi'))?.[1]);
}
