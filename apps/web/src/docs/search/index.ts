import { type DocsLocale, type DocsSection, groups, pageMeta } from "../contents";

/** Every language has its words in a chunk of its own, which loads when the search opens. */
const indexes: Record<DocsLocale, () => Promise<{ default: Record<string, DocsSection[]> }>> = {
  en: () => import("./en"),
  "zh-CN": () => import("./zh-CN"),
};

/** The words of a page with their place in it. */
type Entry = { page: string; id?: string; title: string; heading?: string; text: string };
export type Hit = Entry & { excerpt: string };

export async function loadIndex(locale: DocsLocale): Promise<Entry[]> {
  const files = (await indexes[locale]()).default;
  return groups
    .flatMap(({ pages }) => [...pages])
    .flatMap((page) => {
      const { title, description } = pageMeta(locale, page);
      const [first, ...rest] = files[`../${locale}/${page || "index"}.md`];
      // The description leads the page, so it is found with the part before the first heading.
      const top = first.id ? { text: description } : { text: `${description} ${first.text}` };
      return [top, ...(first.id ? [first, ...rest] : rest)].map((section) => ({ page, title, ...section }));
    });
}

/** How many results the list holds, and how many letters before a found word its line shows. */
const maxHits = 8;
const lettersBefore = 12;

export const searchWords = (query: string) => query.toLowerCase().split(/\s+/).filter(Boolean);

/**
 * search finds the sections that hold every word of the query. It compares letters,
 * not words, as Chinese has no spaces between them. Pages with a fitting title come
 * first, then sections with a fitting heading, then those with a fitting text.
 */
export function search(entries: Entry[], query: string): Hit[] {
  const words = searchWords(query);
  if (!words.length) return [];
  const holds = (text = "") => words.every((word) => text.toLowerCase().includes(word));
  const ranked = [
    entries.filter(({ id, title }) => !id && holds(title)),
    entries.filter(({ heading }) => holds(heading)),
    entries.filter(({ heading, text }) => holds(`${heading ?? ""} ${text}`)),
  ];
  return [...new Set(ranked.flat())].slice(0, maxHits).map((entry) => {
    const text = entry.text.toLowerCase();
    const first = Math.min(...words.map((word) => text.indexOf(word)).filter((place) => place >= 0));
    // The line is cut at its end by the style sheet.
    const cut = Number.isFinite(first) && first > lettersBefore * 2 ? first - lettersBefore : 0;
    return { ...entry, excerpt: (cut ? "…" : "") + entry.text.slice(cut, cut + 200) };
  });
}
