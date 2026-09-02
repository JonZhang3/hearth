import en from './locales/en.json';
import ja from './locales/ja.json';
import zhCN from './locales/zh-CN.json';
import zhHK from './locales/zh-HK.json';
import zhTW from './locales/zh-TW.json';

export const SUPPORTED_LOCALES = ['en', 'zh-CN', 'zh-TW', 'zh-HK', 'ja'] as const;
export type SupportedLocale = (typeof SUPPORTED_LOCALES)[number];

export const TRANSLATION_CATALOGS = {
  en,
  ja,
  'zh-CN': zhCN,
  'zh-HK': zhHK,
  'zh-TW': zhTW,
} as const;

/** Provides the shared i18next resource shape used by Main and Renderer instances. */
export const I18NEXT_RESOURCES = Object.fromEntries(
  Object.entries(TRANSLATION_CATALOGS).map(([locale, translation]) => [locale, { translation }]),
);
