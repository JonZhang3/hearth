import type { Plugin } from "vite";

/** siteFiles writes the files that name the site's own address, next to those in public. */
export function siteFiles(siteURL: string): Plugin {
  // Who the app is, for services that the user signs in to. Its address is built into
  // the app and sign-ins belong to it: see mcp_oauth.go in apps/desktop/internal/runtime.
  const client = {
    client_id: `${siteURL}/oauth/desktop/client.json`,
    client_name: "Hearth",
    client_uri: siteURL,
    redirect_uris: [`${siteURL}/oauth/desktop/callback`],
    grant_types: ["authorization_code", "refresh_token"],
    response_types: ["code"],
    token_endpoint_auth_method: "none",
  };
  return {
    name: "hearth-site-files",
    applyToEnvironment: (environment) => environment.name === "client",
    generateBundle() {
      this.emitFile({ type: "asset", fileName: "oauth/desktop/client.json", source: `${JSON.stringify(client, null, 2)}\n` });
      this.emitFile({ type: "asset", fileName: "robots.txt", source: `User-agent: *\nAllow: /\n\nSitemap: ${siteURL}/sitemap.xml\n` });
    },
  };
}
