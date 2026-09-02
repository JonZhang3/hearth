import { describe, expect, test } from 'bun:test';

import {
  CLIPBOARD_DIRECT_PASTE_MAX_BYTES,
  CLIPBOARD_TEXT_MAX_BYTES,
  classifyClipboardText,
  createClipboardReadResult,
  measureClipboardTextBytes,
} from '../src/clipboard-text';

describe('bounded Clipboard text', () => {
  test('measures ASCII, CJK, and supplementary characters as UTF-8 bytes', () => {
    expect(measureClipboardTextBytes('abc').byteLength).toBe(3);
    expect(measureClipboardTextBytes('中文').byteLength).toBe(6);
    expect(measureClipboardTextBytes('😀').byteLength).toBe(4);
  });

  test('classifies exact direct and total byte boundaries', () => {
    expect(classifyClipboardText('😀', { directMaxBytes: 4, maxBytes: 8 })).toBe('direct');
    expect(classifyClipboardText('😀a', { directMaxBytes: 4, maxBytes: 8 })).toBe('chunked');
    expect(classifyClipboardText('😀中文', { directMaxBytes: 4, maxBytes: 9 })).toBe('too-large');
  });

  test('enforces the production direct and total limits exactly', () => {
    expect(classifyClipboardText('x'.repeat(CLIPBOARD_DIRECT_PASTE_MAX_BYTES))).toBe('direct');
    expect(classifyClipboardText('x'.repeat(CLIPBOARD_DIRECT_PASTE_MAX_BYTES + 1))).toBe('chunked');
    expect(classifyClipboardText('x'.repeat(CLIPBOARD_TEXT_MAX_BYTES))).toBe('chunked');
    expect(classifyClipboardText('x'.repeat(CLIPBOARD_TEXT_MAX_BYTES + 1))).toBe('too-large');
  });

  test('rejects text before it crosses the privileged bridge', () => {
    expect(createClipboardReadResult('abcd', 4)).toEqual({ ok: true, text: 'abcd' });
    expect(createClipboardReadResult('中文', 5)).toEqual({ ok: false, reason: 'too-large' });
  });
});
