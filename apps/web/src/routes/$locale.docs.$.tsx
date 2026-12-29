import { createFileRoute, notFound, useRouter } from "@tanstack/react-router";
import type { MouseEvent } from "react";
import { DocsArticle } from "../components/docs/DocsArticle";
import { DocsHeader } from "../components/docs/DocsHeader";
import { DocsContents, OnThisPage } from "../components/docs/DocsContents";
import { type DocsLocale, docsLocales, isDocsLocale, loadPage, pagePath } from "../docs/contents";
import { texts } from "../docs/texts";
import { pageHead } from "../lib/head";

/** One route for all pages of the documentation. Its rest names the page, or nothing for the first one. */
export const Route = createFileRoute("/$locale/docs/$")({
  loader: async ({ params: { locale, _splat = "" } }) => {
    const page = isDocsLocale(locale) ? await loadPage(locale, _splat) : undefined;
    if (!page) throw notFound();
    return page;
  },
  head: ({ params: { locale, _splat = "" }, loaderData }) =>
    loaderData
      ? pageHead(
          locale,
          pagePath(_splat),
          `${loaderData.title} · Hearth ${texts[locale as DocsLocale].title}`,
          loaderData.description,
          docsLocales,
        )
      : {},
  component: Docs,
});

function Docs() {
  const page = Route.useLoaderData();
  const params = Route.useParams();
  const router = useRouter();
  const locale = params.locale as DocsLocale;
  const current = params._splat ?? "";

  /** The links are plain ones, so that they work before the scripts load. Afterwards the page changes in place. */
  function follow(event: MouseEvent) {
    const link = (event.target as Element).closest("a");
    const plain = event.button === 0 && !(event.metaKey || event.ctrlKey || event.shiftKey || event.altKey);
    if (!plain || !link || link.origin !== location.origin || !link.pathname.startsWith(`/${locale}/docs`)) return;
    event.preventDefault();
    router.history.push(link.pathname + link.hash);
  }

  return (
    <div className="docs-page" onClick={follow}>
      <DocsHeader locale={locale} />
      <div className="docs-wrap docs">
        <DocsContents locale={locale} current={current} />
        <main>
          <DocsArticle key={current} locale={locale} current={current} page={page} />
        </main>
        <OnThisPage key={current} label={texts[locale].onThisPage} headings={page.headings} />
      </div>
    </div>
  );
}
