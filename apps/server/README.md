# Hearth server

Hearth's backend service. It hands out the list and the details of the plugins that the desktop offers, and is where team collaboration will keep its shared data. Released versions of the desktop read `HEARTH_API_URL` of the build, https://api.ifhearth.dev for the official one, development builds the server on the same computer ([plugins.md](../../docs/plugins.md)).

It is one Go program with a PostgreSQL database. It keeps nothing on disk or in memory between requests, so it can be restarted, replaced or run several times over one database.

## Run it on this machine

```sh
export HEARTH_DB_PASSWORD=localtest   # Letters and digits only.
docker compose -f apps/server/compose.yaml up -d --build --wait
curl localhost:7480/healthz
```

Only this machine can reach the server and its database. To offer it to others, put a reverse proxy with HTTPS in front.

To use a database elsewhere, run only the image, with `HEARTH_DATABASE_URL`:

```sh
docker build -f apps/server/Dockerfile -t hearth-server .
docker run -p 127.0.0.1:7480:7480 -e HEARTH_DATABASE_URL=… hearth-server
```

The server creates and updates its tables when it starts, in the schema `hearth`.

| Path | Answer |
| ---- | ------ |
| `GET /v1/plugins` | One page of the plugin list: `plugins`, and `next` if there are more |
| `GET /v1/plugins/{id}` | The details of one plugin, with their signature in the header `Hearth-Signature` |
| `GET /healthz` | 200 while the database can be reached |

The plugins are open to anyone, without a sign-in. Parameters:

- `language`: `en`, `ja`, `zh-CN`, `zh-HK` or `zh-TW`. A plugin without that translation answers in English.
- `limit`: how many plugins a page has, 50 unless given and at most 100.
- `after`: the `next` of the page before.

Send the `ETag` of an answer as `If-None-Match` to get an empty 304 while it is current.

## Change the plugins

Plugins are rows in the database. They are edited first and published afterwards, so nobody sees a half-finished change. There is no web address for either: the commands connect to the database directly.

```sh
export HEARTH_DATABASE_URL=postgres://hearth:localtest@127.0.0.1:7481/hearth
go run ./apps/server catalog export > catalog.json
# Edit catalog.json. It may be cut down to the plugins that change.
go run ./apps/server catalog import < catalog.json
go run ./apps/server catalog publish -key <folder>/plugin-catalog.key -dry-run
go run ./apps/server catalog publish -key <folder>/plugin-catalog.key
```

[catalog.json](../desktop/internal/plugins/catalog.json) holds the plugins that are part of the desktop, and fills a new database. It is also what the desktop offers before it has reached a server. [catalog.go](../../internal/plugincatalog/catalog.go) describes every field.

- `tagline`, `about` and `examples` are the service's own words. `translations` holds them in the other languages of the desktop, translated without adding anything; a missing one shows English. An icon is an SVG, and every address uses HTTPS. Import refuses the whole file otherwise.
- Keep out what the app can read elsewhere. `source` names the public Git repository, on any host, from which it takes the Skills, their descriptions and the license; a service without Skills has none. Tools and most sign-in addresses come from the service itself.
- What differs between plugins on their page comes from blocks built into the desktop; the data only says which ones a plugin has. `resources` is the one for what an account can reach, such as GitHub repositories. The desktop reads those from the service itself, and none of it passes through this server.
- A new group in the plugin list needs a new version of the desktop, which brings its name.
- Data alone is enough for a service with an online MCP server and a sign-in in the browser, for which it registers clients by itself, or with a code. Anything else needs a new version of the desktop first; `minAppVersion` keeps the plugin from older ones.
- To take a plugin back, set `"withdrawn": true`. It disappears for new users and goes on working for those who have it. Publishing refuses to go on when a plugin is missing.
- When the address of a service changes, its users have to sign in again.

### The signing key

The details of a plugin decide where a user's sign-ins go. They are therefore signed on the computer of the person who publishes, once for each language, and the desktop connects only with what that key signed: somebody who gets into the server or its database cannot pass off a plugin of their own. The list is not signed, as it only shows what there is.

```sh
go run ./apps/server catalog keygen -o <folder outside the repository>
```

`plugin-catalog.key` never belongs on the server, in the repository or in CI. Keep a backup: without it nothing can be published until a new version of the desktop brings another public key. `plugin-catalog.pub` is built into the desktop, as `HEARTH_PLUGIN_KEY` in `.env` ([.env.example](../../.env.example)).

For the server on your computer, create another key with `-o ~/.hearth-server-dev-key`. Development builds accept what it signed, and nobody else's app does.

## Run it on Cloudflare

[cloudflare](cloudflare) runs the same image in Cloudflare Containers. It is a Wrangler configuration and a Worker that starts the container and passes requests on; the rules of the service stay in Go, which uses nothing of Cloudflare's. Cloudflare's cache answers most requests for plugins, as `Cache-Control` allows it, so a change can take a few minutes to arrive.

```sh
cd apps/server/cloudflare
npm ci
npm run check
npx wrangler secret put HEARTH_DATABASE_URL
npm run deploy   # Needs Docker and a Workers Paid plan.
```

To try it locally, write `HEARTH_DATABASE_URL=…` to `.dev.vars`, with an address that a container can reach, and run `npm run dev`. The cache only works once deployed.

- Cloudflare does not add containers under load by itself. `INSTANCES` and `SIZE` in [index.ts](cloudflare/src/index.ts) set how many share the requests and how large they are. Each opens up to four connections to the database, or as many as `pool_max_conns` in its address says.
- `npm run deploy` takes the address from `HEARTH_API_URL` in `.env` at the root of the repository, a copy of [.env.example](../../.env.example), or from the environment. For your own service, set yours there. Its domain has to be in the Cloudflare account that you deploy to, and Cloudflare then sets up DNS and the certificate.
- Hearth's database is at Supabase, in Tokyo. `LOCATION` in index.ts asks for containers close to it: change it together with the region of the database. The address is that of the transaction pooler, on port 6543, so the server uses no prepared statements. Nothing else may rely on a connection staying the same between transactions either.

## Tests

The tests need a PostgreSQL server where they can create databases, such as the one above, and are skipped without:

```sh
HEARTH_TEST_DATABASE_URL=$HEARTH_DATABASE_URL go test ./apps/server ./internal/plugincatalog
```
