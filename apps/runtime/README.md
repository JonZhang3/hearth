# Hearth runtime

`hearth-runtime` owns Projects, Chats, agents, Git, Terminals and SSH. The desktop starts it and shows what it reports. It can keep running after the desktop quits.

| Path | Content |
| ---- | ------- |
| `cmd/runtime` | `hearth-runtime`: startup and request routing |
| `cmd/relay` | `hearth-relay`, the part of the Runtime that is deployed to SSH hosts |
| `cmd/ssh-askpass` | `hearth-ssh-askpass`, which passes SSH's questions to the Runtime |
| `cmd/codex-probe`, `cmd/provider-probe` | Diagnostic commands, not shipped |
| `runtimeclient` | Starts the Runtime or finds the one that runs, and the typed client that other programs use |
| `internal/runtime` | The implementation that `hearth-runtime` and `hearth-relay` share |
| `internal/providers` | The connections to the agents |

Go keeps programs outside this folder from importing `internal`, so the desktop can only reach the Runtime through `runtimeclient`. Code that both need belongs in the [`internal`](../../internal) folder of the repository root.

## Local socket

The Runtime listens on `run/runtime.sock` in its data folder, on Windows too. Only the user may open the folder, and nothing listens on the network. A connection starts with a greeting that names its channel (requests, host or browser) and its role:

| Role | Use |
| ---- | --- |
| `desktop` | Shows Chats and answers questions. A Runtime has one at a time. |
| `status` | Shows that the Runtime runs while no desktop does |
| `command` | A short command that keeps nothing running |

Without a desktop, the Runtime ends 30 seconds after its last Chat finished, unless the user lets it stay in the background. Its log is `logs/runtime.log` in the data folder.

`go run ./apps/desktop/scripts dev` builds these programs with the desktop. To check only the Runtime:

```sh
go test ./apps/runtime/...
```
