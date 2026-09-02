import { afterEach, describe, expect, test } from 'bun:test';

import type { DesktopLocale } from '@hearth/contracts';
import { changeMainLocale, initializeMainI18n, mainI18n } from '../src/i18n/main';

describe('Main-process i18next', () => {
  afterEach(async () => {
    await changeMainLocale('en');
  });

  test('reads native dialog copy for every locale from the shared catalogs', async () => {
    const cases: ReadonlyArray<readonly [DesktopLocale, string, string]> = [
      ['en', 'Update this Agent?', 'Update'],
      ['zh-CN', '确认更新此智能体？', '更新'],
      ['zh-TW', '確認更新此智能體？', '更新'],
      ['zh-HK', '確認更新此智能體？', '更新'],
      ['ja', 'この Provider を更新しますか？', '更新'],
    ];

    await initializeMainI18n('en');
    for (const [locale, message, confirm] of cases) {
      await changeMainLocale(locale);
      expect(mainI18n.t('nativeDialogs.providerMaintenance.update.message')).toBe(message);
      expect(mainI18n.t('nativeDialogs.providerMaintenance.update.confirm')).toBe(confirm);
    }
  });
});
