package runtime

import (
	"path/filepath"
	"regexp"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// codexSharedHome is the Codex home of an instance: where Codex runs with the
// instance's own sign-in. Every account of the instance shares it.
func codexSharedHome(config c.ProviderInstanceConfig, source map[string]string, home, cwd string) string {
	env, err := BuildProviderEnvironment(config, source, nil, home, cwd)
	if err != nil {
		return codexConfiguredHome(config, home, cwd)
	}
	if path := env["HOME"]; filepath.IsAbs(path) {
		home = path
	}
	return filepath.Clean(codexHome(env, home))
}

// codexConfiguredHome is the home an instance's settings name, or ~/.codex.
func codexConfiguredHome(config c.ProviderInstanceConfig, home, cwd string) string {
	shared := "~/.codex"
	if config.HomePath != nil && *config.HomePath != "" {
		shared = *config.HomePath
	}
	return filepath.Clean(ExpandProviderHome(shared, home, cwd))
}

// Codex names model catalogs per originator as models_cache.<originator>.json.
var codexModelsCache = regexp.MustCompile(`^models_cache(?:\.[^.]+)?\.json$`)

// Databases are opened in the shared home through CODEX_SQLITE_HOME: a linked
// database would get a second write-ahead log beside the link.
var codexSQLiteEntry = regexp.MustCompile(`(?i)\.sqlite(?:-wal|-shm|-journal)?$`)

// codexAccountHome keeps a Codex account's sign-in, and the model catalog that
// depends on it, in the account's home. Secrets and the sandbox are keyed to
// the path of the home that wrote them, so each home keeps its own.
var codexAccountHome = accountHome{
	provider: "Codex",
	signIn:   "auth.json",
	private: func(name string) bool {
		return name == "auth.json" || name == "auth.lock" || name == "auth.json.lock" || codexModelsCache.MatchString(name) || codexSQLiteEntry.MatchString(name)
	},
	local:   []string{"log", "memories", "tmp", ".DS_Store", "app-server-control", "app-server-daemon", "ipc", "secrets", ".sandbox", ".sandbox-bin", ".sandbox-secrets"},
	created: []string{"sessions", "archived_sessions", "sqlite", "shell_snapshots", "worktrees", "skills", "plugins", "cache", "logs", "mcp-oauth-locks", "thread-writer-locks"},
	merged:  []string{"sessions", "archived_sessions"},
	kept:    []string{"worktrees"},
}
