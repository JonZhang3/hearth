/**
 * The privacy page in English, which also sets the shape of the other languages.
 * Names in braces become links, see routes/$locale.privacy.tsx. The texts describe
 * the released app in short: check them whenever the app or the site connects to
 * something new, and change the date.
 */
const en = {
  title: "Privacy",
  description: "What Hearth stores on your computer, and which services the app and this website connect to.",
  updated: "Last updated: December 29, 2026",
  intro:
    "You can use Hearth without a Hearth account. Your chats and code are not sent to us, and the app contains no analytics, ads or tracking.",
  sections: [
    {
      title: "On your computer",
      text: "Chats, settings and files stay on your computer. When you work over SSH, some data is also stored on that host. Secrets for MCP servers are encrypted.",
    },
    {
      title: "What goes to other services",
      text: "Your messages, and what an agent reads while it works, go to the model provider, MCP servers and other tools that you use. The app also connects to services such as GitHub to look for updates and to show your remaining usage, profile pictures and previews of links. This can include the name of a repository. Searches in the address bar of the built-in browser go to Google. The privacy terms of each service apply.",
    },
    {
      title: "This website",
      text: "Cloudflare delivers this website and counts the visits with Cloudflare Web Analytics, which uses no cookies. Downloads and version information come from GitHub. Both services see your IP address, see the privacy pages of {cloudflare} and {github}. We only use a cookie to remember the language you choose. When you sign in to a plugin in the app, the answer of that service passes through this website to the app on your computer. We do not store it.",
    },
    {
      title: "Contact",
      text: "Hearth is an open source project, maintained by {maintainer}. If you have a question about privacy, open an issue on {issues}. Issues are public, so please leave out personal data.",
    },
  ],
};

export type PrivacyTexts = typeof en;
export default en;
