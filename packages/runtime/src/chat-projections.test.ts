import { expect, test } from 'bun:test';
import type { ProviderRuntimeEvent } from '@hearth/contracts';
import { normalizeChatPlanSteps, projectChatPlan } from './chat-plan';
import { mergeChatUsage, projectChatUsage } from './chat-usage';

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

test('projects normalized context counters from all Providers', () => {
  expect(
    projectChatUsage(
      event('codex.usage.updated', {
        usedTokens: 12,
        maxTokens: 100,
        totalProcessedTokens: 500,
        compactsAutomatically: true,
      }),
    ),
  ).toEqual({
    usedTokens: 12,
    maxTokens: 100,
    totalProcessedTokens: 500,
    compactsAutomatically: true,
  });
  expect(projectChatUsage(event('claude.usage.updated', { usedTokens: 33 }))).toEqual({
    usedTokens: 33,
  });
  expect(projectChatUsage(event('opencode.usage.updated', { usedTokens: 17 }))).toEqual({
    usedTokens: 17,
  });
  expect(projectChatUsage(event('pi.usage.updated', { usedTokens: 50, maxTokens: 200 }))).toEqual({
    usedTokens: 50,
    maxTokens: 200,
  });
  expect(projectChatUsage(event('claude.usage.updated', { utilization: 0.5 }))).toBeUndefined();
  expect(projectChatUsage(event('pi.usage.updated', { usedTokens: -1 }))).toBeUndefined();
});

test('merges partial usage only for the current model', () => {
  expect(
    mergeChatUsage(
      { usedTokens: 10, maxTokens: 1_000, modelId: 'model-a' },
      { usedTokens: 20 },
      'model-a',
    ),
  ).toEqual({ usedTokens: 20, maxTokens: 1_000, modelId: 'model-a' });
  expect(
    mergeChatUsage(
      { usedTokens: 10, maxTokens: 1_000, modelId: 'model-a' },
      { usedTokens: 5 },
      'model-b',
    ),
  ).toEqual({ usedTokens: 5, modelId: 'model-b' });
});

test('malformed task snapshots are ignored rather than clearing or inventing pending work', () => {
  expect(normalizeChatPlanSteps([{ content: 'Inspect', status: 'unknown' }])).toBeUndefined();
  expect(
    normalizeChatPlanSteps([{ content: 'Inspect', status: 'pending' }, { status: 'completed' }]),
  ).toBeUndefined();
  expect(normalizeChatPlanSteps([])).toEqual([]);
});
