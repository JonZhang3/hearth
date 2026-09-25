import { readFile } from 'node:fs/promises';
import { homedir } from 'node:os';
import { join } from 'node:path';
import type { ProviderInstanceConfig, ProviderModel } from '@hearth/contracts';
import { REASONING_EFFORT_OFF } from '@hearth/core';
import { providerEnvironment } from './shared';

type Effort = 'low' | 'medium' | 'high' | 'xhigh' | 'max';
type ClaudeModelEntry = {
  id: string;
  name: string;
  description: string;
  minVersion?: string;
  efforts?: readonly Effort[];
  defaultEffort?: Effort;
  thinkingOff?: boolean;
  fast?: boolean;
  defaultPriority?: number;
};

const standard = ['low', 'medium', 'high', 'max'] as const;
const extended = ['low', 'medium', 'high', 'xhigh', 'max'] as const;
export const CLAUDE_ULTRACODE_EFFORT = 'ultracode';

/** Model descriptions come from Claude Platform documentation; capabilities follow the maintained catalog. */
const MODELS: readonly ClaudeModelEntry[] = [
  {
    id: 'claude-opus-5-5[1m]',
    name: 'Opus 5.5 1M',
    // https://platform.claude.com/docs/en/models/overview
    description: 'For long-running agentic coding and knowledge work',
    minVersion: '2.1.280',
    efforts: extended,
    defaultEffort: 'medium',
    fast: true,
    defaultPriority: 3,
  },
  {
    id: 'claude-opus-5',
    name: 'Opus 5',
    // https://platform.claude.com/docs/en/about-claude/models/whats-new-claude-4-7
    description: 'For complex agentic coding and enterprise work',
    minVersion: '2.1.219',
    efforts: extended,
    thinkingOff: true,
    fast: true,
    defaultPriority: 2,
  },
  {
    id: 'claude-fable-5-1',
    name: 'Fable 5.1',
    // https://platform.claude.com/docs/en/models/overview
    description: 'For demanding reasoning and long-horizon agentic work',
    efforts: extended,
  },
  {
    id: 'claude-fable-5',
    name: 'Fable 5',
    // https://platform.claude.com/docs/en/models/fable-5/introducing-claude-fable-5-and-claude-mythos-5
    description: 'Built for demanding reasoning and long-horizon agentic work',
    minVersion: '2.1.169',
    efforts: extended,
  },
  {
    id: 'claude-opus-4-8[1m]',
    name: 'Opus 4.8 1M',
    // https://platform.claude.com/docs/en/about-claude/models/whats-new-claude-4-5
    description: 'For complex agentic coding and enterprise work',
    efforts: extended,
    thinkingOff: true,
    fast: true,
  },
  {
    id: 'claude-opus-4-8',
    name: 'Opus 4.8',
    description: 'For complex agentic coding and enterprise work',
    efforts: extended,
    thinkingOff: true,
    fast: true,
    defaultPriority: 1,
  },
  {
    id: 'claude-sonnet-5',
    name: 'Sonnet 5',
    description: 'The best combination of speed and intelligence',
    efforts: extended,
    thinkingOff: true,
  },
  {
    id: 'claude-sonnet-5[1m]',
    name: 'Sonnet 5 1M',
    description: 'The best combination of speed and intelligence',
    efforts: extended,
    thinkingOff: true,
  },
  {
    id: 'claude-opus-4-7[1m]',
    name: 'Opus 4.7 1M',
    // https://platform.claude.com/docs/en/api/python/beta/sessions/list
    description: 'Frontier intelligence for long-running agents and coding',
    efforts: extended,
    thinkingOff: true,
  },
  {
    id: 'claude-opus-4-7',
    name: 'Opus 4.7',
    description: 'Frontier intelligence for long-running agents and coding',
    efforts: extended,
    thinkingOff: true,
  },
  {
    id: 'claude-opus-4-6[1m]',
    name: 'Opus 4.6 1M',
    // https://platform.claude.com/docs/en/api/messages/create
    description: 'Powerful intelligence for long-running agents and coding',
    efforts: standard,
    thinkingOff: true,
  },
  {
    id: 'claude-opus-4-6',
    name: 'Opus 4.6',
    description: 'Powerful intelligence for long-running agents and coding',
    efforts: standard,
    thinkingOff: true,
  },
  {
    id: 'claude-sonnet-4-6[1m]',
    name: 'Sonnet 4.6 1M',
    // https://platform.claude.com/docs/en/api/messages/create
    description: 'Best combination of speed and intelligence',
    efforts: standard,
    thinkingOff: true,
  },
  {
    id: 'claude-sonnet-4-6',
    name: 'Sonnet 4.6',
    description: 'Best combination of speed and intelligence',
    efforts: standard,
    thinkingOff: true,
  },
  {
    id: 'claude-haiku-4-5',
    name: 'Haiku 4.5',
    description: 'The fastest model with near-frontier intelligence',
  },
];

