import { expect, test } from 'bun:test';
import { createInstance } from 'i18next';
import { I18NEXT_RESOURCES, SUPPORTED_LOCALES } from '../src/i18n/resources';
import { buildSettingsSearchItems } from '../src/renderer/features/settings/settings-search-items';

test('power settings have localized search entries and stable navigation targets', async () => {
  const i18n = createInstance();
  await i18n.init({ resources: I18NEXT_RESOURCES, lng: 'en', fallbackLng: 'en' });
  for (const locale of SUPPORTED_LOCALES) {
    await i18n.changeLanguage(locale);
    const items = buildSettingsSearchItems(i18n.t.bind(i18n), [], [], [], 'linux');
    for (const platform of ['darwin', 'win32']) {
      expect(
        buildSettingsSearchItems(i18n.t.bind(i18n), [], [], [], platform).some(
          (item) => item.id === 'general-lid-awake',
        ),
      ).toBe(false);
    }
    for (const id of ['general-prevent-sleep', 'general-lid-awake']) {
      const item = items.find((item) => item.id === id);
      expect(item?.section).toBe('general');
      expect(item?.label).not.toContain('settings.power');
      expect(item?.keywords).toContain('sleep');
      expect(item?.keywords).toContain('合盖');
    }
  }
});
