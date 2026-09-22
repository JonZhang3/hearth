import { createInstance } from 'i18next';
import { initReactI18next } from 'react-i18next';

import {
  I18NEXT_RESOURCES,
  SUPPORTED_LOCALES,
  TRANSLATION_CATALOGS,
  type SupportedLocale,
} from '../../i18n/resources';

export {
  SUPPORTED_LOCALES,
  TRANSLATION_CATALOGS,
  type SupportedLocale,
} from '../../i18n/resources';

/** Maps one BCP 47 language tag to the closest locale shipped by Hearth. */
export function matchSupportedLocale(language: string): SupportedLocale | undefined {
  const normalized = language.trim().replaceAll('_', '-');
  if (!normalized) return undefined;

  let locale: Intl.Locale;
  try {
    locale = new Intl.Locale(normalized);
  } catch {
    return undefined;
  }

  if (locale.language === 'en') return 'en';
  if (locale.language === 'ja') return 'ja';
  if (locale.language !== 'zh') return undefined;

  const region = locale.region?.toUpperCase();
  const script = locale.script;
  if (region === 'HK' || region === 'MO') return 'zh-HK';
  if (region === 'TW') return 'zh-TW';
  if (script === 'Hant') return 'zh-TW';
  return 'zh-CN';
}

/** Selects the first supported system preference and falls back to English. */
export function resolveSupportedLocale(preferredLanguages: readonly string[]): SupportedLocale {
  for (const language of preferredLanguages) {
    const locale = matchSupportedLocale(language);
    if (locale) return locale;
  }
  return 'en';
}

export const desktopI18n = createInstance();

/** Reads Electron's system preferences and preserves a browser fallback for bridge failures. */
export async function readPreferredLanguages(
  getSystemLanguages: () => Promise<string[]>,
  browserLanguages: readonly string[],
): Promise<readonly string[]> {
  try {
    const systemLanguages = await getSystemLanguages();
    return systemLanguages.length > 0 ? systemLanguages : browserLanguages;
  } catch {
    return browserLanguages;
  }
}

/** Initializes the single Renderer i18n instance before React mounts. */
export async function initializeI18n(
  preferredLanguages: readonly string[],
): Promise<SupportedLocale> {
  const locale = resolveSupportedLocale(preferredLanguages);
  await desktopI18n.use(initReactI18next).init({
    resources: I18NEXT_RESOURCES,
    lng: locale,
    fallbackLng: 'en',
    defaultNS: 'translation',
    interpolation: { escapeValue: false },
    returnEmptyString: false,
  });
  document.documentElement.lang = locale;
  return locale;
}
