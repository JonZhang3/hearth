import { execFile } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { promisify } from 'node:util';

import { ProviderMaintenancePreviewSchema, ProviderMaintenanceResolutionIdSchema, ProviderMaintenanceResultSchema, type ProviderInstanceConfig, type ProviderMaintenanceAction, type ProviderMaintenanceInfo, type ProviderMaintenancePrepareInput, type ProviderMaintenanceResolutionId } from '@hearth/contracts';

import { HearthRuntimeError } from './errors.ts';
import { providerEnvironment } from './providers/shared.ts';

const execFileAsync = promisify(execFile);
const RESOLUTION_TTL_MS = 60_000;
const MAINTENANCE_TIMEOUT_MS = 10 * 60_000;
const MAINTENANCE_OUTPUT_LIMIT = 10 * 1024;

interface MaintenanceCommand {
  id: string;
  label: string;
  packageManager: ProviderMaintenanceInfo['methods'][number]['packageManager'];
  actions: readonly ProviderMaintenanceAction[];
  command: string;
  args: readonly string[];
}

interface MaintenanceResolution {
  expiresAt: number;
  input: ProviderMaintenancePrepareInput;
  command: MaintenanceCommand;
  kind: ProviderInstanceConfig['kind'];
}

const PACKAGE_NAMES: Record<ProviderInstanceConfig['kind'], string> = {
  codex: '@openai/codex',
  claude: '@anthropic-ai/claude-code',
  opencode: 'opencode-ai',
  pi: '@earendil-works/pi-coding-agent',
};

/** Returns fixed, platform-independent package-manager operations for one Provider kind. */
function maintenanceCommands(kind: ProviderInstanceConfig['kind']): readonly MaintenanceCommand[] {
  const packageName = PACKAGE_NAMES[kind];
  return [
    {
      id: 'npm-global',
      label: 'npm',
      packageManager: 'npm',
      actions: ['install', 'update'],
      command: 'npm',
      args: ['install', '--global', packageName],
    },
    {
      id: 'bun-global',
      label: 'Bun',
      packageManager: 'bun',
      actions: ['install', 'update'],
      command: 'bun',
      args: ['add', '--global', packageName],
    },
  ];
}

/** Owns short-lived maintenance resolutions and serialized package-manager execution. */
export class ProviderMaintenanceManager {
  private readonly resolutions = new Map<ProviderMaintenanceResolutionId, MaintenanceResolution>();
  private readonly managerTails = new Map<string, Promise<void>>();

  constructor(private readonly getConfig: (instanceId: string) => ProviderInstanceConfig | undefined) {}

  info(config: ProviderInstanceConfig, currentVersion: string | null, latestVersion: string | null, checking: boolean): ProviderMaintenanceInfo {
    const current = normalizeVersion(currentVersion);
    return {
      methods: maintenanceCommands(config.kind).map(({ command: _command, args: _args, ...method }) => ({
        ...method,
        actions: [...method.actions],
        direct: true,
      })),
      latestVersion,
      updateAvailable: Boolean(current && latestVersion && compareVersions(latestVersion, current) > 0),
      checking,
    };
  }

  /** Resolves an allowlisted method into a one-time command preview. */
  /** Creates a short-lived preview only for an enabled Provider and allowlisted command. */
  prepare(input: ProviderMaintenancePrepareInput) {
    const config = this.getConfig(input.instanceId);
    if (!config) throw new HearthRuntimeError('PROVIDER_NOT_FOUND', `Provider instance ${input.instanceId} is not configured.`);
    if (!config.enabled) throw new HearthRuntimeError('PROVIDER_DISABLED', 'Enable the Provider before running maintenance.');
    const command = maintenanceCommands(config.kind).find((candidate) => candidate.id === input.methodId && candidate.actions.includes(input.action));
    if (!command) throw new HearthRuntimeError('INVALID_PROVIDER_MAINTENANCE', 'The selected Provider maintenance method is unavailable.');
    const resolutionId = ProviderMaintenanceResolutionIdSchema.parse(randomUUID());
    const expiresAt = Date.now() + RESOLUTION_TTL_MS;
    this.resolutions.set(resolutionId, {
      expiresAt,
      input,
      command,
      kind: config.kind,
    });
    const cleanup = setTimeout(() => this.resolutions.delete(resolutionId), RESOLUTION_TTL_MS);
    cleanup.unref();
    return ProviderMaintenancePreviewSchema.parse({
      resolutionId,
      instanceId: input.instanceId,
      action: input.action,
      methodLabel: command.label,
      commandPreview: [command.command, ...command.args].map(quotePreviewArgument).join(' '),
      expiresAt: new Date(expiresAt).toISOString(),
    });
  }

  /** Revalidates and executes one confirmed maintenance resolution exactly once. */
  async execute(resolutionId: ProviderMaintenanceResolutionId) {
    const resolution = this.resolutions.get(resolutionId);
    this.resolutions.delete(resolutionId);
    if (!resolution || resolution.expiresAt < Date.now()) {
      throw new HearthRuntimeError('PROVIDER_MAINTENANCE_EXPIRED', 'The Provider maintenance confirmation expired.');
    }
    const config = this.getConfig(resolution.input.instanceId);
    if (!config || config.kind !== resolution.kind) {
      throw new HearthRuntimeError('PROVIDER_MAINTENANCE_STALE', 'The Provider configuration changed before maintenance started.');
    }
    if (!config.enabled) throw new HearthRuntimeError('PROVIDER_DISABLED', 'Enable the Provider before running maintenance.');
    const result = await this.serialize(resolution.command.packageManager, async () => {
      try {
        return await execFileAsync(resolution.command.command, [...resolution.command.args], {
          env: providerEnvironment(config),
          timeout: MAINTENANCE_TIMEOUT_MS,
          maxBuffer: MAINTENANCE_OUTPUT_LIMIT,
          windowsHide: true,
        });
      } catch (error) {
        const record = error as { message?: string; stderr?: string };
        throw new HearthRuntimeError('PROVIDER_MAINTENANCE_FAILED', String(record.stderr || record.message || 'Provider maintenance failed.').slice(0, MAINTENANCE_OUTPUT_LIMIT), true, config.kind);
      }
    });
    return ProviderMaintenanceResultSchema.parse({
      instanceId: config.instanceId,
      action: resolution.input.action,
      stdout: String(result.stdout).slice(0, MAINTENANCE_OUTPUT_LIMIT),
      stderr: String(result.stderr).slice(0, MAINTENANCE_OUTPUT_LIMIT),
    });
  }

  private async serialize<T>(manager: string, operation: () => Promise<T>): Promise<T> {
    const previous = this.managerTails.get(manager) ?? Promise.resolve();
    let release!: () => void;
    const queued = new Promise<void>((resolve) => {
      release = resolve;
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

function quotePreviewArgument(value: string): string {
  return /^[A-Za-z0-9@/._-]+$/.test(value) ? value : JSON.stringify(value);
}

function normalizeVersion(value: string | null | undefined): string | null {
  const match = value?.match(/\d+(?:\.\d+){1,3}/);
  return match?.[0] ?? null;
}

function compareVersions(left: string, right: string): number {
  const leftParts = left.split('.').map(Number);
  const rightParts = right.split('.').map(Number);
  for (let index = 0; index < Math.max(leftParts.length, rightParts.length); index += 1) {
    const difference = (leftParts[index] ?? 0) - (rightParts[index] ?? 0);
    if (difference !== 0) return difference;
  }
  return 0;
}

export { PACKAGE_NAMES, compareVersions, normalizeVersion };
