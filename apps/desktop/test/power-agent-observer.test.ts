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

test('streamed metadata updates stay incremental and old sequences cannot undo current activity', async () => {
  let listener: (event: RuntimeEventEnvelope) => void = () => {};
  let reads = 0;
  const counts: number[] = [];
  const observer = new PowerAgentObserver((count) => counts.push(count));
  observer.connect(
    {
      request: async () => {
        reads++;
        return snapshot('working');
      },
      subscribe: (callback) => {
        listener = callback;
        return () => {};
      },
    },
    'current',
  );
  await tick();
  const emit = (sequence: number, activity: string) =>
    listener({
      runtimeInstanceId: 'current',
      sequence,
      event: {
        type: 'agent.navigation.changed',
        changes: [{ operation: 'upsert', summary: snapshot(activity).items[0], active: true }],
      },
    } as RuntimeEventEnvelope);
  for (let sequence = 2; sequence <= 100; sequence++) emit(sequence, 'working');
  expect(reads).toBe(1);
  expect(counts).toEqual([0, 1]);
  emit(101, 'done');
  emit(100, 'working');
  expect(counts.at(-1)).toBe(0);
  observer.disconnect();
});
