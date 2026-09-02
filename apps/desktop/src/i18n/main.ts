import { createInstance } from 'i18next';

import type { DesktopLocale } from '@hearth/contracts';
import { I18NEXT_RESOURCES } from './resources';

export const mainI18n = createInstance();

/** Initializes the Main-process translation instance from the shared bundled catalogs. */
export async function initializeMainI18n(locale: DesktopLocale): Promise<void> {
  await mainI18n.init({
    resources: I18NEXT_RESOURCES,
    lng: locale,
    fallbackLng: 'en',
    defaultNS: 'translation',
    interpolation: { escapeValue: false },
    returnEmptyString: false,
  });
}

/** Keeps native Main-process messages aligned with the locale selected by the Renderer. */
export async function changeMainLocale(locale: DesktopLocale): Promise<void> {
  await mainI18n.changeLanguage(locale);
}
