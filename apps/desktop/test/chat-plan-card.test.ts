import { describe, expect, test } from 'bun:test';
import {
  chatPlanBody,
  chatPlanFilename,
  chatPlanIsLong,
  chatPlanStreamingClose,
  chatPlanStreamingStep,
  chatPlanTitle,
  type ChatPlanStreamingState,
} from '../src/renderer/features/chat/chat-plan-card';

describe('Chat Plan card presentation', () => {
  test('promotes the first heading without repeating it in the body', () => {
    const content = 'Context\n\n# Repair plan\n\n1. Inspect\n2. Verify';
    expect(chatPlanTitle(content)).toBe('Repair plan');
    expect(chatPlanBody(content)).toBe('Context\n\n1. Inspect\n2. Verify');
  });

  test('builds a portable title-derived filename', () => {
    expect(chatPlanFilename('# Fix: Chat/View?\n\nDetails')).toBe('Fix-Chat-View.md');
    expect(chatPlanFilename('No heading')).toBe('plan.md');
  });

  test('previews only Plans long enough to be worth previewing', () => {
    expect(chatPlanIsLong('short')).toBe(false);
    expect(chatPlanIsLong('x'.repeat(900))).toBe(false);
    expect(chatPlanIsLong('x'.repeat(901))).toBe(true);
    expect(chatPlanIsLong('line\n'.repeat(20).trimEnd())).toBe(false);
    expect(chatPlanIsLong('line\n'.repeat(21).trimEnd())).toBe(true);
  });
});

describe('Chat Plan streamed disclosure', () => {
  /** Mirrors how the card seeds its state from the status the row mounted with. */
  const mount = (streaming: boolean): ChatPlanStreamingState => ({ open: streaming, streaming });

  test('holds a Plan open while it is written and closes it once it settles', () => {
    const opened = chatPlanStreamingStep(mount(false), true);
    expect(opened).toEqual({ open: true, streaming: true });
    expect(chatPlanStreamingStep(opened, false)).toEqual({ open: false, streaming: false });
  });

  test('leaves a Plan that was already complete when it mounted collapsed', () => {
    const state = mount(false);
    expect(chatPlanStreamingStep(state, false)).toBe(state);
  });

  test('keeps a Plan open across a remount in the middle of the stream', () => {
    const state = mount(true);
    expect(state.open).toBe(true);
    expect(chatPlanStreamingStep(state, true)).toBe(state);
    expect(chatPlanStreamingStep(state, false)).toEqual({ open: false, streaming: false });
  });

  test('does not reopen a Plan the reader collapsed mid-stream', () => {
    const collapsed: ChatPlanStreamingState = { open: false, streaming: true };
    expect(chatPlanStreamingStep(collapsed, true)).toBe(collapsed);
    expect(chatPlanStreamingStep(collapsed, false)).toEqual({ open: false, streaming: false });
  });

  test('the reader collapsing a streamed Plan is the same transition as it settling closed', () => {
    const closed = chatPlanStreamingClose(mount(true));
    expect(closed).toEqual({ open: false, streaming: true });
    // Reapplied by the settling effect on its next run, this must be a no-op, not a re-trigger.
    expect(chatPlanStreamingStep(closed, true)).toBe(closed);
  });

  test('closing an already-collapsed Plan changes nothing', () => {
    const collapsed = mount(false);
    expect(chatPlanStreamingClose(collapsed)).toBe(collapsed);
  });
});
