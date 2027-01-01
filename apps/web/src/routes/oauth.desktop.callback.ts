import { createFileRoute } from "@tanstack/react-router";
import { visitorLocale } from "../i18n/locales";

/**
 * A service sends the browser here after a sign-in that the desktop app started,
 * so that its consent page names this domain. The app waits on a port of the
 * visitor's own computer, which the state begins with: "<port>.<random text>".
 * The answer goes on to that port and never to another host, so nobody can use
 * this address to get hold of it. Nothing is kept.
 *
 * The app then sends the browser here once more, without an answer, for a last
 * page. See mcpAuthorizationCallback in apps/runtime/internal/runtime/mcp_oauth.go.
 */
export const Route = createFileRoute("/oauth/desktop/callback")({
  server: {
    handlers: {
      GET: ({ request }) => {
        const { pathname, search, searchParams } = new URL(request.url);
        const port = Number(searchParams.get("state")?.match(/^(\d{4,5})\./)?.[1]);
        // The ports below 1024 belong to the system. The app never gets one of them.
        const location =
          port >= 1024 && port <= 65535
            ? `http://127.0.0.1:${port}${pathname}${search}`
            : `/${visitorLocale(request)}/signed-in`;
        return new Response(null, {
          status: 302,
          headers: {
            Location: location,
            "Cache-Control": "no-store",
            "Referrer-Policy": "no-referrer",
          },
        });
      },
    },
  },
});
