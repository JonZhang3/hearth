import { defineConfig } from "cf/config";

export default defineConfig({
  worker: {
    name: "hearth-web",
    entrypoint: "@tanstack/react-start/server-entry",
    compatibilityDate: "2026-12-27",
    compatibilityFlags: ["nodejs_compat"],
    observability: { enabled: true },
  },
});
