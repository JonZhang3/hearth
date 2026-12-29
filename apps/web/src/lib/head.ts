import { type Locale, locales } from "../i18n/locales";
import { siteURL } from "./site";

/** Open Graph names a region with each language. */
const regions: Record<Locale, string> = {
  en: "en_US",
  "zh-CN": "zh_CN",
  "zh-TW": "zh_TW",
  "zh-HK": "zh_HK",
  ja: "ja_JP",
};

/**
 * pageHead describes a page to search engines and link previews. The path is what
 * follows the language in its address, such as "/privacy", or nothing. The languages
 * are those the page is written in.
 */
export function pageHead(
  locale: string,
  path: string,
  title: string,
  description: string,
  languages: string[] = Object.keys(locales),
) {
  const fallback = languages.includes("en") ? "en" : languages[0];
  return {
    meta: [
      { title },
      { name: "description", content: description },
      { property: "og:type", content: "website" },
      { property: "og:site_name", content: "Hearth" },
      { property: "og:locale", content: regions[locale as Locale] },
      { property: "og:title", content: title },
      { property: "og:description", content: description },
      { property: "og:url", content: `${siteURL}/${locale}${path}` },
      { property: "og:image", content: `${siteURL}/share/${locale}.png` },
      { property: "og:image:width", content: "1200" },
      { property: "og:image:height", content: "630" },
      { name: "twitter:card", content: "summary_large_image" },
    ],
    links: [
      { rel: "canonical", href: `${siteURL}/${locale}${path}` },
      // Only the root address picks a language by itself, so other pages fall back to English, or the language they have.
      { rel: "alternate", hrefLang: "x-default", href: `${siteURL}${path ? `/${fallback}${path}` : "/"}` },
      ...languages.map((other) => ({
        rel: "alternate",
        hrefLang: other,
        href: `${siteURL}/${other}${path}`,
      })),
    ],
  };
}
