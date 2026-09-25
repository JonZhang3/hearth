import {
  ProviderContextUsagePayloadSchema,
  type ChatThread,
  type ProviderRuntimeEvent,
} from '@hearth/contracts';

const CONTEXT_USAGE_EVENT_TYPES = new Set<ProviderRuntimeEvent['type']>([
  'codex.usage.updated',
  'claude.usage.updated',
  'opencode.usage.updated',
  'pi.usage.updated',
]);

/** Projects context counters already normalized at the Provider boundary. */
export function projectChatUsage(event: ProviderRuntimeEvent): ChatThread['usage'] {
  if (!CONTEXT_USAGE_EVENT_TYPES.has(event.type)) return undefined;
  const result = ProviderContextUsagePayloadSchema.safeParse(event.payload);
  return result.success ? result.data : undefined;
}

/** Preserves partial counters only while they describe the Thread's current model. */
export function mergeChatUsage(
  previous: ChatThread['usage'],
  update: NonNullable<ChatThread['usage']>,
  modelId: string | null,
): NonNullable<ChatThread['usage']> {
  const compatiblePrevious =
    previous && (!previous.modelId || previous.modelId === (modelId ?? undefined))
      ? previous
      : undefined;
  return { ...compatiblePrevious, ...update, ...(modelId ? { modelId } : {}) };
}
