import { expect, test } from 'bun:test';
import { createChatTextSharing } from '../src/renderer/features/chat/chat-text-sharing';

test('preserves complete historical payloads and immutable row identities across updates', () => {
  const share = createChatTextSharing();
  const output = '完整工具输出\n'.repeat(1_000);
  const activity = {
    detail: output,
    payload: { detail: output, data: { params: { diff: output } } },
  };
  const input = { activities: [activity], messages: [{ content: output }] };
  const first = share(input);
  expect(first).toEqual(input);
  expect(first).not.toBe(input);
  expect(first.activities[0]).not.toBe(activity);
  const next = share({ ...input, activities: [...first.activities, { detail: 'new output' }] });
  expect(next.activities[0]).toBe(first.activities[0]);
  expect(share(input)).toBe(first);
  expect(share(first)).toBe(first);
  expect(input.activities[0]).toBe(activity);
});

test('preserves transport values, sparse arrays, cycles, and prototype-shaped JSON keys', () => {
  const share = createChatTextSharing();
  const sparse = new Array(3);
  sparse[1] = { text: 'x'.repeat(4_000) };
  const input = JSON.parse('{"__proto__":{"text":"safe"}}');
  input.self = input;
  input.values = sparse;
  input.date = new Date(0);
  const result = share(input);
  expect(result.self).toBe(result);
  expect(Object.getPrototypeOf(result)).toBe(Object.prototype);
  expect(Object.hasOwn(result, '__proto__')).toBe(true);
  expect(result.__proto__).toEqual({ text: 'safe' });
  expect(result.values.length).toBe(3);
  expect(0 in result.values).toBe(false);
  expect(2 in result.values).toBe(false);
  expect(result.date).toBe(input.date);
});

test('keeps oversized values intact when the sharing budget cannot retain them', () => {
  const share = createChatTextSharing(128);
  const input = { output: 'x'.repeat(100_000) };
  expect(share(input)).toEqual(input);
  expect(share(null)).toBeNull();
});
