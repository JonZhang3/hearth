package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// HomeOverrides are the settings a Codex home needs at launch. A shadow home
// links .tmp to the shared home, whose configuration names the bundled
// marketplace by the shared home's path. Codex accepts bundled plugins only
// under its own CODEX_HOME, so a shadow home names them through its own path.
// They come before any launch argument, so an explicit source still wins.
func HomeOverrides(home string) []string {
	if !filepath.IsAbs(home) {
		return nil
	}
	if _, err := os.Readlink(filepath.Join(home, ".tmp")); err != nil {
		return nil
	}
	source, _ := json.Marshal(filepath.Join(home, ".tmp", "bundled-marketplaces", "openai-bundled"))
	return []string{"marketplaces.openai-bundled.source=" + string(source)}
}

// environmentHome is the CODEX_HOME an environment list sets.
func environmentHome(environment []string) string {
	home := ""
	for _, entry := range environment {
		if value, ok := strings.CutPrefix(entry, "CODEX_HOME="); ok {
			home = value
		}
	}
	return home
}
