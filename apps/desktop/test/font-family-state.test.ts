import { describe, expect, test } from 'bun:test';
import {
  applyFontFamilies,
  CODE_FONT_FAMILIES_STORAGE_KEY,
  DEFAULT_CODE_FONT_FAMILY,
  DEFAULT_UI_FONT_FAMILY,
  fontFamilyStack,
  normalizeFontFamilies,
  readStoredFontFamilies,
  UI_FONT_FAMILIES_STORAGE_KEY,
  writeStoredFontFamilies,
} from '../src/renderer/theme/typography-state';

function memoryStorage(initial: Record<string, string> = {}) {
  const values = new Map(Object.entries(initial));
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => {
      values.set(key, value);
    },
    values,
  };
}

describe('Font family preferences', () => {
  test('retains multilingual priority while trimming, deduplicating and rejecting invalid names', () => {
    expect(
      normalizeFontFamilies([' Menlo ', '苹方', 'menlo', '', null, 'bad\nname', 'Noto Sans JP']),
    ).toEqual(['Menlo', '苹方', 'Noto Sans JP']);
    expect(normalizeFontFamilies('Menlo, 苹方')).toEqual([]);
  });

  test('serializes literal names without allowing commas or CSS syntax to alter priority', () => {
    expect(
      fontFamilyStack(['A,B', 'quote"font', 'slash\\font', 'x; color: red'], 'monospace'),
    ).toBe('"A,B", "quote\\"font", "slash\\\\font", "x; color: red", monospace');
    expect(fontFamilyStack([], DEFAULT_CODE_FONT_FAMILY)).toBe(DEFAULT_CODE_FONT_FAMILY);
  });

  test('round trips ordered preferences and resets to defaults without changing the other stack', () => {
    const storage = memoryStorage();
    writeStoredFontFamilies(UI_FONT_FAMILIES_STORAGE_KEY, ['苹方', 'Arial'], storage);
    writeStoredFontFamilies(CODE_FONT_FAMILIES_STORAGE_KEY, ['Menlo', '苹方'], storage);
    expect(readStoredFontFamilies(UI_FONT_FAMILIES_STORAGE_KEY, storage)).toEqual([
      '苹方',
      'Arial',
    ]);
    expect(readStoredFontFamilies(CODE_FONT_FAMILIES_STORAGE_KEY, storage)).toEqual([
      'Menlo',
      '苹方',
    ]);
    writeStoredFontFamilies(UI_FONT_FAMILIES_STORAGE_KEY, [], storage);
    expect(readStoredFontFamilies(UI_FONT_FAMILIES_STORAGE_KEY, storage)).toEqual([]);
    expect(readStoredFontFamilies(CODE_FONT_FAMILIES_STORAGE_KEY, storage)).toEqual([
      'Menlo',
      '苹方',
    ]);
  });

  test('malformed or unavailable storage does not break the default fonts', () => {
    for (const raw of ['broken', 'null', '{}', '"Arial"']) {
      expect(
        readStoredFontFamilies(
          UI_FONT_FAMILIES_STORAGE_KEY,
          memoryStorage({ [UI_FONT_FAMILIES_STORAGE_KEY]: raw }),
        ),
      ).toEqual([]);
    }
    const unavailable = {
      getItem: () => {
        throw new Error('blocked');
      },
      setItem: () => {
        throw new Error('blocked');
      },
    };
    expect(readStoredFontFamilies(UI_FONT_FAMILIES_STORAGE_KEY, unavailable)).toEqual([]);
    expect(() =>
      writeStoredFontFamilies(UI_FONT_FAMILIES_STORAGE_KEY, ['Arial'], unavailable),
    ).not.toThrow();
  });

  test('separates UI, UI monospace labels, and code without changing either font size', () => {
    const properties = new Map<string, string>([
      ['--ui-font-size', '14px'],
      ['--code-font-size', '18px'],
    ]);
    const root = {
      style: {
        setProperty: (key: string, value: string) => {
          properties.set(key, value);
        },
      },
    } as unknown as HTMLElement;
    applyFontFamilies(['Arial'], ['Menlo', '苹方'], root);
    expect(properties.get('--ui-font-family')).toBe(`"Arial", ${DEFAULT_UI_FONT_FAMILY}`);
    expect(properties.get('--ui-monospace-font-family')).toBe(
      `"Arial", ${DEFAULT_CODE_FONT_FAMILY}`,
    );
    expect(properties.get('--code-font-family')).toBe(
      `"Menlo", "苹方", ${DEFAULT_CODE_FONT_FAMILY}`,
    );
    expect(properties.get('--ui-font-size')).toBe('14px');
    expect(properties.get('--code-font-size')).toBe('18px');
    applyFontFamilies([], [], root);
    expect(properties.get('--ui-font-family')).toBe(DEFAULT_UI_FONT_FAMILY);
    expect(properties.get('--code-font-family')).toBe(DEFAULT_CODE_FONT_FAMILY);
  });
});
