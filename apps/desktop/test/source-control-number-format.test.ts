import { describe, expect, test } from 'bun:test';

import { SUPPORTED_LOCALES } from '../src/renderer/i18n';
import { formatSourceControlNumber } from '../src/renderer/features/source-control/source-control-number-format';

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
});
