import { expect, test } from 'bun:test';
import {
  composerSkillInsertion,
  detectComposerTrigger,
  reconcileComposerTrigger,
  resolveInlineRanges,
} from '../src/renderer/features/chat/chat-composer-document';
import { createChatReferencePlugin } from '../src/renderer/features/chat/chat-markdown';

test('keeps a button menu open across focus-only updates and suppresses its underlying trigger on close', () => {
  const buttonTrigger = { marker: '/', query: '', start: 0, end: 0, source: 'button' as const };
  const textTrigger = detectComposerTrigger('/', 1, []);

  expect(reconcileComposerTrigger(buttonTrigger, null, null)).toEqual(buttonTrigger);
  expect(reconcileComposerTrigger(null, textTrigger, JSON.stringify(textTrigger))).toBeNull();
});
import type { ChatContext, ChatDraftDocument } from '@hearth/contracts';

const context: ChatContext = {
  id: '40bd6ac2-2897-49f7-a451-31860c81c718',
  kind: 'file',
  label: 'src/main.ts',
  text: 'File: src/main.ts',
};
const document: ChatDraftDocument = { version: 1, contexts: [context], images: [] };

test('detects an interior multiline trigger with its exact replacement range', () => {
  expect(detectComposerTrigger('hello\n@mai suffix', 10, [])).toEqual({
    marker: '@',
    query: 'mai',
    start: 6,
    end: 10,
  });
  expect(detectComposerTrigger('email@example.com', 17, [])).toBeNull();
  expect(
    detectComposerTrigger('@main', 5, [{ start: 0, end: 5, contextId: context.id }]),
  ).toBeNull();
});

test('uses slash for commands and Skills without treating dollar text as a trigger', () => {
  expect(detectComposerTrigger('/review', 7, [])).toEqual({
    marker: '/',
    query: 'review',
    start: 0,
    end: 7,
  });
  expect(detectComposerTrigger('$review', 7, [])).toBeNull();
});

test('inserts file Skills as slash text and only marks native Skills for direct dispatch', () => {
  expect(composerSkillInsertion({ kind: 'file', invocation: 'review' })).toEqual({
    text: '/review ',
  });
  expect(composerSkillInsertion({ kind: 'native', invocation: '/skill:review' })).toEqual({
    text: '/skill:review ',
    nativeCommand: 'skill:review',
  });
});

test('restores unambiguous legacy references but never guesses repeated labels', () => {
  expect(resolveInlineRanges('@src/main.ts ', document)).toEqual([
    { contextId: context.id, start: 0, end: 12 },
  ]);
  expect(resolveInlineRanges('@src/main.ts @src/main.ts', document)).toEqual([]);
  expect(resolveInlineRanges('email@src/main.ts', document)).toEqual([]);
});

test('explicit empty references keep ordinary text ordinary', () => {
  expect(
    resolveInlineRanges('@src/main.ts', {
      ...document,
      inlineReferences: { version: 1, ranges: [] },
    }),
  ).toEqual([]);
});

test('validates repeated, stale and overlapping reference positions', () => {
  const ranges = [
    { contextId: context.id, start: 0, end: 12 },
    { contextId: context.id, start: 13, end: 25 },
  ];
  expect(
    resolveInlineRanges('@src/main.ts @src/main.ts', {
      ...document,
      inlineReferences: { version: 1, ranges },
    }),
  ).toEqual(ranges);
  expect(
    resolveInlineRanges('ordinary text', { ...document, inlineReferences: { version: 1, ranges } }),
  ).toEqual([]);
});

test('preserves spaces and special characters in explicitly positioned paths', () => {
  const special = { ...context, label: 'a b/[c]#?.ts' };
  const text = `@${special.label}`;
  expect(
    resolveInlineRanges(text, {
      ...document,
      contexts: [special],
      inlineReferences: {
        version: 1,
        ranges: [{ contextId: context.id, start: 0, end: text.length }],
      },
    }),
  ).toHaveLength(1);
});

test('turns only persisted inline references into semantic markdown links', () => {
  const content = `Review @${context.label} and leave @ordinary text unchanged`;
  const start = content.indexOf('@');
  const referenceDocument: ChatDraftDocument = {
    ...document,
    inlineReferences: {
      version: 1,
      ranges: [{ contextId: context.id, start, end: start + context.label.length + 1 }],
    },
  };
  const text = {
    type: 'text',
    value: content,
    position: { start: { offset: 0 }, end: { offset: content.length } },
  };
  const tree = { type: 'root', children: [{ type: 'paragraph', children: [text] }] };

  createChatReferencePlugin(content, referenceDocument)()(tree);

  expect(tree.children[0]!.children).toEqual([
    { type: 'text', value: 'Review ' },
    {
      type: 'link',
      url: `chat-reference:${encodeURIComponent(context.id)}`,
      children: [{ type: 'text', value: `@${context.label}` }],
    },
    { type: 'text', value: ' and leave @ordinary text unchanged' },
  ]);
});

test('leaves stale reference ranges as ordinary markdown text', () => {
  const content = 'Review ordinary text';
  const staleDocument: ChatDraftDocument = {
    ...document,
    inlineReferences: { version: 1, ranges: [{ contextId: context.id, start: 7, end: 19 }] },
  };
  const text = {
    type: 'text',
    value: content,
    position: { start: { offset: 0 }, end: { offset: content.length } },
  };
  const tree = { type: 'root', children: [{ type: 'paragraph', children: [text] }] };

  createChatReferencePlugin(content, staleDocument)()(tree);

  expect(tree.children[0]!.children).toEqual([text]);
});
