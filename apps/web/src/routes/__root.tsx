import { HeadContent, Outlet, Scripts, createRootRoute, useLocation } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { notFoundMessages } from "../i18n";
import { type Locale, isLocale } from "../i18n/locales";
import { themeScript } from "../lib/theme";
import styles from "../styles/index.css?url";

export const Route = createRootRoute({
  head: () => ({
    meta: [{ charSet: "utf-8" }, { name: "viewport", content: "width=device-width, initial-scale=1" }],
    links: [
      { rel: "stylesheet", href: styles },
      // Search engines want a square picture that keeps its address.
      { rel: "icon", href: "/favicon.ico", sizes: "96x96" },
      { rel: "apple-touch-icon", href: "/apple-touch-icon.png" },
    ],
  }),
  shellComponent: Document,
  component: Outlet,
  notFoundComponent: NotFound,
});

/** The language in the address, or English where there is none. */
function useLocale(): Locale {
  const locale = useLocation().pathname.split("/")[1];
  return isLocale(locale) ? locale : "en";
}

function Document({ children }: { children: ReactNode }) {
  return (
    // The script sets the theme on this element before React takes over.
    <html lang={useLocale()} suppressHydrationWarning>
      <head>
        <script dangerouslySetInnerHTML={{ __html: themeScript }} />
        <HeadContent />
      </head>
      <body id="top">
        {children}
        <Scripts />
      </body>
    </html>
  );
}

function NotFound() {
  const { title, home } = notFoundMessages[useLocale()];
  return (
    <main className="not-found">
      <title>{`${title} · Hearth`}</title>
      <h1>{title}</h1>
      <a className="btn dark" href="/">
        {home}
      </a>
    </main>
  );
}
