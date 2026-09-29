import { describe, expect, test } from 'bun:test';

import { chatComposerSurfaceKey } from '../src/renderer/features/chat/chat-composer-transition';

describe('Chat Composer surface transitions', () => {
  test('switches directly to the Composer while Plan acknowledgement is still pending', () => {
    expect(
      chatComposerSurfaceKey({
        threadId: 'thread',
        writerBlocked: false,
        actionablePlanId: 'plan',
        showingPlanDecision: false,
      }),
    ).toBe('thread:composer');
  });

  test('keys only surfaces that replace the Composer', () => {
    expect(
      chatComposerSurfaceKey({
        threadId: 'thread',
        writerBlocked: false,
        actionablePlanId: 'plan',
        showingPlanDecision: true,
      }),
    ).toBe('thread:plan');
    expect(
      chatComposerSurfaceKey({
        threadId: 'thread',
        writerBlocked: false,
        pendingRequestId: 'question',
        actionablePlanId: 'plan',
        showingPlanDecision: true,
      }),
    ).toBe('thread:question');
    expect(
      chatComposerSurfaceKey({
        threadId: 'thread',
        writerBlocked: true,
        pendingRequestId: 'question',
        actionablePlanId: 'plan',
        showingPlanDecision: true,
      }),
    ).toBe('thread:writer-blocked');
  });
});
