import { z } from 'zod';

/** Creates a non-empty string Schema bounded by Unicode code points. */
export function unicodeTextSchema(maxCharacters: number, label: string) {
  return z
    .string()
    .min(1)
    .refine(
      (value) => Array.from(value).length <= maxCharacters,
      `${label} exceeds ${maxCharacters} Unicode characters.`,
    );
}
