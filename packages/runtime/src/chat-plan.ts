import type { ChatActivity, ProviderRuntimeEvent } from '@hearth/contracts';

/** Normalizes Provider task progress without treating it as a final proposed Plan document. */
export function normalizeChatPlanSteps(source: unknown): ChatActivity['steps'] {
  const record = (value: unknown): Record<string, unknown> =>
    value && typeof value === 'object' ? (value as Record<string, unknown>) : {};
  if (!Array.isArray(source)) return undefined;
  return source.flatMap((value, index) => {
    const item = record(value);
    const title =
      typeof item.step === 'string'
        ? item.step
        : typeof item.content === 'string'
          ? item.content
          : '';
    if (!title.trim()) return [];
    const status =
      item.status === 'completed'
        ? 'completed'
        : item.status === 'in_progress' || item.status === 'inProgress'
          ? 'in-progress'
          : item.status === 'cancelled'
            ? 'cancelled'
            : 'pending';
    return [
      { id: typeof item.id === 'string' ? item.id : String(index), title, status },
    ] as NonNullable<ChatActivity['steps']>;
  });
}

/** Normalizes native task lists without presenting arbitrary tool output as executable plans. */
export function projectChatPlan(event: ProviderRuntimeEvent): ChatActivity['steps'] {
  const record = (value: unknown): Record<string, unknown> =>
    value && typeof value === 'object' ? (value as Record<string, unknown>) : {};
  const payload = event.payload;
  const source =
    event.type === 'codex.plan.updated'
      ? record(payload.params).plan
      : event.type === 'opencode.todo.updated'
        ? record(payload.properties).todos
        : undefined;
  return normalizeChatPlanSteps(source);
}

/** Defines the explicit document boundary for Providers without native proposed-plan events. */
export const CHAT_PLAN_RESPONSE_INSTRUCTIONS =
  'Discuss and refine the task without making changes. Only when a concrete plan is complete, wrap its Markdown in <proposed_plan> and </proposed_plan> on separate lines. Do not wrap ordinary discussion or questions. Wait for a later explicit implementation request.';
