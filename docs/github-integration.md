# Native GitHub integration

GitHub is a native desktop integration shown in Settings → Plugins. It is not an Agent Skill or an MCP connection. The Tasks view is lazy-loaded, and its controls reuse `packages/ui`. GitHub API requests run in the local utility-process Runtime; Git commands use the existing local/SSH execution route.

## Application registration

Register a GitHub App for github.com and enable Device Flow. Configure repository permissions:

- Issues and Pull requests: read/write.
- Contents, Checks, Commit statuses and Metadata: read.
- Account permissions → Email addresses: read, to display the connected account’s private primary email. Without this permission, Hearth uses the public profile email or falls back to the username. Existing users may need to authorize the updated permissions again.

Set the public configuration in the repository-root `.env.local` (ignored by Git), or export it before starting the desktop build:

```sh
export HEARTH_GITHUB_CLIENT_ID='your-public-client-id'
export HEARTH_GITHUB_INSTALLATION_URL='https://github.com/apps/your-app/installations/new'
bun run desktop:dev
```

The same variables configure packaged builds through `vite.main.config.ts`, which explicitly loads the repository-root environment files for the selected Vite mode, regardless of the launch directory. Existing process environment variables take precedence. Restart development after changing these values; packaged applications require a rebuild. No client secret or private key belongs in the application. Without a Client ID the card reports that the integration is not configured. The App must be installed with access to the repositories needed by the user; authorization and installation are separate steps.

Device authorization uses the system browser. Access tokens are encrypted by Electron Main using the existing safeStorage bridge before SQLite persistence. The Renderer receives only the user code and connection metadata. Expired or revoked tokens require authorization again. Disconnect removes the local token and cached private contents; revoke the App separately in GitHub settings when desired.

## Repository roles

A Project host binding owns a development repository, contribution target and optional push repository. Existing forks default to their immediate parent as contribution target; the network source is retained separately. Selecting a target or writable fork updates the binding, including its other Workspaces. Different remotes require an explicit choice.

Tasks aggregate the contribution targets of added Projects, deduplicated by repository. The scope selector can instead display development repositories. Search supports keywords, quoted values, `is`, `state`, `author`, `assignee`, `label`, `review-requested`, `repo` and `@me`. Repository qualifiers can narrow but never widen the selected project scope. Boolean groups and OR/NOT are deliberately rejected. GitHub search pagination is bounded by its 1,000-result limit; incomplete results are labeled.

Existing personal forks are detected and reused. New fork creation opens GitHub in the browser; after returning, use **Detect fork and continue**. GitHub App fork creation has source-installation and destination-all-repositories requirements, so the desktop does not depend on that API. Detection does not create or modify a remote. Creating a PR with push enabled adds a uniquely named remote only when no matching push URL already exists; existing remote names and URLs are preserved.

PR creation verifies the current branch and commit, checks for an existing PR with the same source repository, and pushes only when the user chooses **Push and create PR**. API authorization does not configure Git HTTPS/SSH credentials. Uncommitted work is not committed automatically. A failed PR request can be retried: existing PRs are checked again before writing. Workspace associations are local state and never imply that an Issue has been closed.

Use the existing Source Control interface to fetch, compare, merge or rebase upstream changes. There is no automatic fork synchronization, force push or conflict resolution.

## Verification

Focused suites:

```sh
bun test packages/core/src/github-query.test.ts packages/runtime/src/github-service.test.ts
node --test packages/runtime/src/storage.node-test.ts
bun run typecheck
bun run check:ui-tokens
```

With the Renderer fixture server running as documented in `apps/desktop/test/README.md`:

```sh
bun run test:ui github-tasks
```

Live acceptance requires a registered GitHub App and a dedicated test repository: authorize, inspect private/public access, import an existing fork, create a fork in the browser and detect it, push a test branch, create a Draft PR, retry without duplication, and inspect review/check results. Also verify Git credentials separately on an SSH host. Automated fixtures do not establish live GitHub, native-window or SSH interoperability.
