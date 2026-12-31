# Hearth website

The official website, built with [TanStack Start](https://tanstack.com/start) (React) for Cloudflare Workers. The build writes the page of every language as HTML, which Cloudflare serves as a file. The Worker only answers the root address, which leads to the visitor's language, the end of a sign-in from the app, and wrong addresses.

## Commands

Needs Node.js 22.18 or later and pnpm, which switches to the version in `package.json` by itself. Copy `.env.example` at the root of the repository to `.env`, set `HEARTH_SITE_URL` there, and run `pnpm install` first.

| Task | Command |
| ---- | ------- |
| Develop, on port 7490 | `pnpm dev` |
| Check the types | `pnpm check` |
| Build and run the Worker locally | `pnpm preview` |
| Build and deploy | `pnpm run deploy` |

The site's address is `HEARTH_SITE_URL` in `.env` or the environment, and the build stops without it. It becomes the domain of the Worker, and search engines and link previews get it in every page and in the sitemap. The build also writes the files that name it, see `site-files.ts`: `robots.txt`, and `oauth/desktop/client.json`, which says who the app is to services that the user signs in to. The app names that address, so keep it.

`pnpm deploy` without `run` is a command of pnpm itself. `pnpm run deploy` uses the Cloudflare account that `pnpm cf auth login` signed in to. The Worker's name and settings are in `cloudflare.config.ts`. Nothing deploys on its own, not even a merge.

## Structure

| Path | Purpose |
| ---- | ------- |
| `src/routes` | The document, the redirect at `/`, the page at `/<language>`, its `/privacy` and its `/docs`, and the end of a sign-in from the app |
| `src/i18n` | The languages and their texts |
| `src/components` | The sections of the page |
| `src/scenes` | Motion outside React: the demo window's tour, the companion, scrolling, flames |
| `src/lib` | Installers, theme and agents |
| `src/docs` | The documentation at `/<language>/docs`: a folder of Markdown files per language, their order and the search |
| `env.ts`, `site-files.ts` | The site's address for the build, and the files that name it |
| `docs-plugin.ts` | Turns those files into modules during the build |
| `src/styles` | `base.css` with the colors, `workbench.css` for the demo window, `docs.css` for the documentation, `sections.css` for the rest |

## Change the texts

The site has the languages of the app and uses the app's terms, see `apps/desktop/internal/i18n/catalogs`. `src/i18n/en.ts` sets the shape, and `pnpm check` finds a text that another language lacks. Write about released features only.

To add a language, add its texts, then its entry in `locales`, `catalogs`, `notFoundMessages` and, where its rules differ, `preferredLocale`. Add its preview image, 1200 by 630 pixels, as `public/share/<language>.png`.

The privacy page has its texts in `src/i18n/privacy`. It says what the released app and this site store and which services they connect to, so check it, and change its date, whenever that changes.

## Write the documentation

A page is a Markdown file in `src/docs/<language>`, and its path there is its address. Its front matter needs a `title` and a `description`, which is the first line of the page. Add the page to `groups` in `src/docs/contents.ts`, which sets the order, and write it in every language the documentation has.

- Give each heading an ID, `## Title {#id}`, the same in every language.
- A quote is a note. `<kbd>` is a key.
- Link to another page with `/docs/<page>#<id>`. The build stops at a page, heading or picture that does not exist.
- A PNG in a paragraph of its own becomes a figure. It needs twice the size it is shown at. An MP4 written the same way plays silently in a loop while it is in view.
- Write the way a person would explain it to a friend. Begin with what the reader wants to do, not with how Hearth works or what a feature is, and explain a mechanism only where the reader needs it. In Chinese, avoid the tone of a translation or a manual.
- Name buttons and menus as the app's catalogs do, and check in `apps/desktop/cmd/workbench` that they are in use. Pictures show demo data only.

To add a language, add its texts to `src/docs/texts.ts`, its search file next to the others in `src/docs/search`, and its folder of pages. `docsLocaleFor` picks what readers of the other languages get.

## Change the colors

Write each color as `light-dark(light, dark)`, or use a variable of `base.css`. The demo window uses the colors of the app's default theme.

## Add a section

The companion measures the sections to find its place, so give a new section a place in `destination()` in `src/scenes/hearthling.ts`. Otherwise it only glides along the edge of the page there.
