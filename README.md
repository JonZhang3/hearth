# Hearth

Hearth is a native desktop coding workspace built with Go and MyGo.

Run the desktop app from the repository root:

```sh
go run ./apps/desktop/scripts dev
```

Use the Go version declared in [go.mod](go.mod). Packaging on macOS arm64 also
requires CMake and the system C++ toolchain.

| Task | Command |
| --- | --- |
| Generate Desktop resources | `go generate ./...` |
| Build | `go build ./...` |
| Test the changed package while editing | `go test ./<package> -run <Test>` |
| Test with the race detector before pushing | `go test -race ./...` |
| Lint | `golangci-lint run ./...` |
| Build the development bundle | `go run ./apps/desktop/scripts dev --build-only` |
| Build signed release artifacts | `go run ./apps/desktop/scripts release` |
| Build SSH Relay for all supported targets | `go run ./apps/desktop/scripts relay --all` |

For signed installers, updates and the installation rehearsal, see the [Desktop release guide](docs/desktop-updates.md).

See the [Desktop development guide](apps/desktop/README.md) for platform setup, data directories, and verification.

## License

Copyright 2026 Jon.

Hearth is licensed under the [Apache License 2.0](LICENSE).
Third-party dependencies and assets remain under their respective licenses.
