import { createFileRoute } from "@tanstack/react-router";
import logo from "../assets/logo.svg";
import { returnMessages } from "../i18n";
import type { Locale } from "../i18n/locales";

/**
 * The last page of a sign-in that the desktop app started. The app shows how it
 * went, so this page only leads back there, also after a refusal.
 */
export const Route = createFileRoute("/$locale/signed-in")({
  head: ({ params }) => ({
    meta: [
      { title: `${returnMessages[params.locale as Locale]?.title} · Hearth` },
      { name: "robots", content: "noindex" },
    ],
  }),
  component: SignedIn,
});

function SignedIn() {
  const { title, text } = returnMessages[Route.useParams().locale as Locale];
  return (
    <main className="notice">
      <img alt="" src={logo} />
      <h1>{title}</h1>
      <p>{text}</p>
    </main>
  );
}
