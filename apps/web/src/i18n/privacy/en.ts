/**
 * The privacy page in English, which also sets the shape of the other languages.
 * Names in braces become links, see routes/$locale.privacy.tsx. The texts describe
 * the released app: check them whenever the app or the site connects to something
 * new, and change the date.
 */
const en = {
  title: "Privacy",
  description: "What Hearth stores on your computer, and which services the app and this website connect to.",
  updated: "Last updated: December 27, 2026",
  intro:
    "You can use Hearth without a Hearth account. The app contains no analytics, ads or tracking. This website only counts visits, without cookies. We do not receive your chats or your code. Some data does go to other services, and this page says which.",
  sections: [
    {
      title: "On your computer",
      items: [
        "Chats, settings, terminal history and the data of the built-in browser are in the folder .hearth in your home folder.",
        "The files of chats without a project are in Documents/Hearth, and the Git worktrees that Hearth creates are in hearth/work in your home folder.",
        "Secrets for MCP servers are encrypted with a key in your system’s keychain, or in a local file if the system has none.",
        "When you work over SSH, Hearth also stores data in .hearth/remote on that host.",
      ],
      end: "Deleting these folders removes the data for good, including changes in a worktree that you have not committed. The agents also keep files of their own in other places.",
    },
    {
      title: "Agents and models",
      text: "Your messages, and what an agent reads while it works, such as files and command output, go to the model provider you use with that agent. Hearth also has these models write chat titles, commit messages and suggested messages. MCP servers, other tools and remote hosts receive what is sent to them. The privacy terms of each service apply.",
    },
    {
      title: "Connections the app makes",
      text: "Hearth connects to these services by itself, or when you open something. Like any server, they see your IP address.",
      items: [
        "GitHub, about once a day, to look for a new version of Hearth.",
        "npm, Homebrew and pi.dev, to look for new versions of the agents. You can turn this off in the settings.",
        "The providers of your agents, to show the remaining usage of your accounts. You can turn off the automatic refresh in the settings.",
        "GitHub, for the pictures of repository owners and commit authors. This can send the repository’s name and a commit’s ID, also for private repositories, with your GitHub sign-in if there is one.",
        "The Git repositories of your Skills, to look for updates when you open the Skills settings.",
        "Websites that you open in the built-in browser. Hearth also loads the titles, icons and images of websites that a chat or a document links to. Searches in the address bar go to Google.",
      ],
    },
    {
      title: "This website",
      items: [
        "Cloudflare delivers this website. To do so and to fend off attacks, it processes your IP address and the details of each request, and it shows us totals, such as the number of requests. We keep no visitor log of our own. See the privacy policy of {cloudflare}.",
        "Cloudflare Web Analytics counts the visits. A small script in each page sends Cloudflare the page’s address, the page you came from and how fast the page loaded. We see totals of these, also by country, browser, operating system and type of device. Cloudflare says that it uses no cookies for this and does not recognize individual visitors by their IP address or browser.",
        "The home page asks GitHub for the latest version, and downloads come from GitHub, so GitHub sees your IP address. See the privacy statement of {github}.",
        "If you choose a language, a cookie remembers it for a year. If you choose a theme, your browser stores it. We set no other cookies.",
        "Your browser works out which installer fits your system. We do not receive the result.",
      ],
    },
    {
      title: "Contact",
      text: "Hearth is an open source project, maintained by {maintainer}. If you have a question about privacy, open an issue on {issues}. Issues are public, so please leave out personal data. When this page changes, so does the date at the top.",
    },
  ] as { title: string; text?: string; items?: string[]; end?: string }[],
};

export type PrivacyTexts = typeof en;
export default en;
