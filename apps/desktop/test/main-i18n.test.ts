import { afterEach, describe, expect, test } from 'bun:test';

import { TRANSLATION_CATALOGS } from '../src/i18n/resources';
import { changeMainLocale, initializeMainI18n, mainI18n } from '../src/i18n/main';

describe('Main-process i18next', () => {
  afterEach(async () => {
    await changeMainLocale('en');
  });

  test('reads native dialog copy for every locale from the shared catalogs', async () => {
    await initializeMainI18n('en');
    for (const [locale, catalog] of Object.entries(TRANSLATION_CATALOGS)) {
      await changeMainLocale(locale as keyof typeof TRANSLATION_CATALOGS);
      expect(mainI18n.t('nativeDialogs.providerMaintenance.update.message')).toBe(
        catalog.nativeDialogs.providerMaintenance.update.message,
      );
      expect(mainI18n.t('nativeDialogs.providerMaintenance.update.confirm')).toBe(
        catalog.nativeDialogs.providerMaintenance.update.confirm,
      );
    }
  });
});
