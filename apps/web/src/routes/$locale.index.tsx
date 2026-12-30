import { createFileRoute } from "@tanstack/react-router";
import { useEffect } from "react";
import { Agents } from "../components/Agents";
import { BrowserRun } from "../components/BrowserRun";
import { Download } from "../components/Download";
import { Faq } from "../components/Faq";
import { Header } from "../components/Header";
import { Hearthling } from "../components/Hearthling";
import { Hero } from "../components/Hero";
import { Hearthmates } from "../components/Hearthmates";
import { Parallel } from "../components/Parallel";
import { Plugins } from "../components/Plugins";
import { Tools } from "../components/Tools";
import { Workbench } from "../components/Workbench";
import { Workflow } from "../components/Workflow";
import { loadMessages } from "../i18n";
import type { Locale } from "../i18n/locales";
import { useInstallers } from "../lib/installers";
import { pageHead } from "../lib/head";
import { startHearthling } from "../scenes/hearthling";
import { startScrollMotion } from "../scenes/scroll";

export const Route = createFileRoute("/$locale/")({
  loader: async ({ params }) => {
    const { title, description } = await loadMessages(params.locale as Locale);
    return { title, description };
  },
  head: ({ params, loaderData }) =>
    loaderData ? pageHead(params.locale, "", loaderData.title, loaderData.description) : {},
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
        <Hearthmates />
        <Parallel />
        <Workflow />
        <BrowserRun />
        <Plugins />
        <Tools />
        <Faq />
        <Download installers={installers} />
      </main>
      <Hearthling />
    </>
  );
}
