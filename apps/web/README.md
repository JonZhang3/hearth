# Hearth website

The official website, built with [TanStack Start](https://tanstack.com/start) (React) for Cloudflare Workers. The build writes the page of every language as HTML, which Cloudflare serves as a file. The Worker only answers the root address, which leads to the visitor's language, the end of a sign-in from the app, and wrong addresses.

## Commands

Needs Node.js 22.18 or later and pnpm, which switches to the version in `package.json` by itself. Run `pnpm install` first.

| Task | Command |
| ---- | ------- |
| Develop, on port 7490 | `pnpm dev` |
| Check the types | `pnpm check` |
| Build and run the Worker locally | `pnpm preview` |
| Build and deploy | `pnpm run deploy` |

The site's address is `siteURL` in `src/lib/site.ts`. Search engines and link previews get it in every page and in the sitemap, which the build writes. `public/robots.txt` repeats it.

`pnpm deploy` without `run` is a command of pnpm itself. `pnpm run deploy` uses the Cloudflare account that `pnpm cf auth login` signed in to. The Worker's name, domain and settings are in `cloudflare.config.ts`. Nothing deploys on its own, not even a merge.

## Structure

| Path | Purpose |
| ---- | ------- |
| `src/routes` | The document, the redirect at `/`, the page at `/<language>` and its `/privacy`, and the end of a sign-in from the app |
| `public/oauth` | Who the app is, for services that the user signs in to. The app names this address, so keep it |
| `src/i18n` | The languages and their texts |
| `src/components` | The sections of the page |
| `src/scenes` | Motion outside React: the demo window's tour, the companion, scrolling, flames |
| `src/lib` | Installers, theme and agents |
| `src/styles` | `base.css` with the colors, `workbench.css` for the demo window, `sections.css` for the rest |

## Change the texts

The site has the languages of the app and uses the app's terms, see `apps/desktop/internal/i18n/catalogs`. `src/i18n/en.ts` sets the shape, and `pnpm check` finds a text that another language lacks. Write about released features only.

To add a language, add its texts, then its entry in `locales`, `catalogs`, `notFoundMessages` and, where its rules differ, `preferredLocale`. Add its preview image, 1200 by 630 pixels, as `public/share/<language>.png`.

The privacy page has its texts in `src/i18n/privacy`. It says what the released app and this site store and which services they connect to, so check it, and change its date, whenever that changes.

## Change the colors

Write each color as `light-dark(light, dark)`, or use a variable of `base.css`. The demo window uses the colors of the app's default theme.

## Add a section

The companion measures the sections to find its place, so give a new section a place in `destination()` in `src/scenes/hearthling.ts`. Otherwise it only glides along the edge of the page there.
