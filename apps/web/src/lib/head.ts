import { locales } from "../i18n/locales";
import { siteURL } from "./site";

/**
 * pageHead describes a page to search engines and link previews. The path is what
 * follows the language in its address, such as "/privacy", or nothing.
 */
export function pageHead(locale: string, path: string, title: string, description: string) {
  return {
    meta: [
      { title },
      { name: "description", content: description },
      { property: "og:type", content: "website" },
      { property: "og:site_name", content: "Hearth" },
      { property: "og:locale", content: locale.replace("-", "_") },
      { property: "og:title", content: title },
      { property: "og:description", content: description },
      ...(siteURL
        ? [
            { property: "og:url", content: `${siteURL}/${locale}${path}` },
            { property: "og:image", content: `${siteURL}/share/${locale}.png` },
            { property: "og:image:width", content: "1200" },
            { property: "og:image:height", content: "630" },
            { name: "twitter:card", content: "summary_large_image" },
          ]
        : []),
    ],
    links: siteURL
      ? [
          { rel: "canonical", href: `${siteURL}/${locale}${path}` },
          // Only the root address picks a language by itself, so other pages fall back to English.
          {
            rel: "alternate",
            hrefLang: "x-default",
            href: `${siteURL}${path ? `/en${path}` : "/"}`,
          },
          ...Object.keys(locales).map((other) => ({
            rel: "alternate",
            hrefLang: other,
            href: `${siteURL}/${other}${path}`,
          })),
        ]
      : [],
  };
}
