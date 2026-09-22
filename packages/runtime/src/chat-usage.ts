import type { ChatThread, ProviderRuntimeEvent } from '@hearth/contracts';

/** Reads Provider-specific context counters without confusing account quotas with token usage. */
export function projectChatUsage(event: ProviderRuntimeEvent): ChatThread['usage'] {
  const record = (value: unknown): Record<string, unknown> =>
    value && typeof value === 'object' ? (value as Record<string, unknown>) : {};
  const number = (value: unknown): number | undefined =>
    typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : undefined;
  if (event.type === 'codex.usage.updated') {
    const usage = record(record(event.payload.params).tokenUsage);
    const usedTokens = number(record(usage.last).totalTokens);
    const maxTokens = number(usage.modelContextWindow);
    return usedTokens === undefined
      ? undefined
      : {
          usedTokens,
          compactsAutomatically: true,
          ...(number(record(usage.total).totalTokens) !== undefined
            ? { totalProcessedTokens: number(record(usage.total).totalTokens) }
            : {}),
          ...(maxTokens ? { maxTokens } : {}),
        };
  }
  if (event.type === 'claude.usage.updated') {
    const usage = record(record(event.payload.message).usage);
    const input = number(usage.input_tokens);
    return input === undefined
      ? undefined
      : {
          usedTokens:
            input +
            (number(usage.cache_read_input_tokens) ?? 0) +
            (number(usage.cache_creation_input_tokens) ?? 0),
        };
  }
  if (event.type === 'opencode.usage.updated') {
    const usage = record(record(event.payload.info).tokens);
    const input = number(usage.input);
    const cache = record(usage.cache);
    return input === undefined
      ? undefined
      : { usedTokens: input + (number(cache.read) ?? 0) + (number(cache.write) ?? 0) };
  }
  if (event.type === 'pi.usage.updated') {
    const usage = record(event.payload.usage);
    const usedTokens = number(usage.tokens);
    const maxTokens = number(usage.contextWindow);
    return usedTokens === undefined
      ? undefined
      : { usedTokens, ...(maxTokens ? { maxTokens } : {}) };
  }
  return undefined;
}
