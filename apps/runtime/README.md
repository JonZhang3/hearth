# Hearth runtime

`hearth-runtime` owns Projects, Chats, agents, Git, Terminals and SSH. The desktop starts it and shows what it reports. It can keep running after the desktop quits.

| Path | Content |
| ---- | ------- |
| `cmd/runtime` | `hearth-runtime`: startup, request routing, access from other computers and the `hearth` commands |
| `cmd/ssh-askpass` | `hearth-ssh-askpass`, which passes SSH's questions to the Runtime |
| `cmd/codex-probe`, `cmd/provider-probe` | Diagnostic commands, not shipped |
| `runtimeclient` | Starts the Runtime or finds the one that runs, and the typed client that other programs use |
| `internal/runtime` | The implementation |
| `package` | The script that installs Hearth on a Linux computer without a desktop |
| `internal/providers` | The connections to the agents |

Go keeps programs outside this folder from importing `internal`, so the desktop can only reach the Runtime through `runtimeclient`. Code that both need belongs in the [`internal`](../../internal) folder of the repository root.

## Local socket

The Runtime listens on `run/runtime.sock` in its data folder, on Windows too. Only the user may open the folder, and nothing listens on the network. A connection starts with a greeting that names its channel (requests, host, browser or remote). A requests channel also names its role:

| Role | Use |
| ---- | --- |
| `desktop` | Shows Chats and answers questions. A Runtime has one at a time. |
| `status` | Shows that the Runtime runs while no desktop does |
| `command` | A short command that keeps nothing running |

Who started a Runtime decides who ends it:

| Started by | Ends |
| ---------- | ---- |
| A desktop | With it, or 30 seconds after the last Chat finished, unless the user lets it stay in the background |
| Another computer over SSH (`serve --ssh`) | Never by itself. A desktop with another version replaces it while it has nothing to do. |
| The system or the user (`serve`) | Only by them |

The log of the first two is `logs/runtime.log` in the data folder.

## Without a desktop

`hearth service install` makes a systemd service of the user who runs it, which starts with the computer. `hearth help` lists the other commands. The program `hearth` of the desktop passes them on to the Runtime beside it.

A release holds `hearth-server-linux-<architecture>.tar.gz` and `install-server.sh`, which installs or updates it for one user without root:

```sh
curl -fsSL https://github.com/<repository>/releases/latest/download/install-server.sh | sh
```

## SSH hosts

A desktop copies its version of the Runtime to `~/.hearth/bin/<build>` on the host and runs `hearth-runtime attach` there for each connection. That joins the connection to the Runtime that runs on the host, and only if there is none, the desktop starts one with `serve --ssh`. All computers that connect, and the desktop of the host itself, see the same Projects and Chats.

Earlier versions ran `hearth-relay` on hosts, with its data in `~/.hearth/remote`. The Runtime takes that data over when it first starts (`legacy_relay.go`); while an old `hearth-relay` still works, `attach` uses that instead. Worktrees and accounts stay in `~/.hearth/remote`, as Git and the agents know their paths.

## Remote control

`internal/remotecontrol` lets paired computers control this one, once the user turned that on in the settings or with `hearth remote on`. `hearth pair` lets a device in, `hearth devices` lists them and takes the access back. `remote_computers.go` in `internal/runtime` has the list of what they may do. The computer that controls uses a paired one like an SSH host, except that it cannot run or install anything there itself.

A computer is first looked for in the same network or VPN, and then asked for at the [relay](../relay/README.md), if there is one. Both ways carry the same encrypted connection, with the same keys and the same rights.

- While the switch is on, the Runtime listens on port 7483 (TCP), or on a random one if that is taken. It answers only to private addresses, and a wrong code ends the pairing after ten tries.
- Computers find each other with a question by UDP to the same port. It names the computer that is looked for only by a hash, and only that one answers. Where a network blocks this, the user types the address that the other computer shows with the code.

`config.toml` can change both ways:

```toml
[remote_control]
relay = "https://relay.example.com" # Otherwise that of the build, which may have none.
port = 7483                         # 0 takes no connections from the network.
```

`go run ./apps/desktop/scripts dev` builds these programs with the desktop. To check only the Runtime:

```sh
go test ./apps/runtime/...
```
