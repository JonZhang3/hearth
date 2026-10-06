import { expect, test } from 'bun:test';
import { WorkspaceAgentSummarySchema, type WorkspaceAgentSummary } from '@hearth/contracts';

import {
  buildChatAgentNotificationId,
  resolveChatAgentNotificationSummary,
} from '../src/renderer/features/agent-notification';

function chatSummary(activity: string, sequence = 1) {
  return WorkspaceAgentSummarySchema.parse({
    kind: 'chat',
    threadId: 'thread-1',
    workspaceId: 'workspace-1',
    tabId: null,
    title: 'Current work',
    providerKind: 'codex',
    providerInstanceId: 'codex',
    modelId: 'model',
    activity,
    sequence,
    createdAt: '2026-10-06T00:00:00.000Z',
    updatedAt: '2026-10-06T00:00:00.000Z',
    sortAt: '2026-10-06T00:00:00.000Z',
    lastResponseAt: null,
    completionId: null,
  }) as Extract<WorkspaceAgentSummary, { kind: 'chat' }>;
}

/** Holds language initialization until the test has delivered newer navigation state. */
function deferredReady() {
  let resolve!: () => void;
  const promise = new Promise<void>((accept) => {
    resolve = accept;
  });
  return { promise, resolve };
}

for (const activity of ['waiting-input', 'waiting-permission', 'done']) {
  test(`discards ${activity} when the Chat resumes before language initialization`, async () => {
    const ready = deferredReady();
    const observed = chatSummary(activity);
    let current = observed;
    let reads = 0;
    const pending = resolveChatAgentNotificationSummary(observed, ready.promise, () => {
      reads += 1;
      return current;
    });
    expect(reads).toBe(0);
    current = chatSummary('working', 2);
    ready.resolve();
    expect(await pending).toBeUndefined();
    expect(reads).toBe(1);
  });
}

test('discards a removed Chat and mismatched or older navigation state', async () => {
  const observed = chatSummary('waiting-input', 2);
  for (const current of [
    undefined,
    { ...observed, threadId: 'other-thread' },
    { ...observed, workspaceId: 'other-workspace' },
    chatSummary('waiting-input', 1),
  ] as Array<WorkspaceAgentSummary | undefined>) {
    expect(
      await resolveChatAgentNotificationSummary(observed, Promise.resolve(), () => current),
    ).toBeUndefined();
  }
});

test('keeps a valid delayed notification and reads the latest title and sequence', async () => {
  const ready = deferredReady();
  const observed = chatSummary('waiting-input');
  let current = observed;
  const pending = resolveChatAgentNotificationSummary(observed, ready.promise, () => current);
  current = { ...observed, title: 'Renamed work', sequence: 2 };
  ready.resolve();
  expect(await pending).toEqual(current);
});

test('waits for the initial navigation snapshot before checking a valid Chat', async () => {
  const ready = deferredReady();
  const observed = chatSummary('waiting-input');
  let current: WorkspaceAgentSummary | undefined;
  const pending = resolveChatAgentNotificationSummary(observed, ready.promise, () => current);
  current = observed;
  ready.resolve();
  expect(await pending).toEqual(observed);
});

test('coalesces notification identities when a Chat returns to the same waiting status', async () => {
  const ready = deferredReady();
  let current = chatSummary('waiting-input');
  const first = resolveChatAgentNotificationSummary(current, ready.promise, () => current);
  current = chatSummary('working', 2);
  current = chatSummary('waiting-input', 3);
  const second = resolveChatAgentNotificationSummary(current, ready.promise, () => current);
  ready.resolve();
  const [left, right] = await Promise.all([first, second]);
  expect(left).toEqual(current);
  expect(right).toEqual(current);
  expect(buildChatAgentNotificationId(left!.threadId, left!.sequence, 'waiting-input')).toBe(
    buildChatAgentNotificationId(right!.threadId, right!.sequence, 'waiting-input'),
  );
});
