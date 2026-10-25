import { z } from 'zod';
import type { ChatActivity, ProviderRuntimeEvent } from '@hearth/contracts';

const taskStep = z.object({
  id: z.string().min(1),
  title: z.string().trim().min(1),
  status: z.enum(['pending', 'in-progress', 'completed', 'cancelled']),
});
const taskUpdate = z.discriminatedUnion('operation', [
  z.object({
    operation: z.literal('replace'),
    steps: z.array(taskStep),
    source: z.enum(['write', 'read']).optional(),
  }),
  z.object({
    operation: z.literal('upsert'),
    step: taskStep.partial({ title: true, status: true }),
  }),
  z.object({ operation: z.literal('remove'), id: z.string().min(1) }),
]);
export type ChatTaskListUpdate = z.infer<typeof taskUpdate>;

/** Applies native deltas to durable state, never inventing a title for an unknown task ID. */
export function applyChatTaskListUpdate(
  source: unknown,
  previous: NonNullable<ChatActivity['steps']> = [],
): ChatActivity['steps'] {
  const parsed = taskUpdate.safeParse(source);
  if (!parsed.success) return undefined;
  const update = parsed.data;
  if (update.operation === 'replace') return update.steps;
  if (update.operation === 'remove') return previous.filter((step) => step.id !== update.id);
  const index = previous.findIndex((step) => step.id === update.step.id);
  const step = taskStep.safeParse({ ...(index >= 0 ? previous[index] : {}), ...update.step });
  if (!step.success) return undefined;
  const next = [...previous];
  if (index >= 0) next[index] = step.data;
  else next.push(step.data);
  return next;
}

/** Keeps native session state for patches while displaying only tasks touched in this turn. */
export function projectClaudeTurnTasks(
  source: unknown,
  previousState: unknown,
  currentSteps: NonNullable<ChatActivity['steps']> = [],
):
  | { state: NonNullable<ChatActivity['steps']>; steps: NonNullable<ChatActivity['steps']> }
  | undefined {
  const update = taskUpdate.safeParse(source);
  if (!update.success) return undefined;
  const previous = z.array(taskStep).safeParse(previousState).data ?? [];
  const state = applyChatTaskListUpdate(update.data, previous);
  if (!state) return undefined;
  const visible = new Set(currentSteps.map((step) => step.id));
  const prior = new Map(previous.map((step) => [step.id, step]));
  if (update.data.operation === 'upsert') visible.add(update.data.step.id);
  return {
    state,
    steps: state.filter((step) => {
      const old = prior.get(step.id);
      // TodoWrite reasserts unfinished work; TaskList only reads the session catalog.
      if (
        update.data.operation === 'replace' &&
        update.data.source === 'write' &&
        (step.status === 'pending' || step.status === 'in-progress')
      )
        return true;
      return visible.has(step.id) || !old || old.title !== step.title || old.status !== step.status;
    }),
  };
}

/** Identifies progress snapshots separately from proposed-plan documents and background tasks. */
export function isChatTaskListEvent(type: ProviderRuntimeEvent['type']): boolean {
  return (
    type === 'codex.plan.updated' ||
    type === 'opencode.todo.updated' ||
    type === 'claude.todo.updated'
  );
}

/** Normalizes Provider task progress without treating it as a final proposed Plan document. */
export function normalizeChatPlanSteps(source: unknown): ChatActivity['steps'] {
  const record = (value: unknown): Record<string, unknown> =>
    value && typeof value === 'object' ? (value as Record<string, unknown>) : {};
  if (!Array.isArray(source)) return undefined;
  const steps: NonNullable<ChatActivity['steps']> = [];
  for (const [index, value] of source.entries()) {
    const item = record(value);
    const title =
      typeof item.step === 'string'
        ? item.step
        : typeof item.content === 'string'
          ? item.content
          : '';
    if (
      !title.trim() ||
      !['pending', 'in_progress', 'inProgress', 'completed', 'cancelled'].includes(
        String(item.status),
      )
    )
      return undefined;
    const status =
      item.status === 'completed'
        ? 'completed'
        : item.status === 'in_progress' || item.status === 'inProgress'
          ? 'in-progress'
          : item.status === 'cancelled'
            ? 'cancelled'
            : 'pending';
    steps.push({
      id: typeof item.id === 'string' ? item.id : String(index),
      title,
      status,
    });
  }
  return steps;
}

/** Normalizes native task lists without presenting arbitrary tool output as executable plans. */
export function projectChatPlan(
  event: ProviderRuntimeEvent,
  previous?: ChatActivity['steps'],
): ChatActivity['steps'] {
  if (event.type === 'claude.todo.updated')
    return applyChatTaskListUpdate(event.payload.update, previous);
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
