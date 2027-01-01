// Deploys the Worker to the host of HEARTH_RELAY_URL, which a Wrangler configuration
// cannot read by itself. Arguments go on to `wrangler deploy`.
import { spawnSync } from "node:child_process";
import { existsSync } from "node:fs";
import { resolve } from "node:path";

// The values of the whole project, see .env.example at the root of the repository.
// A variable that the environment already has keeps its value.
const file = resolve(import.meta.dirname, "../../..", ".env");
if (existsSync(file)) process.loadEnvFile(file);

const address = process.env.HEARTH_RELAY_URL ?? "";
if (!URL.canParse(address) || address !== `https://${new URL(address).host}`) {
	throw new Error("Set HEARTH_RELAY_URL to an address such as https://relay.example.com, without a path, in .env or the environment. See .env.example.");
}

const wrangler = resolve(import.meta.dirname, "node_modules/wrangler/bin/wrangler.js");
const { status } = spawnSync(
	process.execPath,
	[wrangler, "deploy", "--domain", new URL(address).hostname, ...process.argv.slice(2)],
	{ cwd: import.meta.dirname, stdio: "inherit" },
);
process.exit(status ?? 1);
