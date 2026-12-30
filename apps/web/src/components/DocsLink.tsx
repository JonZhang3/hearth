import { useParams } from "@tanstack/react-router";
import { docsLocaleFor } from "../docs/contents";
import type { Locale } from "../i18n/locales";
import { Icon } from "./Icon";

/** A link to a page of the documentation, in the language closest to the visitor's. */
export function DocsLink({ page, children }: { page: string; children: string }) {
  const { locale } = useParams({ strict: false });
  return (
    <a className="more" href={`/${docsLocaleFor(locale as Locale)}/docs/${page}`}>
      {children}
      <Icon name="ws-ArrowRight01" />
    </a>
  );
}
