import { Outlet, createFileRoute, notFound } from "@tanstack/react-router";
import { loadMessages } from "../i18n";
import { isLocale } from "../i18n/locales";

/** Loads the texts that all pages of a language share. */
export const Route = createFileRoute("/$locale")({
  loader: ({ params: { locale } }) => {
    if (!isLocale(locale)) throw notFound();
    return loadMessages(locale);
  },
  component: Outlet,
});
