# Hearth relay

Joins a computer and the devices that control it when they cannot reach each other directly. Both connect out to the relay, so no port has to be opened at home or in an office.

The relay cannot read what it carries: the two sides encrypt it with keys that only they have ([devicelink](../../internal/devicelink/devicelink.go)). It sees the network addresses, when something is sent and how much. It has no accounts and no database, and writes nothing down.

## Run it

```sh
docker compose -f apps/relay/compose.yaml up -d --build --wait
curl localhost:7482/healthz
```

Only this machine can reach it. To offer it to others, put a reverse proxy with HTTPS in front that passes WebSockets on, and name the header in which that proxy gives the sender's address.

| Variable | Default | Meaning |
| -------- | ------- | ------- |
| `HEARTH_RELAY_LISTEN` | `127.0.0.1:7482` | Address to listen on |
| `HEARTH_RELAY_MAX_FILE_MB` | 50 | Largest file or folder that one transfer may carry, 0 for no limit |
| `HEARTH_RELAY_MAX_RATE_MB` | 4 | MB per second in each direction of a connection, 0 for no limit |
| `HEARTH_RELAY_IP_HEADER` | none | Header with the sender's address. Set it only behind a proxy that always writes it, or a sender can pretend to be many. |

The relay tells the limit for files to the computers, and they keep to it, as the relay itself cannot see what is a file. The rate holds for everything.

Run only one: a computer and its devices have to meet in the same process. After a restart they all connect again by themselves.

## Use it

A build of the desktop gets the address from `HEARTH_RELAY_URL` ([.env.example](../../.env.example)). A user can choose another relay in `~/.hearth/config.toml`. Two computers need the same one to pair through it. Without a relay, they connect in the same network only.

```toml
[remote_control]
relay = "https://relay.example.com"
```

Addresses without HTTPS are only accepted for the same computer.

## Run it on Cloudflare

[cloudflare](cloudflare) runs the same image in Cloudflare Containers, behind a Worker that starts the container and passes connections on.

```sh
cd apps/relay/cloudflare
npm ci
npm run check
npm run deploy   # Needs Docker and a Workers Paid plan.
```

- `npm run deploy` takes the address from `HEARTH_RELAY_URL` in `.env` at the root of the repository or from the environment. Its domain has to be in the Cloudflare account that you deploy to.
- The container runs while a computer is connected and stops ten minutes after the last one left. With users, that means it always runs.
- `npm run dev` runs it on this computer.

## What it does

| Path | Use |
| ---- | --- |
| `/v1/host` | A computer waits here for its devices |
| `/v1/connect/{address}` | A device asks for a computer, which then opens `/v1/accept/{id}` for it |
| `/v1/pair/{room}` | A device that has a pairing code looks for the computer that shows it |
| `/v1/computers/{address}` | Whether a computer is connected |
| `/healthz` | 200 while the relay runs |

An address is the hash of a secret that only the computer has, so nobody else can wait in its place. Whoever knows an address still needs a key that the computer has accepted.

```sh
go test ./apps/relay ./internal/relaylink ./internal/devicelink
```
