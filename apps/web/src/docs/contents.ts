import type { Locale } from "../i18n/locales";
import { texts } from "./texts";

export type DocsMeta = { title: string; description: string };
export type DocsPage = DocsMeta & { headings: { id: string; text: string }[]; html: string };
/** A part of a page as the search sees it. The part before the first heading has no ID. */
export type DocsSection = { id?: string; heading?: string; text: string };

/** The languages of the documentation, which are fewer than those of the site. */
export type DocsLocale = keyof typeof texts;
export const docsLocales = Object.keys(texts) as DocsLocale[];
export const isDocsLocale = (value: string): value is DocsLocale => Object.hasOwn(texts, value);

/** docsLocaleFor picks the language of the documentation that a reader of the site's language gets. */
export function docsLocaleFor(locale: Locale): DocsLocale {
  if (isDocsLocale(locale)) return locale;
  return locale.startsWith("zh") ? "zh-CN" : "en";
}

/** The order of the pages, by group. A page is named by its address after "/docs/"; the first one has none. */
export const groups = [
  { id: "start", pages: ["", "install", "quick-start", "concepts"] },
  {
    id: "chat",
    pages: [
      "chat/messages",
      "chat/permissions",
      "chat/branches",
      "chat/switch-agent",
      "chat/hearthmates",
      "chat/subagents",
      "chat/history",
    ],
  },
  { id: "agents", pages: ["agents", "agents/accounts", "agents/models"] },
  { id: "projects", pages: ["projects", "projects/folders", "projects/worktrees"] },
  {
    id: "workspace",
    pages: [
      "workspace/tabs",
      "workspace/files",
      "workspace/terminal",
      "workspace/browser",
      "workspace/annotations",
      "workspace/simulator",
    ],
  },
  { id: "review", pages: ["review/changes", "review/commit"] },
  { id: "extend", pages: ["extend/plugins", "extend/plugin-list", "extend/mcp", "extend/skills"] },
  { id: "remote", pages: ["remote/connect", "remote/work"] },
  { id: "examples", pages: ["examples/report", "examples/parallel", "examples/web-page"] },
  {
    id: "reference",
    pages: [
      "reference/settings",
      "reference/shortcuts",
      "reference/notifications",
      "reference/data",
      "reference/troubleshooting",
    ],
  },
] as const;
const order: string[] = groups.flatMap(({ pages }) => pages);

const metas = import.meta.glob<DocsMeta>("./*/**/*.md", { query: "?meta", import: "default", eager: true });
const pages = import.meta.glob<DocsPage>("./*/**/*.md", { query: "?page", import: "default" });
const file = (locale: DocsLocale, page: string) => `./${locale}/${page || "index"}.md`;

/** pagePath is the address of a page after the language. */
export const pagePath = (page: string) => (page ? `/docs/${page}` : "/docs");
export const pageMeta = (locale: DocsLocale, page: string) => metas[file(locale, page)];
/** loadPage returns the page, or nothing for a wrong address. */
export const loadPage = (locale: DocsLocale, page: string) => pages[file(locale, page)]?.();
/** neighbors returns the pages before and after a page. */
export function neighbors(page: string) {
  const place = order.indexOf(page);
  return { previous: order[place - 1] as string | undefined, next: order[place + 1] as string | undefined };
}
