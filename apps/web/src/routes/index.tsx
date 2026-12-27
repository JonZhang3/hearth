import { createFileRoute } from "@tanstack/react-router";
import { isLocale, localeCookie, preferredLocale } from "../i18n/locales";

/** The root address has no page. It leads to the language the visitor chose before, or prefers. */
export const Route = createFileRoute("/")({
  server: {
    handlers: {
      GET: ({ request }) => {
        const cookies = request.headers.get("Cookie") ?? "";
        const chosen = cookies.match(new RegExp(`(?:^|;\\s*)${localeCookie}=([\\w-]+)`))?.[1];
        const locale = isLocale(chosen)
          ? chosen
          : preferredLocale(request.headers.get("Accept-Language") ?? "");
        return new Response(null, {
          status: 302,
          headers: {
            Location: `/${locale}${new URL(request.url).search}`,
            "Cache-Control": "no-store",
          },
        });
      },
    },
  },
});
