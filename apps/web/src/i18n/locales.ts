/** The languages of the site, the same as in the app, each with its own address and its own name. */
export const locales = {
  en: "English",
  "zh-CN": "简体中文",
  "zh-TW": "繁體中文（台灣）",
  "zh-HK": "繁體中文（香港）",
  ja: "日本語",
};
export type Locale = keyof typeof locales;
export const localeCookie = "locale";

export function isLocale(value: string | undefined): value is Locale {
  return value !== undefined && Object.hasOwn(locales, value);
}

/**
 * preferredLocale picks the language for a visitor from the Accept-Language header.
 * It follows the same rules as ResolveLanguage in apps/desktop/internal/app/language.go.
 */
export function preferredLocale(header: string): Locale {
  const tags = header
    .split(",")
    .map((entry) => {
      const [tag, quality] = entry.trim().split(/\s*;\s*q=/);
      return { tag: tag.toLowerCase(), quality: quality === undefined ? 1 : Number(quality) };
    })
    .filter(({ quality }) => quality > 0)
    .sort((a, b) => b.quality - a.quality);
  for (const { tag } of tags) {
    const [language, ...subtags] = tag.split("-");
    if (language === "en" || language === "ja") return language;
    if (language !== "zh") continue;
    if (subtags.includes("hk") || subtags.includes("mo")) return "zh-HK";
    if (subtags.includes("tw") || subtags.includes("hant")) return "zh-TW";
    return "zh-CN";
  }
  return "en";
}

/** visitorLocale is the language the visitor chose before on this site, or else prefers. */
export function visitorLocale(request: Request): Locale {
  const cookies = request.headers.get("Cookie") ?? "";
  const chosen = cookies.match(new RegExp(`(?:^|;\\s*)${localeCookie}=([\\w-]+)`))?.[1];
  return isLocale(chosen) ? chosen : preferredLocale(request.headers.get("Accept-Language") ?? "");
}
