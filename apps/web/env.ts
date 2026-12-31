import { existsSync } from "node:fs";
import { resolve } from "node:path";

// The values of the whole project, see .env.example at the root of the repository.
// A variable that the environment already has keeps its value.
const file = resolve(import.meta.dirname, "../..", ".env");
if (existsSync(file)) process.loadEnvFile(file);

/** The site's address, for the build. Pages get it from src/lib/site.ts. */
export const siteURL = process.env.HEARTH_SITE_URL ?? "";

if (!URL.canParse(siteURL) || siteURL !== `https://${new URL(siteURL).host}`) {
  throw new Error("Set HEARTH_SITE_URL to an address such as https://example.com, without a path, in .env or the environment. See .env.example.");
}
