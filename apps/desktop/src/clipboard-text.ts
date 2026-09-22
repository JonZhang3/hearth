export const CLIPBOARD_DIRECT_PASTE_MAX_BYTES = 64 * 1024;
export const CLIPBOARD_TEXT_MAX_BYTES = 16 * 1024 * 1024;

export type ClipboardReadResult = { ok: true; text: string } | { ok: false; reason: 'too-large' };

export type ClipboardTextSize = 'direct' | 'chunked' | 'too-large';

/** Measures UTF-8 bytes without allocating a second copy of the clipboard text. */
export function measureClipboardTextBytes(
  text: string,
  stopAfterBytes = Number.POSITIVE_INFINITY,
): {
  byteLength: number;
  exceededLimit: boolean;
} {
  let byteLength = 0;
  for (let index = 0; index < text.length; index += 1) {
    const codeUnit = text.charCodeAt(index);
    if (codeUnit < 0x80) byteLength += 1;
    else if (codeUnit < 0x800) byteLength += 2;
    else if (codeUnit >= 0xd800 && codeUnit <= 0xdbff && index + 1 < text.length) {
      const nextCodeUnit = text.charCodeAt(index + 1);
      if (nextCodeUnit >= 0xdc00 && nextCodeUnit <= 0xdfff) {
        byteLength += 4;
        index += 1;
      } else byteLength += 3;
    } else byteLength += 3;
    if (byteLength > stopAfterBytes) return { byteLength, exceededLimit: true };
  }
  return { byteLength, exceededLimit: false };
}

/** Classifies text against the editor's direct, chunked, and rejected paste ranges. */
export function classifyClipboardText(
  text: string,
  limits: {
    directMaxBytes?: number;
    maxBytes?: number;
  } = {},
): ClipboardTextSize {
  const maxBytes = limits.maxBytes ?? CLIPBOARD_TEXT_MAX_BYTES;
  const directMaxBytes = Math.min(
    limits.directMaxBytes ?? CLIPBOARD_DIRECT_PASTE_MAX_BYTES,
    maxBytes,
  );
  if (text.length > maxBytes) return 'too-large';
  const directMeasurement = measureClipboardTextBytes(text, directMaxBytes);
  if (!directMeasurement.exceededLimit) return 'direct';
  return measureClipboardTextBytes(text, maxBytes).exceededLimit ? 'too-large' : 'chunked';
}

/** Produces the bounded result returned across the privileged Clipboard bridge. */
export function createClipboardReadResult(
  text: string,
  maxBytes = CLIPBOARD_TEXT_MAX_BYTES,
): ClipboardReadResult {
  if (text.length > maxBytes || measureClipboardTextBytes(text, maxBytes).exceededLimit) {
    return { ok: false, reason: 'too-large' };
  }
  return { ok: true, text };
}
