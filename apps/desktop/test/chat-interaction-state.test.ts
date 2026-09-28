import { expect, test } from 'bun:test';
import { ChatActivitySchema } from '@hearth/contracts';
import {
  chatQuestionAdvance,
  chatQuestionAnswerIsValid,
  chatQuestionSelectOption,
  questionAnswer,
  toolAwaitsApproval,
} from '../src/renderer/features/chat/chat-interaction-state';

/** Builds matching and unrelated native identifiers without relying on command text. */
function activity(patch: Record<string, unknown> = {}) {
  return ChatActivitySchema.parse({
    id: 'activity',
    threadId: 'thread',
    turnId: 'turn',
    itemId: 'tool',
    kind: 'tool',
    eventType: 'item.started',
    status: 'running',
    title: 'Command',
    payload: {},
    createdAt: '2026-09-12T00:00:00.000Z',
    updatedAt: '2026-09-12T00:00:00.000Z',
    ...patch,
  });
}

test('approval shimmer requires an exact tool identity in the same thread and turn', () => {
  const tool = activity();
  const approval = activity({ kind: 'approval', status: 'pending' });
  expect(toolAwaitsApproval(tool, [approval])).toBe(true);
  for (const patch of [
    { threadId: 'other' },
    { turnId: 'old' },
    { itemId: 'other' },
    { itemId: undefined },
    { status: 'done' },
    { kind: 'user-input' },
  ]) {
    expect(toolAwaitsApproval(tool, [{ ...approval, ...patch } as typeof approval])).toBe(false);
  }
  expect(
    toolAwaitsApproval(activity({ itemId: 'part', toolCallId: 'call' }), [
      activity({ kind: 'approval', status: 'pending', itemId: 'call' }),
    ]),
  ).toBe(true);
});

test('custom text matching an option remains a custom answer rather than a selection', () => {
  const question = { id: 'q', title: 'Choose', options: [{ value: 'same', label: 'Same' }] };
  const record = activity({
    payload: { answers: { q: ['same'] } },
    answerDetails: { q: { selected: [], custom: 'same' } },
  });
  expect(questionAnswer(record, question)).toEqual({ selected: [], custom: 'same' });
  expect(questionAnswer({ ...record, answerDetails: undefined }, question)).toEqual({
    selected: ['same'],
    custom: undefined,
  });
  expect(questionAnswer(record, { ...question, secret: true })).toEqual({
    selected: [],
    custom: undefined,
  });
});

test('legacy answers retain all selected choices and unmatched text', () => {
  const question = {
    id: 'q',
    title: 'Choose',
    options: [
      { value: 'a', label: 'A' },
      { value: 'b', label: 'B' },
    ],
  };
  expect(
    questionAnswer(activity({ payload: { answers: { q: ['a', 'b', 'custom'] } } }), question),
  ).toEqual({ selected: ['a', 'b'], custom: 'custom' });
});

test('question navigation advances in order and revisits the first missing required answer', () => {
  const questions = [
    { id: 'first', title: 'First' },
    { id: 'optional', title: 'Optional', required: false },
    { id: 'last', title: 'Last' },
  ];
  expect(chatQuestionAdvance(questions, {}, 0)).toEqual({ kind: 'navigate', step: 1 });
  expect(
    chatQuestionAdvance(
      questions,
      {
        last: { selected: ['yes'] },
        optional: { selected: [], custom: '' },
      },
      2,
    ),
  ).toEqual({ kind: 'navigate', step: 0 });
  expect(
    chatQuestionAdvance(
      questions,
      {
        first: { selected: ['yes'] },
        optional: { selected: [], custom: '' },
        last: { selected: [], custom: 'done' },
      },
      2,
    ),
  ).toEqual({ kind: 'submit' });
  expect(
    chatQuestionAdvance(
      [
        { id: 'first', title: 'First', required: false },
        { id: 'last', title: 'Last', required: false },
      ],
      { last: { selected: [], custom: '' } },
      1,
    ),
  ).toEqual({ kind: 'submit' });
});

test('question validation accepts optional and prefilled answers without weakening required input', () => {
  expect(chatQuestionAnswerIsValid({ id: 'q', title: 'Required' }, undefined)).toBe(false);
  expect(
    chatQuestionAnswerIsValid({ id: 'q', title: 'Optional', required: false }, undefined),
  ).toBe(true);
  expect(
    chatQuestionAnswerIsValid({ id: 'q', title: 'Prefilled', prefill: 'value' }, undefined),
  ).toBe(true);
  expect(
    chatQuestionAnswerIsValid(
      { id: 'q', title: 'Cleared prefill', prefill: 'value' },
      { selected: [], custom: '' },
    ),
  ).toBe(false);
});

test('single and multiple option selection clears custom text and toggles only multiple values', () => {
  const answer = { selected: ['a'], custom: 'stale' };
  expect(chatQuestionSelectOption({ id: 'q', title: 'Single' }, answer, 'b')).toEqual({
    selected: ['b'],
    custom: '',
  });
  const multiple = { id: 'q', title: 'Multiple', multiple: true };
  expect(chatQuestionSelectOption(multiple, answer, 'b')).toEqual({
    selected: ['a', 'b'],
    custom: '',
  });
  expect(chatQuestionSelectOption(multiple, answer, 'a')).toEqual({
    selected: [],
    custom: '',
  });
});
