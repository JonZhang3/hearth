import { describe, expect, test } from 'bun:test';

import { SUPPORTED_LOCALES } from '../src/renderer/i18n';
import {
  formatSourceControlCompactNumber,
  formatSourceControlNumber,
} from '../src/renderer/features/source-control/source-control-number-format';

describe('Source Control number formatting', () => {
  test('groups every three integer digits for every supported locale', () => {
    for (const locale of SUPPORTED_LOCALES) {
      expect(formatSourceControlNumber(0, locale)).toBe('0');
      expect(formatSourceControlNumber(999, locale)).toBe('999');
      expect(formatSourceControlNumber(1_000, locale)).toBe('1,000');
      expect(formatSourceControlNumber(3_126, locale)).toBe('3,126');
      expect(formatSourceControlNumber(12_345_678, locale)).toBe('12,345,678');
    }
  });

  test('compacts comparison metrics to three significant digits and promotes rounded units', () => {
    expect(formatSourceControlCompactNumber(0, 'en')).toBe('0');
    expect(formatSourceControlCompactNumber(999, 'en')).toBe('999');
    expect(formatSourceControlCompactNumber(1_000, 'en')).toBe('1K');
    expect(formatSourceControlCompactNumber(2_767, 'en')).toBe('2.77K');
    expect(formatSourceControlCompactNumber(503_412, 'en')).toBe('503K');
    expect(formatSourceControlCompactNumber(2_030_021, 'en')).toBe('2.03M');
    expect(formatSourceControlCompactNumber(999_950, 'en')).toBe('1M');
  });
});
