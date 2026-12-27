import { createFileRoute, notFound } from "@tanstack/react-router";
import { useEffect } from "react";
import { Agents } from "../components/Agents";
import { BrowserRun } from "../components/BrowserRun";
import { Download } from "../components/Download";
import { Faq } from "../components/Faq";
import { Header } from "../components/Header";
import { Hearthling } from "../components/Hearthling";
import { Hero } from "../components/Hero";
import { Parallel } from "../components/Parallel";
import { Tools } from "../components/Tools";
import { Workbench } from "../components/Workbench";
import { Workflow } from "../components/Workflow";
import { loadMessages } from "../i18n";
import { isLocale, locales } from "../i18n/locales";
import { useInstallers } from "../lib/installers";
import { siteURL } from "../lib/site";
import { startHearthling } from "../scenes/hearthling";
import { startScrollMotion } from "../scenes/scroll";

export const Route = createFileRoute("/$locale")({
  loader: ({ params: { locale } }) => {
    if (!isLocale(locale)) throw notFound();
    return loadMessages(locale);
  },
  head: ({ params: { locale }, loaderData }) => {
    if (!loaderData) return {};
    const { title, description } = loaderData;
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
              { property: "og:url", content: `${siteURL}/${locale}` },
              { property: "og:image", content: `${siteURL}/share/${locale}.png` },
              { property: "og:image:width", content: "1200" },
              { property: "og:image:height", content: "630" },
              { name: "twitter:card", content: "summary_large_image" },
            ]
          : []),
      ],
      links: siteURL
        ? [
            { rel: "canonical", href: `${siteURL}/${locale}` },
            { rel: "alternate", hrefLang: "x-default", href: `${siteURL}/` },
            ...Object.keys(locales).map((other) => ({
              rel: "alternate",
              hrefLang: other,
              href: `${siteURL}/${other}`,
            })),
          ]
        : [],
    };
  },
  component: Home,
});

function Home() {
  const installers = useInstallers();
  // Both scenes measure the sections below, so they start once those are in place.
  useEffect(() => {
    const controller = new AbortController();
    startScrollMotion(controller.signal);
    startHearthling(controller.signal);
    return () => controller.abort();
  }, []);

  return (
    <>
      <Header />
      <main>
        <Hero installers={installers} />
        <Workbench />
        <Agents />
        <Parallel />
        <Workflow />
        <BrowserRun />
        <Tools />
        <Faq />
        <Download installers={installers} />
      </main>
      <Hearthling />
    </>
  );
}
