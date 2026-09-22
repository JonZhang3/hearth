import { expect, test } from 'bun:test';
import { extractProposedPlan, splitProposedPlan, splitStreamingProposedPlan } from './chat-plan';

test('ordinary planning discussion never becomes an executable document', () => {
  expect(extractProposedPlan('Hello, I can help you plan.')).toBeUndefined();
  expect(extractProposedPlan('<proposed_plan>unfinished')).toBeUndefined();
  expect(extractProposedPlan('<proposed_plan> </proposed_plan>')).toBeUndefined();
  expect(
    extractProposedPlan('```xml\n<proposed_plan>example</proposed_plan>\n```'),
  ).toBeUndefined();
});

test('extracts the completed document while preserving fenced commands inside it', () => {
  expect(
    extractProposedPlan(
      'Discussion\n<proposed_plan>\n# Plan\n```sh\nbun test\n```\n</proposed_plan>\nAfter',
    ),
  ).toBe('# Plan\n```sh\nbun test\n```');
  expect(
    extractProposedPlan(
      '~~~xml\n<proposed_plan>example</proposed_plan>\n~~~\n<proposed_plan>real</proposed_plan>',
    ),
  ).toBe('real');
});

test('preserves surrounding discussion separately from executable content', () => {
  expect(splitProposedPlan('Before\n<proposed_plan>Plan</proposed_plan>\nAfter')).toEqual({
    before: 'Before',
    plan: 'Plan',
    after: 'After',
  });
});

test('exposes unfinished plan content for streaming presentation without making it executable', () => {
  expect(splitStreamingProposedPlan('Context\n<proposed_plan>\n# Plan\n\n1. Inspect')).toEqual({
    plan: '# Plan\n\n1. Inspect',
    before: 'Context',
    after: '',
    complete: false,
  });
  expect(splitProposedPlan('<proposed_plan>\n# Plan')).toBeUndefined();
  expect(extractProposedPlan('<proposed_plan>\n# Plan')).toBeUndefined();
});
