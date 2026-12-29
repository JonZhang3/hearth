import { createFileRoute } from "@tanstack/react-router";
import { visitorLocale } from "../i18n/locales";

/** The root address has no page. It leads to the language the visitor chose before, or prefers. */
export const Route = createFileRoute("/")({
  server: {
    handlers: {
      GET: ({ request }) =>
        new Response(null, {
          status: 302,
          headers: {
            Location: `/${visitorLocale(request)}${new URL(request.url).search}`,
            "Cache-Control": "no-store",
          },
        }),
    },
  },
});
