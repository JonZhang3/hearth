import { defineConfig } from "cf/config";

export default defineConfig({
  worker: {
    name: "hearth-web",
    entrypoint: "@tanstack/react-start/server-entry",
    compatibilityDate: "2026-12-27",
    compatibilityFlags: ["nodejs_compat"],
    // Errors are logged, but not each request: the privacy page says that there is
    // no visitor log.
    observability: { enabled: true, logs: { invocationLogs: false } },
  },
});
