import { execFile, spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { constants } from 'node:fs';
import { access, readFile, realpath } from 'node:fs/promises';
import { homedir } from 'node:os';
import { delimiter, dirname, isAbsolute, join, resolve } from 'node:path';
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
import { expandHome, providerEnvironment } from './providers/shared.ts';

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
  ownershipKey: string;
  environment?: NodeJS.ProcessEnv;
  homebrew?: {
    kind: 'cask' | 'formula';
    name: string;
  };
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
  command: MaintenanceCommand | null;
  latestVersion: string | null;
  expiresAt: number;
}

interface ResolvedExecutable {
  resolvedPath: string;
  realPath: string;
}

interface HomebrewOwnership {
  prefix: string;
  kind: 'cask' | 'formula';
  name: string;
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
        ownershipKey: `install:npm:${kind}`,
        direct: true,
      }
    : {
        id: `${action}-bun-global`,
        label: 'Bun',
        packageManager: 'bun',
        actions: [action],
        command: 'bun',
        args: ['add', '--global', packageName],
        ownershipKey: `install:bun:${kind}`,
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
    ownershipKey: `native:${config.kind}:${config.binaryPath}:${subcommand}`,
    direct: true,
  };
}

function managerPackageCommand(
  config: ProviderInstanceConfig,
  manager: 'npm' | 'bun' | 'pnpm' | 'yarn',
  packageName: string,
  ownershipKey = `${manager}:${config.kind}`,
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
    ownershipKey,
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
    ownershipKey: `manual:${manager}`,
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
  private readonly refreshTails = new Map<string, Promise<void>>();

  constructor(
    private readonly getConfig: (instanceId: string) => ProviderInstanceConfig | undefined,
  ) {}

  info(config: ProviderInstanceConfig, currentVersion: string | null): ProviderMaintenanceInfo {
    const current = normalizeVersion(currentVersion);
    const discovery = this.currentDiscovery(config, current);
    const command = discovery?.command ?? null;
    const latestVersion = discovery?.latestVersion ?? null;
    const methods = current
      ? command
        ? [this.publicMethod(command)]
        : []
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
  async refresh(
    config: ProviderInstanceConfig,
    currentVersion: string | null,
    options: { force?: boolean } = {},
  ): Promise<void> {
    const previous = this.refreshTails.get(config.instanceId) ?? Promise.resolve();
    const task = previous
      .catch(() => undefined)
      .then(() => this.refreshNow(config, currentVersion, options.force === true));
    this.refreshTails.set(config.instanceId, task);
    try {
      await task;
    } finally {
      if (this.refreshTails.get(config.instanceId) === task)
        this.refreshTails.delete(config.instanceId);
    }
  }

  private async refreshNow(
    config: ProviderInstanceConfig,
    currentVersion: string | null,
    force: boolean,
  ): Promise<void> {
    const current = normalizeVersion(currentVersion);
    const cached = this.currentDiscovery(config, current);
    if (!force && cached && cached.expiresAt > Date.now()) return;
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
    let command = resolution.command;
    if (resolution.input.action === 'update') {
      const currentCommand = await this.resolveUpdateCommand(config);
      if (!currentCommand || commandFingerprint(currentCommand) !== commandFingerprint(command)) {
        throw new HearthRuntimeError(
          'PROVIDER_MAINTENANCE_STALE',
          'The Provider installation changed before maintenance started.',
        );
      }
      command = currentCommand;
    }
    const result = await this.serialize(command.packageManager, async () => {
      try {
        return command.scriptUrl
          ? await this.executeInstallerScript(command, config)
          : await execFileAsync(command.command, [...command.args], {
              env: providerEnvironment(config, command.environment),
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

  private async resolveUpdateCommand(
    config: ProviderInstanceConfig,
  ): Promise<MaintenanceCommand | null> {
    if (config.kind === 'pi') return nativeCommand(config, 'update');
    const environment = providerEnvironment(config);
    const executable = await resolveExecutable(config.binaryPath, environment);
    if (!executable) return null;
    const normalized = normalizeCommandPath(executable.realPath);
    if (config.kind === 'opencode') {
      const homebrew = homebrewOwnershipFromCommandPath(executable.realPath);
      if (homebrew?.kind === 'formula' && homebrew.name.toLowerCase() === 'opencode')
        return this.homebrewCommand(config, homebrew, ['upgrade', homebrew.name]);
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
          ownershipKey: `standalone:opencode:${executable.realPath}`,
          direct: true,
        };
      }
      return nativeCommand(config, 'upgrade');
    }
    if (config.kind === 'codex') {
      const commandPaths = [executable.resolvedPath, executable.realPath].map(normalizeCommandPath);
      if (commandPaths.some((path) => path.includes('/packages/standalone/')))
        return this.codexStandaloneCommand(config, executable);
      if (commandPaths.some(isVitePlusGlobalCommandPath))
        return {
          id: 'update-official',
          label: 'Vite+',
          packageManager: 'vite-plus',
          actions: ['update'],
          command: 'vp',
          args: ['i', '-g', PACKAGE_NAMES.codex],
          ownershipKey: 'vite-plus-global:codex',
          direct: true,
        };
      if (commandPaths.some(isBunGlobalCommandPath))
        return managerPackageCommand(
          config,
          'bun',
          `${PACKAGE_NAMES.codex}@latest`,
          'bun-global:codex',
        );
      if (commandPaths.some(isPnpmGlobalCommandPath))
        return managerPackageCommand(
          config,
          'pnpm',
          `${PACKAGE_NAMES.codex}@latest`,
          'pnpm-global:codex',
        );
      const npmPrefix = await resolveNpmGlobalPrefix(executable, PACKAGE_NAMES.codex);
      if (npmPrefix)
        return {
          id: 'update-official',
          label: 'npm',
          packageManager: 'npm',
          actions: ['update'],
          command: 'npm',
          args: [
            'install',
            '--global',
            '--prefix',
            npmPrefix,
            `--allow-scripts=${PACKAGE_NAMES.codex}`,
            `${PACKAGE_NAMES.codex}@latest`,
          ],
          ownershipKey: `npm-global:${normalizeCommandPath(npmPrefix)}`,
          direct: true,
        };
      const homebrew = homebrewOwnershipFromCommandPath(executable.realPath);
      if (homebrew?.kind === 'cask' && homebrew.name.toLowerCase() === 'codex')
        return this.homebrewCommand(config, homebrew, ['upgrade', '--cask', homebrew.name]);
      return null;
    }
    const homebrew = homebrewOwnershipFromCommandPath(executable.realPath);
    if (
      homebrew?.kind === 'cask' &&
      ['claude-code', 'claude-code@latest'].includes(homebrew.name.toLowerCase())
    )
      return this.homebrewCommand(config, homebrew, ['upgrade', '--cask', homebrew.name]);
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
        ownershipKey: 'winget:claude-code',
        direct: true,
      };
    }
    if (await ownsPackage('dpkg-query', ['--search', executable.realPath], 'claude-code', config))
      return manualCommand('apt', 'sudo apt update && sudo apt upgrade claude-code');
    if (
      await ownsPackage(
        'rpm',
        ['-qf', executable.realPath, '--queryformat', '%{NAME}'],
        'claude-code',
        config,
      )
    )
      return manualCommand('dnf', 'sudo dnf upgrade claude-code');
    if (
      await ownsPackage('apk', ['info', '--who-owns', executable.realPath], 'claude-code', config)
    )
      return manualCommand('apk', 'sudo apk update && sudo apk upgrade claude-code');
    return nativeCommand(config, 'update');
  }

  private codexStandaloneCommand(
    config: ProviderInstanceConfig,
    executable: ResolvedExecutable,
  ): MaintenanceCommand {
    return {
      id: 'update-official',
      label: 'Codex installer',
      packageManager: 'standalone',
      actions: ['update'],
      command: executable.resolvedPath,
      args: ['update'],
      ownershipKey: `standalone:codex:${normalizeCommandPath(executable.realPath)}`,
      environment: { CODEX_HOME: resolve(expandHome(config.homePath || '~/.codex')) },
      direct: true,
    };
  }

  private async homebrewCommand(
    config: ProviderInstanceConfig,
    ownership: HomebrewOwnership,
    args: readonly string[],
  ): Promise<MaintenanceCommand | null> {
    const brew = await resolveExecutable('brew', providerEnvironment(config));
    if (!brew) return null;
    const prefix = normalizeVersionSourcePath(
      (await probeCommand(brew.resolvedPath, ['--prefix'], config)).trim(),
    );
    const ownedPrefix = normalizeVersionSourcePath(ownership.prefix);
    if (!prefix || prefix !== ownedPrefix) return null;
    return {
      id: 'update-official',
      label: 'Homebrew',
      packageManager: 'homebrew',
      actions: ['update'],
      command: brew.resolvedPath,
      args,
      commandPreview: ['brew', ...args].join(' '),
      ownershipKey: `homebrew:${ownedPrefix}:${ownership.kind}:${ownership.name.toLowerCase()}`,
      homebrew: { kind: ownership.kind, name: ownership.name },
      direct: true,
    };
  }

  private async latestVersion(
    config: ProviderInstanceConfig,
    command: MaintenanceCommand | null,
  ): Promise<string | null> {
    if (config.kind === 'pi') {
      const body = (await fetchJson('https://pi.dev/api/latest-version')) as { version?: unknown };
      return typeof body.version === 'string' ? body.version : null;
    }
    if (command?.homebrew) {
      const source = command.homebrew;
      const body = (await fetchJson(
        `https://formulae.brew.sh/api/${source.kind}/${encodeURIComponent(source.name)}.json`,
      )) as { version?: unknown; versions?: { stable?: unknown } };
      const version = source.kind === 'cask' ? body.version : body.versions?.stable;
      return typeof version === 'string' ? normalizeVersion(version) : null;
    }
    if (config.kind === 'opencode') {
      if (command?.targetVersion) return command.targetVersion;
      return latestPackageVersion(PACKAGE_NAMES.opencode);
    }
    if (command?.packageManager === 'apt')
      return parseCandidateVersion(
        await probeCommand('apt-cache', ['policy', 'claude-code'], config),
      );
    if (command?.packageManager === 'dnf')
      return parseLabeledVersion(
        await probeCommand('dnf', ['info', 'claude-code'], config),
        'Version',
      );
    if (command?.packageManager === 'apk') return null;
    const tag =
      command?.releaseTag ??
      (config.kind === 'claude' ? await claudeReleaseChannel(config) : 'latest');
    const body = (await fetchJson(
      `https://registry.npmjs.org/${encodeURIComponent(PACKAGE_NAMES[config.kind])}/${tag}`,
    )) as { version?: unknown };
    return typeof body.version === 'string' ? normalizeVersion(body.version) : null;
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
        env: providerEnvironment(config, command.environment),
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

async function resolveExecutable(
  command: string,
  environment: NodeJS.ProcessEnv,
): Promise<ResolvedExecutable | null> {
  if (isAbsolute(command)) {
    const resolvedPath = resolve(command);
    try {
      await access(resolvedPath, process.platform === 'win32' ? constants.F_OK : constants.X_OK);
      return { resolvedPath, realPath: await realpath(resolvedPath) };
    } catch {
      return null;
    }
  }
  const extensions =
    process.platform === 'win32' ? (environment.PATHEXT ?? '.EXE;.CMD;.BAT').split(';') : [''];
  for (const directory of (environment.PATH ?? '').split(delimiter).filter(Boolean)) {
    for (const extension of extensions) {
      const candidate = join(directory, `${command}${extension}`);
      try {
        await access(candidate, process.platform === 'win32' ? constants.F_OK : constants.X_OK);
        return { resolvedPath: resolve(candidate), realPath: await realpath(candidate) };
      } catch {
        /* Continue through PATH in launch order. */
      }
    }
  }
  return null;
}

function normalizeCommandPath(value: string): string {
  return value.replaceAll('\\', '/').replace(/\/+$/, '').toLowerCase();
}

function normalizeVersionSourcePath(value: string): string | null {
  const trimmed = value.trim();
  return trimmed ? normalizeCommandPath(resolve(trimmed)) : null;
}

function homebrewOwnershipFromCommandPath(value: string): HomebrewOwnership | null {
  const normalized = value.replaceAll('\\', '/');
  const match = normalized.match(/^(.*)\/(Cellar|Caskroom)\/([^/]+)\/[^/]+\//i);
  if (!match) return null;
  return {
    prefix: match[1]!,
    kind: match[2]!.toLowerCase() === 'caskroom' ? 'cask' : 'formula',
    name: match[3]!,
  };
}

function isVitePlusGlobalCommandPath(value: string): boolean {
  return value.includes('/.vite-plus/bin/');
}

function isBunGlobalCommandPath(value: string): boolean {
  return value.includes('/.bun/bin/') || value.includes('/bun/install/');
}

function isPnpmGlobalCommandPath(value: string): boolean {
  return [
    '/.local/share/pnpm/',
    '/library/pnpm/',
    '/local/share/pnpm/',
    '/appdata/local/pnpm/',
    '/pnpm/global/',
  ].some((fragment) => value.includes(fragment));
}

export function npmGlobalPrefixFromCommandPath(value: string, packageName: string): string | null {
  const normalized = value.replaceAll('\\', '/');
  const packageMarker = `/lib/node_modules/${packageName}/`;
  const packageIndex = normalized.toLowerCase().indexOf(packageMarker.toLowerCase());
  if (packageIndex < 1) return null;
  const prefix = normalized.slice(0, packageIndex);
  if (prefix.toLowerCase().includes('/node_modules/')) return null;
  const miseMatch = prefix.match(/\/mise\/installs\/([^/]+)\//i);
  if (miseMatch && miseMatch[1]?.toLowerCase() !== 'node') return null;
  return prefix;
}

async function resolveNpmGlobalPrefix(
  executable: ResolvedExecutable,
  packageName: string,
): Promise<string | null> {
  const prefix = npmGlobalPrefixFromCommandPath(executable.realPath, packageName);
  if (prefix) return prefix;
  if (process.platform !== 'win32') return null;
  const windowsPrefix = dirname(executable.resolvedPath);
  const manifest = join(windowsPrefix, 'node_modules', ...packageName.split('/'), 'package.json');
  try {
    await access(manifest, constants.F_OK);
    return windowsPrefix;
  } catch {
    return null;
  }
}

function commandFingerprint(command: MaintenanceCommand): string {
  return JSON.stringify([
    command.ownershipKey,
    command.packageManager,
    command.command,
    command.args,
    command.environment ?? null,
    command.scriptUrl ?? null,
  ]);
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
