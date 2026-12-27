import { cloudflare } from "@cloudflare/vite-plugin";
import { tanstackStart } from "@tanstack/react-start/plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { locales } from "./src/i18n/locales.ts";

export default defineConfig({
  server: { port: 7490 },
  plugins: [
    cloudflare({ viteEnvironment: { name: "ssr" } }),
    // Every page is the same for all visitors, so the build writes it as HTML and
    // Cloudflare serves it as a file. The Worker only answers what is not a file:
    // the root address, which leads to a language, and wrong addresses.
    tanstackStart({
      pages: Object.keys(locales).flatMap((locale) => [
        { path: `/${locale}` },
        { path: `/${locale}/privacy` },
      ]),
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
