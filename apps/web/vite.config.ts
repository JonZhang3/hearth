import { cloudflare } from "@cloudflare/vite-plugin";
import { tanstackStart } from "@tanstack/react-start/plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { docsPaths, docsPlugin } from "./docs-plugin.ts";
import { siteURL } from "./env.ts";
import { siteFiles } from "./site-files.ts";
import { locales } from "./src/i18n/locales.ts";

export default defineConfig({
  server: { port: 7490 },
  define: { "import.meta.env.HEARTH_SITE_URL": JSON.stringify(siteURL) },
  plugins: [
    docsPlugin(),
    siteFiles(siteURL),
    cloudflare({ viteEnvironment: { name: "ssr" } }),
    // Every page is the same for all visitors, so the build writes it as HTML and
    // Cloudflare serves it as a file. The Worker only answers what is not a file:
    // the root address, which leads to a language, the end of a sign-in, and wrong
    // addresses.
    tanstackStart({
      pages: [
        ...Object.keys(locales).flatMap((locale) => [
          { path: `/${locale}` },
          { path: `/${locale}/privacy` },
          // Only a sign-in leads here, so search engines need not find it.
          { path: `/${locale}/signed-in`, sitemap: { exclude: true } },
        ]),
        ...docsPaths().map((path) => ({ path })),
      ],
      sitemap: { enabled: true, host: siteURL },
      prerender: {
        enabled: true,
        autoStaticPathsDiscovery: false,
        crawlLinks: false,
        autoSubfolderIndex: false,
      },
    }),
    react(),
  ],
});
