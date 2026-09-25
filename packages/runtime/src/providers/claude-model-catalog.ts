import type { ProviderModel } from '@hearth/contracts';
import { REASONING_EFFORT_OFF } from '@hearth/core';

type Effort = 'low' | 'medium' | 'high' | 'xhigh' | 'max';
type ClaudeModelEntry = {
  id: string;
  name: string;
  description: string;
  efforts?: readonly Effort[];
  defaultEffort?: Effort;
  thinkingOff?: boolean;
};

const standard = ['low', 'medium', 'high', 'max'] as const;
const extended = ['low', 'medium', 'high', 'xhigh', 'max'] as const;
export const CLAUDE_ULTRACODE_EFFORT = 'ultracode';

/** Model descriptions come from Claude Platform documentation; capabilities follow the maintained catalog. */
const MODELS: readonly ClaudeModelEntry[] = [
  {
    id: 'claude-opus-5-5',
    name: 'Opus 5.5',
    description: 'For long-running agentic coding and knowledge work',
    efforts: extended,
    defaultEffort: 'medium',
  },
  {
    id: 'claude-opus-5-5[1m]',
    name: 'Opus 5.5 1M',
    // https://platform.claude.com/docs/en/models/overview
    description: 'For long-running agentic coding and knowledge work',
    efforts: extended,
    defaultEffort: 'medium',
  },
  {
    id: 'claude-opus-5',
    name: 'Opus 5',
    // https://platform.claude.com/docs/en/about-claude/models/whats-new-claude-4-7
    description: 'For complex agentic coding and enterprise work',
    efforts: extended,
    thinkingOff: true,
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
    efforts: extended,
  },
  {
    id: 'claude-opus-4-8[1m]',
    name: 'Opus 4.8 1M',
    // https://platform.claude.com/docs/en/about-claude/models/whats-new-claude-4-5
    description: 'For complex agentic coding and enterprise work',
    efforts: extended,
    thinkingOff: true,
  },
  {
    id: 'claude-opus-4-8',
    name: 'Opus 4.8',
    description: 'For complex agentic coding and enterprise work',
    efforts: extended,
    thinkingOff: true,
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

/** Uses SDK models for availability, order, and native capabilities; curated entries only add copy and explicitly supported synthetic efforts. */
export function claudeModelsFromSdk(values: unknown[]): ProviderModel[] {
  const records = values.filter((value): value is Record<string, unknown> =>
    Boolean(value && typeof value === 'object' && !Array.isArray(value)),
  );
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
    if (!id || models.has(id)) continue;
    const baseId = id.replace(/-\d{8}(?=\[1m\]$|$)/, '');
    const official =
      MODELS.find((entry) => entry.id === baseId) ??
      MODELS.find((entry) => entry.id === baseId.replace(/\[1m\]$/i, ''));
    const effortValues = Array.isArray(record.supportedEffortLevels)
      ? record.supportedEffortLevels.filter(
          (effort): effort is Effort =>
            typeof effort === 'string' &&
            ['low', 'medium', 'high', 'xhigh', 'max'].includes(effort),
        )
      : [];
    const efforts = record.supportsEffort === true ? effortValues : [];
    const name = official
      ? official.name
      : typeof record.displayName === 'string'
        ? record.displayName
        : id;
    models.set(id, {
      id,
      name,
      ...(official ? { description: official.description } : {}),
      provider: 'anthropic',
      reasoning: efforts.length > 0,
      isDefault: Boolean(defaultId && id === defaultId),
      reasoningEfforts: [
        ...(efforts.length > 0 && official?.thinkingOff ? [REASONING_EFFORT_OFF] : []),
        ...efforts,
        ...(efforts.includes('xhigh') && official?.efforts?.includes('xhigh')
          ? [CLAUDE_ULTRACODE_EFFORT]
          : []),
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
