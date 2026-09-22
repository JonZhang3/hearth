import { describe, expect, test } from 'bun:test';

import {
  TRANSLATION_CATALOGS,
  matchSupportedLocale,
  readPreferredLanguages,
  resolveSupportedLocale,
} from '../src/renderer/i18n';
import { getTabDisplayTitle } from '../src/renderer/features/workspace/tab-titles';

/** Returns every leaf key so locale catalogs can be compared independent of object order. */
function catalogKeys(value: object, prefix = ''): string[] {
  return Object.entries(value).flatMap(([key, entry]) => {
    const path = prefix ? `${prefix}.${key}` : key;
    return entry && typeof entry === 'object' ? catalogKeys(entry, path) : [path];
  });
}

/** Returns every leaf value for the non-empty translation invariant. */
function catalogValues(value: object): string[] {
  return Object.values(value).flatMap((entry) =>
    entry && typeof entry === 'object' ? catalogValues(entry) : [String(entry)],
  );
}

describe('desktop locale resolution', () => {
  test('maps supported English, Japanese, and Chinese language tags', () => {
    expect(matchSupportedLocale('en-GB')).toBe('en');
    expect(matchSupportedLocale('ja-JP')).toBe('ja');
    expect(matchSupportedLocale('zh')).toBe('zh-CN');
    expect(matchSupportedLocale('zh-Hans')).toBe('zh-CN');
    expect(matchSupportedLocale('zh-CN')).toBe('zh-CN');
    expect(matchSupportedLocale('zh-SG')).toBe('zh-CN');
    expect(matchSupportedLocale('zh-Hans-SG')).toBe('zh-CN');
    expect(matchSupportedLocale('zh-Hant')).toBe('zh-TW');
    expect(matchSupportedLocale('zh-Hant-TW')).toBe('zh-TW');
    expect(matchSupportedLocale('zh-TW')).toBe('zh-TW');
    expect(matchSupportedLocale('zh-HK')).toBe('zh-HK');
    expect(matchSupportedLocale('zh-MO')).toBe('zh-HK');
  });

  test('uses the first supported preference and falls back to English', () => {
    expect(resolveSupportedLocale(['fr-FR', 'ja-JP', 'en-US'])).toBe('ja');
    expect(resolveSupportedLocale(['fr-FR', 'de-DE'])).toBe('en');
  });

  test('falls back to browser preferences when the Electron bridge fails or is empty', async () => {
    expect(
      await readPreferredLanguages(async () => {
        throw new Error('unavailable');
      }, ['zh-TW']),
    ).toEqual(['zh-TW']);
    expect(await readPreferredLanguages(async () => [], ['ja-JP'])).toEqual(['ja-JP']);
  });
});

test('all translation catalogs have the same non-empty leaves', () => {
  const englishKeys = catalogKeys(TRANSLATION_CATALOGS.en).sort();
  for (const catalog of Object.values(TRANSLATION_CATALOGS)) {
    expect(catalogKeys(catalog).sort()).toEqual(englishKeys);
    expect(catalogValues(catalog).every((value) => value.trim().length > 0)).toBeTrue();
  }
});

test('localizes Agent terminology instead of exposing the English product term', () => {
  expect(TRANSLATION_CATALOGS.en.providerHistory.title).toBe('Resume Agent session');
  expect(TRANSLATION_CATALOGS['zh-CN'].providerHistory.title).toBe('恢复智能体会话');
  expect(TRANSLATION_CATALOGS['zh-TW'].providerHistory.title).toBe('恢復智能體工作階段');
  expect(TRANSLATION_CATALOGS['zh-HK'].providerHistory.title).toBe('恢復智能體工作階段');
  expect(TRANSLATION_CATALOGS.ja.providerHistory.title).toBe('エージェントセッションを再開');

  for (const catalog of [
    TRANSLATION_CATALOGS['zh-CN'],
    TRANSLATION_CATALOGS['zh-TW'],
    TRANSLATION_CATALOGS['zh-HK'],
    TRANSLATION_CATALOGS.ja,
  ]) {
    expect(catalogValues(catalog).some((value) => /\bAgent\b/.test(value))).toBeFalse();
  }
});

test('default tab titles localize while custom and unknown titles remain unchanged', () => {
  const translate = (
    key: 'tabs.newChat' | 'tabs.newTerminal' | 'tabs.newBrowser' | 'tabs.openFile',
  ) =>
    ({
      'tabs.newChat': '新聊天',
      'tabs.newTerminal': '新终端',
      'tabs.newBrowser': '新浏览器',
      'tabs.openFile': '打开文件',
    })[key];

  expect(getTabDisplayTitle({ kind: 'terminal', title: 'New Terminal' }, translate)).toBe('新终端');
  expect(
    getTabDisplayTitle(
      { kind: 'terminal', title: 'New Terminal', customTitle: 'New Terminal' },
      translate,
    ),
  ).toBe('New Terminal');
  expect(getTabDisplayTitle({ kind: 'terminal', title: 'Production shell' }, translate)).toBe(
    'Production shell',
  );
  expect(getTabDisplayTitle({ kind: 'future', title: 'Future resource' }, translate)).toBe(
    'Future resource',
  );
});
