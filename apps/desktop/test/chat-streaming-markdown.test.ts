import { expect, test } from 'bun:test';
import { streamingMarkdownBlocks } from '../src/renderer/features/chat/chat-markdown';

test('streaming Markdown keeps completed blocks stable and reparses the tail', () => {
  const first = streamingMarkdownBlocks('message:body', 'First paragraph.\n\nSecond');
  expect(first).toHaveLength(2);
  expect(first[0]).toMatchObject({ content: 'First paragraph.\n\n', mutable: false });
  expect(first[1]).toMatchObject({ content: 'Second', mutable: true });

  const next = streamingMarkdownBlocks(
    'message:body',
    'First paragraph.\n\nSecond paragraph.\n\nThird',
  );
  expect(next[0]).toBe(first[0]);
  expect(next.map(({ content }) => content)).toEqual([
    'First paragraph.\n\n',
    'Second paragraph.\n\n',
    'Third',
  ]);
  expect(next.map(({ mutable }) => mutable)).toEqual([false, false, true]);
});

test('streaming Markdown retains incomplete fenced code in the mutable tail', () => {
  const blocks = streamingMarkdownBlocks('message:fence', 'Before.\n\n```ts\nconst value = 1;');
  expect(blocks).toHaveLength(2);
  expect(blocks[0]?.mutable).toBe(false);
  expect(blocks[1]).toMatchObject({ content: '```ts\nconst value = 1;', mutable: true });
});

test('streaming Markdown resets safely when content is replaced', () => {
  streamingMarkdownBlocks('message:replace', 'Old paragraph.\n\nTail');
  const replaced = streamingMarkdownBlocks('message:replace', 'New content');
  expect(replaced).toEqual([{ start: 0, end: 11, content: 'New content', mutable: true }]);
});
