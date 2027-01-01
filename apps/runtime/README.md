# Hearth runtime

`hearth-runtime` owns Projects, Chats, agents, Git, Terminals and SSH. The desktop starts it and shows what it reports.

| Path | Content |
| ---- | ------- |
| `cmd/runtime` | `hearth-runtime`: startup and request routing |
| `cmd/relay` | `hearth-relay`, the part of the Runtime that is deployed to SSH hosts |
| `cmd/ssh-askpass` | `hearth-ssh-askpass`, which passes SSH's questions to the Runtime |
| `cmd/codex-probe`, `cmd/provider-probe` | Diagnostic commands, not shipped |
| `runtimeclient` | Starts and supervises the Runtime, and the typed client that other programs use |
| `internal/runtime` | The implementation that `hearth-runtime` and `hearth-relay` share |
| `internal/providers` | The connections to the agents |

Go keeps programs outside this folder from importing `internal`, so the desktop can only reach the Runtime through `runtimeclient`. Code that both need belongs in the [`internal`](../../internal) folder of the repository root.

`go run ./apps/desktop/scripts dev` builds these programs with the desktop. To check only the Runtime:

```sh
go test ./apps/runtime/...
```
