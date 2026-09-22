import { expect, test } from 'bun:test';
import type { ProviderRuntimeEvent } from '@hearth/contracts';
import { normalizeChatPlanSteps, projectChatPlan } from './chat-plan';
import { projectChatUsage } from './chat-usage';

/** Keeps fixtures focused on native payload projection rather than transport identifiers. */
function event(
  type: ProviderRuntimeEvent['type'],
  payload: Record<string, unknown>,
): ProviderRuntimeEvent {
  return { type, payload } as ProviderRuntimeEvent;
}

test('normalizes native task states and excludes arbitrary tool output', () => {
  expect(
    projectChatPlan(
      event('codex.plan.updated', {
        params: {
          plan: [
            { step: 'Inspect', status: 'completed' },
            { step: 'Implement', status: 'in_progress' },
          ],
        },
      }),
    ),
  ).toEqual([
    { id: '0', title: 'Inspect', status: 'completed' },
    { id: '1', title: 'Implement', status: 'in-progress' },
  ]);
  expect(
    projectChatPlan(
      event('opencode.todo.updated', {
        properties: { todos: [{ id: 'task', content: 'Test', status: 'pending' }] },
      }),
    ),
  ).toEqual([{ id: 'task', title: 'Test', status: 'pending' }]);
  expect(
    projectChatPlan(event('item.completed', { output: [{ step: 'Not a plan' }] })),
  ).toBeUndefined();
  expect(
    normalizeChatPlanSteps([
      { id: 'one', content: 'Inspect', status: 'inProgress' },
      { step: 'Verify', status: 'cancelled' },
    ]),
  ).toEqual([
    { id: 'one', title: 'Inspect', status: 'in-progress' },
    { id: '1', title: 'Verify', status: 'cancelled' },
  ]);
});

test('projects all four context counters without treating quotas or totals as context', () => {
  expect(
    projectChatUsage(
      event('codex.usage.updated', {
        params: {
          tokenUsage: {
            last: { totalTokens: 12 },
            total: { totalTokens: 500 },
            modelContextWindow: 100,
          },
        },
      }),
    ),
  ).toEqual({
    usedTokens: 12,
    maxTokens: 100,
    totalProcessedTokens: 500,
    compactsAutomatically: true,
  });
  expect(
    projectChatUsage(
      event('claude.usage.updated', {
        message: {
          usage: { input_tokens: 10, cache_read_input_tokens: 20, cache_creation_input_tokens: 3 },
        },
      }),
    ),
  ).toEqual({ usedTokens: 33 });
  expect(
    projectChatUsage(
      event('opencode.usage.updated', {
        info: { tokens: { input: 10, cache: { read: 5, write: 2 } } },
      }),
    ),
  ).toEqual({ usedTokens: 17 });
  expect(
    projectChatUsage(event('pi.usage.updated', { usage: { tokens: 50, contextWindow: 200 } })),
  ).toEqual({ usedTokens: 50, maxTokens: 200 });
  expect(
    projectChatUsage(
      event('claude.usage.updated', { event: { rate_limit_info: { utilization: 0.5 } } }),
    ),
  ).toBeUndefined();
  expect(projectChatUsage(event('pi.usage.updated', { usage: { tokens: -1 } }))).toBeUndefined();
});
