import { expect, test } from 'bun:test';
import {
  attachTerminalClipboard,
  decodeTerminalClipboard,
} from '../src/renderer/features/terminal/terminal-clipboard';

test('decodes UTF-8 clipboard writes and rejects queries, invalid base64 and invalid UTF-8', () => {
  const text = '中文🙂\nsecond line';
  expect(decodeTerminalClipboard('c;' + Buffer.from(text).toString('base64'))).toBe(text);
  expect(decodeTerminalClipboard(';')).toBe('');
  for (const input of ['c;?', 'c;@@', 'c;/w==', 'unexpected;YQ==', 'c;YQ=', 'missing'])
    expect(decodeTerminalClipboard(input)).toBeUndefined();
});

test('clipboard writes are limited to live output and never answer clipboard queries', async () => {
  let handler!: (value: string) => boolean | Promise<boolean>;
  let live = false;
  const writes: string[] = [];
  const errors: unknown[] = [];
  let disposed = false;
  const subscription = attachTerminalClipboard(
    {
      parser: {
        registerOscHandler(id: number, callback: typeof handler) {
          expect(id).toBe(52);
          handler = callback;
          return {
            dispose() {
              disposed = true;
            },
          };
        },
      } as never,
    },
    {
      isLive: () => live,
      writeText: async (text) => {
        writes.push(text);
        if (text === 'error') throw Error('clipboard unavailable');
      },
      onError: (reason) => errors.push(reason),
    },
  );
  handler('c;YQ==');
  live = true;
  handler('c;?');
  handler('c;YQ==');
  handler('c;ZXJyb3I=');
  await Promise.resolve();
  expect(writes).toEqual(['a', 'error']);
  expect(errors).toHaveLength(1);
  subscription.dispose();
  expect(disposed).toBe(true);
});

test('rejects oversized clipboard payloads before decoding', () => {
  expect(
    decodeTerminalClipboard('c;' + 'A'.repeat(Math.ceil((16 * 1024 * 1024) / 3) * 4 + 4)),
  ).toBeUndefined();
});