/** Uses SDK model metadata for availability and capabilities; only official copy supplies descriptions. */
export function claudeModelsFromSdk(values: unknown[]): ProviderModel[] {
  const records = values.filter((value): value is Record<string, unknown> =>
    Boolean(value && typeof value === 'object' && !Array.isArray(value)),
  );
  const modelKey = (id: string) => id.replace(/\[1m\]$/i, '');
  const defaultValue = records.find((record) => record.value === 'default')?.resolvedModel;
  const defaultId = typeof defaultValue === 'string' ? defaultValue : undefined;
  const models = new Map<string, ProviderModel>();
  for (const record of records) {
    const value = typeof record.value === 'string' ? record.value : undefined;
    const resolved = typeof record.resolvedModel === 'string' ? record.resolvedModel : undefined;
    if (
      !value ||
      value === 'default' ||
      value.startsWith('cc-update-required') ||
      record.disabled === true
    )
      continue;
    // Generic aliases must resolve before they can become a persisted model selection.
    const id = resolved || (value.startsWith('claude-') ? value : undefined);
    // The CLI lists 1M variants separately; keep its first row and concrete resolved ID.
    if (!id || models.has(modelKey(id))) continue;
    const baseId = modelKey(id).replace(/-\d{8}$/, '');
    const official = MODELS.find((entry) => modelKey(entry.id) === baseId);
    const effortValues = Array.isArray(record.supportedEffortLevels)
      ? record.supportedEffortLevels.filter(
          (effort): effort is Effort =>
            typeof effort === 'string' &&
            ['low', 'medium', 'high', 'xhigh', 'max'].includes(effort),
        )
      : [];
    const efforts = record.supportsEffort === true ? effortValues : [];
    const name = official
      ? official.name.replace(/ 1M$/, '')
      : typeof record.displayName === 'string'
        ? record.displayName
        : id;
    models.set(modelKey(id), {
      id,
      name,
      ...(official ? { description: official.description } : {}),
      provider: 'anthropic',
      reasoning: efforts.length > 0,
      isDefault: Boolean(defaultId && modelKey(id) === modelKey(defaultId)),
      reasoningEfforts: [
        ...(efforts.length > 0 && official?.thinkingOff ? [REASONING_EFFORT_OFF] : []),
        ...efforts,
        ...(efforts.includes('xhigh') ? [CLAUDE_ULTRACODE_EFFORT] : []),
      ],
      defaultReasoningEffort:
        official?.defaultEffort && efforts.includes(official.defaultEffort)
          ? official.defaultEffort
          : efforts.includes('high')
            ? 'high'
            : efforts[0],
      supportsAutoReasoning: record.supportsAdaptiveThinking === true,
      serviceTiers: record.supportsFastMode === true ? ['fast'] : [],
      availability: 'available',
    });
  }
  return [...models.values()];
}

const SETTINGS_MODEL_KEYS = [
  'ANTHROPIC_MODEL',
  'ANTHROPIC_SMALL_FAST_MODEL',
  'ANTHROPIC_DEFAULT_OPUS_MODEL',
  'ANTHROPIC_DEFAULT_SONNET_MODEL',
  'ANTHROPIC_DEFAULT_HAIKU_MODEL',
] as const;

function supportedByVersion(model: ClaudeModelEntry, version: string | null): boolean {
  if (!model.minVersion || !version) return true;
  const actual = /\b(\d+)\.(\d+)\.(\d+)\b/.exec(version)?.slice(1).map(Number);
  const minimum = model.minVersion.split('.').map(Number);
  if (!actual) return false;
  for (let index = 0; index < 3; index += 1) {
    if (actual[index]! !== minimum[index]!) return actual[index]! > minimum[index]!;
  }
  return true;
}

export function claudeManifestModels(version: string | null): ProviderModel[] {
  const available = MODELS.filter((model) => supportedByVersion(model, version));
  const defaultModel = available.reduce<ClaudeModelEntry | undefined>(
    (selected, model) =>
      (model.defaultPriority ?? 0) > (selected?.defaultPriority ?? 0) ? model : selected,
    undefined,
  );
  return available.map((model) => ({
    id: model.id,
    name: model.name,
    description: model.description,
    provider: 'anthropic',
    reasoning: Boolean(model.efforts),
    isDefault: model === defaultModel,
    reasoningEfforts: model.efforts
      ? [
          ...(model.thinkingOff ? [REASONING_EFFORT_OFF] : []),
          ...model.efforts,
          ...(model.efforts.includes('xhigh') ? [CLAUDE_ULTRACODE_EFFORT] : []),
        ]
      : [],
    defaultReasoningEffort: model.efforts ? (model.defaultEffort ?? 'high') : undefined,
    supportsAutoReasoning: Boolean(model.efforts),
    serviceTiers: model.fast ? ['fast'] : [],
    availability: 'available',
  }));
}

/** User-configured IDs are appended after maintained models, preserving settings order. */
export async function claudeModelsWithSettings(
  config: ProviderInstanceConfig,
  version: string | null,
): Promise<ProviderModel[]> {
  const models = claudeManifestModels(version);
  const environment = providerEnvironment(config);
  const settingsPath = join(
    environment.CLAUDE_CONFIG_DIR || join(environment.HOME || homedir(), '.claude'),
    'settings.json',
  );
  let settings: unknown;
  try {
    settings = JSON.parse(await readFile(settingsPath, 'utf8'));
  } catch {
    return models;
  }
  if (!settings || typeof settings !== 'object' || Array.isArray(settings)) return models;
  const record = settings as Record<string, unknown>;
  const env =
    record.env && typeof record.env === 'object' && !Array.isArray(record.env)
      ? (record.env as Record<string, unknown>)
      : {};
  for (const value of [record.model, ...SETTINGS_MODEL_KEYS.map((key) => env[key])]) {
    if (typeof value !== 'string' || !value.trim()) continue;
    const id = value.trim();
    if (models.some((model) => model.id === id)) continue;
    models.push({
      id,
      name: id,
      provider: 'anthropic',
      isDefault: false,
      reasoningEfforts: [],
      supportsAutoReasoning: false,
      serviceTiers: [],
      availability: 'available',
    });
  }
  return models;
}
