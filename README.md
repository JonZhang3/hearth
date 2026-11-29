# Hearth

Hearth is a native desktop coding workspace built with Go and MyGo.

Run the desktop app from the repository root:

```sh
go run ./apps/desktop-native/scripts dev
```

Use the Go version declared in [go.mod](go.mod). Packaging on macOS arm64 also
requires CMake and the system C++ toolchain.

| Task | Command |
| --- | --- |
| Generate Native resources | `go generate ./...` |
| Build | `go build ./...` |
| Test with the race detector | `go test -race ./...` |
| Lint | `golangci-lint run ./...` |
| Build the development bundle | `go run ./apps/desktop-native/scripts dev --build-only` |
| Build SSH Relay for all supported targets | `go run ./apps/desktop-native/scripts relay --all` |

If you use Bun, the root scripts expose the same commands as `bun run dev`,
`build`, `test`, `lint`, `generate`, `package`, and `relay:build`.

For signed installers, updates and the installation rehearsal, see the [Native release guide](docs/desktop-updates.md).

See the [Native development guide](apps/desktop-native/README.md) for platform setup, data directories, and verification.

## License

Copyright 2026 Jon.

Hearth is licensed under the [Apache License 2.0](LICENSE).
Third-party dependencies and assets remain under their respective licenses.
