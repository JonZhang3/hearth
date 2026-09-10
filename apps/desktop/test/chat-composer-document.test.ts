import { expect, test } from 'bun:test';
import { detectComposerTrigger, resolveInlineRanges } from '../src/renderer/features/chat/chat-composer-document';
import type { ChatContext, ChatDraftDocument } from '@hearth/contracts';

const context: ChatContext = { id: '40bd6ac2-2897-49f7-a451-31860c81c718', kind: 'file', label: 'src/main.ts', text: 'File: src/main.ts' };
const document: ChatDraftDocument = { version: 1, contexts: [context], images: [] };

test('detects an interior multiline trigger with its exact replacement range', () => {
  expect(detectComposerTrigger('hello\n@mai suffix', 10, [])).toEqual({ marker: '@', query: 'mai', start: 6, end: 10 });
  expect(detectComposerTrigger('email@example.com', 17, [])).toBeNull();
  expect(detectComposerTrigger('@main', 5, [{ start: 0, end: 5, contextId: context.id }])).toBeNull();
});

test('restores unambiguous legacy references but never guesses repeated labels', () => {
  expect(resolveInlineRanges('@src/main.ts ', document)).toEqual([{ contextId: context.id, start: 0, end: 12 }]);
  expect(resolveInlineRanges('@src/main.ts @src/main.ts', document)).toEqual([]);
  expect(resolveInlineRanges('email@src/main.ts', document)).toEqual([]);
});

test('explicit empty references keep ordinary text ordinary', () => {
  expect(resolveInlineRanges('@src/main.ts', { ...document, inlineReferences: { version: 1, ranges: [] } })).toEqual([]);
});

test('validates repeated, stale and overlapping reference positions', () => {
  const ranges = [{ contextId: context.id, start: 0, end: 12 }, { contextId: context.id, start: 13, end: 25 }];
  expect(resolveInlineRanges('@src/main.ts @src/main.ts', { ...document, inlineReferences: { version: 1, ranges } })).toEqual(ranges);
  expect(resolveInlineRanges('ordinary text', { ...document, inlineReferences: { version: 1, ranges } })).toEqual([]);
});

test('preserves spaces and special characters in explicitly positioned paths', () => {
  const special = { ...context, label: 'a b/[c]#?.ts' };
  const text = `@${special.label}`;
  expect(resolveInlineRanges(text, { ...document, contexts: [special], inlineReferences: { version: 1, ranges: [{ contextId: context.id, start: 0, end: text.length }] } })).toHaveLength(1);
});
