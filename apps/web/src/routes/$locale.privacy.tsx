import { createFileRoute } from "@tanstack/react-router";
import { Footer } from "../components/Footer";
import { Header } from "../components/Header";
import { fillNodes } from "../i18n";
import type { Locale } from "../i18n/locales";
import type { PrivacyTexts } from "../i18n/privacy/en";
import { pageHead } from "../lib/head";
import { repository } from "../lib/site";

/** The texts have chunks of their own, so the home page does not load them. */
const texts: Record<Locale, () => Promise<{ default: PrivacyTexts }>> = {
  en: () => import("../i18n/privacy/en"),
  "zh-CN": () => import("../i18n/privacy/zh-CN"),
  "zh-TW": () => import("../i18n/privacy/zh-TW"),
  "zh-HK": () => import("../i18n/privacy/zh-HK"),
  ja: () => import("../i18n/privacy/ja"),
};

export const Route = createFileRoute("/$locale/privacy")({
  // The route above has already refused an unknown language.
  loader: async ({ params }) => (await texts[params.locale as Locale]()).default,
  head: ({ params, loaderData }) =>
    loaderData
      ? pageHead(params.locale, "/privacy", `${loaderData.title} · Hearth`, loaderData.description)
      : {},
  component: Privacy,
});

function link(name: string, href: string) {
  return (
    <a href={href} target="_blank" rel="noopener">
      {name}
    </a>
  );
}

/** What the names in braces stand for in the texts. */
const links = {
  cloudflare: link("Cloudflare", "https://www.cloudflare.com/privacypolicy/"),
  github: link(
    "GitHub",
    "https://docs.github.com/site-policy/privacy-policies/github-general-privacy-statement",
  ),
  issues: link("GitHub Issues", `${repository}/issues`),
  maintainer: link("JonZhang3", "https://github.com/JonZhang3"),
};

function Privacy() {
  const { title, updated, intro, sections } = Route.useLoaderData();
  return (
    <>
      <Header />
      <main className="wrap document">
        <h1>{title}</h1>
        <p className="updated">{updated}</p>
        <p>{intro}</p>
        {sections.map(({ title, text, items, end }) => (
          <section key={title}>
            <h2>{title}</h2>
            {text && <p>{fillNodes(text, links)}</p>}
            {items && (
              <ul>
                {items.map((item) => (
                  <li key={item}>{fillNodes(item, links)}</li>
                ))}
              </ul>
            )}
            {end && <p>{end}</p>}
          </section>
        ))}
      </main>
      <Footer />
    </>
  );
}
