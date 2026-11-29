# GitHub integration

The Native Source Control view resolves GitHub repository and commit links from Git remotes. See the [desktop implementation](../apps/desktop/cmd/workbench/source_github.go).

```sh
go test -race ./apps/desktop/cmd/workbench -run GitHub
```

The [Electron integration design](https://github.com/JonZhang3/hearth/blob/cfe5bba4/docs/github-integration.md) records the previous GitHub App permissions, device authorization and contribution workflows.
