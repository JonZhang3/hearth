import type { ChatTaskListUpdate } from '../chat-plan';

const record = (value: unknown): Record<string, unknown> =>
  value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
const text = (value: unknown): string | undefined =>
  typeof value === 'string' && value.trim() ? value : undefined;
const status = (value: unknown): 'pending' | 'in-progress' | 'completed' | undefined =>
  value === 'in_progress'
    ? ('in-progress' as const)
    : value === 'pending' || value === 'completed'
      ? value
      : undefined;

function task(value: unknown) {
  const item = record(value);
  const id = text(item.id);
  const title = text(item.subject);
  const state = status(item.status);
  return id && title && state ? { id, title, status: state } : undefined;
}

/** Reads only successful native tool results; background-task events are unrelated to todos. */
export function claudeTaskListUpdate(
  toolName: string,
  inputValue: unknown,
  resultValue: unknown,
  failed: boolean,
): ChatTaskListUpdate | undefined {
  if (failed) return undefined;
  const input = record(inputValue);
  const result = record(resultValue);
  if (toolName === 'TodoWrite') {
    const todos = result.newTodos ?? input.todos;
    if (!Array.isArray(todos)) return undefined;
    const steps = todos.map((value, index) => {
      const item = record(value);
      const title = text(item.content);
      const state = status(item.status);
      return title && state ? { id: String(index), title, status: state } : undefined;
    });
    return steps.every((step) => step !== undefined)
      ? { operation: 'replace', steps, source: 'write' }
      : undefined;
  }
  if (toolName === 'TaskCreate') {
    const created = record(result.task);
    const id = text(created.id);
    const title = text(created.subject) ?? text(input.subject);
    return id && title
      ? { operation: 'upsert', step: { id, title, status: 'pending' } }
      : undefined;
  }
  if (toolName === 'TaskUpdate') {
    if (result.success !== true) return undefined;
    const id = text(result.taskId) ?? text(input.taskId) ?? text(input.id) ?? text(input.task_id);
    if (!id) return undefined;
    if (input.status === 'deleted') return { operation: 'remove', id };
    const title = text(input.subject);
    const state = status(record(result.statusChange).to) ?? status(input.status);
    if (!title && !state) return undefined;
    return {
      operation: 'upsert',
      step: { id, ...(title ? { title } : {}), ...(state ? { status: state } : {}) },
    };
  }
  if (toolName === 'TaskList') {
    if (!Array.isArray(result.tasks)) return undefined;
    const steps = result.tasks.map(task);
    return steps.every((step) => step !== undefined)
      ? { operation: 'replace', steps, source: 'read' }
      : undefined;
  }
  if (toolName === 'TaskGet') {
    const step = task(result.task);
    if (step) return { operation: 'upsert', step };
  }
  return undefined;
}
