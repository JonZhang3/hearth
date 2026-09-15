import { describe, expect, test } from 'bun:test';
import { chatPlanBody, chatPlanFilename, chatPlanTitle } from '../src/renderer/features/chat/chat-plan-card';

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
});
