const INPUT_LIMIT_BYTES = 64 * 1024;

/** Splits terminal input with one linear Unicode pass while preserving write order at the caller. */
export function splitTerminalInput(value: string): string[] {
  const chunks: string[] = [];
  let current: string[] = [];
  let currentBytes = 0;
  for (const character of value) {
    const characterBytes = utf8CodePointBytes(character.codePointAt(0)!);
    if (currentBytes + characterBytes > INPUT_LIMIT_BYTES && current.length > 0) {
      chunks.push(current.join(''));
      current = [];
      currentBytes = 0;
    }
    current.push(character);
    currentBytes += characterBytes;
  }
  if (current.length > 0) chunks.push(current.join(''));
  return chunks;
}

/** Returns the UTF-8 width of one Unicode code point without allocating an encoded prefix. */
function utf8CodePointBytes(codePoint: number): number {
  if (codePoint <= 0x7f) return 1;
  if (codePoint <= 0x7ff) return 2;
  if (codePoint <= 0xffff) return 3;
  return 4;
}
