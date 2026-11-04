import { test, expect } from 'bun:test';
import type { AgentNavigationSnapshot, RuntimeEventEnvelope } from '@hearth/contracts';
import { PowerAgentObserver } from '../src/main/power-agent-observer';

const tick = () => new Promise((resolve) => setTimeout(resolve, 0));
const snapshot = (activity: string, executionLive = true): AgentNavigationSnapshot => ({
  runtimeInstanceId: 'current',
  sequence: 1,
  items: [
    { kind: 'chat', threadId: 'thread', workspaceId: 'workspace', activity, executionLive },
  ] as AgentNavigationSnapshot['items'],
});

test('only confirmed executing agents count, including long silent tasks', async () => {
  const counts: number[] = [];
  const observer = new PowerAgentObserver((count) => counts.push(count));
  let state = snapshot('working');
  observer.connect({ request: async () => state, subscribe: () => () => {} }, 'current');
  await tick();
  expect(counts.at(-1)).toBe(1);
  for (const activity of [
    'waiting-input',
    'waiting-permission',
    'plan-ready',
    'unknown',
    'done',
    'failed',
  ]) {
    state = snapshot(activity);
    observer.refresh();
    await tick();
    expect(counts.at(-1)).toBe(0);
  }
  state = snapshot('working', false);
  observer.refresh();
  await tick();
  expect(counts.at(-1)).toBe(0);
  state = snapshot('connecting');
  observer.refresh();
  await tick();
  expect(counts.at(-1)).toBe(1);
  observer.disconnect();
  expect(counts.at(-1)).toBe(0);
});

test('events during snapshot reads invalidate old results and disconnected reads cannot reactivate', async () => {
  let listener: (event: RuntimeEventEnvelope) => void = () => {};
  const pending: Array<(value: AgentNavigationSnapshot) => void> = [];
  const counts: number[] = [];
  const observer = new PowerAgentObserver((count) => counts.push(count));
  observer.connect(
    {
      request: () => new Promise((resolve) => pending.push(resolve)),
      subscribe: (callback) => {
        listener = callback;
        return () => {};
      },
    },
    'current',
  );
  listener({
    runtimeInstanceId: 'current',
    sequence: 2,
    event: {
      type: 'agent.navigation.changed',
      changes: [{ operation: 'invalidate', workspaceId: 'workspace', version: 1 }],
    },
  } as RuntimeEventEnvelope);
  pending.shift()!(snapshot('working'));
  await tick();
  expect(counts.at(-1)).toBe(0);
  pending.shift()!(snapshot('done'));
  await tick();
  expect(counts.at(-1)).toBe(0);
  observer.refresh();
  observer.disconnect();
  pending.shift()!(snapshot('working'));
  await tick();
  expect(counts.at(-1)).toBe(0);
});
